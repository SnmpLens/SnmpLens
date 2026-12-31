package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/snmp"
)

// fakeSnmp is the identifiers as the SNMP section reads and writes them.
type fakeSnmp struct {
	snmpMu   sync.Mutex
	ids      app.SnmpIdentifiers
	locked   error
	keyState app.SettingsKeyState
	written  []app.SnmpIdentifiers
	// writtenOver is what each was said to have been.
	writtenOver []app.SnmpIdentifiers
	withAsked   []string
	earlier     bool
}

func (f *fakeSnmp) SnmpIdentifiers() (app.SnmpIdentifiers, error) {
	f.snmpMu.Lock()
	defer f.snmpMu.Unlock()
	return f.ids, f.locked
}

func (f *fakeSnmp) SaveSnmpIdentifiers(was, ids app.SnmpIdentifiers) (app.SnmpSaved, error) {
	f.snmpMu.Lock()
	defer f.snmpMu.Unlock()
	f.writtenOver = append(f.writtenOver, was)
	f.written = append(f.written, ids)
	f.ids = ids
	return app.SnmpSaved{SessionsUpdated: 2, Trap: snmp.TrapListenerInfo{Users: 1, Restarted: true}}, nil
}

func (f *fakeSnmp) IdentifiersKey() app.SettingsKeyState { return f.keyState }

// CanLimitVersions is false on a server of an earlier version.
func (f *fakeSnmp) CanLimitVersions() bool { return !f.earlier }

func (f *fakeSnmp) SnmpVersionsOff() []string {
	f.snmpMu.Lock()
	defer f.snmpMu.Unlock()
	return f.ids.VersionsOff
}

func (f *fakeSnmp) SnmpVersionsRefused() []string { return f.SnmpVersionsOff() }

// TestIdentifiers fails for 10.9.x.x, as an unreachable device does, and keeps what it
// was asked with.
func (f *fakeSnmp) TestIdentifiers(_ context.Context, t app.TestedIdentifiers) *snmp.BulkResult {
	f.snmpMu.Lock()
	defer f.snmpMu.Unlock()
	how := "defaults"
	if t.OwnTransport {
		how = "own"
	}
	f.withAsked = append(f.withAsked, t.Target+" "+t.Version+" "+t.Community+t.V3.User+" "+how)
	if strings.HasPrefix(t.Target, "10.9.") {
		return &snmp.BulkResult{Target: t.Target, Error: "request timeout"}
	}
	return &snmp.BulkResult{Target: t.Target}
}

func (f *fakeSnmp) saves() []app.SnmpIdentifiers {
	f.snmpMu.Lock()
	defer f.snmpMu.Unlock()
	return slices.Clone(f.written)
}

// openSnmp opens the settings on the SNMP section of an application that
// has started, and waits for the section to have read the identifiers.
func (s *shell) openSnmp() *snmpForm {
	s.t.Helper()
	s.u.m.mu.Lock()
	s.u.m.started = true
	s.u.m.mu.Unlock()
	s.u.openSettings()
	s.u.settings.nav.Selected = slices.IndexFunc(settingsSections, func(sec struct{ id, key, icon string }) bool { return sec.id == "snmp" })
	v := &s.u.settings.snmp
	s.settle("the identifiers", func() bool { return v.read })
	return v
}

func identifiersBench(s *shell) {
	s.app.keyState = app.SettingsKeyState{Backend: "file", Available: true, HasKey: true}
	s.app.ids = app.SnmpIdentifiers{
		Community: "public", V3: app.V3Block{SecLevel: "NoAuthNoPriv", AuthProto: "MD5", PrivProto: "DES"},
		AcceptDefaultUser: true,
		Profiles: []app.CredentialProfile{
			{ID: "p-core01", Name: "Core", Version: "v3", AcceptTraps: true,
				V3: app.V3Block{User: "ops", SecLevel: "AuthPriv", AuthProto: "SHA", AuthPass: "auth-pass", PrivProto: "AES", PrivPass: "priv-pass"}},
		},
		Assigned: map[string]string{"127.0.0.1": "p-core01"},
	}
	s.app.book = &app.TargetBook{
		List: []app.Target{{Address: "127.0.0.1", Enabled: true}, {Address: "10.0.0.2", Label: "edge", Enabled: true}},
	}
}

// The section edits a copy: nothing is written until Save, which writes it
// whole and says what followed; Save with nothing changed writes nothing of
// it.
func TestTheSnmpSectionIsSavedWithTheDialog(t *testing.T) {
	s := newShell(t, 1400)
	identifiersBench(s)
	v := s.openSnmp()
	if v.community.Text() != "public" || len(v.profiles) != 1 || v.v3.level.Selected != 0 || !v.acceptDef.Value {
		t.Fatalf("read %q, %d profiles", v.community.Text(), len(v.profiles))
	}
	s.clickSave()
	s.settle("the dialog", func() bool { return !s.u.settings.open })
	if n := len(s.app.saves()); n != 0 {
		t.Fatalf("an unchanged section was written %d times", n)
	}

	v = s.openSnmp()
	v.community.SetText("rotated")
	v.v3.level.Selected = 2
	s.tick(&v.acceptDef)
	s.frame()
	if len(s.app.saves()) != 0 {
		t.Fatal("written before Save")
	}
	s.u.settings.save.Click()
	said := s.settle("the save", func() bool { return !s.u.settings.open })
	saves := s.app.saves()
	if len(saves) != 1 || saves[0].Community != "rotated" || saves[0].V3.SecLevel != "AuthPriv" || saves[0].AcceptDefaultUser ||
		saves[0].Assigned["127.0.0.1"] != "p-core01" {
		t.Fatalf("written %+v", saves)
	}
	for _, want := range []string{"2 monitoring sessions now use the updated identifiers.", "Trap listener restarted with 1 SNMPv3 user."} {
		if !slices.Contains(said, want) {
			t.Errorf("said %q, not %q", said, want)
		}
	}
}

// A profile is made in the editor, held to the renderer's rules on Apply,
// given to the targets ticked, copied, switched out of traps and deleted —
// asked about first while a target uses it — and Escape steps back out of
// each.
func TestAProfileIsEditedAppliedAndDeleted(t *testing.T) {
	s := newShell(t, 1400)
	identifiersBench(s)
	v := s.openSnmp()
	v.addUsm.Click()
	s.frame()
	e := &v.editor
	if !e.open || !e.isNew || app.ProfileVersions[e.version.Selected] != "v3" || app.SecLevels[e.v3.level.Selected] != "AuthPriv" {
		t.Fatalf("editor %+v", e)
	}
	e.apply.Click()
	s.frame()
	probs := s.u.problems(v.check(), e.tried)
	if !e.open || probs["name"].text != "Give the profile a name." || !probs["authPass"].bad || len(v.profiles) != 1 {
		t.Fatalf("an empty profile was applied: %v", probs)
	}
	e.name.SetText("Lab")
	e.v3.user.SetText("lab")
	e.v3.authPass.SetText("short")
	e.v3.privPass.SetText("long enough")
	s.tick(e.tick("10.0.0.2"))
	s.frame()
	if p := s.u.problems(v.check(), true)["authPass"]; p.bad || p.text == "" {
		t.Errorf("a short passphrase: %+v", p)
	}
	e.apply.Click()
	s.frame()
	if e.open || len(v.profiles) != 2 || v.profiles[1].p.Name != "Lab" || v.assigned["10.0.0.2"] != v.profiles[1].p.ID {
		t.Fatalf("applied: open %v, %d profiles, assigned %v", e.open, len(v.profiles), v.assigned)
	}

	core := v.profiles[0]
	core.dup.Click()
	s.frame()
	if !e.open || e.name.Text() != "Core (copy)" || e.id == core.p.ID || e.isNew != true {
		t.Fatalf("copy %q", e.name.Text())
	}
	s.press(key.NameEscape, 0)
	if e.open || !s.u.settings.open || len(v.profiles) != 2 {
		t.Fatalf("Escape: editor %v, dialog %v", e.open, s.u.settings.open)
	}

	core.traps.Click()
	s.frame()
	if core.p.AcceptTraps {
		t.Error("the traps switch did nothing")
	}
	core.del.Click()
	s.frame()
	if v.pendingDelete != core.p.ID {
		t.Fatal("a profile in use was deleted without asking")
	}
	s.press(key.NameEscape, 0)
	if v.pendingDelete != "" || !s.u.settings.open {
		t.Fatal("Escape did not take the question back")
	}
	core.del.Click()
	s.frame()
	v.deleteYes.Click()
	s.frame()
	if len(v.profiles) != 1 || v.assigned["127.0.0.1"] != "" {
		t.Fatalf("deleted: %d profiles, assigned %v", len(v.profiles), v.assigned)
	}
	// Narrow, the section and the editor lay out.
	s.size.X = 700
	v.profiles[0].edit.Click()
	s.frame()
	if !e.open || e.isNew || e.name.Text() != "Lab" || !e.tick("10.0.0.2").Value {
		t.Fatalf("editing Lab: %q", e.name.Text())
	}
}

// The tests ask with what is typed, saved or not: the defaults in the
// version picked over the defaults' transport, a draft over the target's.
func TestTheTestsAskWithWhatIsTyped(t *testing.T) {
	s := newShell(t, 1400)
	identifiersBench(s)
	v := s.openSnmp()
	v.community.SetText("typed")
	v.test.target.SetText("127.0.0.1")
	v.test.version.Selected = 0
	s.frame()
	v.test.button.Click()
	said := s.settle("the test", func() bool { return v.test.run.shown })
	if !slices.Contains(said, "Connection successful to 127.0.0.1") || v.test.run.failed {
		t.Errorf("said %q, %+v", said, v.test.run)
	}
	v.test.identity.Selected = 1
	v.test.target.SetText("10.9.0.1")
	s.frame()
	v.test.button.Click()
	s.settle("the profile's test", func() bool { return v.test.run.shown && !v.test.run.testing })
	if !v.test.run.failed || v.test.run.answer != "request timeout" {
		t.Errorf("%+v", v.test.run)
	}

	v.profiles[0].edit.Click()
	s.frame()
	v.editor.v3.user.SetText("drafted")
	v.editor.test.Click()
	s.settle("the draft's test", func() bool { return v.editor.run.shown })
	want := []string{"127.0.0.1 v1 typed defaults", "10.9.0.1 v3 ops defaults", "127.0.0.1 v3 drafted own"}
	if got := s.app.withAsked; !slices.Equal(got, want) {
		t.Errorf("asked %q\nwant %q", got, want)
	}
}

// Identifiers that cannot be opened are not offered: the banner says why,
// and Save writes nothing of them.
func TestLockedIdentifiersAreNotOffered(t *testing.T) {
	s := newShell(t, 1400)
	identifiersBench(s)
	s.app.locked = errors.New("the stored identifiers cannot be opened: keychain locked")
	v := s.openSnmp()
	if v.locked == nil || v.changed() {
		t.Fatal("locked identifiers were read as editable")
	}
	s.clickSave()
	s.settle("the dialog", func() bool { return !s.u.settings.open })
	if len(s.app.saves()) != 0 {
		t.Error("locked identifiers were written")
	}
}

// The protocols are named as the webview names them.
func TestTheProtocolsAreNamedAsTheWebviewNamesThem(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "utils", "snmpSecurity.js"))
	if err != nil {
		t.Fatal(err)
	}
	pairs := regexp.MustCompile(`\{ value: '([^']+)', label: '([^']+)' \}`).FindAllStringSubmatch(string(src), -1)
	if len(pairs) != len(protocolLabels) {
		t.Errorf("snmpSecurity.js offers %d protocols, the window names %d", len(pairs), len(protocolLabels))
	}
	for _, p := range pairs {
		if protocolLabels[p[1]] != p[2] {
			t.Errorf("%s: %q, the webview says %q", p[1], protocolLabels[p[1]], p[2])
		}
	}
	for _, v := range append(slices.Clone(app.AuthProtocols), app.PrivProtocols...) {
		if protocolLabels[v] == "" {
			t.Errorf("%s has no name", v)
		}
	}
}

// What CheckProfile says is an i18n key, which the window translates as it
// comes: each must be one en.json answers.
func TestEveryProblemOfAProfileIsTranslated(t *testing.T) {
	en := inWords(t, "en")
	src, err := os.ReadFile(filepath.Join("..", "app", "snmpsettings.go"))
	if err != nil {
		t.Fatal(err)
	}
	keys := regexp.MustCompile(`"(profiles\.(?:err|warn)\.[a-zA-Z]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(keys) < 8 {
		t.Fatalf("found %d keys: the pattern no longer reads CheckProfile", len(keys))
	}
	for _, k := range keys {
		if !en.Has(k[1]) {
			t.Errorf("CheckProfile says %q, which en.json does not have", k[1])
		}
	}
}
