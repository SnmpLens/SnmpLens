package native

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// fakeTraps is the listener and the sender as the Traps tab asks them.
type fakeTraps struct {
	trapMu      sync.Mutex
	listening   bool
	trapRefused []snmp.TrapUserRefusal
	sent        []string
}

func (f *fakeTraps) ListenForTraps() (snmp.TrapListenerInfo, error) {
	f.trapMu.Lock()
	defer f.trapMu.Unlock()
	f.listening = true
	return snmp.TrapListenerInfo{Users: 2, Refused: f.trapRefused}, nil
}

func (f *fakeTraps) StopTrapListener() {
	f.trapMu.Lock()
	f.listening = false
	f.trapMu.Unlock()
}

func (f *fakeTraps) TrapListenerEngineID() string { return "8000000005736e6d706c656e73" }

func (f *fakeTraps) SendTrap(target string, port int, community, version, oid string, vars []snmp.TrapVariable) error {
	f.trapMu.Lock()
	defer f.trapMu.Unlock()
	f.sent = append(f.sent, fmt.Sprintf("trap %s:%d %s %s %s %v", target, port, community, version, oid, vars))
	return nil
}

// SendInform is answered, except by 10.9.x.x, which never acknowledges.
func (f *fakeTraps) SendInform(target string, port int, community, version, oid string, vars []snmp.TrapVariable) snmp.InformResult {
	f.trapMu.Lock()
	f.sent = append(f.sent, fmt.Sprintf("inform %s:%d %s %s %s %v", target, port, community, version, oid, vars))
	f.trapMu.Unlock()
	if strings.HasPrefix(target, "10.9.") {
		return snmp.InformResult{}
	}
	return snmp.InformResult{Acknowledged: true, ResponseTimeMs: 4}
}

// GetOidDetails names linkDown and ifIndex, and gives a Cisco notification
// no MIB names its vendor.
func (f *fakeTraps) GetOidDetails(oid string) mib.OidDetails {
	switch {
	case oid == "1.3.6.1.6.3.1.1.5.3":
		return mib.OidDetails{Name: "IF-MIB::linkDown"}
	case strings.HasPrefix(oid, "1.3.6.1.2.1.2.2.1.1."):
		return mib.OidDetails{Name: "IF-MIB::ifIndex"}
	case strings.HasPrefix(oid, "1.3.6.1.4.1.9."):
		return mib.OidDetails{Vendor: "Cisco"}
	}
	return mib.OidDetails{}
}

func (f *fakeTraps) sentList() []string {
	f.trapMu.Lock()
	defer f.trapMu.Unlock()
	return append([]string(nil), f.sent...)
}

// trap is a "newTrap" event's payload as pkg/snmp emits it.
func trap(source, version, pdu, oid string, extra ...snmp.Result) map[string]any {
	vars := []snmp.Result{
		{Oid: ".1.3.6.1.2.1.1.3.0", Type: "TimeTicks", Value: uint64(8640123)},
		{Oid: ".1.3.6.1.6.3.1.1.4.1.0", Type: "ObjectIdentifier", Value: oid},
	}
	return map[string]any{
		"source": source, "version": version, "pduType": pdu,
		"timestamp": time.Now().UTC().Format(time.RFC3339), "variables": append(vars, extra...),
	}
}

// What arrives is listed newest first, named as the loaded MIBs name it,
// filtered as TrapPanel.svelte filters, and said as a toast only while the
// tab is not the one shown — a burst as its first and "and N more".
func TestTheTrapsThatArriveAreListedAndFiltered(t *testing.T) {
	s := newShell(t, 1280)
	s.u.m.onEvent("newTrap", trap("10.0.0.1", "2c", "Trap", ".1.3.6.1.6.3.1.1.5.3",
		snmp.Result{Oid: ".1.3.6.1.2.1.2.2.1.1.3", Type: "Integer", Value: 3}))
	said := s.settle("the first trap", func() bool { return len(s.u.traps.list) == 1 })
	if len(said) != 1 || said[0] != "New Trap received from 10.0.0.1" {
		t.Errorf("said %q", said)
	}
	for i := 0; i < 3; i++ {
		s.u.m.onEvent("newTrap", trap("10.0.0.2", "3", "Inform", ".1.3.6.1.4.1.9.9.41.2.0.1"))
	}
	s.settle("the burst", func() bool { return len(s.u.traps.list) == 4 })
	s.u.traps.gateEnds = time.Now()
	said = s.settle("the burst's summary", func() bool { return s.u.traps.more == 0 })
	if len(said) != 1 || said[0] != "and 3 more traps" {
		t.Errorf("the burst said %q", said)
	}

	s.u.tab.Selected = indexOf(tabTraps)
	s.frame()
	list := s.u.traps.list
	if list[0].source != "10.0.0.2" || list[3].source != "10.0.0.1" {
		t.Errorf("not newest first: %s … %s", list[0].source, list[3].source)
	}
	if got := s.u.trapMessage(list[3]); got != "IF-MIB::linkDown" {
		t.Errorf("a v2c linkDown reads %q", got)
	}
	if got := s.u.trapMessage(list[0]); got != "Cisco · 1.3.6.1.4.1.9.9.41.2.0.1" {
		t.Errorf("a vendor's notification reads %q", got)
	}
	if v, ok := list[3].vars[0].Value.(int64); !ok || (&trapVar{Type: "TimeTicks", Value: v}).shown(mib.OidInfo{}, "en") != "1d 0h 0m 1s (8,640,123)" {
		t.Errorf("the uptime is %T %v", list[3].vars[0].Value, list[3].vars[0].Value)
	}

	// A date, and one octet that only its hexadecimal tells from a text.
	for _, c := range []struct {
		x    trapVar
		info mib.OidInfo
		want string
	}{
		{trapVar{Type: "OctetString", Value: "07:E6:0C:1F:0C:00:00:00"}, mib.OidInfo{Writing: mib.Writing{Hint: "2d-1d-1d,1d:1d:1d.1d,1a1d:1d"}}, "2022-12-31 12:00:00"},
		{trapVar{Type: "OctetString", Value: "A0", Sent: "a0"}, mib.OidInfo{EnumValues: map[string]int64{"a": 0, "c": 2}, Writing: mib.Writing{Bits: true}}, "a(0), c(2)"},
		{trapVar{Type: "Integer", Value: int64(2)}, mib.OidInfo{EnumValues: map[string]int64{"down": 2}}, "down(2)"},
		{trapVar{Type: "Null"}, mib.OidInfo{}, "-"},
	} {
		if got := c.x.shown(c.info, "en"); got != c.want {
			t.Errorf("%+v is shown %q, not %q", c.x, got, c.want)
		}
	}

	s.u.traps.version.Selected = 3 // v3
	if n := len(s.u.traps.filtered(time.Now())); n != 3 {
		t.Errorf("%d v3 notifications", n)
	}
	s.u.traps.version.Selected = 0
	s.u.traps.search.SetText("ifindex")
	if n := len(s.u.traps.filtered(time.Now())); n != 0 {
		t.Errorf("the search reads names: %d", n)
	}
	s.u.traps.search.SetText("2.2.1.1.3")
	if got := s.u.traps.filtered(time.Now()); len(got) != 1 || got[0].source != "10.0.0.1" {
		t.Errorf("the search by OID found %d", len(got))
	}
	s.u.traps.search.SetText("")
	list[3].at = time.Now().Add(-20 * time.Minute)
	s.u.traps.span.Selected = 2 // 15 minutes
	if n := len(s.u.traps.filtered(time.Now())); n != 3 {
		t.Errorf("%d in the last 15 minutes", n)
	}
	s.u.traps.span.Selected = 0

	// Shown, the tab says nothing of what arrives.
	before := len(s.said)
	s.u.m.onEvent("newTrap", trap("10.0.0.3", "1", "Trap", ".1.3.6.1.6.3.1.1.5.1"))
	s.settle("a trap on the tab", func() bool { return len(s.u.traps.list) == 5 })
	if len(s.said) != before {
		t.Errorf("said %q with the tab shown", s.said[before:])
	}

	// A row opens on its varbinds, and Clear All asks first.
	s.push(&list[3].row)
	if !list[3].open {
		t.Error("the row did not open")
	}
	s.push(&s.u.traps.clear)
	if len(s.u.traps.list) != 5 {
		t.Fatal("cleared without asking")
	}
	s.push(&s.u.traps.clear)
	if len(s.u.traps.list) != 0 || s.u.m.head.traps != 0 {
		t.Errorf("%d left, badge %d", len(s.u.traps.list), s.u.m.head.traps)
	}
}

// Start listens with the settings' users and marks the ones it refused; the
// strip lists who is heard, and who is not.
func TestTheListenerIsStartedAndWhoItHearsIsShown(t *testing.T) {
	s := newShell(t, 1280)
	s.app.ids = app.SnmpIdentifiers{
		V3: app.V3Block{User: "admin", SecLevel: "AuthPriv"}, AcceptDefaultUser: true,
		Profiles: []app.CredentialProfile{
			{ID: "p-1", Name: "Core", Version: "v3", V3: app.V3Block{User: "ops", SecLevel: "AuthNoPriv"}, AcceptTraps: true},
			{ID: "p-2", Name: "Lab", Version: "v3", V3: app.V3Block{User: "lab", SecLevel: "NoAuthNoPriv"}},
			{ID: "p-3", Name: "Edge", Version: "v2c", Community: "edge"},
		},
	}
	s.app.trapRefused = []snmp.TrapUserRefusal{{User: "ops", Reason: "no passphrase"}}
	s.u.tab.Selected = indexOf(tabTraps)
	s.settle("who is heard", func() bool { return len(s.u.traps.users) == 3 && s.u.traps.engineID != "" })
	users := s.u.traps.users
	if users[0].ref != "default" || !users[0].accepted || users[1].user != "ops" || users[2].accepted {
		t.Errorf("heard %+v", users)
	}
	s.push(&s.u.traps.toggle)
	said := s.settle("the listener", func() bool { return !s.u.traps.busy && len(s.u.traps.refused) == 1 })
	if len(said) != 2 || !strings.HasPrefix(said[0], "Trap listener started") || !strings.Contains(said[1], "no passphrase") {
		t.Errorf("said %q", said)
	}
}

// The sender sends what the form says, the default community when its field
// is empty, and an INFORM nobody acknowledges is said as one that did not
// arrive.
func TestATrapAndAnInformAreSent(t *testing.T) {
	s := newShell(t, 1280)
	s.app.ids = app.SnmpIdentifiers{Community: "public"}
	s.u.tab.Selected = indexOf(tabTraps)
	s.frame()
	s.push(&s.u.traps.sendToggle)
	f := &s.u.traps.send
	s.settle("the default community", func() bool { return f.defaultCommunity == "public" })
	s.push(&f.send)
	if said := s.settle("no target", func() bool { return true }); len(said) != 1 || said[0] != "Please enter a target IP." {
		t.Errorf("said %q", said)
	}
	f.target.SetText("10.0.0.9")
	s.push(&f.add)
	f.vars[0].oid.SetText("1.3.6.1.2.1.1.5.0")
	f.vars[0].value.SetText("lab-sw")
	s.push(&f.send)
	s.settle("the trap", func() bool { return len(s.app.sentList()) == 1 && !f.sending })
	if got := s.app.sentList()[0]; got != "trap 10.0.0.9:162 public v2c 1.3.6.1.4.1.99999.1 [{1.3.6.1.2.1.1.5.0 OctetString lab-sw}]" {
		t.Errorf("sent %s", got)
	}

	f.version.Selected = 0 // v1
	f.kind.Selected = 1    // inform
	f.target.SetText("10.9.0.1")
	f.community.SetText("private")
	s.frame()
	if sendVersions[f.version.Selected] != "v2c" {
		t.Error("an INFORM left as v1")
	}
	s.push(&f.send)
	said := s.settle("the inform", func() bool { return len(s.app.sentList()) == 2 && !f.sending })
	if !strings.HasPrefix(s.app.sentList()[1], "inform 10.9.0.1:162 private v2c") {
		t.Errorf("sent %s", s.app.sentList()[1])
	}
	if len(said) == 0 || said[len(said)-1] != "Inform not acknowledged: no response from the receiver" {
		t.Errorf("said %q", said)
	}
}

// The listener's failure is said as its cause, as trapListenerMessage says
// it.
func TestTheListenersFailureIsSaidAsItsCause(t *testing.T) {
	for _, c := range []struct {
		detail any
		want   string
	}{
		{snmp.TrapListenerError{Port: 162, Cause: "privileged", Detail: "permission denied"}, "traps.bind.privileged"},
		{snmp.TrapListenerError{Port: 162, Detail: "something else"}, "traps.listenerError"},
		{"a bare string", "traps.listenerError"},
	} {
		if got := trapListenerMessage(c.detail); got.key != c.want {
			t.Errorf("%v: %s", c.detail, got.key)
		}
	}
}

// A search reads what it always did of a notification, the source, each OID and each value as it
// is exported, each by itself; and what there is to read is made once, not at every frame.
func TestASearchOfTheTrapsIsMadeOnce(t *testing.T) {
	s := newShell(t, 1280)
	p := &s.u.traps
	arrive := func(source string, vars ...snmp.Result) {
		t.Helper()
		n := len(p.list) + 1
		s.u.m.onEvent("newTrap", trap(source, "2c", "Trap", ".1.3.6.1.6.3.1.1.5.3", vars...))
		s.settle("the trap", func() bool { return len(p.list) == n })
	}
	arrive("fe80::AB", snmp.Result{Oid: ".1.3.6.1.2.1.31.1.1.1.18.7", Type: "OctetString", Value: "Étage 2\n\"Uplink\""})
	arrive("10.0.0.7", snmp.Result{Oid: ".1.3.6.1.2.1.2.2.1.1.3", Type: "Integer", Value: 4242}, snmp.Result{Oid: ".1.3.6.1.2.1.2.2.1.7.3", Type: "Null"})
	found := func(search string) (sources []string) {
		p.search.SetText(search)
		for _, it := range p.filtered(time.Now()) {
			sources = append(sources, it.source)
		}
		return sources
	}
	both := []string{"10.0.0.7", "fe80::AB"}
	for range 2 {
		for _, c := range []struct {
			search string
			want   []string
		}{
			{"", both},
			{"FE80::ab", both[1:]},
			{"1.31.1.1.1.18.7", both[1:]},
			{"étage 2", both[1:]},
			{`\n\"uplink\""`, both[1:]}, // as JSON writes it
			{"4242", both[:1]},
			{"null", both[:1]},
			{"1.3.6.1.6.3.1.1.5.3", both},
			{"10.0.0.71.3.6", nil}, // its source, then an OID
			{"10.0.0.7 1.3.6", nil},
			{"2.2.1.1.34242", nil}, // an OID, then its value
		} {
			if got := found(c.search); !slices.Equal(got, c.want) {
				t.Errorf("%q found %q, not %q", c.search, got, c.want)
			}
		}
	}

	// One that arrives while a search is typed is searched as the others.
	p.search.SetText("uplink")
	arrive("10.0.0.8", snmp.Result{Oid: ".1.3.6.1.2.1.31.1.1.1.18.9", Type: "OctetString", Value: "UPLINK to core"})
	if got := found("uplink"); !slices.Equal(got, []string{"10.0.0.8", "fe80::AB"}) {
		t.Errorf("once another has arrived, %q are found", got)
	}

	// As much is done for thirty values as for the few above.
	p.search.SetText("nowhere")
	few := testing.AllocsPerRun(10, func() { p.filtered(time.Now()) })
	var vars []snmp.Result
	for i := range 30 {
		vars = append(vars, snmp.Result{Oid: fmt.Sprintf(".1.3.6.1.2.1.2.2.1.8.%d", i), Type: "Integer", Value: i})
	}
	arrive("10.0.0.9", vars...)
	p.filtered(time.Now())
	if many := testing.AllocsPerRun(10, func() { p.filtered(time.Now()) }); many != few {
		t.Errorf("searched again, thirty values more take %v allocations instead of %v", many, few)
	}
}
