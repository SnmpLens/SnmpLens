package native

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// The SNMP section is SnmpSettings.svelte's: what the stored credentials are
// sealed with, the default identifiers, the credential profiles and their
// editor (CredentialProfiles.svelte), and a connection test. Like the General
// section it edits a copy, written by the dialog's Save — sealed, in Go,
// then followed by the sessions and the trap listener
// (Lifecycle.SaveSnmpIdentifiers). It is read opened, and not offered at all
// when the stored credentials cannot be opened: blanks saved over them would
// be credentials lost.

type snmpSource interface {
	SnmpIdentifiers() (app.SnmpIdentifiers, error)
	SaveSnmpIdentifiers(was, is app.SnmpIdentifiers) (app.SnmpSaved, error)
	IdentifiersKey() app.SettingsKeyState
	TestIdentifiers(context.Context, app.TestedIdentifiers) *snmp.BulkResult
	CanLimitVersions() bool
	SnmpVersionsOff() []string
}

// The labels of utils/snmpSecurity.js, by value; snmp_test.go holds them to
// it.
var protocolLabels = map[string]string{
	"MD5": "MD5", "SHA": "SHA", "SHA224": "SHA-224", "SHA256": "SHA-256", "SHA384": "SHA-384", "SHA512": "SHA-512",
	"DES": "DES", "AES": "AES-128", "AES192C": "AES-192", "AES256C": "AES-256",
	"AES192": "AES-192 (Blumenthal)", "AES256": "AES-256 (Blumenthal)",
}

func labelsOf(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = protocolLabels[v]
	}
	return out
}

// snmpForm is the section's copy of the identifiers.
type snmpForm struct {
	reading, read bool
	// locked is why the stored identifiers could not be opened.
	locked error
	key    app.SettingsKeyState
	// initial is what the form held once read, to tell whether Save has
	// anything to write.
	initial   app.SnmpIdentifiers
	book      *app.TargetBook
	targets   []app.Target
	community credential
	v3        usmFields
	acceptDef widget.Bool
	// versions are the versions allowed, a box each, and canLimit says that whoever
	// keeps the settings would follow them.
	versions [3]widget.Bool
	canLimit bool
	profiles []*profileRow
	assigned map[string]string

	addCommunity, addUsm widget.Clickable
	// pendingDelete is the profile whose deletion is asked about in the
	// list.
	pendingDelete       string
	deleteYes, deleteNo widget.Clickable

	editor profileEditor
	test   snmpTest
}

type profileRow struct {
	p                     app.CredentialProfile
	edit, dup, del, traps widget.Clickable
}

// usmFields are UsmFields.svelte's seven fields.
type usmFields struct {
	user, context      widget.Editor
	authPass, privPass credential
	level, auth, priv  kit.Select
}

// profileEditor is the profile being edited, over the settings: a draft,
// and the targets ticked for it, touching the section only on Apply.
type profileEditor struct {
	open, isNew bool
	// tried is whether Apply was pressed: errors show from then on,
	// warnings always.
	tried       bool
	dlg         kit.Dialog
	id          string
	name        widget.Editor
	version     kit.Choice
	community   credential
	v3          usmFields
	acceptTraps widget.Bool
	ticked      map[string]*widget.Bool
	filter      widget.Editor
	target      widget.Editor
	confirming  bool
	run         snmpRun
	list        widget.List

	test, apply, cancel, del, delYes widget.Clickable
}

// snmpTest is the section's connection test.
type snmpTest struct {
	target   widget.Editor
	identity kit.Select // the defaults, then each profile
	version  kit.Select
	button   widget.Clickable
	run      snmpRun
}

// snmpRun is a test under way or its answer.
type snmpRun struct {
	testing bool
	answer  string
	// descr is the sysDescr read, which the answer says.
	descr  string
	failed bool
	shown  bool
}

func single(ed *widget.Editor, text string) {
	ed.SingleLine, ed.Submit = true, false
	ed.SetText(text)
}

func secret(ed *widget.Editor, text string) {
	single(ed, text)
	ed.Mask = '•'
}

// credential is the field of a community or a passphrase. This window is not given
// those a server keeps, only a name for each: the field is blank and says that there
// is one, and left blank it gives the name back, which leaves the credential there.
type credential struct {
	widget.Editor
	kept string
}

// load puts v in the field, as dots when it is a passphrase.
func (c *credential) load(v string, dots bool) {
	if c.kept = ""; app.KeptByServer(v) {
		c.kept, v = v, ""
	}
	if dots {
		secret(&c.Editor, v)
	} else {
		single(&c.Editor, v)
	}
}

func (c *credential) value() string { return cmp.Or(c.Text(), c.kept) }

// credentialField is one drawn.
func (u *ui) credentialField(c *credential, hint string) kit.FieldStyle {
	if c.kept != "" {
		hint = u.tr.T("native.snmp.kept")
	}
	return u.th.Field(&c.Editor, hint)
}

func (f *usmFields) load(v app.V3Block) {
	single(&f.user, v.User)
	f.authPass.load(v.AuthPass, true)
	f.privPass.load(v.PrivPass, true)
	single(&f.context, v.ContextName)
	f.level = kit.Select{Selected: max(0, indexIn(app.SecLevels, v.SecLevel))}
	f.auth = kit.Select{Selected: max(0, indexIn(app.AuthProtocols, v.AuthProto))}
	f.priv = kit.Select{Selected: max(0, indexIn(app.PrivProtocols, v.PrivProto))}
}

func (f *usmFields) value() app.V3Block {
	return app.V3Block{
		User: f.user.Text(), SecLevel: app.SecLevels[f.level.Selected],
		AuthProto: app.AuthProtocols[f.auth.Selected], AuthPass: f.authPass.value(),
		PrivProto: app.PrivProtocols[f.priv.Selected], PrivPass: f.privPass.value(),
		ContextName: f.context.Text(),
	}
}

func (f *usmFields) update(gtx C) {
	f.level.Update(gtx, len(app.SecLevels))
	f.auth.Update(gtx, len(app.AuthProtocols))
	f.priv.Update(gtx, len(app.PrivProtocols))
}

// readSnmp reads the identifiers on a goroutine of its own: opening them
// asks the system's credential store.
func (u *ui) readSnmp() {
	s := &u.settings.snmp
	s.reading = true
	src := u.app
	go func() {
		key := src.IdentifiersKey()
		ids, err := src.SnmpIdentifiers()
		book, canLimit := src.Targets(), src.CanLimitVersions()
		u.m.post(func() {
			s.canLimit = canLimit
			s.reading, s.read, s.key, s.locked = false, true, key, err
			if err == nil {
				s.load(ids, book)
			}
		})
	}()
}

func (s *snmpForm) load(ids app.SnmpIdentifiers, book *app.TargetBook) {
	s.book, s.targets = book, book.List
	s.community.load(ids.Community, false)
	s.v3.load(ids.V3)
	s.acceptDef.Value = ids.AcceptDefaultUser
	s.loadVersions(ids)
	s.profiles = nil
	for _, p := range ids.Profiles {
		s.profiles = append(s.profiles, &profileRow{p: p})
	}
	s.assigned = map[string]string{}
	for a, id := range ids.Assigned {
		s.assigned[a] = id
	}
	single(&s.test.target, "")
	s.test.version = kit.Select{Selected: indexIn(app.ProfileVersions, allowed(s.versionsOff(), "v2c", app.ProfileVersions...))}
	s.initial = s.value()
}

// value is what the section holds.
func (s *snmpForm) value() app.SnmpIdentifiers {
	ids := app.SnmpIdentifiers{
		Community: s.community.value(), V3: s.v3.value(), AcceptDefaultUser: s.acceptDef.Value,
		Profiles: []app.CredentialProfile{}, Assigned: map[string]string{}, VersionsOff: s.versionsOff().Names(),
	}
	for _, r := range s.profiles {
		ids.Profiles = append(ids.Profiles, r.p)
	}
	for a, id := range s.assigned {
		ids.Assigned[a] = id
	}
	return ids
}

// changed says whether Save has anything of the section's to write.
func (s *snmpForm) changed() bool {
	return s.read && s.locked == nil && !reflect.DeepEqual(s.value(), s.initial)
}

func (s *snmpForm) list() []app.CredentialProfile {
	out := make([]app.CredentialProfile, len(s.profiles))
	for i, r := range s.profiles {
		out[i] = r.p
	}
	return out
}

func (s *snmpForm) usage(id string) []string {
	var out []string
	for a, p := range s.assigned {
		if p == id {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

func (s *snmpForm) find(id string) *profileRow {
	for _, r := range s.profiles {
		if r.p.ID == id {
			return r
		}
	}
	return nil
}

// remove deletes a profile; its targets go back to the defaults.
func (s *snmpForm) remove(id string) {
	s.profiles = slices.DeleteFunc(s.profiles, func(r *profileRow) bool { return r.p.ID == id })
	for a, p := range s.assigned {
		if p == id {
			delete(s.assigned, a)
		}
	}
	s.pendingDelete = ""
	if s.editor.id == id {
		s.editor.open = false
	}
	if n := len(s.profiles); s.test.identity.Selected > n {
		s.test.identity.Selected = 0
	}
}

// openEditor opens the editor on a draft: a new profile, a copy, or one of
// the list. Both shapes are kept while editing, so v2c → v3 → v2c throws
// nothing typed away; Apply keeps the one the version uses.
func (s *snmpForm) openEditor(p app.CredentialProfile, isNew bool, ticked []string, anon bool) {
	e := &s.editor
	*e = profileEditor{open: true, isNew: isNew, id: p.ID}
	e.list.Axis = layout.Vertical
	single(&e.name, p.Name)
	e.version.Selected = max(0, indexIn(app.ProfileVersions, p.Version))
	e.community.load(p.Community, false)
	v3 := app.NewV3
	if p.Version == "v3" {
		v3 = p.V3
	}
	e.v3.load(v3)
	e.acceptTraps.Value = p.Version != "v3" || p.AcceptTraps
	e.ticked = map[string]*widget.Bool{}
	for _, a := range ticked {
		e.ticked[a] = &widget.Bool{Value: true}
	}
	single(&e.filter, "")
	// A target the profile is given — the device the question is about —
	// or the first enabled one. Never in Anonymous Mode: the field would
	// show the address the mode exists to hide.
	target := ""
	switch i := slices.IndexFunc(s.targets, func(t app.Target) bool { return t.Enabled }); {
	case anon:
	case len(ticked) > 0:
		target = ticked[0]
	case i >= 0:
		target = s.targets[i].Address
	}
	single(&e.target, target)
}

func (e *profileEditor) tick(address string) *widget.Bool {
	b, ok := e.ticked[address]
	if !ok {
		b = new(widget.Bool)
		e.ticked[address] = b
	}
	return b
}

// draft is the profile the editor holds, as typed.
func (e *profileEditor) draft() app.CredentialProfile {
	return app.CredentialProfile{
		ID: e.id, Name: e.name.Text(), Version: app.ProfileVersions[e.version.Selected],
		Community: e.community.value(), V3: e.v3.value(), AcceptTraps: e.acceptTraps.Value,
	}
}

// check is validateProfile over the normalised draft, among the others.
func (s *snmpForm) check() app.ProfileCheck {
	d := s.editor.draft().Normalised()
	list := s.list()
	if s.editor.isNew {
		list = append(list, d)
	}
	return app.CheckProfile(d, list)
}

// apply puts the draft in the list and gives it to the targets ticked,
// taking it from those that had it and are not; with errors it shows them
// and changes nothing.
func (s *snmpForm) apply() {
	e := &s.editor
	if len(s.check().Errors) > 0 {
		e.tried = true
		return
	}
	p := e.draft().Normalised()
	if r := s.find(p.ID); r != nil {
		r.p = p
	} else {
		s.profiles = append(s.profiles, &profileRow{p: p})
	}
	for _, t := range s.targets {
		wants := e.ticked[t.Address] != nil && e.ticked[t.Address].Value
		has := s.assigned[t.Address] == p.ID
		switch {
		case wants && !has:
			s.assigned[t.Address] = p.ID
		case !wants && has:
			delete(s.assigned, t.Address)
		}
	}
	e.open = false
}

// updateSnmp reads what was done in the section since the last frame.
func (u *ui) updateSnmp(gtx C, f frame) {
	s := &u.settings.snmp
	if !s.read {
		if !s.reading && f.started {
			u.readSnmp()
		}
		return
	}
	if s.locked != nil {
		return
	}
	if s.editor.open {
		u.updateEditor(gtx)
		return
	}
	s.v3.update(gtx)
	if s.addCommunity.Clicked(gtx) {
		s.openEditor(app.CredentialProfile{ID: app.NewProfileID(s.list()), Version: allowed(s.versionsOff(), "v2c", "v1")}, true, nil, u.anon.on)
	}
	if s.addUsm.Clicked(gtx) {
		s.openEditor(app.CredentialProfile{ID: app.NewProfileID(s.list()), Version: "v3", V3: app.NewV3, AcceptTraps: true}, true, nil, u.anon.on)
	}
	for _, r := range slices.Clone(s.profiles) {
		if r.edit.Clicked(gtx) {
			s.openEditor(r.p, false, s.usage(r.p.ID), u.anon.on)
		}
		if r.dup.Clicked(gtx) {
			c := r.p
			c.ID = app.NewProfileID(s.list())
			c.Name = app.UniqueName(u.tr.T("profiles.copyOf", "name", r.p.Name), s.list(), "")
			// A copy starts with no targets: it exists to become
			// something else.
			s.openEditor(c, true, nil, u.anon.on)
		}
		if r.del.Clicked(gtx) {
			// A profile nothing uses goes at once; one in use asks first.
			if len(s.usage(r.p.ID)) == 0 {
				s.remove(r.p.ID)
			} else {
				s.pendingDelete = r.p.ID
			}
		}
		if r.traps.Clicked(gtx) {
			r.p.AcceptTraps = !r.p.AcceptTraps
		}
	}
	if s.deleteYes.Clicked(gtx) && s.pendingDelete != "" {
		s.remove(s.pendingDelete)
	}
	if s.deleteNo.Clicked(gtx) {
		s.pendingDelete = ""
	}
	t := &s.test
	t.identity.Update(gtx, len(s.profiles)+1)
	t.version.Update(gtx, len(app.ProfileVersions))
	if t.button.Clicked(gtx) {
		u.testSection()
	}
}

func (u *ui) updateEditor(gtx C) {
	s := &u.settings.snmp
	e := &s.editor
	if e.dlg.Dismissed(gtx) || e.cancel.Clicked(gtx) {
		e.open = false
		return
	}
	e.version.Update(gtx)
	e.v3.update(gtx)
	if e.apply.Clicked(gtx) {
		s.apply()
		return
	}
	if e.del.Clicked(gtx) {
		if len(s.usage(e.id)) == 0 {
			s.remove(e.id)
			return
		}
		e.confirming = true
	}
	if e.delYes.Clicked(gtx) && e.confirming {
		s.remove(e.id)
		return
	}
	if e.test.Clicked(gtx) {
		u.testDraft()
	}
}

// escape steps back one thing: the question asked in an editor, the editor,
// the question asked in a list, then the dialog.
func (d *settingsDialog) escape() {
	s := &d.snmp
	switch {
	case d.resetting:
		d.resetting = false
	case s.editor.open && s.editor.confirming:
		s.editor.confirming = false
	case s.editor.open:
		s.editor.open = false
	case s.pendingDelete != "":
		s.pendingDelete = ""
	case d.notify.sink != nil:
		d.notify.sink = nil
	case d.notify.route != nil:
		d.notify.route = nil
	case d.server.escape():
	default:
		d.open = false
	}
}

// testSection tests the identifiers picked under the section: the defaults
// in the version picked beside them, or a profile in its own; over the
// defaults' transport, as the webview's test is sent.
func (u *ui) testSection() {
	s := &u.settings.snmp
	t := &s.test
	target := strings.TrimSpace(t.target.Text())
	if target == "" || t.run.testing {
		return
	}
	version, community, v3 := app.ProfileVersions[t.version.Selected], s.community.value(), s.v3.value()
	if i := t.identity.Selected - 1; i >= 0 && i < len(s.profiles) {
		version, community, v3 = s.profiles[i].p.Identity()
	}
	u.runTest(&t.run, app.TestedIdentifiers{Target: target, Version: version, Community: community, V3: v3}, true)
}

// testDraft tests the draft on a target, with that target's own port and
// timeout: the question is whether these identifiers work on that device.
func (u *ui) testDraft() {
	e := &u.settings.snmp.editor
	target := strings.TrimSpace(e.target.Text())
	if target == "" || e.run.testing {
		return
	}
	version, community, v3 := e.draft().Normalised().Identity()
	u.runTest(&e.run, app.TestedIdentifiers{Target: target, Version: version, Community: community, V3: v3, OwnTransport: true}, false)
}

// runTest asks the device on a goroutine, and says what came back under the test
// and, for the section's, in a notification.
func (u *ui) runTest(run *snmpRun, tested app.TestedIdentifiers, announce bool) {
	*run = snmpRun{testing: true}
	src := u.app
	go func() {
		res := src.TestIdentifiers(context.Background(), tested)
		var err error
		switch {
		case res == nil:
			err = errors.New("no response")
		case res.Error != "":
			err = errors.New(res.Error)
		}
		answer := "OK"
		if err == nil && res.Result != nil && res.Result.Value != nil {
			answer = fmt.Sprint(res.Result.Value)
		}
		switch {
		case !announce:
		case err != nil:
			u.m.tell(message{key: "settings.snmp.testFailed", args: []any{"error", u.reason(err)}}, kit.StateBad)
		default:
			u.m.tell(message{key: "settings.snmp.testSuccess", args: []any{"target", tested.Target}}, kit.StateGood)
		}
		u.m.post(func() {
			*run = snmpRun{shown: true, failed: err != nil, answer: "sysDescr: " + answer, descr: answer}
			if err != nil {
				run.answer = u.reason(err)
			}
		})
	}()
}

// saveSnmp writes the section, then closes the dialog; what the save set in
// motion is said in notifications, as the webview's stores say it. A save
// that fails leaves the dialog open, holding what was typed.
func (u *ui) saveSnmp(then func()) {
	s := &u.settings
	was, is := s.snmp.initial, s.snmp.value()
	s.saving = true
	src := u.app
	go func() {
		saved, err := src.SaveSnmpIdentifiers(was, is)
		// Said before the dialog closes, so the notifications come with it.
		u.tellSaved(saved, err)
		u.m.post(func() {
			s.saving = false
			if err == nil {
				// The Traps tab reads who is heard again, and the listener
				// restarted with the new users refused what it refused.
				u.traps.shown = false
				u.m.refreshHead()
				if saved.Trap.Restarted {
					u.traps.refused = saved.Trap.Refused
				}
				then()
			}
		})
	}()
}

func (u *ui) tellSaved(saved app.SnmpSaved, err error) {
	if err != nil {
		u.failed(err)
		return
	}
	if saved.SessionsUpdated > 0 {
		u.m.tell(message{key: "profiles.sessionsUpdated", args: []any{"count", saved.SessionsUpdated}}, kit.StateValue)
	}
	for _, e := range saved.SessionErrors {
		u.m.tell(message{text: e}, kit.StateBad)
	}
	if saved.VersionsError != "" {
		u.m.tell(message{key: "native.versions.notTold", args: []any{"error", saved.VersionsError}}, kit.StateBad)
	}
	if saved.TrapError != "" {
		u.m.tell(message{key: "traps.listenerError", args: []any{"error", saved.TrapError}}, kit.StateBad)
		return
	}
	if saved.Trap.Restarted {
		u.m.tell(message{key: "profiles.trapUsersApplied", args: []any{"count", saved.Trap.Users}}, kit.StateValue)
		for _, r := range saved.Trap.Refused {
			u.m.tell(message{key: "profiles.trapUserRefused", args: []any{"user", r.User, "reason", r.Reason}}, kit.StateWarn)
		}
	}
}

// problems are the check's messages by field, translated: the warnings,
// and the errors once Apply was tried.
func (u *ui) problems(c app.ProfileCheck, tried bool) map[string]problem {
	out := map[string]problem{}
	say := func(p app.ProfileProblem, bad bool) {
		var args []any
		for k, v := range p.Values {
			args = append(args, k, v)
		}
		out[p.Field] = problem{text: u.tr.T(p.Key, args...), bad: bad}
	}
	for _, w := range c.Warnings {
		say(w, false)
	}
	if tried {
		for _, e := range c.Errors {
			say(e, true)
		}
	}
	return out
}

type problem struct {
	text string
	bad  bool
}
