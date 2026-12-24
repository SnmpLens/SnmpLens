package native

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

// How often a rule writes, and what it waits for (notify.Pace): the part of the
// rule's editor the webview does not have, which keeps what it reads of it.

type paceForm struct {
	mode       kit.Choice // each alert at once, or gathered
	every, max widget.Editor
	unit, by   kit.Select
	first      widget.Bool
	wait       widget.Bool
	waitMin    widget.Editor
	ends       widget.Bool
	pairs      []*pairForm
	addPair    widget.Clickable
}

type pairForm struct {
	start, end, object widget.Editor
	remove             widget.Clickable
}

var paceBy = []string{notify.ByDevice, notify.ByRepeat, notify.ByAll}

// minutesText is a number of seconds in minutes, as a field shows it.
func minutesText(sec int) string {
	return strconv.FormatFloat(float64(sec)/60, 'f', -1, 64)
}

// secondsOf is a field of minutes, or of hours with of at 3600, in seconds. A
// decimal comma is one, and anything else is no number.
func secondsOf(s string, of float64) (int, bool) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	if err != nil || math.IsNaN(v) || v <= 0 || v > 1e6 {
		return 0, false
	}
	return int(math.Round(v * of)), true
}

// open fills the form. named is an OID as the form shows it.
func (f *paceForm) open(p notify.Pace, named func(string) string) {
	f.every.SetText("10")
	f.waitMin.SetText("5")
	if p.EverySec > 0 {
		f.mode.Selected = 1
		f.every.SetText(minutesText(p.EverySec))
		if p.EverySec%3600 == 0 {
			f.unit.Selected = 1
			f.every.SetText(strconv.Itoa(p.EverySec / 3600))
		}
	}
	if p.Max > 0 {
		f.max.SetText(strconv.Itoa(p.Max))
	}
	f.by.Selected = pick(paceBy, p.By)
	f.first.Value = p.First || p.EverySec == 0
	if p.WaitSec > 0 {
		f.wait.Value = true
		f.waitMin.SetText(minutesText(p.WaitSec))
	}
	f.ends.Value = p.Ends
	for _, pair := range p.Pairs {
		f.add(notify.TrapPair{Start: named(pair.Start), End: named(pair.End), Object: named(pair.Object)})
	}
}

func (f *paceForm) add(p notify.TrapPair) {
	pf := new(pairForm)
	pf.start.SetText(p.Start)
	pf.end.SetText(p.End)
	pf.object.SetText(p.Object)
	f.pairs = append(f.pairs, pf)
}

func (f *paceForm) update(gtx C) {
	f.mode.Update(gtx)
	f.unit.Update(gtx, 2)
	f.by.Update(gtx, len(paceBy))
	if f.addPair.Clicked(gtx) {
		f.add(notify.TrapPair{})
	}
	for i := len(f.pairs) - 1; i >= 0; i-- {
		if f.pairs[i].remove.Clicked(gtx) {
			f.pairs = append(f.pairs[:i:i], f.pairs[i+1:]...)
		}
	}
}

func (f *paceForm) everyUnit() float64 {
	if f.unit.Selected == 1 {
		return 3600
	}
	return 60
}

// pace is what the form says, or what is wrong with it. oidOf gives the OID of
// an object or a trap written by its name.
func (f *paceForm) pace(oidOf func(string) (string, bool)) (notify.Pace, *message) {
	p := notify.Pace{Ends: f.ends.Value}
	if f.mode.Selected == 1 {
		sec, ok := secondsOf(f.every.Text(), f.everyUnit())
		if !ok || sec < notify.MinEverySec || sec > notify.MaxEverySec {
			return p, &message{key: "notify.pace.badEvery"}
		}
		p.EverySec, p.By, p.First = sec, paceBy[f.by.Selected], f.first.Value
		if s := strings.TrimSpace(f.max.Text()); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 2 || n > notify.MaxGathered {
				return p, &message{key: "notify.pace.badMax", args: []any{"max", notify.MaxGathered}}
			}
			p.Max = n
		}
	}
	if !f.wait.Value {
		return p, nil
	}
	sec, ok := secondsOf(f.waitMin.Text(), 60)
	if !ok || sec > notify.MaxWaitSec {
		return p, &message{key: "notify.pace.badWait"}
	}
	p.WaitSec = sec
	for _, pf := range f.pairs {
		var pair notify.TrapPair
		if strings.TrimSpace(pf.start.Text()+pf.end.Text()+pf.object.Text()) == "" {
			continue
		}
		for _, x := range []struct {
			ed       *widget.Editor
			to       *string
			optional bool
		}{{&pf.start, &pair.Start, false}, {&pf.end, &pair.End, false}, {&pf.object, &pair.Object, true}} {
			name := strings.TrimSpace(x.ed.Text())
			if name == "" && x.optional {
				continue
			}
			oid, ok := oidOf(name)
			if !ok {
				return p, &message{key: "notify.pace.unknownName", args: []any{"name", cmpOr(name, "—")}}
			}
			*x.to = oid
		}
		p.Pairs = append(p.Pairs, pair)
	}
	if err := p.Validate(); err != nil {
		return p, &message{text: err.Error()}
	}
	return p, nil
}

var writtenOID = regexp.MustCompile(`^\.?\d+(\.\d+)+$`)

// oidWritten is the OID of what a person wrote: an OID, or a name the loaded
// MIBs know, with the instance after it if there is one (ifIndex.3).
func (u *ui) oidWritten(s string) (string, bool) {
	if writtenOID.MatchString(s) {
		return strings.TrimPrefix(s, "."), true
	}
	if s == "" {
		return "", false
	}
	o, err := u.app.DescribeObject(s)
	if err != nil || o.Oid == "" {
		return "", false
	}
	oid := strings.TrimPrefix(o.Oid, ".")
	if o.Instance != "" {
		oid += "." + o.Instance
	}
	return oid, true
}

// writtenOf is an OID by its name in the loaded MIBs, when that name says it
// back: a rule holds OIDs, since the supervision runs with no MIB loaded.
func (u *ui) writtenOf(oid string) string {
	if oid == "" {
		return ""
	}
	o, err := u.app.DescribeObject(oid)
	if err != nil || o.Name == "" {
		return oid
	}
	name := o.Name
	if o.Instance != "" {
		// Only an object has instances: what is below anything else is an OID no
		// loaded MIB names, and enterprises.9.9.1 says less than the OID.
		if o.Kind != "Column" && o.Kind != "Scalar" {
			return oid
		}
		name += "." + o.Instance
	}
	if back, ok := u.oidWritten(name); !ok || back != strings.TrimPrefix(oid, ".") {
		return oid
	}
	return name
}

// paceView draws the form. forwards names the destinations each trap is sent on
// to, which nothing here concerns.
func (u *ui) paceView(f *paceForm, forwards string) layout.Widget {
	th, tr := u.th, u.tr
	c := th.C
	line := func(ws ...layout.Widget) layout.Widget {
		return func(gtx C) D {
			items := make([]func(C) D, len(ws))
			for i, w := range ws {
				items[i] = func(gtx C) D { return w(gtx) }
			}
			return kit.Flow(gtx, 8, items...)
		}
	}
	// A word on a line of fields sits level with what they hold.
	word := func(s string) layout.Widget {
		return func(gtx C) D { return layout.Inset{Top: 5}.Layout(gtx, th.Label(13, c.Text, s).Layout) }
	}
	apart := func(w layout.Widget) layout.Widget {
		return func(gtx C) D { return layout.Inset{Top: 6}.Layout(gtx, w) }
	}
	inside := func(rows ...layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Left: 26}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 8, rows...) })
		}
	}
	return func(gtx C) D {
		rows := []layout.Widget{th.Segmented(&f.mode, tr.T("notify.pace.each"), tr.T("notify.pace.grouped")).Layout}
		if f.mode.Selected == 1 {
			hint := "notify.pace.allWait"
			if f.first.Value {
				hint = "notify.pace.firstLeaves"
			}
			rows = append(rows,
				line(word(tr.T("notify.pace.every")), th.Field(&f.every, "10").Code().Wide(70).Layout,
					th.Select(&f.unit, tr.T("notify.pace.minutes"), tr.T("notify.pace.hours")).Wide(110).Layout),
				line(word(tr.T("notify.pace.about")), th.Select(&f.by, tr.T("notify.pace.byDevice"),
					tr.T("notify.pace.byRepeat"), tr.T("notify.pace.byAll")).Wide(270).Layout),
				line(word(tr.T("notify.pace.sooner")), th.Field(&f.max, "—").Code().Wide(70).Layout, word(tr.T("notify.pace.alerts"))),
				th.Checkbox(&f.first, tr.T("notify.pace.first")).Layout,
				u.sub(tr.T(hint)))
		}
		rows = append(rows, apart(th.Checkbox(&f.wait, tr.T("notify.pace.wait")).Layout))
		if f.wait.Value {
			rows = append(rows, inside(
				line(th.Field(&f.waitMin, "5").Code().Wide(70).Layout, word(tr.T("notify.pace.minutes"))),
				u.sub(tr.T("notify.pace.waitHint")),
				u.pairsView(f)))
		}
		rows = append(rows, apart(th.Checkbox(&f.ends, tr.T("notify.pace.ends")).Layout), u.sub(tr.T("notify.pace.endsHint")))
		if forwards != "" && (f.mode.Selected == 1 || f.wait.Value) {
			rows = append(rows, u.note(tr.T("notify.pace.forwarded", "sink", forwards), false))
		}
		return u.rows(gtx, 8, rows...)
	}
}

func (u *ui) pairsView(f *paceForm) layout.Widget {
	th, tr := u.th, u.tr
	return func(gtx C) D {
		rows := []layout.Widget{th.Label(13, th.C.TextLight, tr.T("notify.pace.pairs")).Layout, u.sub(tr.T("notify.pace.pairsHint"))}
		for _, p := range f.pairs {
			rows = append(rows, func(gtx C) D {
				cell := func(ed *widget.Editor, hint string) layout.FlexChild {
					return layout.Flexed(1, th.Field(ed, hint).Code().Layout)
				}
				gap := layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					cell(&p.start, tr.T("notify.pace.pairStart")), gap,
					cell(&p.end, tr.T("notify.pace.pairEnd")), gap,
					cell(&p.object, tr.T("notify.pace.pairObject")), gap,
					layout.Rigid(th.IconButton(&p.remove, "trash-2").Layout))
			})
		}
		rows = append(rows, th.Button(&f.addPair, kit.Secondary, tr.T("notify.pace.addPair")).WithIcon("plus").Smaller().Layout)
		return u.rows(gtx, 6, rows...)
	}
}

// paceSummary is a rule's rhythm on its row.
func (u *ui) paceSummary(p notify.Pace) string {
	var out []string
	if p.WaitSec > 0 {
		out = append(out, u.tr.T("notify.pace.rowWait", "minutes", minutesText(p.WaitSec)))
	}
	if p.EverySec > 0 {
		out = append(out, u.tr.T("notify.pace.rowEvery", "minutes", minutesText(p.EverySec)))
	}
	return strings.Join(out, " · ")
}

// droppedText is why a delivery was not sent, in the window's language.
func (u *ui) droppedText(why string) string {
	switch why {
	case storage.DroppedEnded:
		return u.tr.T("notify.dropped.ended")
	case storage.DroppedAcked:
		return u.tr.T("notify.dropped.acked")
	case storage.DroppedUntold:
		return u.tr.T("notify.dropped.untold")
	case storage.DroppedNoSink:
		return u.tr.T("notify.dropped.noSink")
	case storage.DroppedMoved:
		return u.tr.T("notify.dropped.moved")
	}
	return why
}
