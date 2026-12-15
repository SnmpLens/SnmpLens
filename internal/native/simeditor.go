package native

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// The device's editor in the simulator's dialog: its five tabs, the model
// picker and the recording of a device, the preview of what it answers.

const (
	// simPreviewPause is how long the preview waits after a change before
	// it asks, and simPreviewLive how often it asks again while the Data tab
	// is open, so that what moves is seen moving.
	simPreviewPause = 400 * time.Millisecond
	simPreviewLive  = 5 * time.Second
)

type simUserForm struct {
	usm    usmFields
	write  widget.Bool
	remove widget.Clickable
}

type simDestForm struct {
	id                              string
	host, port, community, engineID widget.Editor
	version, user                   kit.Select
	userName                        string
	inform                          widget.Bool
	remove, useListener             widget.Clickable
}

type simScheduleForm struct {
	notification kit.Select
	name         string
	every        widget.Editor
	irregular    widget.Bool
	remove       widget.Clickable
}

type simOverrideForm struct {
	oid, value widget.Editor
	typ        kit.Select
	hex        widget.Bool
	remove     widget.Clickable
}

type simEditor struct {
	id, model            string
	engineID             string
	engineBoots          uint32
	defaultName          string
	tab                  kit.Choice
	list                 widget.List
	name, address, port  widget.Editor
	location, contact    widget.Editor
	autoStart            widget.Bool
	versions             [3]widget.Bool
	community, writeComm widget.Editor
	users                []*simUserForm
	addUser              widget.Clickable
	dests                []*simDestForm
	addDest              widget.Clickable
	onStart, onAuthFail  widget.Bool
	schedules            []*simScheduleForm
	addSchedule          widget.Clickable
	params               map[string]*widget.Editor
	overrides            []*simOverrideForm
	addOverride          widget.Clickable
	picker               pickerForm
	faults               faultsForm
	save, cancel         widget.Clickable
	saving               bool
	saveErr              string
	trapPort             int
	problems             simProblems
	preview              *app.SimulatorPreviewPage
	previewErr           string
	previewBusy          bool
	previewSeq           int
	previewAsked         string
	previewDue, openedAt time.Time
	previewFilter        widget.Editor
	previewDynamic       widget.Bool
	previewRefresh       widget.Clickable
	previewTable         kit.Table
	previewVersion       int
	lastPreview          time.Time
}

func newSimEditor(d simDraft, trapPort int) *simEditor {
	e := &simEditor{id: d.ID, model: d.Model, trapPort: trapPort, params: map[string]*widget.Editor{}}
	e.list.Axis = layout.Vertical
	e.picker.init()
	single(&e.name, d.Name)
	single(&e.address, d.Address)
	single(&e.port, d.Port)
	single(&e.location, d.Location)
	single(&e.contact, d.Contact)
	e.autoStart.Value = d.AutoStart
	for i, v := range simVersions {
		e.versions[i].Value = slices.Contains(d.Versions, v)
	}
	secret(&e.community, d.Community)
	secret(&e.writeComm, d.WriteCommunity)
	for _, u := range d.Users {
		e.users = append(e.users, newSimUser(u))
	}
	for _, t := range d.Dests {
		e.dests = append(e.dests, newSimDest(t))
	}
	e.onStart.Value, e.onAuthFail.Value = d.OnStart, d.OnAuthFailure
	for _, s := range d.Schedules {
		e.schedules = append(e.schedules, newSimSchedule(s))
	}
	for name, v := range d.Params {
		ed := new(widget.Editor)
		single(ed, v)
		e.params[name] = ed
	}
	for _, o := range d.Overrides {
		e.overrides = append(e.overrides, newSimOverride(o))
	}
	single(&e.previewFilter, "")
	return e
}

func newSimUser(u simDraftUser) *simUserForm {
	f := &simUserForm{}
	f.usm.load(app.V3Block{User: u.User, SecLevel: u.SecLevel, AuthProto: u.AuthProto, AuthPass: u.AuthPass,
		PrivProto: u.PrivProto, PrivPass: u.PrivPass})
	f.write.Value = u.Write
	return f
}

func newSimDest(t simDraftDest) *simDestForm {
	f := &simDestForm{id: t.ID, userName: t.User}
	single(&f.host, t.Host)
	single(&f.port, t.Port)
	secret(&f.community, t.Community)
	single(&f.engineID, t.EngineID)
	f.version.Selected = max(0, slices.Index(simVersions, t.Version))
	f.inform.Value = t.Inform
	return f
}

func newSimSchedule(s simDraftSchedule) *simScheduleForm {
	f := &simScheduleForm{name: s.Notification}
	single(&f.every, s.Every)
	f.irregular.Value = s.Irregular
	return f
}

func newSimOverride(o simDraftOverride) *simOverrideForm {
	f := &simOverrideForm{}
	single(&f.oid, o.OID)
	single(&f.value, o.Value)
	f.typ.Selected = max(0, slices.Index(simOverrideTypes, o.Type))
	f.hex.Value = o.Hex
	return f
}

// userNames is userNames: the device's SNMPv3 users that have a name.
func (e *simEditor) userNames() []string {
	var out []string
	for _, u := range e.users {
		if n := strings.TrimSpace(u.usm.user.Text()); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// draft is the form as it stands.
func (e *simEditor) draft() simDraft {
	d := simDraft{ID: e.id, Name: e.name.Text(), Model: e.model, Address: e.address.Text(), Port: e.port.Text(),
		Community: e.community.Text(), WriteCommunity: e.writeComm.Text(), Location: e.location.Text(),
		Contact: e.contact.Text(), AutoStart: e.autoStart.Value, Params: map[string]string{},
		OnStart: e.onStart.Value, OnAuthFailure: e.onAuthFail.Value}
	for i, v := range simVersions {
		if e.versions[i].Value {
			d.Versions = append(d.Versions, v)
		}
	}
	for _, u := range e.users {
		v := u.usm.value()
		d.Users = append(d.Users, simDraftUser{User: v.User, SecLevel: v.SecLevel, AuthProto: v.AuthProto,
			AuthPass: v.AuthPass, PrivProto: v.PrivProto, PrivPass: v.PrivPass, Write: u.write.Value})
	}
	for _, t := range e.dests {
		d.Dests = append(d.Dests, simDraftDest{ID: t.id, Host: t.host.Text(), Port: t.port.Text(),
			Version: simVersions[t.version.Selected], Community: t.community.Text(), User: t.userName,
			EngineID: t.engineID.Text(), Inform: t.inform.Value})
	}
	for _, s := range e.schedules {
		d.Schedules = append(d.Schedules, simDraftSchedule{Notification: s.name, Every: s.every.Text(), Irregular: s.irregular.Value})
	}
	for name, ed := range e.params {
		d.Params[name] = ed.Text()
	}
	for _, o := range e.overrides {
		d.Overrides = append(d.Overrides, simDraftOverride{OID: o.oid.Text(), Type: simOverrideTypes[o.typ.Selected],
			Value: o.value.Text(), Hex: o.hex.Value})
	}
	return d
}

// escape closes what the editor opened over itself; false when nothing
// was.
func (e *simEditor) escape() bool {
	if e.picker.recordOpen && !e.picker.rec.recording {
		e.picker.recordOpen = false
		return true
	}
	return false
}

func (e *simEditor) tabID() string { return simTabs[e.tab.Selected].id }

// editSimulated opens the editor on a listed device, its secrets read from
// the system's store first.
func (u *ui) editSimulated(dev app.SimulatedDevice) {
	d := &u.sim
	gen, src := d.gen, u.app
	go func() {
		creds, err := src.SimulatorDeviceCredentials(dev.ID)
		if err != nil {
			u.m.tell(plainError(err), kit.StateBad)
			return
		}
		u.m.post(func() {
			if d.gen != gen {
				return
			}
			e := newSimEditor(editableSim(dev, creds), u.trapPort())
			e.engineID, e.engineBoots = dev.EngineID, dev.EngineBoots
			e.faults.load(dev.Faults)
			d.editor = e
		})
	}()
}

// trapPort is the port the settings listen for notifications on, which a
// new destination on this machine is given.
func (u *ui) trapPort() int {
	u.m.mu.Lock()
	defer u.m.mu.Unlock()
	return cmp.Or(u.m.head.trapPort, simDefaultTrapPrt)
}

// nameFor is nameFor: a new device is called after its model and the
// count it makes.
func (u *ui) nameFor(model string) string {
	return u.modelName(u.modelOf(model), model) + " " + strconv.Itoa(len(u.sim.devices)+1)
}

// newSimulated opens the editor on a new device of the first model, where
// Go suggests it answers.
func (u *ui) newSimulated() {
	d := &u.sim
	gen, src := d.gen, u.app
	go func() {
		at := src.SimulatorSuggestAddress()
		u.m.post(func() {
			if d.gen != gen {
				return
			}
			trapPort := u.trapPort()
			model := "linux-server"
			if len(d.models) > 0 {
				model = d.models[0].ID
			}
			e := newSimEditor(blankSimDraft(model, at), trapPort)
			e.defaultName = u.nameFor(model)
			e.name.SetText(e.defaultName)
			d.editor = e
		})
	}()
}

// chooseModel is onModel: a new device takes the model, and its name with
// it while the name is still the one it was given; a schedule of a
// notification the model does not send sends any, and the parameters go.
func (u *ui) chooseModel(id string) {
	e := u.sim.editor
	if e == nil || e.id != "" {
		return
	}
	follows := e.name.Text() == e.defaultName
	e.model = id
	if follows {
		e.defaultName = u.nameFor(id)
		e.name.SetText(e.defaultName)
	}
	notes := notificationsOf(u.sim.models, id)
	for _, s := range e.schedules {
		if s.name != "" && !slices.ContainsFunc(notes, func(n simulator.NotificationInfo) bool { return n.Name == s.name }) {
			s.name = ""
		}
	}
	e.params = map[string]*widget.Editor{}
}

func (e *simEditor) param(name string) *widget.Editor {
	ed := e.params[name]
	if ed == nil {
		ed = new(widget.Editor)
		single(ed, "")
		e.params[name] = ed
	}
	return ed
}

func (u *ui) updateSimEditor(gtx C, news simNews) {
	d := &u.sim
	e := d.editor
	src := u.app
	model := u.modelOf(e.model)
	// The Data tab reads the device as if it had run since the tab was
	// opened, and asks afresh each time it is.
	e.tab.Update(gtx)
	if e.tabID() != "data" {
		e.openedAt = time.Time{}
	} else if e.openedAt.IsZero() {
		e.openedAt, e.preview, e.previewAsked, e.lastPreview = gtx.Now, nil, "", time.Time{}
	}
	if e.cancel.Clicked(gtx) {
		d.editor = nil
		return
	}

	// Identity.
	u.updatePicker(gtx, news)
	// Access.
	for _, f := range e.users {
		f.usm.update(gtx)
	}
	if e.addUser.Clicked(gtx) {
		e.users = append(e.users, newSimUser(blankSimUser(len(e.users)+1)))
	}
	for i, f := range e.users {
		if f.remove.Clicked(gtx) && len(e.users) > 1 {
			e.users = slices.Delete(e.users, i, i+1)
			break
		}
	}
	// Notifications.
	names := e.userNames()
	for _, t := range e.dests {
		if t.version.Update(gtx, len(simVersions)) {
			v := simVersions[t.version.Selected]
			if v == "v3" && t.userName == "" && len(names) > 0 {
				t.userName = names[0]
			}
			if v == "v1" {
				t.inform.Value = false
			}
		}
		t.user.Selected = max(0, slices.Index(names, t.userName))
		if t.user.Update(gtx, len(names)) && t.user.Selected < len(names) {
			t.userName = names[t.user.Selected]
		}
		if simVersions[t.version.Selected] == "v1" {
			t.inform.Value = false
		}
		if t.useListener.Clicked(gtx) {
			id := src.TrapListenerEngineID()
			t.engineID.SetText(id)
		}
	}
	if e.addDest.Clicked(gtx) && len(e.dests) < simMaxDests {
		e.dests = append(e.dests, newSimDest(blankSimDest(e.trapPort)))
	}
	for i, t := range e.dests {
		if t.remove.Clicked(gtx) {
			e.dests = slices.Delete(e.dests, i, i+1)
			break
		}
	}
	notes := notificationsOf(d.models, e.model)
	for _, s := range e.schedules {
		s.notification.Selected = 0
		if i := slices.IndexFunc(notes, func(n simulator.NotificationInfo) bool { return n.Name == s.name }); i >= 0 {
			s.notification.Selected = i + 1
		}
		if s.notification.Update(gtx, len(notes)+1) {
			s.name = ""
			if s.notification.Selected > 0 {
				s.name = notes[s.notification.Selected-1].Name
			}
		}
	}
	if e.addSchedule.Clicked(gtx) && len(e.schedules) < simMaxSchedules {
		e.schedules = append(e.schedules, newSimSchedule(simDraftSchedule{Every: "60"}))
	}
	for i, s := range e.schedules {
		if s.remove.Clicked(gtx) {
			e.schedules = slices.Delete(e.schedules, i, i+1)
			break
		}
	}
	// Data.
	for _, o := range e.overrides {
		o.typ.Update(gtx, len(simOverrideTypes))
	}
	if e.addOverride.Clicked(gtx) && len(e.overrides) < simMaxOverrides {
		e.overrides = append(e.overrides, newSimOverride(simDraftOverride{Type: "OctetString"}))
	}
	for i, o := range e.overrides {
		if o.remove.Clicked(gtx) {
			e.overrides = slices.Delete(e.overrides, i, i+1)
			break
		}
	}
	// Faults, applied to the device as it runs.
	if dev, ok := d.device(e.id); ok && e.tabID() == "faults" {
		if apply, _ := e.faults.update(gtx); apply != nil {
			f, id, name := *apply, dev.ID, dev.Name
			u.simAct(id, func() error { return src.SimulatorSetFaults(id, f) }, plainError, func() {
				key := "simulator.faults.cleared"
				if len(faultChips(f)) > 0 {
					key = "simulator.faults.applied"
				}
				u.m.tell(message{key: key, args: []any{"name", name}}, kit.StateGood)
			})
		}
	}

	draft := e.draft()
	e.problems = draft.problems(model)
	if e.tabID() == "data" {
		u.schedulePreview(gtx, draft)
	}

	if e.save.Clicked(gtx) && !e.saving && len(e.problems) == 0 {
		e.saving, e.saveErr = true, ""
		dev, gen := draft.payload(), d.gen
		go func() {
			_, err := src.SimulatorSaveDevice(dev)
			u.m.post(func() {
				if d.gen != gen || d.editor != e {
					return
				}
				e.saving = false
				if err != nil {
					e.saveErr = err.Error()
					return
				}
				d.editor = nil
				u.readSimulator(false)
			})
		}()
	}
}

// schedulePreview asks for the preview a moment after the form or the
// filter last changed, and again every few seconds while the tab is open;
// only the answer to the latest question is shown.
func (u *ui) schedulePreview(gtx C, draft simDraft) {
	e := u.sim.editor
	raw, _ := json.Marshal(struct {
		D simulator.Device
		F string
		O bool
	}{draft.preview(), e.previewFilter.Text(), e.previewDynamic.Value})
	asked := string(raw)
	now := gtx.Now
	switch {
	case e.previewRefresh.Clicked(gtx):
		e.previewDue = now
	case asked != e.previewAsked:
		e.previewAsked, e.previewDue = asked, now.Add(simPreviewPause)
	case e.previewDue.IsZero() && !e.previewBusy && !e.lastPreview.IsZero():
		// What moves is read again while the tab is open; not while an
		// answer is awaited, whose arrival draws the next frame.
		if next := e.lastPreview.Add(simPreviewLive); now.Before(next) {
			gtx.Execute(op.InvalidateCmd{At: next})
			return
		}
		e.previewDue = now
	}
	if e.previewDue.IsZero() {
		return
	}
	if now.Before(e.previewDue) {
		gtx.Execute(op.InvalidateCmd{At: e.previewDue})
		return
	}
	e.previewDue = time.Time{}
	e.lastPreview = now
	e.previewSeq++
	e.previewBusy = true
	seq, dev := e.previewSeq, draft.preview()
	q := app.SimulatorPreviewQuery{Filter: strings.TrimSpace(e.previewFilter.Text()), DynamicOnly: e.previewDynamic.Value,
		SinceSeconds: max(0, now.Sub(e.openedAt).Seconds())}
	src := u.app
	go func() {
		page, err := src.SimulatorPreview(dev, q)
		u.m.post(func() {
			if u.sim.editor != e || seq != e.previewSeq {
				return
			}
			e.previewBusy = false
			if err != nil {
				e.previewErr = err.Error()
				return
			}
			e.preview, e.previewErr = &page, ""
			e.previewVersion++
		})
	}()
}
