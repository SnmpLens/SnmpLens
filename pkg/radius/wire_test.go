package radius

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"net"
	"slices"
	"strings"
	"testing"
)

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 2865, 7.1: nemo, whose password is arctangent, under "xyzzy5461".
func TestTheExampleOfRFC2865(t *testing.T) {
	asked := unhex(t, `01 00 00 38 0f 40 3f 94 73 97 80 57 bd 83 d5 cb 98 f4 22 7a 01 06 6e 65 6d 6f 02 12 0d be 70 8d 93 d4 13 ce 31 96 e4 3f 78 2a 0a ee 04 06 c0 a8 01 10 05 06 00 00 00 03`)
	answer := unhex(t, `02 00 00 26 86 fe 22 0e 76 24 ba 2a 10 05 f6 bf 9b 55 e0 b2 06 06 00 00 00 01 0f 06 00 00 00 00 0e 06 c0 a8 01 03`)
	p, err := read(asked)
	if err != nil {
		t.Fatal(err)
	}
	if got := hidden("arctangent", "xyzzy5461", p.auth); !bytes.Equal(got, p.get(attrUserPassword)) {
		t.Errorf("% x", got)
	}
	if !bytes.Equal(p.bytes(), asked) {
		t.Errorf("% x", p.bytes())
	}
	a, err := read(answer)
	if err != nil {
		t.Fatal(err)
	}
	if !a.signed(p.auth, "xyzzy5461") || a.signed(p.auth, "xyzzy5462") {
		t.Error("the answer is not signed as it is")
	}
	want := []Attribute{{Name: "Service-Type", Value: "Login-User (1)"}, {Name: "Login-Service", Value: "Telnet (0)"}, {Name: "Login-IP-Host", Value: "192.168.1.3"}}
	if got := a.attributes(); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

// The examples of RFC 5997, 6: a Status-Server and its answer, under "xyzzy5461".
func TestTheExampleOfRFC5997(t *testing.T) {
	p, err := read(unhex(t, `0c da 00 26 8a 54 f4 68 6f b3 94 c5 28 66 e3 02 18 5d 06 23 50 12 5a 66 5e 2e 1e 84 11 f3 e2 43 82 20 97 c8 4f a3`))
	if err != nil {
		t.Fatal(err)
	}
	if has, right := p.checked(p.auth, "xyzzy5461"); !has || !right {
		t.Error("the Message-Authenticator is not what it is")
	}
	a, err := read(unhex(t, `02 da 00 14 ef 0d 55 2a 4b f2 d6 93 ec 2b 6f e8 b5 41 1d 66`))
	if err != nil || !a.signed(p.auth, "xyzzy5461") {
		t.Errorf("%v", err)
	}
}

// The examples of RFC 2759, 9.2, and RFC 3079, 3.5.3.
func TestTheExamplesOfMSCHAP(t *testing.T) {
	server, peer := unhex(t, `5B 5D 7C 7D 7B 3F 2F 3E 3C 2C 60 21 32 26 26 28`), unhex(t, `21 40 23 24 25 5E 26 2A 28 29 5F 2B 3A 33 7C 7E`)
	hash := ntHash("clientPass")
	if want := unhex(t, `44 EB BA 8D 53 12 B8 D6 11 47 44 11 F5 69 89 AE`); !bytes.Equal(hash, want) {
		t.Errorf("% X", hash)
	}
	response := ntResponse(hash, server, peer, "User")
	if want := unhex(t, `82 30 9E CD 8D 70 8B 5E A0 8F AA 39 81 CD 83 54 42 33 11 4A 3D 85 D6 DF`); !bytes.Equal(response, want) {
		t.Errorf("% X", response)
	}
	if !bytes.Equal(ntResponse(hash, server, peer, `DOMAIN\User`), response) {
		t.Error("the domain is hashed")
	}
	proof := serverProof(hash, server, peer, response, "User")
	if proof != "S=407A5589115FD0D6209F510FE9C04566932CDA56" || !proves(proof+" M=Welcome", proof) || proves("S=407A", proof) {
		t.Error(proof)
	}
	send, _ := chapKeys(hash, response)
	if want := unhex(t, `8B 7C DC 14 9B 99 3A 1B A1 18 CB 15 3F 56 DC CB`); !bytes.Equal(send, want) {
		t.Errorf("% X", send)
	}
	for s, want := range map[string]int{"E=691 R=1 C=00 V=3 M=Bad": 691, "E=648": 648, "": 0, "E=": 0, "E=99999999999999999999": 0, "nothing": 0} {
		if got := chapError(s); got != want {
			t.Errorf("%q: %d", s, got)
		}
	}
}

func TestAttributesAreNamed(t *testing.T) {
	vlan := func(tag byte, id string) []attr {
		return []attr{{attrTunnelType, []byte{tag, 0, 0, 13}}, {attrTunnelMedium, []byte{tag, 0, 0, 6}}, {attrTunnelGroup, append([]byte{tag}, id...)}}
	}
	for _, c := range []struct {
		in   attr
		want Attribute
	}{
		{number(27, 3600), Attribute{Name: "Session-Timeout", Value: "3600"}},
		{attr{27, []byte{1}}, Attribute{Name: "Session-Timeout", Value: "0x01"}},
		{text(11, "guests"), Attribute{Name: "Filter-Id", Value: "guests"}},
		{attr{25, []byte("abc")}, Attribute{Name: "Class", Value: "0x616263 (abc)"}},
		{attr{25, []byte{0, 1}}, Attribute{Name: "Class", Value: "0x0001"}},
		{attr{8, []byte{10, 0, 0, 9}}, Attribute{Name: "Framed-IP-Address", Value: "10.0.0.9"}},
		{attr{97, []byte{0, 56, 0x20, 1, 0xd, 0xb8}}, Attribute{Name: "Framed-IPv6-Prefix", Value: "2001:db8::/56"}},
		{attr{attrTunnelGroup, []byte("\x03voice")}, Attribute{Name: "Tunnel-Private-Group-Id", Value: "voice", Tag: 3}},
		{attr{attrTunnelGroup, []byte("120")}, Attribute{Name: "Tunnel-Private-Group-Id", Value: "120"}},
		{attr{attrTunnelType, []byte{1, 0, 0, 13}}, Attribute{Name: "Tunnel-Type", Value: "VLAN (13)", Tag: 1}},
		{attr{56, []byte{'1', 0, 0, 30}}, Attribute{Name: "Egress-VLANID", Value: "tagged 30"}},
		{attr{58, []byte("2staff")}, Attribute{Name: "Egress-VLAN-Name", Value: "untagged staff"}},
		{attr{attrTunnelPassword, []byte("\x00\x80\x01secretly hidden!")}, Attribute{Name: "Tunnel-Password", Hidden: 19}},
		{attr{200, []byte{1, 2}}, Attribute{Name: "Attribute 200", Value: "0x0102"}},
		{text(18, "a\x1b[31mred\u202e\nline"), Attribute{Name: "Reply-Message", Value: "a[31mred line"}},
		{ofVendor(vendorCisco, 1, []byte("shell:priv-lvl=15")), Attribute{Name: "Cisco-AVPair", Value: "shell:priv-lvl=15"}},
		{ofVendor(vendorCisco, 1, []byte("psk=the key of the Wi-Fi")), Attribute{Name: "Cisco-AVPair", Value: "psk=(…)"}},
		{ofVendor(vendorCisco, 1, []byte("ipsec:tunnel-password=private")), Attribute{Name: "Cisco-AVPair", Value: "ipsec:tunnel-password=(…)"}},
		{ofVendor(vendorCisco, 1, []byte("psk-mode=ascii")), Attribute{Name: "Cisco-AVPair", Value: "psk-mode=ascii"}},
		{ofVendor(vendorMicrosoft, msSendKey, make([]byte, 50)), Attribute{Name: "MS-MPPE-Send-Key", Hidden: 50}},
		{ofVendor(14988, 8, []byte("10M/10M")), Attribute{Name: "Mikrotik-Rate-Limit", Value: "10M/10M"}},
		{ofVendor(14823, 2, []byte{0, 0, 0, 9}), Attribute{Name: "Aruba-User-Vlan", Value: "9"}},
		{ofVendor(vendorCisco, 250, []byte{9}), Attribute{Name: "ciscoSystems 250", Value: "0x09"}},
		{attr{attrVendor, []byte{0, 0, 0, 9, 1}}, Attribute{Name: "ciscoSystems", Value: "0x0000000901"}},
		{attr{attrVendor, nil}, Attribute{Name: "Vendor-Specific"}},
	} {
		got := (&packet{attrs: []attr{c.in}}).attributes()
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%+v, not %+v", got, c.want)
		}
	}
	for _, c := range []struct {
		in    []attr
		id    string
		whole bool
	}{
		{vlan(0, "42"), "42", true},
		{vlan(1, "staff"), "staff", true},
		{append(vlan(2, "20"), vlan(1, "10")...), "10", true},
		{vlan(0, "42")[1:], "42", false},
		{[]attr{text(attrTunnelGroup, "42")}, "42", false},
		{nil, "", false},
	} {
		if id, whole := (&packet{attrs: c.in}).vlanOf(); id != c.id || whole != c.whole {
			t.Errorf("%q %v, not %q %v", id, whole, c.id, c.whole)
		}
	}
}

func TestATextOfTheNetworkMovesNothing(t *testing.T) {
	for in, want := range map[string]string{"a\r\nb": "a  b", "\u2067x\u2069": "x", "é中": "é中", "\x00": "", "\u2028": ""} {
		if got := Clean(in); got != want {
			t.Errorf("%q", got)
		}
	}
}

// Whatever comes from the network is read or refused, and never more than that.

func FuzzPacket(f *testing.F) {
	f.Add(unhex(f, `02 00 00 26 86 fe 22 0e 76 24 ba 2a 10 05 f6 bf 9b 55 e0 b2 06 06 00 00 00 01 0f 06 00 00 00 00 0e 06 c0 a8 01 03`))
	all := &packet{code: accessAccept}
	for k := range standard {
		all.attrs = append(all.attrs, attr{k, []byte{1, 2, 3, 4}})
	}
	for v, of := range ofVendors {
		for k := range of {
			all.attrs = append(all.attrs, ofVendor(v, k, []byte{1, 2, 3, 4}))
		}
	}
	f.Add(all.sealed("x"))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := read(b)
		if err != nil {
			return
		}
		for _, a := range p.attributes() {
			if a.Value != Clean(a.Value) || a.Name != Clean(a.Name) || a.Name == "" {
				t.Errorf("%q is %q", a.Name, a.Value)
			}
		}
		p.vlanOf()
		p.eap()
		p.checked(p.auth, "x")
		p.signed(p.auth, "x")
		revealed(p.vendor(vendorMicrosoft, msSendKey), "x", p.auth)
		if again, err := read(p.bytes()); err != nil || !bytes.Equal(again.raw, p.raw) {
			t.Errorf("% x is not written as it was read", p.raw)
		}
	})
}

// eapOf has a try answer what a server says inside a tunnel.
func FuzzInsideTheTunnel(f *testing.F) {
	f.Add([]byte{typeMSCHAP, opChallenge, 7, 0, 0, 16, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 's'})
	f.Add([]byte{typeMSCHAP, opFailure, 7, 0, 0, 'E', '=', '6', '9', '1'})
	f.Add(message{eapRequest, 1, typeTLV, append([]byte{0x80, tlvResult, 0, 2, 0, 1, 0, tlvBinding, 0, 56}, make([]byte, 56)...)}.bytes())
	f.Add(message{eapRequest, 1, typeIdentity, nil}.bytes())
	f.Add(avp(vendorMicrosoft, msCHAP2Success, []byte("\x01S=00")))
	f.Fuzz(func(t *testing.T, b []byte) {
		q := &try{Request: Request{User: "u", Password: "p"}, keys: make([]byte, 128)}
		c := q.chapWith(make([]byte, 16))
		m, _ := innerEAP(b, 3)
		none := (*chap)(nil)
		for _, with := range []**chap{&none, &c} {
			if out := q.inMSCHAP(m.data, with); len(out) > 0 && len(out) != 1 && int(binary.BigEndian.Uint16(out[2:])) != len(out) {
				t.Errorf("% x", out)
			}
		}
		if out := q.results(m.data, c); len(out) < 6 {
			t.Errorf("% x", out)
		}
		for _, a := range avps(b) {
			chapError(string(a.data))
		}
		if m, ok := readEAP(b); ok {
			_ = m.said()
			if again, ok := readEAP(m.bytes()); !ok || again.kind != m.kind || !bytes.Equal(again.data, m.data) {
				t.Errorf("%+v is not written as it was read", m)
			}
		}
	})
}

// FuzzExchange has a server say anything at all after another, to a try that is under way: it
// ends, and gives the password to nobody.
func FuzzExchange(f *testing.F) {
	start := message{eapRequest, 2, typePEAP, []byte{flagStart}}.bytes()
	f.Add(byte(3), slices.Concat([]byte{byte(len(start))}, start, []byte{10}, message{eapRequest, 3, typePEAP, []byte{flagMore | flagLength, 0, 0, 1}}.bytes()))
	f.Add(byte(0), []byte{1, 2, 3})
	f.Fuzz(func(t *testing.T, method byte, says []byte) {
		here, there := net.Pipe()
		defer here.Close()
		q := &try{Request: Request{User: "u", Password: "the password itself", Secret: "s", Method: Methods[int(method)%len(Methods)], MTU: 300, Timeout: minWait, TLS: true}, conn: here, host: "x"}
		if q.Method == Status || q.Method == EAPTLS {
			return
		}
		q.now = timeNow
		go func() {
			defer there.Close()
			buf := make([]byte, maxPacket)
			for {
				n, err := there.Read(buf)
				if err != nil {
					return
				}
				if InTunnel(q.Method) && bytes.Contains(buf[:n], []byte("the password itself")) {
					panic("the password is given")
				}
				p, err := read(buf[:n])
				if err != nil || len(says) == 0 {
					return
				}
				size := min(int(says[0]), len(says)-1)
				out := &packet{code: accessChallenge, id: p.id, auth: p.auth, attrs: carrying(says[1 : 1+size])}
				says = says[1+size:]
				if _, err := there.Write(signedBy(out, p.auth, "s")); err != nil {
					return
				}
			}
		}()
		var err error
		if kind := eapKinds[q.Method]; kind != 0 {
			err = q.eap(kind)
		} else {
			err = q.plain()
		}
		q.concluded(err)
		q.report.judge(timeNow())
		if q.report.Outcome == Accepted {
			t.Error("nobody accepted it")
		}
	})
}
