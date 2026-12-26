package native

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"SnmpLens/internal/app"
)

// fakeOverrides holds each target's overrides as Go would, opened, and what
// was written.
type fakeOverrides struct {
	ovMu     sync.Mutex
	defaults app.TargetOverrides
	own      map[string]app.TargetOverride
	made     []app.CredentialProfile
	ovErr    error
}

func (f *fakeOverrides) TargetOverrides(address string) (app.TargetOverrides, error) {
	f.ovMu.Lock()
	defer f.ovMu.Unlock()
	v := f.defaults
	v.Own = f.own[address]
	if i := strings.LastIndex(address, ":"); i > 0 {
		v.PortInAddress = 1161
	}
	return v, nil
}

func (f *fakeOverrides) SetTargetOverride(address string, was, o app.TargetOverride) error {
	f.ovMu.Lock()
	defer f.ovMu.Unlock()
	if f.ovErr != nil {
		return f.ovErr
	}
	if !reflect.DeepEqual(was, f.own[address]) {
		return fmt.Errorf("%s was not what the form was opened on", address)
	}
	if f.own == nil {
		f.own = map[string]app.TargetOverride{}
	}
	f.own[address] = o
	return nil
}

func (f *fakeOverrides) SaveTargetAsProfile(address string, p app.CredentialProfile, transport app.TargetOverride) (app.SnmpSaved, error) {
	f.ovMu.Lock()
	f.made = append(f.made, p)
	f.ovMu.Unlock()
	transport.Profile = "p-made01"
	return app.SnmpSaved{}, f.SetTargetOverride(address, f.own[address], transport)
}

func (f *fakeOverrides) overrideOf(address string) (app.TargetOverride, bool) {
	f.ovMu.Lock()
	defer f.ovMu.Unlock()
	o, ok := f.own[address]
	return o, ok
}

func overridesShell(t *testing.T) *shell {
	s := newShell(t, 1400)
	s.app.defaults = app.TargetOverrides{
		Community: "public", SnmpVersion: "v2c", Port: 161, Timeout: 5, Retries: 1, Repetitions: 50,
		V3:       app.V3Block{User: "ops", SecLevel: "AuthPriv", AuthProto: "SHA", PrivProto: "AES"},
		Profiles: []app.CredentialProfile{{ID: "p-core01", Name: "Core", Version: "v3", V3: app.V3Block{User: "core", SecLevel: "AuthPriv"}}},
	}
	nine := 9
	s.app.own = map[string]app.TargetOverride{"127.0.0.1": {Timeout: &nine}}
	s.u.openTargets(true)
	// The first frame opens the target the form is asked for: the answer for
	// one that is not open is let go of.
	s.frame()
	if at := s.u.targets.at; at != "127.0.0.1" {
		t.Fatalf("the window opened on %q", at)
	}
	return s
}

// The form opens under the row with what is stored, gives the target a
// profile, its own identifiers or the defaults, and closes on a save.
func TestATargetsOverridesAreEditedUnderItsRow(t *testing.T) {
	s := overridesShell(t)
	d := &s.u.targets
	t127 := app.Target{Address: "127.0.0.1", Enabled: true}
	s.u.openOverrides(t127, -1)
	s.settle("the overrides", func() bool { return d.overridesFor == "127.0.0.1" })
	o := &d.ov
	if o.identity.Selected != 0 || !o.timeout.Value || o.timeoutEd.Text() != "9" || o.port.Value || o.custom() {
		t.Fatalf("opened as identity %d, timeout %v %q, port %v", o.identity.Selected, o.timeout.Value, o.timeoutEd.Text(), o.port.Value)
	}

	// A profile: the identifiers of its own are not sent.
	o.identity.Selected = 1
	o.community.Value = true
	o.communityEd.SetText("ignored")
	s.frame()
	s.push(&o.save)
	s.settle("the save", func() bool { return d.overridesFor == "" })
	got, _ := s.app.overrideOf("127.0.0.1")
	if got.Profile != "p-core01" || got.Community != nil || got.Timeout == nil || *got.Timeout != 9 {
		t.Errorf("with a profile: %+v", got)
	}

	// Its own identifiers: only what is switched on and filled in.
	s.u.openOverrides(t127, -1)
	s.settle("the overrides", func() bool { return d.overridesFor == "127.0.0.1" })
	if o.identity.Selected != 1 {
		t.Errorf("the profile given is not the one shown: %d", o.identity.Selected)
	}
	o.identity.Selected = 2
	s.frame()
	s.tick(&o.community)
	o.communityEd.SetText("private")
	s.tick(&o.v3)
	o.user.SetText("alice")
	o.level.Selected = 3 // AuthPriv, after "(use default)"
	s.tick(&o.retries)
	o.retryEd.SetText("4")
	s.tick(&o.repeats)
	o.repeatsEd.SetText("10")
	s.push(&o.save)
	s.settle("the save", func() bool { return d.overridesFor == "" })
	got, _ = s.app.overrideOf("127.0.0.1")
	if got.Profile != "" || got.Community == nil || *got.Community != "private" || got.SnmpVersion != nil ||
		got.V3 == nil || *got.V3 != (app.V3Block{User: "alice", SecLevel: "AuthPriv"}) || *got.Retries != 4 || *got.Repetitions != 10 {
		t.Errorf("its own: %+v, v3 %+v", got, got.V3)
	}

	// A number out of bounds saves nothing; Escape closes the form first.
	s.u.openOverrides(t127, -1)
	s.settle("the overrides", func() bool { return d.overridesFor == "127.0.0.1" })
	o.retryEd.SetText("1000")
	s.push(&o.save)
	if d.overridesFor == "" {
		t.Error("retries of 1000 were saved")
	}
	s.press("⎋", 0)
	if d.overridesFor != "" || !d.open {
		t.Errorf("Escape: form %q, dialog open %v", d.overridesFor, d.open)
	}

	// Clear takes everything away.
	s.u.openOverrides(t127, -1)
	s.settle("the overrides", func() bool { return d.overridesFor == "127.0.0.1" })
	s.push(&o.clear)
	s.settle("the clear", func() bool { return d.overridesFor == "" })
	if got, _ := s.app.overrideOf("127.0.0.1"); got != (app.TargetOverride{}) {
		t.Errorf("cleared: %+v", got)
	}
}

// "Save as a profile" makes one of the target's identifiers over the
// defaults, named after the target unless named, a name taken made unique;
// one the profile rules refuse is said under the button.
func TestATargetsIdentifiersAreSavedAsAProfile(t *testing.T) {
	s := overridesShell(t)
	d := &s.u.targets
	s.u.openOverrides(app.Target{Address: "127.0.0.1", Label: "edge", Enabled: true}, -1)
	s.settle("the overrides", func() bool { return d.overridesFor == "127.0.0.1" })
	o := &d.ov
	o.identity.Selected = 2
	s.frame()
	s.tick(&o.version)
	o.versionSel.Selected = slices.Index(versions, "v3")
	s.tick(&o.v3)
	o.user.SetText("alice")
	s.frame()

	s.push(&o.saveAs)
	if o.profileErr != "This security level needs an authentication passphrase." || len(s.app.made) != 0 {
		t.Errorf("no passphrase: %q, made %d", o.profileErr, len(s.app.made))
	}

	o.authPass.SetText("auth-pass-1")
	o.privPass.SetText("priv-pass-1")
	s.push(&o.saveAs)
	said := s.settle("the profile", func() bool { return d.overridesFor == "" })
	if len(s.app.made) != 1 {
		t.Fatalf("made %d profiles", len(s.app.made))
	}
	p := s.app.made[0]
	if p.Name != "edge identifiers" || p.Version != "v3" || p.V3.User != "alice" || p.V3.SecLevel != "AuthPriv" ||
		p.V3.AuthProto != "SHA" || p.V3.AuthPass != "auth-pass-1" || !p.AcceptTraps || p.Community != "" {
		t.Errorf("made %+v", p)
	}
	if !slices.Contains(said, "Profile “edge identifiers” created and given to this target.") {
		t.Errorf("said %q", said)
	}
	if got, _ := s.app.overrideOf("127.0.0.1"); got.Profile != "p-made01" || got.Timeout == nil || *got.Timeout != 9 {
		t.Errorf("the target: %+v", got)
	}

	// A name taken is made unique, as uniqueName makes it.
	s.u.openOverrides(app.Target{Address: "127.0.0.1", Enabled: true}, -1)
	s.settle("the overrides", func() bool { return d.overridesFor == "127.0.0.1" })
	o.identity.Selected = 2
	s.frame()
	o.community.Value = true
	o.communityEd.SetText("lab")
	o.profileName.SetText("core")
	s.push(&o.saveAs)
	s.settle("the profile", func() bool { return d.overridesFor == "" })
	if len(s.app.made) != 2 || s.app.made[1].Name != "core 2" || s.app.made[1].Version != "v2c" || s.app.made[1].Community != "lab" {
		t.Errorf("made %+v", s.app.made)
	}
}

// A target whose address names its port is offered no port.
func TestAPortInTheAddressIsNotOffered(t *testing.T) {
	s := overridesShell(t)
	d := &s.u.targets
	d.at = "127.0.0.1:1161"
	s.app.book.List[0].Address = d.at
	s.u.readTargets(s.app.book)
	s.u.openOverrides(app.Target{Address: d.at, Enabled: true}, -1)
	s.settle("the overrides", func() bool { return d.overridesFor != "" })
	o := &d.ov
	o.port.Value = true
	o.portEd.SetText("2161")
	if ov, ok := o.transport(); !ok || ov.Port != nil {
		t.Errorf("a port beside the address's: %+v", ov)
	}
}
