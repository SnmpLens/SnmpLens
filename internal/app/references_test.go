package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestTheServersReferredTo(t *testing.T) {
	r := References{Time: " ntp1.example, ntp2.example:1123 ;ntp1.example\n", DNS: "[2001:db8::53]:53 192.0.2.53"}
	if got := r.TimeServers(); !slices.Equal(got, []string{"ntp1.example", "ntp2.example:1123"}) {
		t.Errorf("%q", got)
	}
	if got := r.DNSServers(); !slices.Equal(got, []string{"[2001:db8::53]:53", "192.0.2.53"}) {
		t.Errorf("%q", got)
	}
	for list, good := range map[string]bool{"": true, "ntp1.example, 10.0.0.5": true, "ntp1.example, -d": false, "a b;c/d": false,
		"1.1.1.1,1.1.1.2,1.1.1.3,1.1.1.4,1.1.1.5,1.1.1.6,1.1.1.7,1.1.1.8,1.1.1.9": false} {
		if err := CheckReferences(list); (err == nil) != good {
			t.Errorf("%q: %v", list, err)
		}
	}
}

// They are written the same way however they were typed, a list that cannot be is refused,
// and one that somebody else wrote is not shown.
func TestTheReferencesAreKept(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	l := &Lifecycle{a: a}
	was := l.GeneralSettings()
	is := was
	is.References = References{Time: "ntp1.example ,ntp2.example", DNS: "10.0.0.53", DHCP: "10.0.0.1 10.0.0.2"}
	if err := l.SaveGeneralSettings(was, is); err != nil {
		t.Fatal(err)
	}
	want := References{Time: "ntp1.example, ntp2.example", DNS: "10.0.0.53", DHCP: "10.0.0.1, 10.0.0.2"}
	if got := l.Settings().References; got != want || l.GeneralSettings().References != want {
		t.Errorf("%+v", got)
	}
	docs, err := a.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	var kept map[string]any
	if err := json.Unmarshal([]byte(docs["settings"]), &kept); err != nil || len(kept) != 1 {
		t.Errorf("%v %s", err, docs["settings"])
	}
	if got := want.DHCPServers(); len(got) != 2 || got[1].String() != "10.0.0.2" {
		t.Errorf("%v", got)
	}
	for _, list := range []string{"dhcp.example", "2001:db8::1", "10.0.0.1:67"} {
		if CheckAddresses(list) == nil {
			t.Errorf("%s was taken", list)
		}
	}
	is.References.DNS = "--help"
	if err := l.SaveGeneralSettings(l.GeneralSettings(), is); err == nil || !strings.Contains(err.Error(), "--help") {
		t.Errorf("%v", err)
	}
	if err := a.StateSave("settings", `{"references":{"time":"ntp1.example","dns":"$(reboot)","dhcp":"dhcp.example"}}`); err != nil {
		t.Fatal(err)
	}
	if got := l.Settings().References; got != (References{Time: "ntp1.example"}) {
		t.Errorf("%+v", got)
	}
}
