package native

import (
	"bytes"
	"encoding/json"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/calc"
)

// monitorViewKey is monitorViewStore's document: the Monitor form and how
// each session is shown, which the two windows keep as one.
const monitorViewKey = "snmpMonitorView"

// monitorForm is the document's form, as MonitorPanel patches it.
type monitorForm struct {
	PollName        string      `json:"pollName"`
	PollOids        []string    `json:"pollOids"`
	PollThresholds  []*formBand `json:"pollThresholds"`
	PollInterval    int         `json:"pollInterval"`
	PollVersion     string      `json:"pollVersion"`
	ExcludedTargets []string    `json:"excludedTargets"`
	// PollCalcs are this window's own: the webview keeps them as they are, and
	// starts its form without them.
	PollCalcs []formCalc `json:"pollCalcs,omitempty"`
}

// formCalc is a computed value of the form, with its band.
type formCalc struct {
	calcDraft
	Band formBand `json:"band"`
}

// formBand is a row's band as the webview's inputs hold it: a bound is a
// number, or an empty string or null while nothing is typed.
type formBand struct {
	Min        any  `json:"min"`
	Max        any  `json:"max"`
	ForSeconds any  `json:"forSeconds"`
	Enabled    bool `json:"enabled"`
}

// chartOpts are a chart's options as MonitorChart announces them.
type chartOpts struct {
	WindowMs   int    `json:"windowMs"`
	YScaleType string `json:"yScaleType"`
	ZeroBased  bool   `json:"zeroBased"`
	Height     int    `json:"height"`
}

// monitorView is the document's view: each map by session ID, chartOpts by
// a chart's key.
type monitorView struct {
	ViewModes        map[string]string     `json:"viewModes"`
	DisplayModes     map[string]string     `json:"displayModes"`
	LayoutModes      map[string]string     `json:"layoutModes"`
	HiddenSeries     map[string][]string   `json:"hiddenSeries"`
	ShowLatency      map[string]bool       `json:"showLatency"`
	ShowStats        map[string]bool       `json:"showStats"`
	ShowHistoryTable map[string]bool       `json:"showHistoryTable"`
	HistoryFrom      map[string]string     `json:"historyFrom"`
	HistoryTo        map[string]string     `json:"historyTo"`
	AutoModeApplied  map[string]bool       `json:"autoModeApplied"`
	ChartOpts        map[string]*chartOpts `json:"chartOpts"`
	StatsSel         map[string][]string   `json:"statsSel"`
	StatsScope       map[string]string     `json:"statsScope"`
	Collapsed        map[string]bool       `json:"collapsed"`
}

// monitorDoc is the document as read: what this window reads of it, and the
// rest kept as it was written.
type monitorDoc struct {
	raw  map[string]json.RawMessage
	form monitorForm
	view monitorView
	// written is the last text saved, and savedAt when it was looked at.
	written string
	savedAt time.Time
}

// readMonitorDoc reads the document as monitorViewStore's load does: a part
// that does not parse is empty.
func readMonitorDoc(text string) *monitorDoc {
	d := &monitorDoc{raw: map[string]json.RawMessage{}}
	if text != "" {
		if err := json.Unmarshal([]byte(text), &d.raw); err != nil {
			log.Printf("native: reading the Monitor view: %v", err)
			d.raw = map[string]json.RawMessage{}
		}
	}
	if f := d.raw["form"]; len(f) > 0 {
		_ = json.Unmarshal(f, &d.form)
	}
	if v := d.raw["view"]; len(v) > 0 {
		_ = json.Unmarshal(v, &d.view)
	}
	d.view.ensure()
	d.written = text
	return d
}

func (v *monitorView) ensure() {
	for _, m := range []*map[string]string{&v.ViewModes, &v.DisplayModes, &v.LayoutModes, &v.HistoryFrom, &v.HistoryTo, &v.StatsScope} {
		if *m == nil {
			*m = map[string]string{}
		}
	}
	for _, m := range []*map[string]bool{&v.ShowLatency, &v.ShowStats, &v.ShowHistoryTable, &v.AutoModeApplied, &v.Collapsed} {
		if *m == nil {
			*m = map[string]bool{}
		}
	}
	for _, m := range []*map[string][]string{&v.HiddenSeries, &v.StatsSel} {
		if *m == nil {
			*m = map[string][]string{}
		}
	}
	if v.ChartOpts == nil {
		v.ChartOpts = map[string]*chartOpts{}
	}
}

// drop forgets a session, as dropSession does: every map by session ID, and
// its charts' options.
func (v *monitorView) drop(id string) {
	for _, m := range []map[string]string{v.ViewModes, v.DisplayModes, v.LayoutModes, v.HistoryFrom, v.HistoryTo, v.StatsScope} {
		delete(m, id)
	}
	for _, m := range []map[string]bool{v.ShowLatency, v.ShowStats, v.ShowHistoryTable, v.AutoModeApplied, v.Collapsed} {
		delete(m, id)
	}
	delete(v.HiddenSeries, id)
	delete(v.StatsSel, id)
	for k := range v.ChartOpts {
		if k == id || k == "hist-"+id || strings.HasPrefix(k, id+"|") {
			delete(v.ChartOpts, k)
		}
	}
}

// text is the document to write: the form and the view this window holds,
// beside whatever else it held.
func (d *monitorDoc) text() string {
	out := map[string]json.RawMessage{}
	for k, v := range d.raw {
		out[k] = v
	}
	out["form"] = marshalRaw(d.form)
	out["view"] = marshalRaw(d.view)
	b, _ := json.Marshal(out)
	return string(b)
}

func marshalRaw(v any) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return json.RawMessage(bytes.TrimSpace(buf.Bytes()))
}

// bandText is a bound as its field shows it.
func bandText(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return x
	}
	return ""
}

// bandValue is a field as Svelte's number binding keeps it: a number, or the
// empty string while it holds none.
func bandValue(s string) any {
	if f := bandNumber(s); f != nil {
		return *f
	}
	return ""
}

// form is a row's band in the document's words, and restore reads it back.
func (o *pollBand) form() formBand {
	fs := 0.0
	if v := bandNumber(o.forSeconds.Text()); v != nil {
		fs = *v
	}
	return formBand{Min: bandValue(o.min.Text()), Max: bandValue(o.max.Text()), ForSeconds: fs, Enabled: true}
}

func (o *pollBand) restore(b formBand) {
	o.min.SetText(bandText(b.Min))
	o.max.SetText(bandText(b.Max))
	if fs := bandText(b.ForSeconds); fs != "" {
		o.forSeconds.SetText(fs)
	}
}

// formOf is the form as the page shows it, in the document's words.
func (p *monitorPage) formOf() monitorForm {
	f := monitorForm{
		PollName:        p.name.Text(),
		PollInterval:    pollIntervals[min(p.interval.Selected, len(pollIntervals)-1)],
		PollVersion:     pollVersions[min(p.version.Selected, len(pollVersions)-1)],
		PollOids:        []string{},
		PollThresholds:  []*formBand{},
		ExcludedTargets: []string{},
	}
	for _, o := range p.oids {
		f.PollOids = append(f.PollOids, o.ed.Text())
		b := o.pollBand.form()
		f.PollThresholds = append(f.PollThresholds, &b)
	}
	for _, c := range p.calcs {
		f.PollCalcs = append(f.PollCalcs, formCalc{c.draft, c.pollBand.form()})
	}
	for a, out := range p.excluded {
		if out {
			f.ExcludedTargets = append(f.ExcludedTargets, a)
		}
	}
	slices.Sort(f.ExcludedTargets)
	return f
}

// restoreForm fills the form from the document, as MonitorPanel's lets are
// read from savedForm.
func (p *monitorPage) restoreForm(f monitorForm) {
	p.ensure()
	p.name.SetText(f.PollName)
	p.oids = nil
	for i, oid := range f.PollOids {
		if len(p.oids) == maxPollOIDs {
			break
		}
		o := newPollOID()
		o.ed.SetText(oid)
		if i < len(f.PollThresholds) && f.PollThresholds[i] != nil {
			o.pollBand.restore(*f.PollThresholds[i])
		}
		p.oids = append(p.oids, o)
	}
	if len(p.oids) == 0 {
		p.oids = []*pollOID{newPollOID()}
	}
	p.calcs = nil
	for _, c := range f.PollCalcs {
		// One this version cannot read is left out: it could not be polled.
		if _, err := calc.Parse(c.Formula); err != nil || len(p.calcs) == maxPollOIDs {
			continue
		}
		v := newPollCalc(c.calcDraft)
		v.pollBand.restore(c.Band)
		p.calcs = append(p.calcs, v)
	}
	if i := slices.Index(pollIntervals, f.PollInterval); i >= 0 {
		p.interval.Selected = i
	}
	if i := slices.Index(pollVersions, f.PollVersion); i >= 0 {
		p.version.Selected = i
	}
	p.excluded = map[string]bool{}
	for _, a := range f.ExcludedTargets {
		p.excluded[a] = true
	}
}

// adopt takes the document read at start: the form as it was left, and each
// card's view as it is drawn.
func (p *monitorPage) adopt(d *monitorDoc) {
	p.doc = d
	if _, ok := d.raw["form"]; ok {
		p.restoreForm(d.form)
	}
}

// restore applies what the document says of session id to its card.
func (c *sessionCard) restore(v *monitorView, id string) {
	if i := slices.Index(modeNames, v.ViewModes[id]); i >= 0 {
		c.mode.Selected = i
	}
	if v.DisplayModes[id] == "table" {
		c.view.Selected = viewTable
	}
	if v.LayoutModes[id] == "stacked" {
		c.layout.Selected = 1
	}
	for _, k := range v.HiddenSeries[id] {
		c.hidden[k] = true
	}
	c.showLatency, c.statsOpen, c.collapsed = v.ShowLatency[id], v.ShowStats[id], v.Collapsed[id]
	c.hist.showTable = v.ShowHistoryTable[id]
	if s := v.HistoryFrom[id]; s != "" {
		c.hist.from.SetText(s)
	}
	if s := v.HistoryTo[id]; s != "" {
		c.hist.to.SetText(s)
	}
	if v.AutoModeApplied[id] {
		c.autoMode = true
	}
	window := -1
	for k, o := range v.ChartOpts {
		if o == nil || (k != id && k != "hist-"+id && !strings.HasPrefix(k, id+"|")) {
			continue
		}
		cp := *o
		c.opts[k] = &cp
		if k != "hist-"+id && (window < 0 || k == id) {
			window = o.WindowMs
		}
	}
	if window >= 0 {
		c.live.window = time.Duration(window) * time.Millisecond
	}
	if sel, ok := v.StatsSel[id]; ok {
		c.statSel = nil
		for _, k := range sel {
			if slices.Contains(statKeys, k) && !slices.Contains(c.statSel, k) {
				c.statSel = append(c.statSel, k)
			}
		}
	}
	c.scopeAll = v.StatsScope[id] == "all"
}

// capture writes the card's view of session id into the document.
func (c *sessionCard) capture(v *monitorView, id string) {
	v.ViewModes[id] = modeNames[c.mode.Selected]
	v.DisplayModes[id] = displayNames[c.view.Selected]
	v.LayoutModes[id] = layoutNames[c.layout.Selected]
	hidden := []string{}
	for k, on := range c.hidden {
		if on {
			hidden = append(hidden, k)
		}
	}
	slices.Sort(hidden)
	v.HiddenSeries[id] = hidden
	v.ShowLatency[id], v.ShowStats[id], v.Collapsed[id] = c.showLatency, c.statsOpen, c.collapsed
	v.ShowHistoryTable[id] = c.hist.showTable
	v.HistoryFrom[id], v.HistoryTo[id] = c.hist.from.Text(), c.hist.to.Text()
	v.AutoModeApplied[id] = c.autoMode
	for k, o := range c.opts {
		if strings.HasPrefix(k, "lat|") {
			// The response time's chart starts from the defaults each time,
			// as the webview's does.
			continue
		}
		cp := *o
		if !strings.HasPrefix(k, "hist-") {
			cp.WindowMs = int(c.live.window / time.Millisecond)
		}
		v.ChartOpts[k] = &cp
	}
	v.StatsSel[id] = slices.Clone(c.statSel)
	v.StatsScope[id] = map[bool]string{true: "all", false: "window"}[c.scopeAll]
}

// persistMonitor writes the document when what it says has changed, looked
// at three times a second as monitorViewStore coalesces its writes: dragging
// a chart's handle would otherwise write it at every move. The writes go in
// order, the latest winning.
func (u *ui) persistMonitor(gtx C, f frame) {
	p := &u.monitor
	d := p.doc
	if d == nil || gtx.Now.Sub(d.savedAt) < 300*time.Millisecond {
		return
	}
	d.savedAt = gtx.Now
	d.form = p.formOf()
	for _, s := range f.monitor {
		if c := p.cards[s.ID]; c != nil && c.restored {
			c.capture(&d.view, s.ID)
		}
	}
	text := d.text()
	if text == d.written {
		return
	}
	d.written = text
	p.saveSeq++
	seq := p.saveSeq
	go func() {
		p.saveMu.Lock()
		defer p.saveMu.Unlock()
		if seq <= p.saved {
			return
		}
		p.saved = seq
		if err := u.app.StateSave(monitorViewKey, text); err != nil {
			log.Printf("native: saving the Monitor view: %v", err)
		}
	}()
}
