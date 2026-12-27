//go:build !js

package ipscan

import (
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// table is what a machine answers with its NetBIOS names: each its name, its suffix and
// whether it is a group's.
func table(names ...string) []byte {
	b := append([]byte{0x53, 0x4c, 0x84, 0, 0, 0, 0, 1, 0, 0, 0, 0, 32}, netbiosQuestion[13:45]...)
	b = append(b, 0, 0, 0x21, 0, 1, 0, 0, 0, 0, 0, byte(1+18*len(names)+46), byte(len(names)))
	for _, n := range names {
		row := []byte("               \x00\x04\x00")
		copy(row, n[1:len(n)-1])
		row[15] = n[len(n)-1]
		if n[0] == 'G' {
			row[16] |= 0x80
		}
		b = append(b, row...)
	}
	return append(b, make([]byte, 46)...)
}

func TestAMachineSaysItsNetBIOSName(t *testing.T) {
	if len(netbiosQuestion) != 50 {
		t.Fatalf("the question is %d octets", len(netbiosQuestion))
	}
	b := table("G\x01\x02__MSBROWSE__\x02\x01", "GWORKGROUP\x1e", "GWORKGROUP\x00", "UFILES\x20", "UFILES\x00", "UOTHER\x00")
	if n, ok := netbiosName(b); !ok || n != (OwnName{Name: "FILES", Group: "WORKGROUP", By: ByNetBIOS}) {
		t.Errorf("%v %+v", ok, n)
	}
	for i := range b {
		netbiosName(b[:i])
	}
	if _, ok := netbiosName(table("GWORKGROUP\x00")); ok {
		t.Error("a group is a machine")
	}
}

func TestAMachineSaysItsMulticastName(t *testing.T) {
	for a, want := range map[string]string{"10.0.0.20": "20.0.0.10.in-addr.arpa.",
		"2001:db8::1": "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa."} {
		q, name := mdnsQuestion(netip.MustParseAddr(a))
		if name != want {
			t.Errorf("%s: %s", a, name)
		}
		var m dnsmessage.Message
		if err := m.Unpack(q); err != nil {
			t.Fatal(err)
		}
		if _, ok := mdnsName(q, name); ok {
			t.Error("the question is taken for an answer")
		}
		m.Response = true
		m.Answers = []dnsmessage.Resource{
			{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("other."), Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}, Body: &dnsmessage.TXTResource{TXT: []string{"x"}}},
			{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}, Body: &dnsmessage.PTRResource{PTR: dnsmessage.MustNewName("printer.local.")}},
		}
		b, err := m.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if n, ok := mdnsName(b, name); !ok || n.Name != "printer.local" || n.By != ByMDNS {
			t.Errorf("%v %+v", ok, n)
		}
		if _, ok := mdnsName(b, "9.9.9.9.in-addr.arpa."); ok {
			t.Error("the name of another address is taken")
		}
	}
}

func FuzzOwnNames(f *testing.F) {
	f.Add(table("UFILES\x00"))
	q, _ := mdnsQuestion(netip.MustParseAddr("10.0.0.20"))
	f.Add(q)
	f.Add([]byte{0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xc0})
	f.Fuzz(func(t *testing.T, b []byte) {
		if n, ok := netbiosName(b); ok && (n.Name == "" || len([]rune(n.Name)) > 15) {
			t.Errorf("%+v", n)
		}
		mdnsName(b, "20.0.0.10.in-addr.arpa.")
	})
}
