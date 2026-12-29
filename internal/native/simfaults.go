package native

import (
	"math"
	"slices"
	"strconv"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// How a simulated device answers: late, not at all, with an error, its counters
// faster than they are. Each is applied to the running device as soon as it is
// set, and kept with it.

var simCounterSpeeds = []int{1, 10, 100, 1000}

// simErrors are the errors a device may answer with, "" for none.
var simErrors = []string{"", "genErr", "tooBig"}

type faultsForm struct {
	// v is what the form shows, and dirty says that the device is still to say so.
	v     simulator.Faults
	dirty bool

	mute                         widget.Bool
	latency, jitter, loss, share kit.Slider
	// outage is in seconds, every in minutes.
	outage, every        widget.Editor
	typing               bool
	errKind, speed, part kit.Select
	clear                widget.Clickable
}

// What the sliders go between.
var (
	latencyRange = kit.Range{Max: simMaxLatencyMs, Step: 50}
	percentRange = kit.Range{Max: 100, Step: 1}
	shareRange   = kit.Range{Min: 1, Max: 100, Step: 1}
)

// load shows what a device does wrong, an error's share 100 until one is chosen.
func (f *faultsForm) load(v simulator.Faults) {
	v.CounterSpeed = max(v.CounterSpeed, 1)
	f.v, f.dirty = v, false
	f.mute.Value = v.Mute
	every := 15.0
	if v.OutageSec > 0 {
		every = float64(v.OutageEverySec) / 60
	}
	single(&f.outage, strconv.Itoa(v.OutageSec))
	single(&f.every, minutes(every))
	f.outage.Submit, f.every.Submit = true, true
	f.errKind.Selected = max(0, indexIn(simErrors, v.Error))
	f.speed.Selected = max(0, slices.Index(simCounterSpeeds, v.CounterSpeed))
}

// follow shows what the device is said to do, unless it is still to say what was
// set here.
func (f *faultsForm) follow(v simulator.Faults) {
	v.CounterSpeed = max(v.CounterSpeed, 1)
	if v == f.v {
		f.dirty = false
		return
	}
	if !f.dirty && !f.typing {
		f.load(v)
	}
}

// minutes writes them so that whole seconds are read back.
func minutes(m float64) string { return strconv.FormatFloat(math.Round(m*100)/100, 'f', -1, 64) }

// outageOf reads the two fields of an outage: long enough to be seen, and no
// longer than half of what is between two.
func outageOf(seconds, every string) (sec, everySec int) {
	n := jsNumber(seconds)
	if math.IsNaN(n) || n <= 0 {
		return 0, 0
	}
	sec = min(max(int(math.Round(n)), simulator.MinOutageSec), simulator.MaxOutageEverySec/2)
	m := jsNumber(every)
	if math.IsNaN(m) {
		m = 0
	}
	return sec, int(math.Round(min(max(m*60, float64(2*sec)), simulator.MaxOutageEverySec)))
}

// update reads the form, and says whether what the device does wrong is to change.
func (f *faultsForm) update(gtx C, parts []simulator.Part) (simulator.Faults, bool) {
	was, set := f.v, false
	slide := func(s *kit.Slider, r kit.Range, to *int) {
		moved, done := s.Update(gtx, r, float64(*to))
		if moved {
			*to = int(math.Round(s.Value))
		}
		set = set || done
	}
	slide(&f.latency, latencyRange, &f.v.LatencyMs)
	slide(&f.jitter, latencyRange, &f.v.JitterMs)
	slide(&f.loss, percentRange, &f.v.LossPercent)
	if f.v.Error != "" {
		slide(&f.share, shareRange, &f.v.ErrorPercent)
	}
	if f.mute.Update(gtx) {
		f.v.Mute, set = f.mute.Value, true
	}
	if f.errKind.Update(gtx, len(simErrors)) {
		f.v.Error, set = simErrors[f.errKind.Selected], true
		if f.v.ErrorPercent = 0; f.v.Error != "" {
			f.v.ErrorPercent = 100
		}
	}
	if f.speed.Update(gtx, len(simCounterSpeeds)) {
		f.v.CounterSpeed, set = simCounterSpeeds[f.speed.Selected], true
	}
	under := f.under(parts)
	if f.part.Update(gtx, len(under)) && f.part.Selected < len(under) {
		f.v.Under, set = under[f.part.Selected].OID, true
	}
	f.part.Selected = max(0, slices.IndexFunc(under, func(p simulator.Part) bool { return p.OID == f.v.Under }))

	enter := submitted(gtx, &f.outage, &f.every)
	typing := gtx.Focused(&f.outage) || gtx.Focused(&f.every)
	if enter || f.typing && !typing {
		sec, every := outageOf(f.outage.Text(), f.every.Text())
		if sec != f.v.OutageSec || sec > 0 && every != f.v.OutageEverySec {
			f.v.OutageSec, f.v.OutageEverySec, set = sec, every, true
		}
		shown := f.v
		f.load(f.v)
		f.v = shown
	}
	f.typing = typing
	if f.clear.Clicked(gtx) {
		f.load(simulator.Faults{})
		set = true
	}
	if !set || f.v == was && !f.held() {
		return f.v, set && f.v != was
	}
	f.dirty = true
	return f.v, true
}

func (f *faultsForm) held() bool {
	return f.latency.Held || f.jitter.Held || f.loss.Held || f.share.Held
}

// under is what the faults may be limited to: all of the device, a part its model
// names, or the one they are limited to already.
func (f *faultsForm) under(parts []simulator.Part) []simulator.Part {
	out := append([]simulator.Part{{}}, parts...)
	if f.v.Under != "" && !slices.ContainsFunc(out, func(p simulator.Part) bool { return p.OID == f.v.Under }) {
		out = append(out, simulator.Part{Name: f.v.Under, OID: f.v.Under})
	}
	return out
}

// faultChip is one of faultChips: a key under simulator.faults.chip and
// its values.
type faultChip struct {
	kind string
	args []any
}

var faultChipKeys = map[string]string{
	"mute": "simulator.faults.chip.mute", "latency": "simulator.faults.chip.latency",
	"latencyJitter": "simulator.faults.chip.latencyJitter", "loss": "simulator.faults.chip.loss",
	"error": "simulator.faults.chip.error", "counters": "simulator.faults.chip.counters", "outage": "simulator.faults.chip.outage",
}

// faultChips is faultChips: what a device is made to do wrong, in a word
// each.
func faultChips(f simulator.Faults) []faultChip {
	var out []faultChip
	if f.Mute {
		out = append(out, faultChip{kind: "mute"})
	}
	if f.LatencyMs != 0 || f.JitterMs != 0 {
		k := "latency"
		if f.JitterMs != 0 {
			k = "latencyJitter"
		}
		out = append(out, faultChip{kind: k, args: []any{"ms", f.LatencyMs, "jitter", f.JitterMs}})
	}
	if f.LossPercent != 0 {
		out = append(out, faultChip{kind: "loss", args: []any{"percent", f.LossPercent}})
	}
	if f.OutageSec > 0 {
		out = append(out, faultChip{kind: "outage", args: []any{"seconds", f.OutageSec, "minutes", minutes(float64(f.OutageEverySec) / 60)}})
	}
	if f.Error != "" {
		out = append(out, faultChip{kind: "error", args: []any{"error", f.Error, "percent", f.ErrorPercent}})
	}
	if f.CounterSpeed > 1 {
		out = append(out, faultChip{kind: "counters", args: []any{"speed", f.CounterSpeed}})
	}
	return out
}

// simFaultWords are the same in the window's language.
func simFaultWords(tr *i18n.Catalog, f simulator.Faults) []string {
	var out []string
	for _, c := range faultChips(f) {
		out = append(out, tr.T(faultChipKeys[c.kind], c.args...))
	}
	return out
}

// faultsView draws them, as a section of the device's page.
func (u *ui) faultsView(gtx C, p *simPage, m *simulator.ModelInfo) D {
	th, tr := u.th, u.tr
	f := &p.answers
	level := func(label string, s *kit.Slider, r kit.Range, v int, unit string) layout.Widget {
		return u.sliderRow(label, 120, 76, th.Slider(s, r).Layout, u.levelSays(float64(v), unit, 1), nil)
	}
	field := func(label string, parts ...layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.fixed(120, th.Label(13, th.C.TextLight, label).Wrapped(2).Layout)),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					children := make([]func(C) D, len(parts))
					for i, w := range parts {
						children[i] = w
					}
					return kit.Flow(gtx, 6, children...)
				}),
			)
		}
	}
	unit := func(s string) layout.Widget { return th.Label(13, th.C.Muted, s).Layout }
	speeds := make([]string, len(simCounterSpeeds))
	for i, s := range simCounterSpeeds {
		speeds[i] = "×" + strconv.Itoa(s)
	}
	parts := []layout.Widget{
		level(tr.T("simulator.faults.latency"), &f.latency, latencyRange, f.v.LatencyMs, "ms"),
		level(tr.T("native.simpage.jitter"), &f.jitter, latencyRange, f.v.JitterMs, "ms"),
		level(tr.T("simulator.faults.loss"), &f.loss, percentRange, f.v.LossPercent, "%"),
		field(tr.T("simulator.faults.error"), th.Select(&f.errKind, tr.T("simulator.faults.errorNone"), "genErr", "tooBig").Wide(150).Layout),
	}
	if f.v.Error != "" {
		parts = append(parts, level(tr.T("native.simpage.share"), &f.share, shareRange, f.v.ErrorPercent, "%"))
	}
	parts = append(parts,
		field(tr.T("native.simpage.silent"), th.Field(&f.outage, "").Wide(56).Layout, unit(tr.T("simulator.faults.outageFor")),
			th.Field(&f.every, "").Wide(56).Layout, unit(tr.T("simulator.faults.outageEvery"))),
		th.Checkbox(&f.mute, tr.T("simulator.faults.mute")).Layout,
	)
	if under := f.under(p.data.Parts); len(under) > 1 {
		names := []string{tr.T("native.simpage.allOfIt")}
		for _, x := range under[1:] {
			names = append(names, u.simText(m, x.Name, simulator.Spot{}))
		}
		parts = append(parts, field(tr.T("native.simpage.under"), th.Select(&f.part, names...).Wide(200).Layout))
	}
	parts = append(parts, field(tr.T("simulator.faults.counters"), th.Select(&f.speed, speeds...).Wide(100).Layout))
	var head layout.Widget
	if len(faultChips(f.v)) > 0 {
		head = th.Button(&f.clear, kit.Tertiary, tr.T("simulator.faults.clear")).Smaller().Layout
	}
	return u.simSection(gtx, "activity", tr.T("native.simpage.answers"), head, parts...)
}
