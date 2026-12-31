package native

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/traffic"
)

// A device's sheet: one page about one device, whichever screen named it — a
// target, a discovery's row, a neighbour — read a section at a time and shown
// as it comes (design/network-tools.md). It is kept nowhere: what is to be
// followed becomes a session. This window's alone.

type sheetSource interface {
	ReadDevice(ctx context.Context, device, answeredTo string, section devicesheet.Section) (devicesheet.Sheet, error)
}

// The sheet's pages. The first holds two sections.
const (
	sheetOverview = iota
	sheetInterfaces
	sheetProcesses
	sheetSoftware
)

// sheetPeriods are how often a session of what was ticked polls.
var sheetPeriods = []time.Duration{30 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute}

type sheetDialog struct {
	open bool
	dlg  kit.Dialog
	// device is its address, answeredTo the profile a discovery found it with.
	device, answeredTo string
	book               *app.TargetBook
	labels             map[string]string

	// shown is the page; pages are those this device has, and tabs their
	// buttons.
	shown int
	pages []int
	tabs  kit.Choice

	sheet devicesheet.Sheet
	rates []traffic.Rate
	at    time.Time
	// has are the sections read, and failed what went wrong with one.
	has    map[devicesheet.Section]bool
	failed map[devicesheet.Section]string

	// queue is what is left to read, one section at a time. again is when the
	// interfaces are read a second time: there is no rate before it.
	queue   []devicesheet.Section
	reading bool
	gen     int
	cancel  context.CancelFunc
	again   time.Time

	refresh, csv, add, traffic, ports, keep widget.Clickable
	list                                    widget.List
	portTable, processTable, softwareTable  kit.Table
	version                                 int

	// ticked are the resources to follow, by their formula.
	ticked map[string]bool
	ticks  map[string]*widget.Clickable
	watch  *sheetWatch
}

// sheetWatch asks what a session of the resources ticked alerts on.
type sheetWatch struct {
	dlg               kit.Dialog
	values            []calc.Value
	limit, forSeconds widget.Editor
	every             kit.Select
	save, cancel      widget.Clickable
}

// openSheet opens the sheet of a device and starts reading it.
func (u *ui) openSheet(device, answeredTo string) {
	u.sheet.close()
	book := u.app.Targets()
	// A neighbour gives its address alone, where a target may name its port.
	if !slices.ContainsFunc(book.List, func(t app.Target) bool { return t.Address == device }) {
		for _, t := range book.List {
			if host, port := netaddr.SplitTarget(t.Address, 0); host == device && port != 0 {
				device = t.Address
				break
			}
		}
	}
	u.sheet = sheetDialog{open: true, device: device, answeredTo: answeredTo, book: book, labels: targetLabels(book), gen: u.sheet.gen,
		has: map[devicesheet.Section]bool{}, failed: map[devicesheet.Section]string{},
		ticked: map[string]bool{}, ticks: map[string]*widget.Clickable{},
		queue: []devicesheet.Section{devicesheet.System, devicesheet.Hardware, devicesheet.Interfaces}}
	p := &u.sheet
	p.processTable.Sort = kit.TableSort{On: true, Col: processMemory, Desc: true}
	p.softwareTable.Sort = kit.TableSort{On: true, Col: softwareName}
	p.portTable.Search.SingleLine, p.processTable.Search.SingleLine, p.softwareTable.Search.SingleLine = true, true, true
	p.findPages()
}

// close gives up what is being read.
func (p *sheetDialog) close() {
	p.open, p.watch = false, nil
	p.gen++
	if p.cancel != nil {
		p.cancel()
	}
	p.cancel, p.reading, p.queue, p.again = nil, false, nil, time.Time{}
}

func (p *sheetDialog) escape() {
	if p.watch != nil {
		p.watch = nil
		return
	}
	p.close()
}

// isTarget says the device is in the list, and enabled that it is asked there:
// what the other views and a session need.
func (p *sheetDialog) isTarget() (listed, enabled bool) {
	for _, t := range p.book.List {
		if t.Address == p.device {
			return true, t.Enabled
		}
	}
	return false, false
}

// findPages are the pages this device has. The interfaces stay until the device
// has said it has none.
func (p *sheetDialog) findPages() {
	p.pages = []int{sheetOverview}
	if !p.has[devicesheet.Interfaces] || p.sheet.Has(devicesheet.Interfaces) {
		p.pages = append(p.pages, sheetInterfaces)
	}
	if f := p.sheet.System; f != nil {
		if f.ListsProcesses {
			p.pages = append(p.pages, sheetProcesses)
		}
		if f.ListsSoftware {
			p.pages = append(p.pages, sheetSoftware)
		}
	}
	p.tabs.Selected = max(slices.Index(p.pages, p.shown), 0)
	p.shown = p.pages[p.tabs.Selected]
}

// sectionsOf are the sections a page shows.
func sectionsOf(page int) []devicesheet.Section {
	switch page {
	case sheetInterfaces:
		return []devicesheet.Section{devicesheet.Interfaces}
	case sheetProcesses:
		return []devicesheet.Section{devicesheet.Processes}
	case sheetSoftware:
		return []devicesheet.Section{devicesheet.Software}
	}
	return []devicesheet.Section{devicesheet.System, devicesheet.Hardware}
}

// sheetUpdate reads what the last frame's input asked for, then the device.
func (u *ui) sheetUpdate(gtx C) {
	p := &u.sheet
	if p.dlg.Dismissed(gtx) {
		p.close()
		return
	}
	if p.tabs.Update(gtx) && p.tabs.Selected < len(p.pages) {
		p.shown = p.pages[p.tabs.Selected]
		p.wantPage()
	}
	if p.refresh.Clicked(gtx) && !p.reading {
		p.again, p.queue = time.Time{}, nil
		for _, s := range devicesheet.Sections {
			// The long lists are read again where they were opened.
			if s <= devicesheet.Interfaces || p.has[s] {
				p.queue = append(p.queue, s)
			}
		}
	}
	for formula, click := range p.ticks {
		if click.Clicked(gtx) {
			if p.ticked[formula] {
				delete(p.ticked, formula)
			} else {
				p.ticked[formula] = true
			}
		}
	}
	if p.csv.Clicked(gtx) {
		u.saveSheet()
	}
	if p.add.Clicked(gtx) {
		u.addSheetTarget()
	}
	if p.keep.Clicked(gtx) && len(p.ticked) > 0 {
		p.watch = u.newSheetWatch()
	}
	if p.traffic.Clicked(gtx) {
		u.network.traffic.want = p.device
		u.leaveSheetFor(netTraffic)
		return
	}
	if p.ports.Clicked(gtx) {
		u.network.ports.want = p.device
		u.leaveSheetFor(netPorts)
		return
	}
	u.sheetWatchUpdate(gtx)
	u.readSheet(gtx)
}

// leaveSheetFor goes to a view of the Network tab, about the same device.
func (u *ui) leaveSheetFor(view int) {
	u.sheet.close()
	u.closeTargets()
	u.network.bookAt = time.Time{}
	u.network.view = view
	u.tab.Selected = indexOf(tabNetwork)
}

// wantPage reads what the page chosen shows, before what else is left.
func (p *sheetDialog) wantPage() {
	for _, s := range sectionsOf(p.shown) {
		if i := slices.Index(p.queue, s); i > 0 {
			p.queue = slices.Delete(p.queue, i, i+1)
		} else if i == 0 || p.has[s] {
			continue
		}
		// After the section being read, which is the queue's first.
		at := 0
		if p.reading {
			at = 1
		}
		p.queue = slices.Insert(p.queue, min(at, len(p.queue)), s)
	}
}

// readSheet asks for the next section. Only the sheet being drawn calls it.
func (u *ui) readSheet(gtx C) {
	p := &u.sheet
	if p.reading || u.away() {
		return
	}
	if len(p.queue) == 0 {
		if p.again.IsZero() {
			return
		}
		if gtx.Now.Before(p.again) {
			gtx.Execute(op.InvalidateCmd{At: p.again})
			return
		}
		p.again, p.queue = time.Time{}, []devicesheet.Section{devicesheet.Interfaces}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.gen++
	p.reading, p.cancel = true, cancel
	gen, section, device, answeredTo, src := p.gen, p.queue[0], p.device, p.answeredTo, u.app
	go func() {
		defer cancel()
		part, err := src.ReadDevice(ctx, device, answeredTo, section)
		ended, failed := time.Now(), ""
		if err != nil {
			failed = u.reason(err)
		}
		u.m.post(func() {
			if p.gen == gen {
				p.took(section, part, failed, ended)
			}
		})
	}()
}

// took is a section arriving, or why it did not. The one read is the queue's first.
func (p *sheetDialog) took(section devicesheet.Section, part devicesheet.Sheet, failed string, ended time.Time) {
	p.reading, p.cancel = false, nil
	p.queue = p.queue[1:]
	delete(p.failed, section)
	if failed != "" {
		p.failed[section] = failed
		if section == devicesheet.System {
			// It does not answer: the rest would wait as long for the same.
			p.queue = nil
			return
		}
		if !part.Has(section) {
			return // what was read before stays
		}
	}
	before := p.sheet.Interfaces
	p.sheet.Take(section, part)
	p.has[section], p.at = true, ended
	if section == devicesheet.Interfaces && p.sheet.Has(section) {
		now := p.sheet.Interfaces.Reading
		// A rate since long ago is an average under a title that says now.
		if before != nil && now.At.Sub(before.Reading.At) <= time.Minute {
			p.rates = traffic.Between(before.Reading, now)
		} else {
			p.rates = traffic.Between(nil, now)
			p.again = ended.Add(firstRates)
		}
	}
	p.version++
	p.findPages()
}

// missing are what the device does not say, once all of it was asked for.
func (p *sheetDialog) missing(tr func(string, ...any) string) []string {
	f, h := p.sheet.System, p.sheet.Hardware
	if f == nil || h == nil || !p.has[devicesheet.Interfaces] || len(p.failed) > 0 {
		return nil
	}
	var out []string
	for _, s := range []struct {
		here bool
		name string
	}{
		{len(h.Processors) > 0 || h.Average != nil, tr("native.sheet.processors")},
		{len(h.Memory) > 0, tr("native.sheet.memory")},
		{len(h.Disks) > 0, tr("native.sheet.disks")},
		{p.sheet.Has(devicesheet.Interfaces), tr("native.sheet.interfaces")},
		{f.ListsProcesses, tr("native.sheet.processes")},
		{f.ListsSoftware, tr("native.sheet.software")},
	} {
		if !s.here {
			out = append(out, s.name)
		}
	}
	return out
}

func (u *ui) addSheetTarget() {
	p := &u.sheet
	name := ""
	if p.sheet.System != nil {
		name = p.sheet.System.Name
	}
	err := u.changeTargets(func(b *app.TargetBook) error {
		b.From = app.FromDiscovery // a sheet is opened from what was found
		return b.Add(p.device, name, "", p.answeredTo)
	})
	if err != nil && !errors.Is(err, app.ErrDuplicateTarget) {
		return
	}
	p.book = u.app.Targets()
	p.labels = targetLabels(p.book)
	u.network.bookAt = time.Time{}
	if err == nil {
		u.m.tell(message{key: "discovery.addedToTargets", args: []any{"ip", u.anon.shownAddr(p.device)}}, kit.StateGood)
	}
}

// resource is one line of what the device runs on: what a tick follows and a
// file writes.
type resource struct {
	kind, name string
	formula    string
	use        *float64
	used, size *float64
	cache      float64
}

func storeOf(kind, name string, s devicesheet.Store) resource {
	r := resource{kind: kind, name: name, formula: s.Formula, cache: s.Cache}
	if use, ok := s.Use(); ok {
		used, size := s.Used-s.Cache, s.Size
		r.use, r.used, r.size = &use, &used, &size
	}
	return r
}

// meanLoad is the mean of the processors, and false without any.
func meanLoad(ps []devicesheet.Processor) (float64, bool) {
	sum := 0.0
	for _, p := range ps {
		sum += p.Load
	}
	return sum / float64(max(len(ps), 1)), len(ps) > 0
}

// resources are the processors together, the memory and the disks, each with
// the name a session gives it.
func (u *ui) resources() (processors *resource, memory, disks []resource) {
	h := u.sheet.sheet.Hardware
	if h == nil {
		return nil, nil, nil
	}
	if mean, ok := meanLoad(h.Processors); ok {
		processors = &resource{kind: "processors", name: u.tr.T("native.sheet.processors"), formula: h.Formula, use: &mean}
	}
	for _, s := range h.Memory {
		memory = append(memory, storeOf("memory", cmpOr(s.Name, u.tr.T("native.sheet.memory")), s))
	}
	for _, s := range h.Disks {
		disks = append(disks, storeOf("disk", cmpOr(s.Name, u.tr.T("native.sheet.disk")), s))
	}
	return processors, memory, disks
}

func (u *ui) newSheetWatch() *sheetWatch {
	d := &sheetWatch{}
	for _, ed := range []*widget.Editor{&d.limit, &d.forSeconds} {
		ed.SingleLine, ed.Submit = true, true
	}
	d.limit.SetText(strconv.Itoa(fullFrom))
	d.forSeconds.SetText("300")
	d.every.Selected = 1
	processors, memory, disks := u.resources()
	all := append(memory, disks...)
	if processors != nil {
		all = append([]resource{*processors}, all...)
	}
	for _, r := range all {
		if r.formula != "" && u.sheet.ticked[r.formula] {
			d.values = append(d.values, calc.Value{Key: calc.Key(r.formula, ""), Name: r.name, Formula: r.formula, Unit: "%"})
		}
	}
	return d
}

func (u *ui) sheetWatchUpdate(gtx C) {
	p := &u.sheet
	d := p.watch
	if d == nil {
		return
	}
	entered := submitted(gtx, &d.limit, &d.forSeconds)
	if d.dlg.Dismissed(gtx) || d.cancel.Clicked(gtx) {
		p.watch = nil
		return
	}
	if !d.save.Clicked(gtx) && !entered {
		return
	}
	p.watch = nil
	bands := map[string]*storage.Thresholds{}
	if limit := bandNumber(d.limit.Text()); limit != nil {
		forSeconds := 0
		if f := bandNumber(d.forSeconds.Text()); f != nil && *f > 0 {
			forSeconds = int(*f)
		}
		for _, v := range d.values {
			bands[v.Key] = &storage.Thresholds{Max: limit, ForSeconds: forSeconds, AlertEnabled: true}
		}
	}
	form := app.PollForm{Name: u.tr.T("native.sheet.session", "device", cmpOr(p.labels[p.device], p.device)), Calcs: d.values,
		Targets: []string{p.device}, IntervalMs: int(sheetPeriods[d.every.Selected] / time.Millisecond), Thresholds: bands,
		DefaultLabel: u.tr.T("profiles.defaultShort"), OwnLabel: u.tr.T("profiles.customShort")}
	count, shown := len(d.values), u.anon.shownTarget(p.labels, p.device)
	clear(p.ticked)
	u.startWatch(form, message{key: "native.sheet.watched", args: []any{"count", count, "device", shown}})
}

// startWatch starts a session of what was ticked, and says so.
func (u *ui) startWatch(form app.PollForm, done message) {
	src := u.app
	go func() {
		started, err := src.StartPolling(form)
		if err == nil {
			for _, why := range started.NotStarted {
				err = fmt.Errorf("%s", why)
			}
		}
		if err != nil {
			u.failed(err)
			return
		}
		u.m.tell(done, kit.StateGood)
	}()
}

// saveSheet writes the page shown as CSV, the figures in full.
func (u *ui) saveSheet() {
	p := &u.sheet
	figure := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	var name string
	var lines []string
	switch p.shown {
	case sheetInterfaces:
		name = "interfaces"
		lines = []string{"port,ifIndex,description,state,speed(bit/s),in(bit/s),in(%),out(bit/s),out(%),addresses,mac,mtu"}
		for _, r := range p.rates {
			also, speed, mtu := p.sheet.Interfaces.Also[r.Index], "", ""
			if r.Speed > 0 {
				speed = figure(&r.Speed)
			}
			if also.MTU > 0 {
				mtu = strconv.Itoa(also.MTU)
			}
			lines = append(lines, csvRow(r.Name, strconv.Itoa(r.Index), r.Alias, portStates[stateOfPort(r.Port)], speed,
				figure(r.In.Bits), figure(r.In.Use), figure(r.Out.Bits), figure(r.Out.Use), strings.Join(also.Addresses, " "), also.MAC, mtu))
		}
	case sheetProcesses:
		name = "processes"
		lines = []string{"pid,name,path,arguments,running,cpu(s),memory(bytes)"}
		for _, r := range p.sheet.Processes {
			cpu := ""
			if r.CPU != nil {
				s := r.CPU.Seconds()
				cpu = figure(&s)
			}
			lines = append(lines, csvRow(strconv.Itoa(r.PID), r.Name, r.Path, r.Args, strconv.FormatBool(r.Running), cpu, figure(r.Memory)))
		}
	case sheetSoftware:
		name = "software"
		lines = []string{"name,installed"}
		for _, r := range p.sheet.Software {
			on := ""
			if !r.Installed.IsZero() {
				on = r.Installed.Format(time.RFC3339)
			}
			lines = append(lines, csvRow(r.Name, on))
		}
	default:
		name = "device"
		lines = []string{"section,name,value,used(bytes),size(bytes),used(%)"}
		for _, f := range u.facts(false) {
			lines = append(lines, csvRow("system", f.name, f.value, "", "", ""))
		}
		if h := p.sheet.Hardware; h != nil {
			for i, c := range h.Processors {
				lines = append(lines, csvRow("processor", strconv.Itoa(i+1), c.Name, "", "", figure(&c.Load)))
			}
		}
		_, memory, disks := u.resources()
		for _, r := range append(memory, disks...) {
			lines = append(lines, csvRow(r.kind, r.name, "", figure(r.used), figure(r.size), figure(r.use)))
		}
	}
	u.saveExport(export{name: name + "-" + notFileChars.ReplaceAllString(p.device, "_") + "-" + fileStamp(time.Now()) + ".csv",
		filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}
