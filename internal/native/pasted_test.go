package native

import (
	"os"
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/netaddr"
)

// A page's address is what a browser gives to be copied: the machine in it is what is meant.
func TestAPagesAddressIsItsMachine(t *testing.T) {
	for text, want := range map[string]string{
		"10.0.0.5":                               "10.0.0.5",
		" core.example ":                         "core.example",
		"https://core.example":                   "core.example",
		"https://core.example:8443/login?to=/#a": "core.example:8443",
		"http://me:secret@core.example/":         "core.example",
		"http://[2001:db8::5]:81/x":              "[2001:db8::5]:81",
		"192.168.1.0/24":                         "192.168.1.0/24",
	} {
		if got := pasted(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
	d := &dnsTool{}
	d.typ.Selected = 0
	for text, want := range map[string]string{"https://www.good.test/page": "www.good.test", "www.good.test:80": "www.good.test", "2001:db8::5": "2001:db8::5", ".": ".", "_sip._tcp.good.test": "_sip._tcp.good.test"} {
		d.name.SetText(text)
		if got := d.typed().Name; got != want {
			t.Errorf("the DNS is asked %q for %q", got, text)
		}
	}
	if as := typedAs(pasted("https://core.example/login")); as != typedName {
		t.Errorf("in the list it is %v", as)
	}
}

func TestATargetIsKnownWithoutItsPort(t *testing.T) {
	book := &app.TargetBook{List: []app.Target{{Address: "10.0.0.5:1161"}, {Address: "10.0.0.6"}, {Address: "10.0.0.7:161"}, {Address: "10.0.0.7:1161"}}}
	for typed, want := range map[string]string{"10.0.0.5": "10.0.0.5:1161", "10.0.0.5:1161": "10.0.0.5:1161", "10.0.0.6": "10.0.0.6", "10.0.0.7": "", "10.0.0.8": "", "10.0.0.5:99": ""} {
		one, listed := targetTyped(book, typed)
		if one.Address != want || listed != (want != "") {
			t.Errorf("%s: %q, %v", typed, one.Address, listed)
		}
	}
}

// What is wrong with a range is said of the part that is, before anything is asked.
func TestAWrongRangeIsNamed(t *testing.T) {
	for _, c := range []struct{ addresses, ports, key, part string }{
		{"10.0.0.0/24, 10.0.1.10-50", "22, 80", "", ""},
		{"not a range", "", "ipScanner.wrongRange", "not"},
		{"10.0.0.1, 10.0.0.0/33", "", "ipScanner.wrongRange", "10.0.0.0/33"},
		{"10.0.0.20-10", "", "ipScanner.wrongRange", "10.0.0.20-10"},
		{", ,", "", "ipScanner.wrongRange", ", ,"},
		{"10.0.0.0/8", "", "ipScanner.tooLarge", ""},
		{"10.0.0.1", "80, http", "ipScanner.wrongPorts", "http"},
		{"10.0.0.1", "1-1000", "ipScanner.manyPorts", ""},
	} {
		m := ipScanWrong(app.IPScanRequest{Addresses: c.addresses, Ports: c.ports})
		if m.key != c.key || c.part != "" && m.args[1] != c.part {
			t.Errorf("%q, %q: %+v", c.addresses, c.ports, m)
		}
	}
}

// A refusal is said in the window's language, one of a server's too.
func TestARefusedAddressIsSaidInTheLanguage(t *testing.T) {
	s := newShell(t, 1200)
	fr, err := i18n.Load(os.DirFS("../../frontend/src/i18n"), "fr")
	if err != nil {
		t.Fatal(err)
	}
	s.u.spoken.Store(fr)
	if said := s.u.reason(netaddr.ValidTarget("not a host")); !strings.Contains(said, "ni un nom de machine") {
		t.Errorf("%q", said)
	}
}
