package native

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// monitorSource is what the Monitoring page and those that have something watched ask of
// the application.
type monitorSource interface {
	StartPolling(app.PollForm) (app.Polling, error)
	DescribeObject(name string) (mib.ObjectInfo, error)
	MonitorStart(sessionID string) error
	MonitorStop(sessionID string) error
	MonitorDeleteSession(sessionID string) error
	MonitorAcceptSlow(sessionID string)
	// SetLimits gives readings of a session limits of their own, or, for nil, their
	// model's again; Forget has a session made by hand read some no more.
	SetLimits(sessionID string, limits map[string]*storage.Thresholds) (storage.Session, error)
	Forget(sessionID string, readings []string) (storage.Session, error)
	SetMonitorNotifications(on bool) error
	SetAlertSound(on bool) error
}

// What is watched, sorted by device and, in each, by what it is about: a port with all
// that is read of it, a disk, the processor. The sessions are how it is polled and are
// said nowhere on the page. Nobody files anything: pkg/watch says where a value goes by
// the objects it is made of.

// watchedValue is one value of a device.
type watchedValue struct {
	session *storage.Session
	curveOf
	place watch.Place
	// own is what it is called beside what it is of: "Inbound use", of a port.
	own  string
	unit string
	// states has the labels and the colours of what is a state, nil for a figure.
	states *preset.Widget
	limits watch.Limits
	band   *storage.Thresholds
	// hand says that it was asked for by hand, by nobody's model.
	hand    bool
	running bool
	// held says that its session waits, its version not being allowed.
	held bool

	last   *point
	raised time.Time
	cond   watch.Condition
}

// polled says that it is being read.
func (v *watchedValue) polled() bool { return v.running && !v.held }

// heldAs is the version some sessions wait for, "" when one of them is read, or when none
// runs.
func heldAs(sessions []*storage.Session, running map[string]bool, refused snmp.Versions) string {
	version := ""
	for _, s := range sessions {
		switch {
		case !running[s.ID]:
		case !refused.Has(s.SnmpVersion):
			return ""
		default:
			version = s.SnmpVersion
		}
	}
	return version
}

// rate says whether what is shown of it is how fast it goes up.
func (v *watchedValue) rate() bool { return v.last != nil && isCounter(v.last.typ) }

// figure is what is drawn of its last reading, nil for none.
func (v *watchedValue) figure() *float64 {
	if v.last == nil {
		return nil
	}
	return figureOf(*v.last, v.rate())
}

// close is how near its limit it is.
func (v *watchedValue) close() (float64, bool) {
	if v.last == nil || v.last.err != "" || v.states != nil {
		return 0, false
	}
	return watch.Closeness(v.last.value, v.limits, v.place.Quantity)
}

// watchedPart is a part of a device: a port, a disk, its processor.
type watchedPart struct {
	key    string
	family watch.Family
	row    string
	name   string
	values []*watchedValue
	// head is the value it is told by, and cond the worst of them all.
	head *watchedValue
	cond watch.Condition
}

// down says that it is a port that is not up, by its state when it is read.
func (p *watchedPart) down() bool {
	return slices.ContainsFunc(p.values, func(v *watchedValue) bool {
		return v.place.Family == watch.Port && v.place.Quantity == watch.State && v.last != nil && v.last.value != nil && *v.last.value != 1
	})
}

// watchedDevice is a device and all that is watched of it.
type watchedDevice struct {
	address  string
	sessions []*storage.Session
	parts    []*watchedPart
	// count is how many values it has, and hand how many of them were asked for by hand.
	count, hand int
	running     bool
	every       time.Duration
	// held is the version that is not allowed when all that runs waits for it.
	held string

	cond watch.Condition
	// worst is the part its line is about, nil for a device that has nothing to say but
	// that it answers.
	worst *watchedPart
	// at is when it was last read, since when it has not answered, and took how long its
	// last answer did.
	at, since time.Time
	took      time.Duration
	why       string
}

// watchBook is all of them.
type watchBook struct {
	devices []*watchedDevice
	of      map[string]*watchedDevice
	in      map[string][]*watchedDevice // by session
	count   int
	conds   [watch.Silent + 1]int
	// version goes up whenever something of it is no longer as it was.
	version int

	// What it was made of.
	made     bool
	sessions int
	refused  snmp.Versions
	names    string
	latest   map[string]*round
	stand    *standing
	// places are where the readings are filed, by what is asked for: worked out once for
	// all the devices one model was given to.
	places map[string]watch.Place
}

// naming is what the book asks of the window for the names: an object's by the loaded
// MIBs, and a sentence in its language.
type naming struct {
	of  func(oid string) (object, instance string)
	say func(key string, args ...any) string
	// word is a word of a model in the window's language.
	word func(string) string
}

// follow brings the book up to date with what the supervision has said, and says whether
// anything changed.
func (b *watchBook) follow(f frame, names string, n naming) bool {
	changed := false
	if !b.made || b.sessions != f.watch.rev || b.names != names || b.refused != f.head.refused {
		b.refused = f.head.refused
		b.file(f.monitor, f.running, n)
		b.made, b.sessions, b.names, b.latest, b.stand = true, f.watch.rev, names, nil, nil
		changed = true
	}
	dirty := map[*watchedDevice]bool{}
	if changed || b.stand != f.watch.stand {
		for _, d := range b.devices {
			dirty[d] = true
		}
	} else {
		for id, r := range f.watch.latest {
			if b.latest[id] != r {
				for _, d := range b.in[id] {
					dirty[d] = true
				}
			}
		}
	}
	b.latest, b.stand = f.watch.latest, f.watch.stand
	if len(dirty) == 0 {
		return changed
	}
	for d := range dirty {
		d.judge(b.latest, b.stand)
	}
	b.conds = [watch.Silent + 1]int{}
	for _, d := range b.devices {
		b.conds[d.cond]++
	}
	b.version++
	return true
}

// calledAs is what a session's own words say of a reading.
type calledAs struct {
	row  string
	sure bool
	own  string
	unit string
	w    *preset.Widget // that says its states
	set  *preset.Threshold
}

// file sorts what the sessions read by device and by part.
func (b *watchBook) file(sessions []storage.Session, running map[string]bool, n naming) {
	b.devices, b.of, b.in, b.count = nil, map[string]*watchedDevice{}, map[string][]*watchedDevice{}, 0
	if b.places == nil {
		b.places = map[string]watch.Place{}
	}
	type partKey struct {
		d   *watchedDevice
		key string
	}
	parts := map[partKey]*watchedPart{}
	seen := map[*watchedDevice]map[string]*watchedValue{}
	for i := range sessions {
		s := &sessions[i]
		words := wordsOf(s, n)
		for _, target := range s.Targets {
			d := b.of[target]
			if d == nil {
				d = &watchedDevice{address: target}
				b.of[target], b.devices = d, append(b.devices, d)
				seen[d] = map[string]*watchedValue{}
			}
			d.sessions = append(d.sessions, s)
			d.running = d.running || running[s.ID]
			if every := time.Duration(s.IntervalMs) * time.Millisecond; running[s.ID] && (d.every == 0 || every < d.every) {
				d.every = every
			}
			b.in[s.ID] = append(b.in[s.ID], d)
			for _, reading := range s.Series() {
				c := words[reading]
				v := &watchedValue{session: s, curveOf: curveOf{reading, target}, own: n.word(c.own), unit: c.unit, states: c.w,
					hand: s.ByHand(), running: running[s.ID], held: b.refused.Has(s.SnmpVersion), band: s.Thresholds[reading]}
				v.limits = limitsOf(v.band, c.set)
				if was := seen[d][reading]; was != nil {
					// Two sessions of one device may read the same thing: it is one value, of
					// the one that polls, and of the one that holds it to something.
					better := v.polled() && !was.polled() || v.polled() == was.polled() && was.band == nil && v.band != nil
					if !better {
						continue
					}
					place := was.place
					*was = *v
					was.place = place
					continue
				}
				seen[d][reading] = v
				v.place = b.placeOf(s, reading, c.unit).Called(c.row)
				p := partKey{d, partOf(v)}
				at := parts[p]
				if at == nil {
					at = &watchedPart{key: p.key, family: v.place.Family, row: v.place.Row}
					if at.family == watch.Processor {
						at.row = ""
					}
					parts[p], d.parts = at, append(d.parts, at)
				}
				at.values = append(at.values, v)
				if c.row != "" && c.sure && at.name == "" {
					if at.name = n.word(c.row); at.family == watch.Disk {
						at.name = devicesheet.StoreName(at.name)
					}
				}
				d.count++
				b.count++
				if v.hand {
					d.hand++
				}
			}
		}
	}
	for _, d := range b.devices {
		d.held = heldAs(d.sessions, running, b.refused)
		for _, p := range d.parts {
			p.settle(n)
		}
		slices.SortStableFunc(d.parts, func(x, y *watchedPart) int {
			return cmp.Or(cmp.Compare(familyAt(x.family), familyAt(y.family)), kit.NaturalCompare(x.name, y.name))
		})
	}
}

func familyAt(f watch.Family) int { return slices.Index(watch.Families, f) }

// placeOf is where a reading is filed.
func (b *watchBook) placeOf(s *storage.Session, reading, unit string) watch.Place {
	key := reading + " " + unit
	if p, ok := b.places[key]; ok {
		return p
	}
	oids := []string{reading}
	if v, ok := s.Calc(reading); ok {
		oids = nil
		if f, err := calc.Parse(v.Formula); err == nil {
			oids = f.OIDs()
		}
	}
	p := watch.Of(oids, unit)
	b.places[key] = p
	return p
}

// partOf is the part of its device a value is of.
func partOf(v *watchedValue) string {
	switch p := v.place; {
	case p.Family == watch.Processor, p.Family == watch.Memory && p.Row == "":
		return string(p.Family)
	case p.Row == "":
		return string(p.Family) + " " + v.reading // by itself
	default:
		return string(p.Family) + " " + p.Row
	}
}

// limitsOf are a band's bounds, and the first level of the widget that shows it.
func limitsOf(band *storage.Thresholds, set *preset.Threshold) watch.Limits {
	var l watch.Limits
	if band != nil {
		l.Min, l.Max, l.Is = band.Min, band.Max, band.Is
	}
	if set != nil && (band == nil || !band.Own) {
		l.WarnMin, l.WarnMax = set.WarnMin, set.WarnMax
	}
	return l
}

// wordsOf are what a session's widgets, or the names of what it computes, say of each of
// its readings.
func wordsOf(s *storage.Session, n naming) map[string]calledAs {
	out := map[string]calledAs{}
	if s.Preset != nil {
		for i := range s.Preset.Widgets {
			w := &s.Preset.Widgets[i]
			for _, r := range preset.ReadBy(*w) {
				c := widgetSays(s, w, r, n)
				if was, ok := out[r]; ok {
					// A widget that names its states says more than one that draws it.
					if was.w == nil {
						was.w = c.w
					}
					if was.set == nil {
						was.set = c.set
					}
					if !was.sure {
						was.row, was.sure = c.row, c.sure
					}
					c = was
				}
				out[r] = c
			}
		}
	}
	for _, r := range s.OIDs() {
		if _, ok := out[r]; !ok {
			out[r] = calledAs{own: objectName(r, n)}
		}
	}
	for _, v := range s.Calcs {
		if _, ok := out[v.Key]; ok {
			continue
		}
		c := calledAs{own: v.Name, unit: v.Unit}
		if port := portCalled(v.Name, n); port != "" {
			c.row, c.sure = port, true
		}
		out[v.Key] = c
	}
	return out
}

// widgetSays is what a widget says of one of its readings.
func widgetSays(s *storage.Session, w *preset.Widget, reading string, n naming) calledAs {
	c := calledAs{own: w.Title, unit: w.Unit, set: w.Threshold}
	if len(w.Labels)+len(w.States) > 0 {
		c.w = w
	}
	if w.Kind == preset.KindTable {
		for _, row := range w.Rows {
			for i := range w.Columns {
				col := &w.Columns[i]
				if col.Reading(row.Suffix) != reading {
					continue
				}
				c.own, c.unit, c.set = col.Name, col.Unit, col.Threshold
				if c.row = row.Label; c.row != "" {
					c.sure = !onlyNumber(c.row)
				}
				if c.w = nil; len(col.Labels)+len(col.States) > 0 {
					c.w = &preset.Widget{Kind: preset.KindStatus, Labels: col.Labels, States: col.States}
				}
				return c
			}
		}
		return c
	}
	label := w.OIDLabels[reading]
	v, computed := s.Calc(reading)
	if !computed {
		if label != "" && !onlyNumber(label) {
			c.row, c.sure = label, true
		} else if len(w.OIDs) > 1 {
			if c.own = objectName(reading, n); c.own == reading {
				c.own = w.Title + " " + strconv.Itoa(slices.Index(w.OIDs, reading)+1)
			}
		}
		return c
	}
	c.unit = cmp.Or(w.Unit, v.Unit)
	if label != "" && label != v.Name {
		c.row, c.sure = label, true
		return c
	}
	if w.From != nil {
		for _, t := range w.From.Calcs {
			if row, ok := strings.CutSuffix(v.Name, " "+t.Name); ok && t.Name != "" {
				c.row, c.sure, c.own = row, true, t.Name
				return c
			}
		}
	}
	c.own = cmp.Or(label, v.Name, w.Title)
	return c
}

func onlyNumber(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// objectName is an OID as the loaded MIBs name it, or as it is.
func objectName(oid string, n naming) string {
	object, instance := n.of(oid)
	switch {
	case object == "":
		return oid
	case instance == "" || instance == "0":
		return object
	}
	return object + "." + instance
}

// portSeries are the names "Keep watching" gives to what it computes of a port, in the
// Traffic view.
var portSeries = []string{"native.traffic.seriesIn", "native.traffic.seriesOut", "native.traffic.seriesErrors",
	"native.traffic.seriesDroppedIn", "native.traffic.seriesDroppedOut"}

// portNamed is the port in such a name, "" when it is none.
func portCalled(name string, n naming) string {
	port := ""
	for _, key := range portSeries {
		before, after, ok := strings.Cut(n.say(key, "port", "\x00"), "\x00")
		if !ok || len(name) <= len(before)+len(after) || !strings.HasPrefix(name, before) || !strings.HasSuffix(name, after) {
			continue
		}
		// The shortest that is left: "Gi1 dropped in" ends as "Gi1 in" does.
		if left := name[len(before) : len(name)-len(after)]; port == "" || len(left) < len(port) {
			port = left
		}
	}
	return port
}

// familyWords are the parts of a device, one and several, and quantityWords what is read
// of one, written out for keys_test.
var (
	familyWords = map[watch.Family]string{
		watch.Processor: "native.watch.one.processor", watch.Memory: "native.watch.one.memory", watch.Disk: "native.watch.one.disk",
		watch.Port: "native.watch.one.port", watch.Sensor: "native.watch.one.sensor", watch.Power: "native.watch.one.power",
		watch.Wireless: "native.watch.one.wireless", watch.Routing: "native.watch.one.routing", watch.Printer: "native.watch.one.printer",
		watch.System: "native.watch.one.system", watch.Other: "native.watch.one.other",
	}
	quantityWords = map[watch.Quantity]string{
		watch.State: "native.watch.of.state", watch.InUse: "native.watch.of.inUse", watch.OutUse: "native.watch.of.outUse",
		watch.InBits: "native.watch.of.inBits", watch.OutBits: "native.watch.of.outBits",
		watch.InErrors: "native.watch.of.inErrors", watch.OutErrors: "native.watch.of.outErrors",
		watch.InDropped: "native.watch.of.inDropped", watch.OutDropped: "native.watch.of.outDropped",
		watch.Used: "native.watch.of.used", watch.Left: "native.watch.of.left", watch.Load: "native.watch.of.load",
		watch.Uptime: "native.watch.of.uptime", watch.Temperature: "native.watch.of.temperature",
		watch.Charge: "native.watch.of.charge", watch.Runtime: "native.watch.of.runtime",
	}
)

// settle names a part and puts its values in order, once they are all there.
func (p *watchedPart) settle(n naming) {
	slices.SortStableFunc(p.values, func(a, b *watchedValue) int { return cmp.Compare(quantityAt(a), quantityAt(b)) })
	one := n.say(familyWords[p.family])
	switch {
	case p.family == watch.Processor:
		p.name = one
	case p.name != "":
	case p.row == "" && p.family == watch.Memory:
		p.name = one
	case p.row == "":
		v := p.values[0]
		p.name = v.own
		if key := quantityWords[v.place.Quantity]; key != "" && tells(v.place.Quantity) {
			p.name = n.say(key)
		}
	default:
		var names []string
		for _, v := range p.values {
			names = append(names, v.own)
		}
		if common := sharedStart(names); common != "" {
			p.name = common
		} else if p.family == watch.Other || p.family == watch.Routing || p.family == watch.Wireless {
			p.name = names[0]
		} else {
			p.name = one + " " + strings.TrimLeft(p.row, "abcdefghijklmnopqrstuvwxyz")
		}
	}
	if p.family == watch.Port {
		p.name = shortPort(p.name)
	}
}

// tells says that a quantity alone names a part of a device that has one of it.
func tells(q watch.Quantity) bool {
	return slices.Contains([]watch.Quantity{watch.Uptime, watch.Temperature, watch.Charge, watch.Runtime}, q)
}

// quantityOrder is how the values of a part are listed.
var quantityOrder = []watch.Quantity{watch.InUse, watch.OutUse, watch.Used, watch.Load, watch.InBits, watch.OutBits, watch.Left,
	watch.InErrors, watch.OutErrors, watch.InDropped, watch.OutDropped, watch.Temperature, watch.Charge, watch.Runtime, watch.Uptime, "", watch.State}

func quantityAt(v *watchedValue) int { return slices.Index(quantityOrder, v.place.Quantity) }

// sharedStart is the words several names begin with, "" when there are none or one name.
func sharedStart(names []string) string {
	if len(names) < 2 {
		return ""
	}
	words := strings.Fields(names[0])
	for _, name := range names[1:] {
		these := strings.Fields(name)
		i := 0
		for i < len(words) && i < len(these) && words[i] == these[i] {
			i++
		}
		words = words[:i]
	}
	return strings.Join(words, " ")
}

// judge says how a device is, by what it read last and what the supervision has raised.
func (d *watchedDevice) judge(latest map[string]*round, stand *standing) {
	d.cond, d.worst, d.at, d.since, d.took, d.why = watch.Unread, nil, time.Time{}, time.Time{}, 0, ""
	read, failed := 0, 0
	for _, s := range d.sessions {
		if stand == nil {
			break
		}
		if since, ok := stand.silent[curveIn{s.ID, curveOf{target: d.address}}]; ok {
			d.cond = watch.Silent
			if d.since.IsZero() || since.Before(d.since) {
				d.since = since
			}
		}
	}
	for _, p := range d.parts {
		p.head, p.cond = nil, watch.Unread
		for _, v := range p.values {
			v.last, v.raised = nil, time.Time{}
			if r := latest[v.session.ID]; r != nil {
				if pt, ok := r.of[v.curveOf]; ok {
					v.last = &pt
				}
			}
			if stand != nil {
				v.raised = stand.raised[curveIn{v.session.ID, v.curveOf}]
			}
			if v.last != nil {
				read++
				if v.last.failed() {
					failed++
					if d.why == "" {
						d.why = v.last.why()
					}
				} else {
					d.took = time.Duration(v.last.latency) * time.Millisecond
				}
				if v.last.at.After(d.at) && !v.last.failed() {
					d.at = v.last.at
				}
			}
			switch {
			case !v.polled():
				v.cond = watch.Paused
			case v.last == nil || v.last.err != "":
				v.cond = watch.Unread
				if !v.raised.IsZero() {
					v.cond = watch.Alert
				}
			default:
				v.cond = watch.Judge(v.last.value, v.limits, !v.raised.IsZero())
			}
			if p.head == nil || v.before(p.head) {
				p.head = v
			}
			p.cond = max(p.cond, v.cond)
		}
		if d.worst == nil || p.before(d.worst) {
			d.worst = p
		}
	}
	switch {
	case d.held != "":
		d.cond = watch.Paused // and not silent: nobody asks it
	case d.cond == watch.Silent && d.running:
	case !d.running:
		d.cond = watch.Paused
	case read > 0 && failed == read:
		d.cond = watch.Attention // its last round, and not yet for as long as it takes
	default:
		d.cond = watch.Unread
		for _, p := range d.parts {
			if p.cond != watch.Paused {
				d.cond = max(d.cond, p.cond)
			}
		}
	}
	if d.worst != nil && d.worst.cond < watch.Attention {
		if _, ok := d.worst.head.close(); !ok {
			d.worst = nil // nothing of it is nearer to a limit than anything else
		}
	}
}

// before says that a value tells more of its part than another: the worst, then the one
// nearest its limit, then a figure before a state.
func (v *watchedValue) before(o *watchedValue) bool {
	if v.cond != o.cond {
		return v.cond > o.cond
	}
	a, oka := v.close()
	b, okb := o.close()
	switch {
	case oka != okb:
		return oka
	case oka && math.Abs(a-b) > 1e-9:
		return a > b
	}
	return false // as they are listed
}

func (p *watchedPart) before(o *watchedPart) bool {
	return p.head != nil && (o.head == nil || p.head.before(o.head))
}

// families are what is watched of a device, and how many parts of each.
func (d *watchedDevice) families() (list []watch.Family, count map[watch.Family]int) {
	count = map[watch.Family]int{}
	for _, p := range d.parts {
		if count[p.family] == 0 {
			list = append(list, p.family)
		}
		count[p.family]++
	}
	return list, count
}
