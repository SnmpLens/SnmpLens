package native

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// monitorSource is what the Monitor tab asks of the application: starting
// what its form describes as the webview's pollingStore does, and the
// sessions' own actions, through the same bound methods.
type monitorSource interface {
	StartPolling(app.PollForm) (app.Polling, error)
	DescribeObject(name string) (mib.ObjectInfo, error)
	UsesOwnIdentifiers(addresses []string) bool
	MonitorStart(sessionID string) error
	MonitorStop(sessionID string) error
	MonitorDeleteSession(sessionID string) error
	MonitorAcceptSlow(sessionID string)
	MonitorGetStats(sessionID string) (storage.SessionStats, error)
	MonitorLoadHistoricalData(sessionID, from, to string) ([]storage.DataPoint, error)
	MonitorLoadBuckets(sessionID, from, to string, bucketSec int) ([]storage.Bucket, error)
	SetMonitorNotifications(on bool) error
	SetAlertSound(on bool) error
}

// maxPollOIDs is MonitorPanel's MAX_OIDS: as many curves as the colour plan
// tells apart.
const maxPollOIDs = 8

// The form's choices, as MonitorPanel offers them.
var (
	pollVersions  = []string{"v1", "v2c", "v3"}
	pollIntervals = []int{1000, 5000, 10000, 30000, 60000}
)

// The four readings a session is drawn as, and the two ways it is shown.
const (
	modeRaw = iota
	modeDelta
	modeRate
	modeLatency
)

const (
	viewGraph = iota
	viewTable
)

// pollOID is a row of the form: an OID and the alert band it is watched
// with.
type pollOID struct {
	pollBand
	ed        widget.Editor
	remove    widget.Clickable
	removeTip kit.Tip
}

func newPollOID() *pollOID {
	o := &pollOID{}
	o.ed.SingleLine = true
	o.pollBand.init()
	return o
}

// pollBand is the alert band of a row of the form, an OID or a computed value,
// and the button that shows it.
type pollBand struct {
	band, clear          widget.Clickable
	bandOpen             bool
	min, max, forSeconds widget.Editor
	bandTip              kit.Tip
}

func (o *pollBand) init() {
	for _, ed := range []*widget.Editor{&o.min, &o.max, &o.forSeconds} {
		ed.SingleLine = true
	}
	o.forSeconds.SetText("0")
}

func (o *pollBand) update(gtx C) {
	if o.band.Clicked(gtx) {
		o.bandOpen = !o.bandOpen
	}
	if o.clear.Clicked(gtx) {
		o.min.SetText("")
		o.max.SetText("")
		o.forSeconds.SetText("0")
	}
}

// threshold is the row's band as MonitorCreateSession takes it: nil when it
// sets no bound.
func (o *pollBand) threshold() *storage.Thresholds {
	min, max := bandNumber(o.min.Text()), bandNumber(o.max.Text())
	if min == nil && max == nil {
		return nil
	}
	th := &storage.Thresholds{Min: min, Max: max, AlertEnabled: true}
	if f := bandNumber(o.forSeconds.Text()); f != nil && *f > 0 {
		th.ForSeconds = int(*f)
	}
	return th
}

// bandNumber reads a field as an <input type="number"> does: nothing when it
// holds no number. A decimal comma is read as a point.
func bandNumber(s string) *float64 {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if s == "" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// sessionCard is what a session's card remembers: how it is shown, folded or
// not, its statistics once asked for, its charts and their window, the
// incidents it raised and the history loaded.
type sessionCard struct {
	id                                                        string
	collapse, copyOID, stop, resume, remove, statsBtn, accept widget.Clickable
	channels, latencyBtn, ask                                 widget.Clickable
	askTip                                                    kit.Tip
	collapsed                                                 bool
	view, mode, layout                                        kit.Choice
	// autoMode is whether the first typed reading has been looked at: a
	// counter switches to its rate once, and a choice made after is kept.
	autoMode    bool
	statsOpen   bool
	stats       *storage.SessionStats
	busy        bool
	showLatency bool
	// hidden are the series left out of the plot, by "target|oid".
	hidden map[string]bool
	// statSel are the statistics on each tile, the first the big figure;
	// scopeAll computes them over every reading rather than the window.
	statSel  []string
	scopeAll bool
	// live is the window the live charts share; past the historical ones'.
	live, past scope
	views      map[string]*chartView
	// liveKeys are the live charts drawn last, in their order.
	liveKeys []string
	opts     map[string]*chartOpts
	alerts   incidents
	hist     historyRange
	// restored is whether the document's view of the session was applied.
	restored bool
	table    kit.Table
	// rows are the table's, newest first, and rowsOf what they were read
	// from: the table is read again only when that changes.
	rows                                       []point
	rowsOID                                    []string
	rowsOf                                     [2]int64
	version                                    int
	thTip, oidTip, acceptTip, copyTip, chanTip kit.Tip
	latTip                                     kit.Tip
}

// monitorPage is the Monitor tab: the form that starts polling and a card per
// session, every session the supervision holds, bound from a preset or not.
type monitorPage struct {
	init bool
	// sysNotify and alertSound are the settings' monitor.systemNotifications
	// and monitor.alertSound, written as they are switched.
	sysNotify, alertSound widget.Bool
	name                  widget.Editor
	oids                  []*pollOID
	addOID                widget.Clickable
	// calcs are the values computed beside them, and calc the one being
	// written.
	calcs      []*pollCalc
	addCalc    widget.Clickable
	addCalcTip kit.Tip
	calc       *calcDialog
	excluded   map[string]bool
	chips      map[string]*widget.Clickable
	allOrNone  widget.Clickable
	version    kit.Select
	interval   kit.Select
	start      widget.Clickable
	stopAll    widget.Clickable
	starting   bool
	versionTip kit.Tip
	// book is the targets, read again every few seconds: the Targets dialog
	// writes them.
	book   *app.TargetBook
	bookAt time.Time
	// ownFor is the selection ownIDs was asked for.
	ownIDs bool
	ownFor string
	cards  map[string]*sessionCard
	list   widget.List
	// doc is the document the form and the cards are kept in, once read.
	doc *monitorDoc
	// full is the chart put full screen, of the session fullID.
	full   *chartView
	fullID string
	// channels is the session whose channels are being chosen.
	channels *channelsDialog
	// The document's writes, one at a time and never an older one after a
	// newer: saveSeq is the newest asked for, saved the newest written.
	saveSeq int
	saveMu  sync.Mutex
	saved   int
}

func (p *monitorPage) ensure() {
	if p.init {
		return
	}
	p.init = true
	p.name.SingleLine = true
	p.oids = []*pollOID{newPollOID()}
	p.excluded, p.chips, p.cards = map[string]bool{}, map[string]*widget.Clickable{}, map[string]*sessionCard{}
	p.version.Selected, p.interval.Selected = 1, 1 // v2c, every 5 s
	p.list.Axis = 1
}

// card is a session's card, made when first drawn.
func (p *monitorPage) card(id string) *sessionCard {
	c := p.cards[id]
	if c == nil {
		c = &sessionCard{id: id, views: map[string]*chartView{}, opts: map[string]*chartOpts{}, hidden: map[string]bool{},
			statSel: slices.Clone(defaultStats)}
		c.live.follow, c.live.window = true, 5*time.Minute
		c.past.follow = true
		c.hist.init()
		p.cards[id] = c
	}
	return c
}

// available is the targets the form offers: the enabled ones, as
// getTargetsAsArray lists them.
func (p *monitorPage) available() []app.Target {
	if p.book == nil {
		return nil
	}
	var out []app.Target
	for _, t := range p.book.List {
		if t.Enabled && t.Address != "" {
			out = append(out, t)
		}
	}
	return out
}

// selected is what Start polls: every target offered but those left out.
func (p *monitorPage) selected() []string {
	var out []string
	for _, t := range p.available() {
		if !p.excluded[t.Address] {
			out = append(out, t.Address)
		}
	}
	return out
}

// cadence is formatCadence: a poll period as an operator reads one.
func cadence(ms int) string {
	n := float64(ms)
	if n < 1000 {
		return strconv.Itoa(int(math.Round(n))) + " ms"
	}
	fixed := func(v float64, digits int) string {
		p := math.Pow(10, float64(digits))
		return strconv.FormatFloat(math.Round(v*p)/p, 'f', -1, 64)
	}
	s := n / 1000
	if s < 60 {
		return fixed(s, map[bool]int{true: 1, false: 0}[s < 10]) + " s"
	}
	m := s / 60
	if m < 60 {
		return fixed(m, map[bool]int{true: 1, false: 0}[m < 10]) + " min"
	}
	return fixed(m/60, 1) + " h"
}

// targetsNow reads the targets again when they were read a while ago, for the
// Monitor and the Dashboard: whichever is opened first has them.
func (u *ui) targetsNow(gtx C) {
	if p := &u.monitor; p.book == nil || gtx.Now.Sub(p.bookAt) > 3*time.Second {
		p.book, p.bookAt = u.app.Targets(), gtx.Now
		p.ownFor = "\x00" // the identifiers may have changed with them
	}
}

// monitorUpdate reads what was pressed since the last frame, before
// anything is laid out.
func (u *ui) monitorUpdate(gtx C, f frame) {
	p := &u.monitor
	p.ensure()
	// The switches show the settings, and write them when switched: the
	// header says the change at once, the settings are read again after.
	for _, sw := range []struct {
		b     *widget.Bool
		shown bool
		write func(bool) error
		set   func(*deskPrefs, bool)
	}{
		{&p.sysNotify, f.head.notify.events, u.app.SetMonitorNotifications, func(n *deskPrefs, on bool) { n.events = on }},
		{&p.alertSound, f.head.notify.sound, u.app.SetAlertSound, func(n *deskPrefs, on bool) { n.sound = on }},
	} {
		if !sw.b.Update(gtx) {
			sw.b.Value = sw.shown
			continue
		}
		on, write, set := sw.b.Value, sw.write, sw.set
		u.m.changeNotify(func(n *deskPrefs) { set(n, on) })
		go func() {
			if err := write(on); err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
			}
			u.m.refreshHead()
		}()
	}
	u.targetsNow(gtx)

	// The form.
	for i := 0; i < len(p.oids); i++ {
		o := p.oids[i]
		o.pollBand.update(gtx)
		if o.remove.Clicked(gtx) && len(p.oids) > 1 {
			p.oids = slices.Delete(p.oids, i, i+1)
			i--
		}
	}
	if p.addOID.Clicked(gtx) && len(p.oids) < maxPollOIDs {
		p.oids = append(p.oids, newPollOID())
	}
	u.calcUpdate(gtx)
	for _, t := range p.available() {
		c := p.chips[t.Address]
		if c == nil {
			c = new(widget.Clickable)
			p.chips[t.Address] = c
		}
		if c.Clicked(gtx) {
			p.excluded[t.Address] = !p.excluded[t.Address]
		}
	}
	if p.allOrNone.Clicked(gtx) {
		if len(p.selected()) < len(p.available()) {
			p.excluded = map[string]bool{}
		} else {
			for _, t := range p.available() {
				p.excluded[t.Address] = true
			}
		}
	}
	// Asked again only when the selection changes: it reads the settings.
	if key := strings.Join(p.selected(), "\n"); key != p.ownFor {
		p.ownFor, p.ownIDs = key, len(key) > 0 && u.app.UsesOwnIdentifiers(p.selected())
	}
	if p.start.Clicked(gtx) && !p.starting {
		u.startPolling()
	}
	if p.stopAll.Clicked(gtx) {
		var ids []string
		for _, s := range f.monitor {
			if f.running[s.ID] {
				ids = append(ids, s.ID)
			}
		}
		go func() {
			for _, id := range ids {
				_ = u.app.MonitorStop(id)
			}
			u.m.tell(message{key: "monitor.allStopped"}, kit.StateGood)
		}()
	}

	// The cards.
	for _, s := range f.monitor {
		c := p.card(s.ID)
		id := s.ID
		if !c.restored && p.doc != nil {
			c.restore(&p.doc.view, id)
			c.restored = true
			if c.statsOpen {
				u.loadStats(id, c)
			}
		}
		if c.collapse.Clicked(gtx) {
			c.collapsed = !c.collapsed
		}
		c.layout.Update(gtx)
		if c.channels.Clicked(gtx) {
			p.channels = newChannelsDialog(id, c)
		}
		if c.latencyBtn.Clicked(gtx) {
			c.showLatency = !c.showLatency
		}
		u.rangeUpdate(gtx, id, c)
		if c.copyOID.Clicked(gtx) {
			copied := s.OIDs()
			for _, v := range s.Calcs {
				copied = append(copied, v.Formula)
			}
			u.copyAs(gtx, strings.Join(copied, ","), u.tr.T("common.oid"))
		}
		if c.ask.Clicked(gtx) {
			u.askAboutSession(s, f.all[s.ID])
		}
		c.view.Update(gtx)
		c.mode.Update(gtx)
		if !c.autoMode {
			if typ := firstType(s.Series(), f.all[s.ID]); typ != "" {
				c.autoMode = true
				if isCounter(typ) && c.mode.Selected == modeRaw {
					c.mode.Selected = modeRate
				}
			}
		}
		if c.stop.Clicked(gtx) && !c.busy {
			c.busy = true
			go func() {
				if err := u.app.MonitorStop(id); err != nil {
					u.m.tell(message{text: err.Error()}, kit.StateBad)
				}
				u.m.post(func() { c.busy = false })
			}()
		}
		if c.resume.Clicked(gtx) && !c.busy {
			c.busy = true
			go func() {
				if err := u.app.MonitorStart(id); err != nil {
					u.m.tell(message{text: err.Error()}, kit.StateBad)
				}
				u.m.post(func() { c.busy = false })
			}()
		}
		if c.remove.Clicked(gtx) && !c.busy {
			c.busy = true
			go func() {
				_ = u.app.MonitorStop(id)
				if err := u.app.MonitorDeleteSession(id); err != nil {
					u.m.tell(message{text: err.Error()}, kit.StateBad)
				}
				if err := u.m.reload(); err != nil {
					u.m.tell(message{text: err.Error()}, kit.StateBad)
				}
				u.m.post(func() {
					delete(p.cards, id)
					if p.doc != nil {
						p.doc.view.drop(id)
					}
				})
			}()
		}
		if c.statsBtn.Clicked(gtx) {
			c.statsOpen = !c.statsOpen
			if c.statsOpen {
				u.loadStats(id, c)
			}
		}
		if c.accept.Clicked(gtx) {
			go u.app.MonitorAcceptSlow(id)
		}
	}
	// A session that is gone takes its card with it.
	for id := range p.cards {
		if !slices.ContainsFunc(f.monitor, func(s storage.Session) bool { return s.ID == id }) {
			delete(p.cards, id)
		}
	}
}

// loadStats asks for a session's statistics.
func (u *ui) loadStats(id string, c *sessionCard) {
	go func() {
		st, err := u.app.MonitorGetStats(id)
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			u.m.post(func() { c.statsOpen = false })
			return
		}
		u.m.post(func() { c.stats = &st })
	}()
}

// firstType is the SNMP type of the first reading that says one.
//
// It is the first reading to carry a type, as `s.results.find` finds it: the
// earliest, and in a round the OID the session names first. A map is not an
// order — taken from one, a session polling a counter beside sysUpTime was put
// on its rate or left raw as the map happened to iterate.
func firstType(oids []string, byOID map[string][]point) string {
	typ, at := "", time.Time{}
	for _, oid := range oids {
		for _, p := range byOID[oid] {
			if p.typ != "" {
				if typ == "" || p.at.Before(at) {
					typ, at = p.typ, p.at
				}
				break
			}
		}
	}
	return typ
}

// startPolling is handleStartPolling: the form checked as the webview checks
// it, then a session per set of identifiers, said in one message.
func (u *ui) startPolling() {
	p := &u.monitor
	tr := u.tr
	var oids []string
	bands := map[string]*storage.Thresholds{}
	for _, o := range p.oids {
		oid := strings.TrimSpace(o.ed.Text())
		if oid == "" {
			continue
		}
		oids = append(oids, oid)
		if th := o.threshold(); th != nil {
			bands[oid] = th
		}
	}
	names := slices.Clone(oids)
	var calcs []calc.Value
	for _, c := range p.calcs {
		v := u.calcValue(c.draft)
		calcs, names = append(calcs, v), append(names, v.Name)
		if th := c.threshold(); th != nil {
			bands[v.Key] = th
		}
	}
	switch {
	case len(names) == 0:
		u.m.tell(message{key: "monitor.enterOid"}, kit.StateBad)
		return
	case len(p.available()) == 0:
		u.m.tell(message{key: "monitor.configureTarget"}, kit.StateBad)
		return
	case len(p.selected()) == 0:
		u.m.tell(message{key: "monitor.noTargetSelected"}, kit.StateBad)
		return
	}
	version := pollVersions[min(p.version.Selected, len(pollVersions)-1)]
	interval := pollIntervals[min(p.interval.Selected, len(pollIntervals)-1)]
	form := app.PollForm{
		Name: p.name.Text(), OIDs: oids, Calcs: calcs, Targets: p.selected(), IntervalMs: interval, Version: version,
		Thresholds: bands, DefaultLabel: tr.T("profiles.defaultShort"), OwnLabel: tr.T("profiles.customShort"),
	}
	with := ""
	if len(bands) > 0 {
		with = tr.T("monitor.withThresholds")
	}
	p.starting = true
	go func() {
		defer u.m.post(func() { p.starting = false })
		started, err := u.app.StartPolling(form)
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		for _, why := range started.NotStarted {
			u.m.tell(message{text: why}, kit.StateBad)
		}
		u.m.tell(message{key: "monitor.pollingStarted", args: []any{"oid", strings.Join(names, ", "), "version", version,
			"interval", interval / 1000, "thresholds", with}}, kit.StateGood)
		if len(started.IDs) > 1 {
			u.m.tell(message{key: "profiles.pollingSplit", args: []any{"count", len(started.IDs)}}, kit.StateValue)
		}
	}()
}

// tableRows are a session's newest hundred readings, newest first, every
// OID's, as the Table view lists session.results reversed; and the OID of
// each.
func (c *sessionCard) tableRows(byOID map[string][]point) ([]point, []string) {
	var n, newest int64
	for _, ps := range byOID {
		n += int64(len(ps))
		if len(ps) > 0 {
			newest = max(newest, ps[len(ps)-1].at.UnixNano())
		}
	}
	if c.rowsOf == [2]int64{n, newest} && c.rows != nil {
		return c.rows, c.rowsOID
	}
	type row struct {
		p   point
		oid string
	}
	var all []row
	for oid, ps := range byOID {
		for _, pt := range ps[max(0, len(ps)-100):] {
			all = append(all, row{pt, oid})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].p.at.Equal(all[j].p.at) {
			return all[i].p.at.After(all[j].p.at)
		}
		return all[i].oid < all[j].oid
	})
	all = all[:min(len(all), 100)]
	c.rows, c.rowsOID = make([]point, len(all)), make([]string, len(all))
	for i, r := range all {
		c.rows[i], c.rowsOID[i] = r.p, r.oid
	}
	c.rowsOf = [2]int64{n, newest}
	c.version++
	return c.rows, c.rowsOID
}

// pointCount is how many readings the window holds for a session.
func pointCount(byOID map[string][]point) int {
	n := 0
	for _, ps := range byOID {
		n += len(ps)
	}
	return n
}

// overrunOf is what the poll clock last said of a session that cannot keep
// its cadence: nothing when it keeps it.
func overrunOf(f frame, id string) (monitor.Overrun, bool) {
	o, ok := f.overrun[id]
	return o, ok
}
