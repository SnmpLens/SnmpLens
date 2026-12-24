package native

import (
	"errors"
	"slices"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// The Targets dialog is TargetManager.svelte in App.svelte's modal, opened
// from the header's Target button: the targets by group, each switched on or
// off, labelled, moved, renamed, tested, given a preset or removed; a form to
// add one, identifying it first; an import of a list. Everything it changes is
// written at once through the Lifecycle (app.TargetBook), as the webview
// writes the settings at each change, and the identifiers a target is asked
// with are resolved in Go as getEffectiveSettings resolves them, and a
// target's overrides are opened under its row (overrides.go).

// targetSource is what the dialog asks of the application.
type targetSource interface {
	Targets() *app.TargetBook
	ChangeTargets(change func(*app.TargetBook) error) error
	TargetRequest(target, profile string) (snmp.TestRequest, error)
	BindPreset(file, target string) (storage.Session, error)
	TestConnection(snmp.TestRequest) *snmp.BulkResult
	IdentifyDevice(snmp.TestRequest) app.DeviceIdentity
	ListPresets() []preset.Info
	MonitorLoadSessions() ([]storage.Session, error)
	overrideSource
}

// testState is the mark a target's row carries after a test.
type testState int

const (
	untested testState = iota
	testRunning
	testPassed
	testFailed
)

// confirmKind is the question the dialog asks before deleting.
type confirmKind int

const (
	noQuestion confirmKind = iota
	askDeleteGroup
	askDeleteShown
)

type targetsDialog struct {
	open bool
	dlg  kit.Dialog
	book *app.TargetBook
	// group is the tab shown, "" for All.
	group string
	all   widget.Clickable
	tabs  map[string]*groupTab
	// newGroup is the + tab; naming says its form is open.
	newGroup             widget.Clickable
	naming               bool
	groupName            widget.Editor
	groupOK, groupCancel widget.Clickable
	// renaming is the group whose name is being changed, after a double
	// click on its tab.
	renaming               string
	rename                 widget.Editor
	renameOK, renameCancel widget.Clickable

	testAll, importBtn, deleteShown, addBtn widget.Clickable
	switchShown                             widget.Clickable

	// The add form.
	adding         bool
	address, label widget.Editor
	detect, add    widget.Clickable
	profile        kit.Select
	preset         kit.Select
	identifying    bool
	identity       *app.DeviceIdentity
	binding        bool
	// presets are the library's presets that can be bound, in the order the
	// last identification gave them.
	presets []preset.Info

	list   widget.List
	rows   map[string]*targetRow
	status map[string]testState
	// editing is the target whose address is being changed.
	editing            string
	editAddress        widget.Editor
	editOK, editCancel widget.Clickable
	// presetFor is the target whose preset line is open, bound what is
	// already bound to it.
	presetFor  string
	rowPreset  kit.Select
	rowBind    widget.Clickable
	rowBinding bool
	bound      []string
	// overridesFor is the target whose overrides are open under its row.
	overridesFor string
	ov           overrideForm

	importing              bool
	importDlg              kit.Dialog
	importText             widget.Editor
	importOK, importCancel widget.Clickable

	// question is asked before deleting: a group, or every target shown
	// (doomed).
	question      confirmKind
	questionGroup string
	questionCount int
	doomed        []string
	questionDlg   kit.Dialog
	yes, no       widget.Clickable
}

type groupTab struct{ click, del widget.Clickable }

// targetRow is a row's controls, kept by address.
type targetRow struct {
	enabled widget.Bool
	label   widget.Editor
	// focused says whether the label had the focus at the last frame: when
	// it leaves, what was typed is written, as the webview writes on blur.
	focused                            bool
	group                              kit.Select
	edit, preset, overrides, test, del widget.Clickable
	sheet                              widget.Clickable
	sheetTip                           kit.Tip
}

func (d *targetsDialog) row(address string) *targetRow {
	r := d.rows[address]
	if r == nil {
		r = &targetRow{}
		r.label.SingleLine, r.label.Submit = true, true
		d.rows[address] = r
	}
	return r
}

func (d *targetsDialog) tab(id string) *groupTab {
	t := d.tabs[id]
	if t == nil {
		t = &groupTab{}
		d.tabs[id] = t
	}
	return t
}

// shown is the targets of the tab chosen.
func (d *targetsDialog) shown() []app.Target {
	if d.group == "" {
		return d.book.List
	}
	var out []app.Target
	for _, t := range d.book.List {
		if d.book.GroupOf(t.Address) == d.group {
			out = append(out, t)
		}
	}
	return out
}

// countIn is how many targets a group holds.
func (d *targetsDialog) countIn(group string) int {
	n := 0
	for _, t := range d.book.List {
		if d.book.GroupOf(t.Address) == group {
			n++
		}
	}
	return n
}

// profileName is the name a target's profile goes by, "" when it has none
// or names one that no longer exists.
func (d *targetsDialog) profileName(address string) string {
	id := d.book.Profile(address)
	for _, p := range d.book.Profiles {
		if id != "" && p.ID == id {
			return p.Name
		}
	}
	return ""
}

// bindable is the presets a target can be bound to: those without problems.
func bindable(list []preset.Info) []preset.Info {
	var out []preset.Info
	for _, p := range list {
		if p.Problems == 0 {
			out = append(out, p)
		}
	}
	return out
}

// presetLabel is a preset as the selects name it.
func presetLabel(p preset.Info) string {
	if p.Name != "" {
		return p.Name
	}
	return p.File
}

// openTargets opens the dialog on every group, as the webview's does, and
// reads the library's presets.
func (u *ui) openTargets(started bool) {
	d := &u.targets
	*d = targetsDialog{
		open: true, book: u.app.Targets(),
		tabs: map[string]*groupTab{}, rows: map[string]*targetRow{}, status: map[string]testState{},
	}
	d.list.Axis = layout.Vertical
	for _, ed := range []*widget.Editor{&d.address, &d.label, &d.groupName, &d.rename, &d.editAddress} {
		ed.SingleLine, ed.Submit = true, true
	}
	if !started {
		return
	}
	src := u.app
	go func() {
		list := bindable(src.ListPresets())
		u.m.post(func() {
			// Detect may have answered first, with the same library in the
			// order that matches the device: that order stays.
			if d.identity != nil && len(d.identity.Presets) > 0 {
				return
			}
			chosen := d.chosenPreset()
			d.presets = list
			d.preset.Selected = 1 + slices.IndexFunc(list, func(p preset.Info) bool { return p.File == chosen })
		})
	}()
}

// changeTargets writes a change and reads the targets back; the header's
// count follows. What is refused is said.
func (u *ui) changeTargets(change func(*app.TargetBook) error) error {
	d := &u.targets
	err := u.app.ChangeTargets(change)
	var dup *app.DuplicateTargetError
	switch {
	case errors.As(err, &dup):
		u.m.tell(message{key: "targets.duplicateAddress", args: []any{"address", dup.Address}}, kit.StateBad)
	case err != nil:
		u.m.tell(message{text: err.Error()}, kit.StateBad)
	default:
		d.book = u.app.Targets()
		u.m.refreshHead()
	}
	return err
}

// testTargets tests each address in turn, with its identifiers, and says how
// each went.
func (u *ui) testTargets(addresses ...string) {
	d := &u.targets
	var todo []string
	for _, a := range addresses {
		if d.status[a] != testRunning {
			d.status[a] = testRunning
			todo = append(todo, a)
		}
	}
	src := u.app
	go func() {
		for _, address := range todo {
			state, msg := testPassed, message{key: "targets.connectionOk", args: []any{"address", address}}
			kind := kit.StateGood
			req, err := src.TargetRequest(address, "")
			if err == nil {
				if res := src.TestConnection(req); res == nil {
					err = errors.New("no response")
				} else if res.Error != "" {
					err = errors.New(res.Error)
				}
			}
			if err != nil {
				state, kind = testFailed, kit.StateBad
				msg = message{key: "targets.connectionFailed", args: []any{"address", address, "error", err.Error()}}
			}
			// Said before it is marked, so that whoever waits for the mark
			// finds the message already there.
			u.m.tell(msg, kind)
			u.m.post(func() {
				if d.status != nil {
					d.status[address] = state
				}
			})
		}
	}()
}

// identify asks the address typed what it is, with the profile picked for it
// when there is one, and puts the presets that claim it first.
func (u *ui) identify() {
	d := &u.targets
	address := strings.TrimSpace(d.address.Text())
	if address == "" || d.identifying {
		return
	}
	d.identifying, d.identity = true, nil
	profile := d.chosenProfile()
	src := u.app
	go func() {
		var id app.DeviceIdentity
		if req, err := src.TargetRequest(address, profile); err != nil {
			id = app.DeviceIdentity{Target: address, Error: err.Error()}
		} else {
			id = src.IdentifyDevice(req)
		}
		u.m.post(func() {
			d.identifying, d.identity = false, &id
			if len(id.Presets) == 0 {
				return
			}
			chosen := d.chosenPreset()
			d.presets = bindable(id.Presets)
			// Offer the best match without choosing it for whoever already
			// chose: they still see which preset is selected before Add.
			if chosen == "" && id.Matched > 0 && len(d.presets) > 0 {
				chosen = d.presets[0].File
			}
			d.preset.Selected = 1 + slices.IndexFunc(d.presets, func(p preset.Info) bool { return p.File == chosen })
		})
	}()
}

// chosenProfile is the profile the add form names, "" for the defaults.
func (d *targetsDialog) chosenProfile() string {
	if i := d.profile.Selected - 1; i >= 0 && i < len(d.book.Profiles) {
		return d.book.Profiles[i].ID
	}
	return ""
}

// chosenPreset is the preset the add form names, "" for none.
func (d *targetsDialog) chosenPreset() string {
	if i := d.preset.Selected - 1; i >= 0 && i < len(d.presets) {
		return d.presets[i].File
	}
	return ""
}

// addTarget writes the target typed, in the group shown (Default from All),
// then binds the preset chosen: a bind that fails does not cost the target.
func (u *ui) addTarget() {
	d := &u.targets
	address := strings.TrimSpace(d.address.Text())
	if address == "" || d.binding {
		return
	}
	group, profile, file := d.group, d.chosenProfile(), d.chosenPreset()
	if group == "" {
		group = "default"
	}
	err := u.changeTargets(func(b *app.TargetBook) error {
		return b.Add(address, d.label.Text(), group, profile)
	})
	if err != nil {
		return
	}
	d.address.SetText("")
	d.label.SetText("")
	d.preset.Selected, d.adding, d.identity = 0, false, nil
	if file != "" {
		u.bindPreset(file, address, &d.binding)
	}
}

// bindPreset binds file to address with the address's identifiers; done, the
// Dashboard shows it and the dialog closes, as the webview's does.
func (u *ui) bindPreset(file, address string, busy *bool) {
	*busy = true
	src := u.app
	go func() {
		_, err := src.BindPreset(file, address)
		// Said before the dialog closes, as the SNMP section's save is.
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		} else {
			u.m.tell(message{key: "targets.presetBound", args: []any{"address", address}}, kit.StateGood)
		}
		u.m.post(func() {
			*busy = false
			if err == nil {
				u.tab.Selected = indexOf(tabDashboard)
				u.targets.open = false
			}
		})
	}()
}

// openPresetRow opens a target's preset line, and reads which presets are
// already bound to it: each bind is a poll clock of its own, so a second is
// bound on purpose.
func (u *ui) openPresetRow(address string) {
	d := &u.targets
	if d.presetFor == address {
		d.presetFor = ""
		return
	}
	d.presetFor, d.bound = address, nil
	d.rowPreset = kit.Select{}
	src := u.app
	go func() {
		sessions, err := src.MonitorLoadSessions()
		if err != nil {
			return
		}
		var names []string
		for _, s := range sessions {
			if s.Preset != nil && slices.Contains(s.Targets, address) {
				names = append(names, cmpOr(s.Preset.Name, s.Preset.File))
			}
		}
		u.m.post(func() {
			if d.presetFor == address {
				d.bound = names
			}
		})
	}()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// saveAddress writes the address being edited, which carries the target's
// overrides and group along.
func (u *ui) saveAddress() {
	d := &u.targets
	from, to := d.editing, strings.TrimSpace(d.editAddress.Text())
	if from == "" {
		return
	}
	if to == "" || to == from {
		d.editing = ""
		return
	}
	if u.changeTargets(func(b *app.TargetBook) error { return b.Rename(from, to) }) != nil {
		return
	}
	d.editing = ""
	if s, ok := d.status[from]; ok {
		d.status[to] = s
		delete(d.status, from)
	}
	delete(d.rows, from)
	if d.presetFor == from {
		d.presetFor = ""
	}
}

// escape closes what is on top: the question, the import, the address or
// the group being named, else the dialog.
func (d *targetsDialog) escape() {
	switch {
	case d.question != noQuestion:
		d.question = noQuestion
	case d.importing:
		d.importing = false
	case d.editing != "":
		d.editing = ""
	case d.overridesFor != "":
		d.overridesFor = ""
	case d.renaming != "":
		d.renaming = ""
	case d.naming:
		d.naming = false
	default:
		d.open = false
	}
}

// updateTargets reads what was done in the dialog since the last frame.
func (u *ui) updateTargets(gtx C, f frame) {
	d := &u.targets
	if d.question != noQuestion {
		u.updateQuestion(gtx)
		return
	}
	if d.importing {
		u.updateImport(gtx)
		return
	}
	if d.dlg.Dismissed(gtx) {
		d.open = false
		return
	}

	// The tabs: a click shows a group, a double click on one of the
	// operator's renames it.
	if d.all.Clicked(gtx) {
		d.group = ""
	}
	for _, g := range d.book.Groups {
		t := d.tab(g.ID)
		for {
			c, ok := t.click.Update(gtx)
			if !ok {
				break
			}
			d.group = g.ID
			if c.NumClicks > 1 && g.ID != "default" {
				d.renaming = g.ID
				d.rename.SetText(g.Name)
				gtx.Execute(key.FocusCmd{Tag: &d.rename})
			}
		}
		if t.del.Clicked(gtx) && g.ID != "default" {
			d.question, d.questionGroup = askDeleteGroup, g.ID
		}
	}
	if d.newGroup.Clicked(gtx) {
		d.naming = !d.naming
		d.groupName.SetText("")
		if d.naming {
			gtx.Execute(key.FocusCmd{Tag: &d.groupName})
		}
	}
	if submitted(gtx, &d.groupName) || d.groupOK.Clicked(gtx) {
		if name := strings.TrimSpace(d.groupName.Text()); name != "" {
			var id string
			if u.changeTargets(func(b *app.TargetBook) error {
				var err error
				id, err = b.AddGroup(name, time.Now())
				return err
			}) == nil {
				d.naming, d.group = false, id
			}
		}
	}
	if d.groupCancel.Clicked(gtx) {
		d.naming = false
	}
	if submitted(gtx, &d.rename) || d.renameOK.Clicked(gtx) {
		id, name := d.renaming, d.rename.Text()
		if strings.TrimSpace(name) != "" {
			_ = u.changeTargets(func(b *app.TargetBook) error { b.RenameGroup(id, name); return nil })
		}
		d.renaming = ""
	}
	if d.renameCancel.Clicked(gtx) {
		d.renaming = ""
	}

	// The actions over the list.
	if d.testAll.Clicked(gtx) && f.started {
		var on []string
		for _, t := range d.book.List {
			if t.Enabled {
				on = append(on, t.Address)
			}
		}
		u.testTargets(on...)
	}
	if d.importBtn.Clicked(gtx) {
		d.importing = true
		d.importText.SetText("")
		gtx.Execute(key.FocusCmd{Tag: &d.importText})
	}
	if d.switchShown.Clicked(gtx) {
		shown, on := d.shown(), true
		at := make([]string, len(shown))
		for i, t := range shown {
			at[i] = t.Address
			on = on && !t.Enabled
		}
		_ = u.changeTargets(func(b *app.TargetBook) error { b.SetEnabledAll(on, at...); return nil })
	}
	if d.deleteShown.Clicked(gtx) {
		if shown := d.shown(); len(shown) > 0 {
			d.question, d.questionCount = askDeleteShown, len(shown)
			d.doomed = d.doomed[:0]
			for _, t := range shown {
				d.doomed = append(d.doomed, t.Address)
			}
		}
	}
	if d.addBtn.Clicked(gtx) {
		d.adding = !d.adding
		if d.adding {
			gtx.Execute(key.FocusCmd{Tag: &d.address})
		}
	}

	// The add form.
	if d.profile.Update(gtx, 1+len(d.book.Profiles)) {
		d.identity = nil
	}
	if d.detect.Clicked(gtx) && f.started {
		u.identify()
	}
	if (submitted(gtx, &d.address) || submitted(gtx, &d.label) || d.add.Clicked(gtx)) && d.adding {
		u.addTarget()
	}

	// The rows.
	for _, t := range d.book.List {
		u.updateRow(gtx, f, t)
	}
	if submitted(gtx, &d.editAddress) || d.editOK.Clicked(gtx) {
		u.saveAddress()
	}
	if d.editCancel.Clicked(gtx) {
		d.editing = ""
	}
	u.updateOverrides(gtx)
	if d.rowBind.Clicked(gtx) && f.started && !d.rowBinding {
		if i := d.rowPreset.Selected - 1; i >= 0 && i < len(d.presets) && d.presetFor != "" {
			u.bindPreset(d.presets[i].File, d.presetFor, &d.rowBinding)
		}
	}
}

// updateRow reads what was done to one target's row, and brings its
// controls to what is written.
func (u *ui) updateRow(gtx C, f frame, t app.Target) {
	d := &u.targets
	r := d.row(t.Address)
	address := t.Address
	if r.enabled.Update(gtx) {
		on := r.enabled.Value
		_ = u.changeTargets(func(b *app.TargetBook) error { b.SetEnabled(address, on); return nil })
	} else {
		r.enabled.Value = t.Enabled
	}
	// The label is written when Enter is pressed or the field is left.
	focused := gtx.Focused(&r.label)
	if submitted(gtx, &r.label) {
		gtx.Execute(key.FocusCmd{})
		focused = false
	}
	if r.focused && !focused && strings.TrimSpace(r.label.Text()) != t.Label {
		label := r.label.Text()
		_ = u.changeTargets(func(b *app.TargetBook) error { b.SetLabel(address, label); return nil })
	} else if !focused && r.label.Text() != t.Label {
		r.label.SetText(t.Label)
	}
	r.focused = focused
	if len(d.book.Groups) > 1 {
		if r.group.Update(gtx, len(d.book.Groups)) {
			g := d.book.Groups[r.group.Selected].ID
			_ = u.changeTargets(func(b *app.TargetBook) error { b.Move(address, g); return nil })
		} else if !r.group.Open() {
			r.group.Selected = max(0, slices.IndexFunc(d.book.Groups, func(g app.TargetGroup) bool { return g.ID == d.book.GroupOf(address) }))
		}
	}
	if r.edit.Clicked(gtx) {
		d.editing = address
		d.editAddress.SetText(address)
		gtx.Execute(key.FocusCmd{Tag: &d.editAddress})
	}
	if r.preset.Clicked(gtx) {
		u.openPresetRow(address)
	}
	if r.overrides.Clicked(gtx) {
		u.openOverrides(t)
	}
	if r.test.Clicked(gtx) && f.started && t.Enabled {
		u.testTargets(address)
	}
	if r.sheet.Clicked(gtx) && f.started {
		u.openSheet(address, "")
	}
	if r.del.Clicked(gtx) {
		_ = u.changeTargets(func(b *app.TargetBook) error { b.Remove(address); return nil })
		delete(d.rows, address)
		delete(d.status, address)
	}
}

// updateQuestion reads the answer to the question asked before deleting.
func (u *ui) updateQuestion(gtx C) {
	d := &u.targets
	if d.questionDlg.Dismissed(gtx) || d.no.Clicked(gtx) {
		u.questionAnswered(false)
	} else if d.yes.Clicked(gtx) {
		u.questionAnswered(true)
	}
}

// questionAnswered deletes what was asked about when the answer is yes.
func (u *ui) questionAnswered(yes bool) {
	d := &u.targets
	q := d.question
	d.question = noQuestion
	if !yes {
		return
	}
	switch q {
	case askDeleteGroup:
		id := d.questionGroup
		if u.changeTargets(func(b *app.TargetBook) error { b.RemoveGroup(id); return nil }) == nil && d.group == id {
			d.group = ""
		}
	case askDeleteShown:
		gone := slices.Clone(d.doomed)
		_ = u.changeTargets(func(b *app.TargetBook) error { b.Remove(gone...); return nil })
		for _, a := range gone {
			delete(d.rows, a)
			delete(d.status, a)
		}
	}
}

// updateImport reads the import dialog.
func (u *ui) updateImport(gtx C) {
	d := &u.targets
	if d.importDlg.Dismissed(gtx) || d.importCancel.Clicked(gtx) {
		d.importing = false
		return
	}
	if d.importOK.Clicked(gtx) {
		if said := u.importList(); said != "" {
			u.toasts.Add(said, kit.StateGood, gtx.Now)
		}
	}
}

// importList adds every line of the import into the group shown, and says
// how many were added and skipped; "" when nothing was written.
func (u *ui) importList() string {
	d := &u.targets
	text, group := d.importText.Text(), d.group
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if group == "" {
		group = "default"
	}
	var added, skipped int
	if u.changeTargets(func(b *app.TargetBook) error {
		added, skipped = b.Import(text, group)
		return nil
	}) != nil {
		return ""
	}
	d.importing = false
	return u.tr.T("targets.import.result", "added", added, "skipped", skipped)
}

// submitted reads fields, and says whether Enter was pressed in one of them
// since the last frame.
func submitted(gtx C, eds ...*widget.Editor) bool {
	done := false
	for _, ed := range eds {
		for {
			e, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := e.(widget.SubmitEvent); ok {
				done = true
			}
		}
	}
	return done
}
