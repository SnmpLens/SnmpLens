package native

import (
	"math"
	"slices"
	"strconv"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// FaultsPanel.svelte: what a device is made to do wrong, applied at once to
// the running device and kept with it.

var simCounterSpeeds = []int{1, 10, 100, 1000}

// simErrors are the errors a device may answer with, "" for none.
var simErrors = []string{"", "genErr", "tooBig"}

type faultsForm struct {
	mute                          widget.Bool
	latency, jitter, loss, errPct widget.Editor
	// outage is in seconds, every in minutes.
	outage, every         widget.Editor
	errKind, speed        kit.Select
	closeIt, clear, apply widget.Clickable
}

// load is editableFaults: what the device does wrong, an error's share 100
// until one is chosen.
func (f *faultsForm) load(v simulator.Faults) {
	f.mute.Value = v.Mute
	for _, e := range []struct {
		ed *widget.Editor
		n  int
	}{{&f.latency, v.LatencyMs}, {&f.jitter, v.JitterMs}, {&f.loss, v.LossPercent}} {
		single(e.ed, strconv.Itoa(e.n))
	}
	every := 15.0
	if v.OutageSec > 0 {
		every = float64(v.OutageEverySec) / 60
	}
	single(&f.outage, strconv.Itoa(v.OutageSec))
	single(&f.every, minutes(every))
	pct := 100
	if v.Error != "" {
		pct = v.ErrorPercent
	}
	single(&f.errPct, strconv.Itoa(pct))
	f.errKind = kit.Select{Selected: max(0, indexIn(simErrors, v.Error))}
	f.speed = kit.Select{Selected: max(0, slices.Index(simCounterSpeeds, max(v.CounterSpeed, 1)))}
}

// minutes writes them so that whole seconds are read back.
func minutes(m float64) string { return strconv.FormatFloat(math.Round(m*100)/100, 'f', -1, 64) }

// value is faultsPayload: each figure rounded into its bounds.
func (f *faultsForm) value() simulator.Faults {
	whole := func(s string, lo, hi int) int {
		n := jsNumber(s)
		if math.IsNaN(n) {
			n = 0
		}
		return min(max(int(math.Round(n)), lo), hi)
	}
	out := simulator.Faults{
		LatencyMs: whole(f.latency.Text(), 0, simMaxLatencyMs), JitterMs: whole(f.jitter.Text(), 0, simMaxLatencyMs),
		LossPercent: whole(f.loss.Text(), 0, 100), Mute: f.mute.Value,
		Error: simErrors[f.errKind.Selected], CounterSpeed: simCounterSpeeds[f.speed.Selected],
	}
	if out.Error != "" {
		out.ErrorPercent = whole(f.errPct.Text(), 1, 100)
	}
	if out.OutageSec = whole(f.outage.Text(), 0, simulator.MaxOutageEverySec/2); out.OutageSec > 0 {
		out.OutageSec = max(out.OutageSec, simulator.MinOutageSec)
		every := jsNumber(f.every.Text())
		if math.IsNaN(every) {
			every = 0
		}
		out.OutageEverySec = int(math.Round(min(max(every*60, float64(2*out.OutageSec)), simulator.MaxOutageEverySec)))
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

// updateFaults reads the panel: what to apply, nil for nothing, and whether
// it was closed.
func (f *faultsForm) update(gtx C) (apply *simulator.Faults, closed bool) {
	f.errKind.Update(gtx, len(simErrors))
	f.speed.Update(gtx, len(simCounterSpeeds))
	if f.closeIt.Clicked(gtx) {
		closed = true
	}
	if f.clear.Clicked(gtx) {
		f.load(simulator.Faults{})
		v := f.value()
		apply = &v
	}
	if f.apply.Clicked(gtx) {
		v := f.value()
		apply = &v
	}
	return apply, closed
}

// faultsLayout draws the panel; closable says whether it has its own Close.
func (u *ui) faultsLayout(gtx C, f *faultsForm, busy, closable bool) D {
	th, tr := u.th, u.tr
	c := th.C
	unit := func(s string) layout.Widget { return th.Label(13, c.Muted, s).Layout }
	figure := func(ed *widget.Editor) layout.Widget { return th.Field(ed, "").Wide(80).Layout }
	line := func(label string, parts ...layout.Widget) layout.Widget {
		return func(gtx C) D {
			return u.labelled(gtx, label, func(gtx C) D {
				children := make([]func(C) D, len(parts))
				for i, p := range parts {
					children[i] = p
				}
				return kit.Flow(gtx, 6, children...)
			})
		}
	}
	errs := []string{tr.T("simulator.faults.errorNone"), "genErr", "tooBig"}
	speeds := make([]string, len(simCounterSpeeds))
	for i, s := range simCounterSpeeds {
		speeds[i] = "×" + strconv.Itoa(s)
	}
	errorParts := []layout.Widget{th.Select(&f.errKind, errs...).Wide(140).Layout}
	if f.errKind.Selected > 0 {
		errorParts = append(errorParts, figure(&f.errPct), unit("%"))
	}
	foot := []func(C) D{}
	if closable {
		foot = append(foot, th.Button(&f.closeIt, kit.Secondary, tr.T("common.close")).Smaller().Layout)
	}
	foot = append(foot,
		th.Button(&f.clear, kit.Secondary, tr.T("simulator.faults.clear")).Smaller().Off(busy).Layout,
		th.Button(&f.apply, kit.Primary, tr.T("simulator.faults.apply")).Smaller().Off(busy).Layout,
	)
	return u.rows(gtx, 10,
		u.iconNote("zap", tr.T("simulator.faults.hint")),
		th.Checkbox(&f.mute, tr.T("simulator.faults.mute")).Layout,
		func(gtx C) D {
			return u.formGrid(gtx,
				line(tr.T("simulator.faults.latency"), figure(&f.latency), unit("ms ±"), figure(&f.jitter), unit("ms")),
				line(tr.T("simulator.faults.loss"), figure(&f.loss), unit("%")),
				line(tr.T("simulator.faults.outage"), figure(&f.outage), unit(tr.T("simulator.faults.outageFor")), figure(&f.every), unit(tr.T("simulator.faults.outageEvery"))),
				line(tr.T("simulator.faults.error"), errorParts...),
				line(tr.T("simulator.faults.counters"), th.Select(&f.speed, speeds...).Wide(100).Layout),
			)
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 8, foot...) }),
			)
		},
	)
}
