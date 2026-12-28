package native

import (
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/pkg/storage"
)

// The cases are frontend/tests/iptext.test.mjs's and anonymous.test.mjs's,
// held against the port.

func TestAddressesAreRecognisedAsIPTextRecognisesThem(t *testing.T) {
	for _, s := range []string{"192.168.1.1", "0.0.0.0", "255.255.255.255", "8.8.8.8"} {
		if !isIPv4(s) {
			t.Errorf("%q is IPv4", s)
		}
	}
	for _, s := range []string{"256.1.1.1", "1.2.3", "1.2.3.4.5", "a.b.c.d", ""} {
		if isIPv4(s) {
			t.Errorf("%q is not IPv4", s)
		}
	}
	for _, s := range []string{
		"2001:db8::1", "::1", "::", "fe80::1%eth0", "2001:0db8:0000:0000:0000:0000:0000:0001",
		"::ffff:192.0.2.1", "2001:db8:0:0:1::1", "fe80::a00:27ff:fe4e:66a1",
	} {
		if !isIPv6(s) {
			t.Errorf("%q is IPv6", s)
		}
	}
	for _, s := range []string{
		"1::2::3", "2001:db8:::1", "2001:db8:0:0:0:0:0:0:1", "gggg::1", "192.168.1.1", "12:34", "",
	} {
		if isIPv6(s) {
			t.Errorf("%q is not IPv6", s)
		}
	}
}

func TestAddressesInTextAreReplacedAsIPTextReplacesThem(t *testing.T) {
	mask := func(ip string) string { return "<" + ip + ">" }
	for _, c := range []struct{ in, want string }{
		{"link down on 192.168.1.1 now", "link down on <192.168.1.1> now"},
		{"link down on 2001:db8::1 now", "link down on <2001:db8::1> now"},
		{"peer fe80::1%eth0 lost", "peer <fe80::1%eth0> lost"},
		{"192.168.1.1 -> 2001:db8::64", "<192.168.1.1> -> <2001:db8::64>"},
		{"sent to [2001:db8::1]:162", "sent to [<2001:db8::1>]:162"},
		// What must not be touched.
		{"1.3.6.1.2.1.1.1.0 = up", "1.3.6.1.2.1.1.1.0 = up"},
		{".1.3.6.1.4.1.9.1.1 nope", ".1.3.6.1.4.1.9.1.1 nope"},
		{"reached 192.168.1.1.", "reached <192.168.1.1>."},
		{"version 1.2.3 released", "version 1.2.3 released"},
		{"at 12:34:56 today", "at 12:34:56 today"},
		{"", ""},
	} {
		if got := replaceAddresses(c.in, mask); got != c.want {
			t.Errorf("replaceAddresses(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	var a anonymizer
	if got := a.text("2001:db8::1 talked to 2001:db8::2 and 2001:db8::1"); got != "Device-1 talked to Device-2 and Device-1" {
		t.Errorf("the same address maps to one label: %q", got)
	}
}

func TestTheMasksAreTheWebviews(t *testing.T) {
	var a anonymizer
	summary := a.text("ifInOctets reached 912.5, above 900, on 10.0.0.1")
	if strings.Contains(summary, "10.0.0.1") || !strings.Contains(summary, "ifInOctets") || !strings.Contains(summary, "912.5") {
		t.Errorf("a summary is masked and the rest survives: %q", summary)
	}
	if a.text("a 10.0.0.1 b") != "a "+a.ip("10.0.0.1")+" b" {
		t.Error("the same address maps to the same label in text and alone")
	}
	if v6 := a.text("trap from fe80::1 received"); strings.Contains(v6, "fe80::1") {
		t.Errorf("an IPv6 literal is masked: %q", v6)
	}
	if a.host("core-sw-01") != "Host-1" || a.host("edge") != "Host-2" || a.host("core-sw-01") != "Host-1" {
		t.Error("host names are labelled Host-N, stably")
	}
	if got := a.cidr("10.1.0.0/24"); got != a.ip("10.1.0.0")+"/24" {
		t.Errorf("a CIDR keeps its prefix: %q", got)
	}
	for _, c := range []struct{ got, want string }{
		{maskVendor("ciscoSystems"), "[vendor]"},
		{maskVendor(""), ""},
		{maskSysDescr("Cisco IOS"), "[device description]"},
		{maskSysDescr(""), ""},
		{maskString("public"), "••••••"},
		{maskString(""), ""},
		{maskMac("00:1a:2b:3c:4d:5e"), "00:1a:2b:••:••:••"},
		{maskMac("001a.2b3c.4d5e"), "••:••:••:••:••:••"},
		{a.ip(""), ""},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

// drawn is every text the frame drew, as Gio's labels describe themselves
// to the router.
func (s *shell) drawn() string {
	var texts []string
	for _, n := range s.r.AppendSemantics(nil) {
		if n.Desc.Label != "" {
			texts = append(texts, n.Desc.Label)
		}
	}
	return strings.Join(texts, "\n")
}

// Ctrl+Shift+A switches Anonymous Mode from anywhere, as App.svelte does: the
// badge shows at the end of the tabs, a target is drawn as its Device-N, and
// switched off the address comes back. Settings > General switches it too,
// on Save, and nothing about it is written to any document.
func TestNamesAreHiddenInWhatIsSaid(t *testing.T) {
	a := &anonymizer{}
	if s := "lookup nas.corp.example: no such host"; a.shownSaid(s) != s || a.shownAt("udp://nas:514") != "udp://nas:514" {
		t.Error("hidden while nothing asks for it")
	}
	a.on = true
	for _, x := range [][2]string{
		{"lookup nas on 10.0.0.53:53: read udp 10.0.0.2:40000->10.0.0.53:53: i/o timeout", "lookup Host-1 on Device-1:53: read udp Device-2:40000->Device-1:53: i/o timeout"},
		{"lookup nas.corp.example.: no such host", "lookup Host-2: no such host"},
		{"tls: certificate is valid for nas.corp.example, not www.corp.example", "tls: certificate is valid for Host-2, not Host-3"},
		{"nas.corp.example ESMTP Postfix 3.8.1", "Host-2 ESMTP Postfix 3.8.1"},
		{"OpenSSH_9.6p1 Ubuntu-3ubuntu13.5", "OpenSSH_9.6p1 Ubuntu-3ubuntu13.5"},
		{"context deadline exceeded", "context deadline exceeded"},
	} {
		if got := a.shownSaid(x[0]); got != x[1] {
			t.Errorf("%q is said as %q", x[0], got)
		}
	}
	if a.shownCard("enx001122334455") != "enx001122••••••" || a.shownCard("enp3s0") != "enp3s0" {
		t.Errorf("a card is %q", a.shownCard("enx001122334455"))
	}
	for _, x := range [][2]string{
		{"tls://nas.corp.example:6514", "tls://Host-2:6514"}, {"nas:514", "Host-1:514"}, {"nas", "Host-1"},
		{"udp://10.0.0.53:514", "udp://Device-1:514"}, {"tcp://[2001:db8::1]:601", "tcp://[Device-3]:601"},
	} {
		if got := a.shownAt(x[0]); got != x[1] {
			t.Errorf("%q is shown as %q", x[0], got)
		}
	}
}

func TestAnonymousModeMasksWhatTheWindowDraws(t *testing.T) {
	s := newShell(t, 1400)
	s.press("4", key.ModShortcut)
	s.frame()
	showSessions(s, []storage.Session{{ID: "a", OID: loadOID, Targets: []string{"127.0.0.1"}, IntervalMs: 10000}}, map[string]bool{"a": true}, nil)
	s.u.openWatched("127.0.0.1", nil)
	s.frame()
	if got := s.drawn(); !strings.Contains(got, "127.0.0.1") || strings.Contains(got, "ANON") {
		t.Fatalf("before: the target is drawn and no badge is:\n%s", got)
	}
	s.press("A", key.ModShortcut|key.ModShift)
	s.frame()
	got := s.drawn()
	if !s.u.anon.on || !strings.Contains(got, "Device-1") || strings.Contains(got, "127.0.0.1") {
		t.Errorf("Ctrl+Shift+A masks the target:\n%s", got)
	}
	if !strings.Contains(got, "ANON") {
		t.Errorf("the badge is drawn:\n%s", got)
	}
	// It works with a dialog open, as the webview reads it first.
	s.press(",", key.ModShortcut)
	s.frame()
	if !s.u.settings.open || !s.u.settings.general.anon.Value {
		t.Fatal("the settings open on Anonymous Mode as the window shows it")
	}
	s.press("A", key.ModShortcut|key.ModShift)
	s.frame()
	if s.u.anon.on {
		t.Error("Ctrl+Shift+A with the settings open switches it off")
	}
	// Save applies what the box says.
	s.u.settings.general.anon.Value = true
	s.u.saveSettings()
	s.frame()
	if !s.u.anon.on || !strings.Contains(s.drawn(), "Device-1") {
		t.Error("Save applies the box and the same address keeps its label")
	}
	s.press("A", key.ModShortcut|key.ModShift)
	s.frame()
	if got := s.drawn(); s.u.anon.on || !strings.Contains(got, "127.0.0.1") || strings.Contains(got, "ANON") {
		t.Errorf("switched off, the address comes back and the badge goes:\n%s", got)
	}
	if strings.Contains(s.app.stateOf("settings"), "anonymous") {
		t.Error("nothing about Anonymous Mode is written")
	}
}
