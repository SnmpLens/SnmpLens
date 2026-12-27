package snmpdiag

import (
	"encoding/hex"
	"net"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

func octets(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// report is what net-snmp 5.9.5 answers a discovery with, and answer a v2c GET.
const (
	report = "3069020103300f02040a1b2c3d020300ffe3040100020103" +
		"0421301f041180001f8880d0b8a51e4c5b4f690000000002010302022a30040004000400" +
		"3030041180001f8880d0b8a51e4c5b4f69000000000400a81902040a1b2c3d0201000201003" +
		"00b3009060a2b060106030f01010400"
	answer = "302e02010104067075626c6963a2210204112233440201000201003013301106082b060102010103004305" + "0012d687aa"
)

func TestAHeaderSaysWhoseAnswerItIs(t *testing.T) {
	h, err := readHeader(octets(t, answer))
	if err != nil || h.version != 1 || h.id != 0x11223344 || h.pdu != pduResponse || h.first != "1.3.6.1.2.1.1.3.0" {
		t.Errorf("%+v %v", h, err)
	}
	// Those SnmpLens itself writes, in each version.
	id, msg, err := discovery()
	if err != nil {
		t.Fatal(err)
	}
	if h, err = readHeader(msg); err != nil || h.version != 3 || h.id != id || h.engine != "" || h.maxSize != maxAnswer {
		t.Errorf("%+v %v", h, err)
	}
	v := &voice{version: gosnmp.Version3, level: gosnmp.AuthPriv, engine: clock{id: "\x80\x00\x1f\x88\x04lab", boots: 3, secs: 77, at: time.Now()},
		user: &gosnmp.UsmSecurityParameters{UserName: "ops", AuthoritativeEngineID: "\x80\x00\x1f\x88\x04lab", AuthenticationProtocol: gosnmp.SHA,
			AuthenticationPassphrase: ops.AuthPass, PrivacyProtocol: gosnmp.AES, PrivacyPassphrase: ops.PrivPass}}
	if err := v.user.InitSecurityKeys(); err != nil {
		t.Fatal(err)
	}
	id, msg, err = v.message(get(upTime))
	if err != nil {
		t.Fatal(err)
	}
	if h, err = readHeader(msg); err != nil || h.id != id || h.engine != v.engine.id || h.boots != 3 || h.secs < 77 || h.pdu != 0 || h.first != "" {
		t.Errorf("%+v %v", h, err)
	}
	for _, bad := range []string{"", "30", "3080", "3005020104", "300302010", "30030201ff", "ffffffff"} {
		if len(bad)%2 == 1 {
			bad += "0"
		}
		if h, err := readHeader(octets(t, bad)); err == nil {
			t.Errorf("%s is read as %+v", bad, h)
		}
	}
}

func TestAnEngineSaysWhatItWasMadeFrom(t *testing.T) {
	for id, want := range map[string][3]string{
		"800000090300112233445566"[:22]:              {"800000090300112233445566"[:22], "ciscoSystems", "00:11:22:33:44:55"},
		"80001f8801c0a80001":                         {"80001f8801c0a80001", "net-snmp", "192.168.0.1"},
		"80001f880220010db8000000000000000000000001": {"80001f880220010db8000000000000000000000001", "net-snmp", "2001:db8::1"},
		"80001f88046c61620a1b5b":                     {"80001f88046c61620a1b5b", "net-snmp", "lab ["},
		"00000009aabbccdd":                           {"00000009aabbccdd", "ciscoSystems", ""},
		"8000":                                       {"8000", "", ""},
	} {
		text, vendor, holds := engineID(octets(t, id))
		if got := [3]string{text, vendor, holds}; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
}

func FuzzReadHeader(f *testing.F) {
	f.Add(octets(f, answer))
	f.Add(octets(f, report))
	_, msg, _ := discovery()
	f.Add(msg)
	f.Fuzz(func(t *testing.T, b []byte) {
		h, err := readHeader(b)
		if err == nil && (h.id > 1<<31-1 || h.boots < 0 || h.secs < 0) {
			t.Errorf("%+v", h)
		}
		engineID([]byte(h.engine))
	})
}

// What an answer holds is read by gosnmp: nothing of it may end the process.
func FuzzOpen(f *testing.F) {
	f.Add(octets(f, answer), false)
	f.Add(octets(f, report), true)
	plain := &voice{version: gosnmp.Version2c, community: "public"}
	user := &voice{version: gosnmp.Version3, user: &gosnmp.UsmSecurityParameters{UserName: "ops"}, engine: clock{id: "\x80\x00\x1f\x88\x04lab", at: time.Now()}}
	f.Fuzz(func(t *testing.T, b []byte, third bool) {
		v := plain
		if third {
			v = user
		}
		p, err := v.open(b)
		if err == nil {
			refusal(header{}, p)
			for _, o := range p.Variables {
				under(o, mib2)
			}
		}
	})
}

// A device that answers without end, or with anything but SNMP, ends as one that is silent.
func TestWhatIsNoAnswerIsPassedOver(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			_, from, err := c.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			for range 200 {
				_, _ = c.WriteToUDPAddrPort([]byte("this is no SNMP"), from)
				_, _ = c.WriteToUDPAddrPort(octets(t, answer), from) // another's
				_, _ = c.WriteToUDPAddrPort(octets(t, report), from)
			}
		}
	}()
	found(t, diagnosed(t, community(c.LocalAddr().String(), "v2c", "public")), "portSilent", "-answers")
}
