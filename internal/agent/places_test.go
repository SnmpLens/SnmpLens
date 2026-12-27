package agent

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestAPlaceIsReadAsItIsWritten(t *testing.T) {
	for text, want := range map[string]string{
		"192.0.2.7":                   "192.0.2.7",
		" [2001:db8::0007] ":          "2001:db8::7",
		"::ffff:192.0.2.7":            "192.0.2.7",
		"fe80::1%eth0":                "fe80::1",
		"192.0.2.77/24":               "192.0.2.0/24",
		"::ffff:192.0.2.0/120":        "192.0.2.0/24",
		"10.0.0.0/8":                  "10.0.0.0/8",
		"192.0.2.10-192.0.2.40":       "192.0.2.10-192.0.2.40",
		"192.0.2.10-40":               "192.0.2.10-192.0.2.40",
		"192.0.2.0-192.0.2.255":       "192.0.2.0/24",
		"2001:db8::/32":               "2001:db8::/32",
		"fc00::/7":                    "fc00::/7",
		"2001:db8::1-2001:db8::ff":    "2001:db8::1-2001:db8::ff",
		"Corp.Example.":               "corp.example",
		"*.corp.example":              "corp.example",
		"zürich.example":              "xn--zrich-kva.example",
		"switch-01":                   "switch-01",
		"lan":                         "lan",
		"_ldap._tcp.dc.corp.internal": "_ldap._tcp.dc.corp.internal",
	} {
		p, err := ParsePlace(text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		if p.String() != want {
			t.Errorf("%q is kept as %q, want %q", text, p, want)
		}
		if again, err := ParsePlace(p.String()); err != nil || again != p {
			t.Errorf("%q, kept as %q, is read back as %q, %v", text, p, again, err)
		}
	}
}

func TestWhatWouldListTheInternetIsRefused(t *testing.T) {
	for text, want := range map[string]error{
		"":                    ErrNotAPlace,
		"*":                   ErrNotAPlace,
		"10.0.0":              ErrNotAPlace,
		"127.1":               ErrNotAPlace,
		"host.0x7f":           ErrNotAPlace,
		"192.0.2.0/33":        ErrNotAPlace,
		"192.0.2.40-10":       ErrNotAPlace,
		"192.0.2.1-::1":       ErrNotAPlace,
		"192.0.2.1-host":      ErrNotAPlace,
		"-oProxy.example":     ErrNotAPlace,
		"a b.example":         ErrNotAPlace,
		"https://a.example/x": ErrNotAPlace,
		"0.0.0.0/0":           ErrPlaceTooBig,
		"10.0.0.0/7":          ErrPlaceTooBig,
		"9.0.0.0-11.0.0.0":    ErrPlaceTooBig,
		"::/0":                ErrPlaceTooBig,
		"2000::/3":            ErrPlaceTooBig,
		"::ffff:0.0.0.0/90":   ErrPlaceTooBig,
		"com":                 ErrPlaceOpen,
		"*.CO.UK":             ErrPlaceOpen,
		"github.io":           ErrPlaceOpen,
	} {
		if p, err := ParsePlace(text); !errors.Is(err, want) {
			t.Errorf("%q is read as %q, %v, want %v", text, p, err, want)
		}
	}
}

func TestOnlyWhatIsListedIsReached(t *testing.T) {
	r := ReachOf([]string{"192.0.2.0/24", "198.51.100.10-198.51.100.20", "2001:db8:1::/48", "corp.example", "zürich.example", "0.0.0.0/0", "nonsense/8"},
		[]string{"203.0.113.9", "Core-SW.other.example", "fe80::1%eth0"})
	for host, want := range map[string]bool{
		"192.0.2.200":                   true,
		"::ffff:192.0.2.200":            true,
		"192.0.3.1":                     false,
		"198.51.100.20":                 true,
		"198.51.100.21":                 false,
		"2001:db8:1:ffff::1":            true,
		"2001:db8:2::1":                 false,
		"corp.example":                  true,
		"WWW.Corp.Example.":             true,
		"a.b.corp.example":              true,
		"evilcorp.example":              false,
		"corp.example.attacker.example": false,
		"ZÜRICH.example":                true,
		"www.xn--zrich-kva.example":     true,
		"zurich.example":                false,
		"203.0.113.9":                   true,
		"203.0.113.10":                  false,
		"core-sw.other.example":         true,
		"below.core-sw.other.example":   false,
		"other.example":                 false,
		"fe80::1%eth1":                  true,
		"3221226184":                    false, // 192.0.2.200, for some systems
		"192.0.712":                     false,
		"":                              false,
		"8.8.8.8":                       false,
	} {
		name, ok := HostName(host)
		if got := ok && r.Host(name); got != want {
			t.Errorf("%q, written %q: reached %v, want %v", host, name, got, want)
		}
	}
}

func TestANameWrittenBackwardsIsItsAddress(t *testing.T) {
	r := ReachOf([]string{"192.0.2.0/24", "2001:db8:1::/48"}, []string{"203.0.113.9"})
	for name, want := range map[string]bool{
		"7.2.0.192.in-addr.arpa":           true,
		"2.0.192.in-addr.arpa":             true,
		"0.192.in-addr.arpa":               false,
		"in-addr.arpa":                     false,
		"9.113.0.203.in-addr.arpa":         true,
		"113.0.203.in-addr.arpa":           false,
		"8.8.8.8.in-addr.arpa":             false,
		"300.2.0.192.in-addr.arpa":         false,
		"secret.2.0.192.in-addr.arpa":      false,
		"007.2.0.192.in-addr.arpa":         false,
		"1.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa": true,
		"2.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa": false,
	} {
		written, _ := HostName(name)
		if got := r.Name(written); got != want {
			t.Errorf("%q: asked %v, want %v", name, got, want)
		}
	}
}

func TestTheNetworkTestsAreOffInAFileFromBefore(t *testing.T) {
	dir := t.TempDir()
	if _, err := Change(dir, func(a *Access) { a.Enabled, a.Targets = true, []string{"10.0.0.1"} }); err != nil {
		t.Fatal(err)
	}
	if a, err := Load(dir); err != nil || a.Tests || len(a.Places) != 0 {
		t.Errorf("a file that says nothing of them: %+v, %v", a, err)
	}
}

func TestSeveralPlacesAreReadAtOnce(t *testing.T) {
	got, err := ReadPlaces("192.0.2.10 - 192.0.2.40, https://user:pw@www.Corp.example/login\n10.0.0.0/8;192.0.2.7:8443 192.0.2.50-60")
	var said []string
	for _, p := range got {
		said = append(said, p.String())
	}
	if want := []string{"192.0.2.10-192.0.2.40", "www.corp.example", "10.0.0.0/8", "192.0.2.7", "192.0.2.50-192.0.2.60"}; err != nil || !slices.Equal(said, want) {
		t.Errorf("%q, %v", said, err)
	}
	if got, err := ReadPlaces("corp.example, com"); got != nil || !errors.Is(err, ErrPlaceOpen) || !strings.HasPrefix(err.Error(), `"com": `) {
		t.Errorf("%v, %v", got, err)
	}
	if ErrPlaceOpen.Place != "" {
		t.Error("the error of one is said of all")
	}
	if _, err := ReadPlaces(" ,\n"); !errors.Is(err, ErrNotAPlace) {
		t.Errorf("nothing: %v", err)
	}
}
