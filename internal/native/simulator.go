package native

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"  // a model's icon may be a GIF
	_ "image/jpeg" // or a JPEG
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// The simulator's dialog, SimulatorModal.svelte: the simulated devices, each
// started, stopped, made a target, made to misbehave, restarted, duplicated,
// exported, edited or deleted; the bench imported or exported; the cables
// between the devices; and the editor of a device (simeditor.go).

// simulatorSource is what the dialog asks of the application.
type simulatorSource interface {
	ListSimulatedDevices() []app.SimulatedDevice
	ListSimulatorModels() []simulator.ModelInfo
	ListSimulatorModelIcons() []app.SimulatorModelIcon
	ListSimulatorLinks() []simulator.Link
	SimulatorSaveDevice(d simulator.Device) (app.SimulatedDevice, error)
	SimulatorDeleteDevice(id string) error
	SimulatorStartDevice(id string) error
	SimulatorStopDevice(id string) error
	SimulatorRestartDevice(id string) error
	SimulatorDuplicateDevice(id, name string) (app.SimulatedDevice, error)
	SimulatorDeviceCredentials(id string) (simulator.DeviceSecrets, error)
	SimulatorSuggestAddress() app.SimulatorAddress
	SimulatorSendTrap(id, notification string) ([]simulator.Delivery, error)
	SimulatorSetFaults(id string, f simulator.Faults) error
	SimulatorPreview(d simulator.Device, q app.SimulatorPreviewQuery) (app.SimulatorPreviewPage, error)
	ImportSimulatorModelsDialog() ([]app.SimulatorModelImportResult, error)
	SimulatorDeleteModel(id string) error
	SimulatorCancelRecording()
	SimulatorExportModelDialog(id string) (string, error)
	SimulatorExportDevicesDialog(ids []string, withSecrets bool) (string, error)
	ImportSimulatedDevicesDialog() ([]app.SimulatorDeviceImportResult, error)
	SimulatorPorts(id string) ([]simulator.Port, error)
	SimulatorConnect(l simulator.Link) (simulator.Link, error)
	SimulatorDisconnect(id string) error
	networkMaker
	TrapListenerEngineID() string
	AddSimulatedTarget(id string) (app.SimulatedTarget, error)
	RecordSimulatedDevice(target, name, description, vendor, category string) (app.SimulatorModelImportResult, error)
}

// simPoll is how often the open dialog reads the devices again, as
// simulatorStore polls them: their packet counts move.
const simPoll = 2 * time.Second

type simDialog struct {
	open bool
	gen  int
	dlg  kit.Dialog
	list widget.List

	devices []app.SimulatedDevice
	links   []simulator.Link
	models  []simulator.ModelInfo
	icons   map[string]paint.ImageOp
	// readAt is when the devices were last asked for, seen what the
	// simulator had said by then, and read whether the models have come.
	readAt  time.Time
	seen    simNews
	read    bool
	reading bool

	rows          map[string]*simRow
	busy          map[string]bool
	confirmDelete string
	faultsOpen    string
	faults        faultsForm

	// asking is the export's question, of the devices in export (none for
	// all of them).
	asking                                  bool
	export                                  []string
	exportWith, exportWithout, exportCancel widget.Clickable
	benchBusy                               bool
	importDevices, exportAll, newDevice     widget.Clickable
	generate                                widget.Clickable
	// find is looked for among the devices, once there are many.
	find widget.Editor

	cable    cableForm
	editor   *simEditor
	network  *netForm // the network being described
	formList widget.List
}

type simRow struct {
	start, stop, target, faults, restart, duplicate, export, edit, del widget.Clickable
	send                                                               kit.Select
}

func (d *simDialog) row(id string) *simRow {
	r := d.rows[id]
	if r == nil {
		r = &simRow{}
		d.rows[id] = r
	}
	return r
}

func (d *simDialog) device(id string) (app.SimulatedDevice, bool) {
	i := slices.IndexFunc(d.devices, func(x app.SimulatedDevice) bool { return x.ID == id })
	if i < 0 {
		return app.SimulatedDevice{}, false
	}
	return d.devices[i], true
}

func (u *ui) openSimulator() {
	d := &u.sim
	*d = simDialog{open: true, gen: d.gen + 1, rows: map[string]*simRow{}, busy: map[string]bool{},
		icons: map[string]paint.ImageOp{}, seen: u.m.simNews()}
	d.list.Axis, d.formList.Axis = layout.Vertical, layout.Vertical
	d.find.SingleLine = true
	u.nets.confirm = ""
	d.cable.ports = map[string][]simulator.Port{}
	u.readSimulator(true)
}

// escape steps back one thing at a time: the export's question, the
// editor's own, the editor, then the dialog.
func (d *simDialog) escape() {
	switch {
	case d.asking:
		d.asking = false
	case d.editor != nil && d.editor.escape():
	case d.editor != nil:
		d.editor = nil
	case d.network != nil:
		d.network = nil
	default:
		d.open = false
	}
}

// readSimulator reads the devices and the cables, and the models and their
// icons with them when asked.
func (u *ui) readSimulator(models bool) {
	d := &u.sim
	d.reading = true
	gen, src := d.gen, u.app
	go func() {
		devices, links := src.ListSimulatedDevices(), src.ListSimulatorLinks()
		var list []simulator.ModelInfo
		var icons map[string]paint.ImageOp
		if models {
			list = src.ListSimulatorModels()
			icons = decodeIcons(src.ListSimulatorModelIcons())
		}
		u.m.post(func() {
			if d.gen != gen {
				return
			}
			d.reading, d.read = false, true
			d.devices, d.links = devices, links
			if models {
				d.models, d.icons = list, icons
			}
		})
	}()
}

// decodeIcons decodes each model's icon from the data URI Go serves it
// as; one that does not decode is left out, and the model drawn with its
// category's.
func decodeIcons(list []app.SimulatorModelIcon) map[string]paint.ImageOp {
	out := map[string]paint.ImageOp{}
	for _, ic := range list {
		_, data, ok := strings.Cut(ic.Icon, ";base64,")
		if !ok {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		out[ic.ID] = paint.NewImageOp(img)
	}
	return out
}

func (u *ui) modelOf(id string) *simulator.ModelInfo {
	i := slices.IndexFunc(u.sim.models, func(m simulator.ModelInfo) bool { return m.ID == id })
	if i < 0 {
		return nil
	}
	return &u.sim.models[i]
}

// modelName is modelName: a built-in model in the window's language, a
// custom one in its own words.
func (u *ui) modelName(m *simulator.ModelInfo, id string) string {
	switch {
	case m == nil:
		return strings.TrimPrefix(id, "custom:")
	case m.Custom:
		return m.Name
	}
	return u.tr.T(simModelKey(m.ID, "name"))
}

func (u *ui) modelDescription(m *simulator.ModelInfo) string {
	switch {
	case m == nil:
		return ""
	case m.Custom:
		return m.Description
	}
	return u.tr.T(simModelKey(m.ID, "description"))
}

// simCategoryIcons are CATEGORY_ICONS.
var simCategoryIcons = map[string]string{
	"server": "server", "network": "network", "security": "shield", "wireless": "wifi", "storage": "hard-drive",
	"power": "battery-charging", "printing": "printer", "environment": "thermometer", "telephony": "phone",
	"other": "package",
}

// simCategories are CUSTOM_CATEGORIES: what a recorded model may be.
var simCategories = []string{"server", "network", "security", "wireless", "storage", "power", "printing",
	"environment", "telephony", "other"}

func categoryIcon(c string) string {
	if i, ok := simCategoryIcons[c]; ok {
		return i
	}
	return "package"
}

// categoryOrder is categoriesOf: the categories in the models' order.
func categoryOrder(models []simulator.ModelInfo) []string {
	var out []string
	for _, m := range models {
		if !slices.Contains(out, m.Category) {
			out = append(out, m.Category)
		}
	}
	return out
}

type deviceGroup struct {
	category string
	devices  []app.SimulatedDevice
}

// deviceGroups is deviceGroups: the devices by their model's category, in
// the order the categories have among the models.
func deviceGroups(devices []app.SimulatedDevice, models []simulator.ModelInfo) []deviceGroup {
	order := categoryOrder(models)
	rank := func(c string) int {
		if i := slices.Index(order, c); i >= 0 {
			return i
		}
		return len(order)
	}
	var groups []deviceGroup
	for _, d := range devices {
		c := "other"
		if i := slices.IndexFunc(models, func(m simulator.ModelInfo) bool { return m.ID == d.Model }); i >= 0 {
			c = models[i].Category
		}
		g := slices.IndexFunc(groups, func(g deviceGroup) bool { return g.category == c })
		if g < 0 {
			groups = append(groups, deviceGroup{category: c})
			g = len(groups) - 1
		}
		groups[g].devices = append(groups[g].devices, d)
	}
	slices.SortStableFunc(groups, func(a, b deviceGroup) int { return rank(a.category) - rank(b.category) })
	return groups
}

func notificationsOf(models []simulator.ModelInfo, id string) []simulator.NotificationInfo {
	if i := slices.IndexFunc(models, func(m simulator.ModelInfo) bool { return m.ID == id }); i >= 0 {
		return models[i].Notifications
	}
	return nil
}

// trapActivity is trapActivity: what a device's destinations sent, failed
// to send and dropped, and the last error.
func trapActivity(t app.SimulatedTraps) (sent, failed uint32, lastError string) {
	for _, d := range t.Destinations {
		sent += d.Sent
		failed += d.Failed
		if d.LastError != "" {
			lastError = d.LastError
		}
	}
	return sent, failed, lastError
}

// reportLine is one line of the reports below: a key and its values, or a
// text, and how it is said.
type reportLine struct {
	msg   message
	state kit.State
}

// deliveryReport is deliveryReport: one line for what arrived — named
// when there was one destination — and one per failure.
func deliveryReport(name string, deliveries []simulator.Delivery) []reportLine {
	var ok []simulator.Delivery
	var out []reportLine
	for _, d := range deliveries {
		if d.Error == "" {
			ok = append(ok, d)
			continue
		}
		out = append(out, reportLine{message{key: "simulator.traps.failed",
			args: []any{"name", name, "destination", d.Destination, "error", d.Error}}, kit.StateBad})
	}
	switch {
	case len(ok) == 1:
		key := "simulator.traps.sent"
		if ok[0].Acknowledged {
			key = "simulator.traps.acknowledged"
		}
		out = append([]reportLine{{message{key: key, args: []any{"name", name, "destination", ok[0].Destination}}, kit.StateGood}}, out...)
	case len(ok) > 1:
		out = append([]reportLine{{message{key: "simulator.traps.sentAll", args: []any{"name", name, "count", len(ok)}}, kit.StateGood}}, out...)
	}
	return out
}

// modelImportReport is importReport.
func modelImportReport(results []app.SimulatorModelImportResult) []reportLine {
	var out []reportLine
	for _, r := range results {
		if !r.Success {
			out = append(out, reportLine{message{key: "simulator.models.failed", args: []any{"file", r.File, "error", r.Error}}, kit.StateBad})
			continue
		}
		key := "simulator.models.imported"
		if r.Replaced {
			key = "simulator.models.replaced"
		}
		out = append(out, reportLine{message{key: key, args: []any{"name", r.Name}}, kit.StateGood})
		for _, w := range r.Warnings {
			out = append(out, reportLine{message{key: simWarningKey + "models.warning." + w.Key, args: []any{"name", r.Name, "detail", w.Detail}}, kit.StateWarn})
		}
	}
	return out
}

// deviceImportReport is deviceImportReport.
func deviceImportReport(results []app.SimulatorDeviceImportResult) []reportLine {
	var out []reportLine
	for _, r := range results {
		if !r.Success {
			out = append(out, reportLine{message{key: "simulator.devices.failed", args: []any{"name", r.Name, "error", r.Error}}, kit.StateBad})
			continue
		}
		out = append(out, reportLine{message{key: "simulator.devices.imported", args: []any{"name", r.Name}}, kit.StateGood})
		for _, w := range r.Warnings {
			out = append(out, reportLine{message{key: simWarningKey + "devices.warning." + w.Key, args: []any{"name", r.Name, "detail", w.Detail}}, kit.StateWarn})
		}
	}
	return out
}

// maskDestinations hides where a notification went, as the webview masks a
// delivery line's destination in Anonymous Mode.
func maskDestinations(lines []reportLine) {
	for i := range lines {
		args := lines[i].msg.args
		for j := 0; j+1 < len(args); j += 2 {
			if args[j] == "destination" {
				if s, ok := args[j+1].(string); ok {
					args[j+1] = maskString(s)
				}
			}
		}
	}
}

func (u *ui) report(lines []reportLine) {
	for _, l := range lines {
		u.m.tell(l.msg, l.state)
	}
}

// simAct runs act for a device off the window's goroutine, the device busy
// meanwhile, and reads the devices again after it.
func (u *ui) simAct(id string, act func() error, failed func(error) message, done func()) {
	d := &u.sim
	d.busy[id] = true
	gen := d.gen
	go func() {
		err := act()
		u.m.post(func() {
			if d.gen != gen {
				return
			}
			delete(d.busy, id)
			if err != nil {
				u.m.tell(failed(err), kit.StateBad)
			} else if done != nil {
				done()
			}
			u.readSimulator(false)
		})
	}()
}

// The keys built from what Go serves — a category, a model, a parameter, a
// warning — which the key test cannot read, since it reads literals:
// TestEverySimulatorKeyBuiltIsTranslated holds them to en.json instead.
const (
	simCategoryKey = "simulator.category."
	simModelKeys   = "simulator.model."
	simParamKey    = "simulator.param."
	simWarningKey  = "simulator."
)

func simModelKey(id, part string) string { return simModelKeys + id + "." + part }

func (u *ui) categoryName(c string) string { return u.tr.T(simCategoryKey + c) }

func (u *ui) paramName(p string) string { return u.tr.T(simParamKey + p) }

func plainError(err error) message { return message{text: err.Error()} }

func (u *ui) updateSimulator(gtx C) {
	d := &u.sim
	if !d.open {
		return
	}
	if d.dlg.Dismissed(gtx) {
		d.open = false
		return
	}
	news := u.m.simNews()
	switch {
	case d.reading:
	case news.models != d.seen.models:
		d.seen, d.readAt = news, gtx.Now
		u.readSimulator(true)
	case news.devices != d.seen.devices || gtx.Now.Sub(d.readAt) >= simPoll:
		d.seen, d.readAt = news, gtx.Now
		u.readSimulator(false)
	}
	if !d.reading {
		// A read under way draws the frame its answer arrives in.
		gtx.Execute(op.InvalidateCmd{At: d.readAt.Add(simPoll)})
	}
	if d.editor != nil {
		u.updateSimEditor(gtx, news)
		return
	}
	if d.network != nil {
		u.updateNetForm(gtx)
		return
	}
	src, tr := u.app, u.tr

	u.serveUpdate(gtx)
	u.updateNetworks(gtx)
	for i := range d.devices {
		// A device in a card that is folded has no row to be pressed on.
		if !u.simListed(&d.devices[i]) {
			continue
		}
		dev := d.devices[i]
		r, id := d.row(dev.ID), dev.ID
		name := dev.Name
		startFailed := func(err error) message {
			return message{key: "simulator.startFailed", args: []any{"name", name, "error", err.Error()}}
		}
		if r.start.Clicked(gtx) && !d.busy[id] {
			u.simAct(id, func() error { return src.SimulatorStartDevice(id) }, startFailed, nil)
		}
		if r.stop.Clicked(gtx) && !d.busy[id] {
			u.simAct(id, func() error { return src.SimulatorStopDevice(id) }, startFailed, nil)
		}
		if r.restart.Clicked(gtx) && !d.busy[id] {
			u.simAct(id, func() error { return src.SimulatorRestartDevice(id) }, startFailed, func() {
				u.m.tell(message{key: "simulator.restarted", args: []any{"name", name}}, kit.StateGood)
			})
		}
		if r.duplicate.Clicked(gtx) && !d.busy[id] {
			var copied app.SimulatedDevice
			copyName := tr.T("simulator.copyName", "name", name)
			u.simAct(id, func() (err error) {
				copied, err = src.SimulatorDuplicateDevice(id, copyName)
				return err
			}, plainError, func() {
				u.m.tell(message{key: "simulator.duplicated", args: []any{"name", name, "copy", copied.Name}}, kit.StateGood)
			})
		}
		if r.target.Clicked(gtx) {
			go func() {
				t, err := src.AddSimulatedTarget(id)
				if err != nil {
					u.m.tell(plainError(err), kit.StateBad)
					return
				}
				key := "simulator.targetUpdated"
				if t.Added {
					key = "simulator.targetAdded"
				}
				u.m.tell(message{key: key, args: []any{"address", t.Target, "version", t.Version}}, kit.StateGood)
				u.m.refreshHead()
			}()
		}
		if r.faults.Clicked(gtx) {
			if d.faultsOpen == id {
				d.faultsOpen = ""
			} else {
				d.faultsOpen = id
				d.faults.load(dev.Faults)
			}
		}
		if r.export.Clicked(gtx) {
			d.asking, d.export = true, []string{id}
		}
		if r.edit.Clicked(gtx) {
			u.editSimulated(dev)
		}
		if r.del.Clicked(gtx) {
			if d.confirmDelete != id {
				d.confirmDelete = id
			} else {
				d.confirmDelete = ""
				u.simAct(id, func() error { return src.SimulatorDeleteDevice(id) }, plainError, nil)
			}
		}
		notes := notificationsOf(d.models, dev.Model)
		if r.send.Update(gtx, len(notes)+1) && r.send.Selected > 0 {
			n := notes[r.send.Selected-1].Name
			r.send.Selected = 0
			masked := u.anon.on
			var deliveries []simulator.Delivery
			u.simAct(id, func() (err error) {
				deliveries, err = src.SimulatorSendTrap(id, n)
				return err
			}, func(err error) message {
				return message{key: "simulator.traps.sendFailed", args: []any{"name", n, "error", err.Error()}}
			}, func() {
				lines := deliveryReport(n, deliveries)
				if masked {
					maskDestinations(lines)
				}
				u.report(lines)
			})
		}
	}
	if d.faultsOpen != "" {
		if dev, ok := d.device(d.faultsOpen); ok {
			apply, closed := d.faults.update(gtx)
			if closed {
				d.faultsOpen = ""
			}
			if apply != nil {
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
	}

	if d.exportCancel.Clicked(gtx) {
		d.asking = false
	}
	for _, with := range []bool{true, false} {
		click := &d.exportWithout
		if with {
			click = &d.exportWith
		}
		if click.Clicked(gtx) && d.asking {
			d.asking, d.benchBusy = false, true
			ids, gen := d.export, d.gen
			go func() {
				path, err := src.SimulatorExportDevicesDialog(ids, with)
				u.m.post(func() {
					if d.gen == gen {
						d.benchBusy = false
					}
				})
				switch {
				case err != nil:
					u.m.tell(plainError(err), kit.StateBad)
				case path != "":
					u.m.tell(message{key: "simulator.export.done", args: []any{"path", path}}, kit.StateGood)
				}
			}()
		}
	}
	if d.exportAll.Clicked(gtx) && !d.benchBusy && len(d.devices) > 0 {
		d.asking, d.export = true, nil
	}
	if d.importDevices.Clicked(gtx) && !d.benchBusy {
		d.benchBusy = true
		gen := d.gen
		go func() {
			results, err := src.ImportSimulatedDevicesDialog()
			if err != nil {
				u.m.tell(plainError(err), kit.StateBad)
			}
			u.report(deviceImportReport(results))
			u.m.post(func() {
				if d.gen == gen {
					d.benchBusy = false
					u.readSimulator(false)
				}
			})
		}()
	}
	if d.generate.Clicked(gtx) {
		u.newNetwork()
	}
	if d.newDevice.Clicked(gtx) {
		u.newSimulated()
	}
	u.updateCabling(gtx)
}
