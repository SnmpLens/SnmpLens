package native

import (
	"errors"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
)

// The values a session computes, added to the Monitor form: a person picks what
// to work out of which objects, and writes a formula only when nothing in the
// list is it. This window's alone.

// The ways a value is computed, and their names in the document.
const (
	calcPercent = iota
	calcBits
	calcSum
	calcDifference
	calcFormula
)

var calcWays = []string{"percent", "bits", "sum", "difference", "formula"}

// calcUnits are the units each way gives; "" is the person's to say.
var calcUnits = []string{"%", "bit/s", "", "", ""}

// calcDraft is a computed value as it is written: the way, its objects as they
// were typed, and what a person calls it.
type calcDraft struct {
	Way  string `json:"way"`
	A    string `json:"a"`
	B    string `json:"b,omitempty"`
	Name string `json:"name,omitempty"`
	Unit string `json:"unit,omitempty"`
	// Formula is what it came to, its objects by their OIDs: a form kept needs
	// no MIB to start again.
	Formula string `json:"formula"`
}

func (d calcDraft) way() int {
	for i, w := range calcWays {
		if w == d.Way {
			return i
		}
	}
	return calcFormula
}

// written is the formula as the objects were typed, "" while one is missing.
func (d calcDraft) written() string {
	a, b := operand(d.A), operand(d.B)
	switch d.way() {
	case calcPercent:
		if a != "" && b != "" {
			return a + " / " + b + " * 100"
		}
	case calcBits:
		if a != "" {
			return "rate(" + strings.TrimSpace(d.A) + ") * 8"
		}
	case calcSum:
		parts := app.SplitOIDs(d.A)
		for i := range parts {
			parts[i] = operand(parts[i])
		}
		return strings.Join(parts, " + ")
	case calcDifference:
		if a != "" && b != "" {
			return a + " - " + b
		}
	case calcFormula:
		return strings.TrimSpace(d.A)
	}
	return ""
}

// operand is an object as it goes into a formula: between brackets when more
// than an object was typed, or what is around it would take a part of it.
func operand(s string) string {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "+*/() ") {
		return "(" + s + ")"
	}
	return s
}

// errNeedsRow is a column named without the row to read.
type errNeedsRow string

func (e errNeedsRow) Error() string { return string(e) + " needs a row" }

// resolveCalc is the formula with the OIDs of the objects it names. A scalar is
// read at its instance, the one it has; a column needs one, unless it stands
// for every row, which makes the formula a template.
func (u *ui) resolveCalc(written string, everyRow bool) (string, error) {
	var column error
	src, err := calc.Resolve(written, func(name string) (string, bool) {
		o, err := u.app.DescribeObject(name)
		if err != nil || o.Oid == "" {
			return "", false
		}
		switch {
		case o.Instance != "":
			return o.Oid + "." + o.Instance, true
		case o.Kind == "Scalar":
			return o.Oid + ".0", true
		case o.Kind == "Column" && everyRow:
			return o.Oid + "." + calc.Instance, true
		case o.Kind == "Column":
			column = errNeedsRow(name)
		}
		return o.Oid, true
	})
	if err == nil {
		err = column
	}
	if err == nil && everyRow {
		_, err = calc.ParseTemplate(src)
	} else if err == nil {
		_, err = calc.Parse(src)
	}
	return src, err
}

// calcProblem is why a formula is refused, in the window's words.
func (u *ui) calcProblem(err error) string {
	var row errNeedsRow
	if errors.As(err, &row) {
		return u.tr.T("native.calc.instance", "name", string(row))
	}
	var e *calc.Error
	if !errors.As(err, &e) {
		return err.Error()
	}
	args := make([]any, 0, 2*len(e.Args))
	for k, v := range e.Args {
		args = append(args, k, v)
	}
	switch e.Code {
	case calc.ErrEmpty:
		return u.tr.T("calc.err.empty")
	case calc.ErrTooLong:
		return u.tr.T("calc.err.tooLong", args...)
	case calc.ErrTooManyOIDs:
		return u.tr.T("calc.err.tooManyOids", args...)
	case calc.ErrNoOID:
		return u.tr.T("calc.err.noOid")
	case calc.ErrNotAnOID:
		return u.tr.T("calc.err.notAnOid", args...)
	case calc.ErrName:
		return u.tr.T("calc.err.name", args...)
	case calc.ErrUnknownFunction:
		return u.tr.T("calc.err.unknownFunction", args...)
	case calc.ErrNeedsOID:
		return u.tr.T("calc.err.needsOid", args...)
	case calc.ErrUnexpected:
		return u.tr.T("calc.err.unexpected", args...)
	case calc.ErrIncomplete:
		return u.tr.T("calc.err.incomplete")
	}
	return e.Error()
}

// pollCalc is a computed value of the form, with the band it is watched with.
type pollCalc struct {
	pollBand
	draft        calcDraft
	edit, remove widget.Clickable
	editTip, del kit.Tip
}

func newPollCalc(d calcDraft) *pollCalc {
	c := &pollCalc{draft: d}
	c.pollBand.init()
	return c
}

// value is what the session computes. An unnamed one is called by its formula:
// an alert has to say what it is about.
func (u *ui) calcValue(d calcDraft) calc.Value {
	return calc.Value{Key: calc.Key(d.Formula, ""), Name: cmpOr(d.Name, u.formulaShown(d.Formula)), Formula: d.Formula, Unit: d.Unit}
}

// calcDialog is a computed value being written: changing says it is one there
// already, and done takes it once it is.
type calcDialog struct {
	dlg      kit.Dialog
	changing bool
	done     func(calcDraft)
	// everyRow lets a column stand for each row of its table.
	everyRow         bool
	way              kit.Select
	a, b, name, unit widget.Editor
	save, cancel     widget.Clickable
	// wayWas is the way drawn last: another brings its unit with it.
	wayWas int
	// formula and problem are what readFor came to: the objects are looked up
	// when what is written changes, and not at every frame.
	readFor, formula, problem string
}

func newCalcDialog(of *calcDraft, done func(calcDraft)) *calcDialog {
	d := &calcDialog{changing: of != nil, done: done}
	for _, ed := range []*widget.Editor{&d.a, &d.b, &d.name, &d.unit} {
		ed.SingleLine, ed.Submit = true, true
	}
	d.unit.SetText(calcUnits[calcPercent])
	if w := of; w != nil {
		d.way.Selected, d.wayWas = w.way(), w.way()
		d.a.SetText(w.A)
		d.b.SetText(w.B)
		d.name.SetText(w.Name)
		d.unit.SetText(w.Unit)
	}
	return d
}

func (d *calcDialog) draft() calcDraft {
	return calcDraft{Way: calcWays[d.way.Selected], A: strings.TrimSpace(d.a.Text()), B: strings.TrimSpace(d.b.Text()),
		Name: strings.TrimSpace(d.name.Text()), Unit: strings.TrimSpace(d.unit.Text()), Formula: d.formula}
}

// calcUpdate reads the dialog and the form's rows of computed values.
func (u *ui) calcUpdate(gtx C) {
	p := &u.monitor
	for i := 0; i < len(p.calcs); i++ {
		c := p.calcs[i]
		c.pollBand.update(gtx)
		if c.edit.Clicked(gtx) {
			p.calc = newCalcDialog(&c.draft, func(d calcDraft) { c.draft = d })
		}
		if c.remove.Clicked(gtx) {
			p.calcs = append(p.calcs[:i:i], p.calcs[i+1:]...)
			i--
		}
	}
	if p.addCalc.Clicked(gtx) && len(p.calcs) < maxPollOIDs {
		p.calc = newCalcDialog(nil, func(d calcDraft) { p.calcs = append(p.calcs, newPollCalc(d)) })
	}
	if p.calc != nil && u.calcDialogUpdate(gtx, p.calc) {
		p.calc = nil
	}
}

// calcDialogUpdate reads the dialog, and says whether it is over.
func (u *ui) calcDialogUpdate(gtx C, d *calcDialog) bool {
	entered := submitted(gtx, &d.a, &d.b, &d.name, &d.unit)
	if way := d.way.Selected; way != d.wayWas {
		if was := strings.TrimSpace(d.unit.Text()); was == "" || was == calcUnits[d.wayWas] {
			d.unit.SetText(calcUnits[way])
		}
		d.wayWas = way
	}
	if written := d.draft().written(); written != d.readFor {
		d.readFor, d.formula, d.problem = written, "", ""
		if written != "" {
			if src, err := u.resolveCalc(written, d.everyRow); err != nil {
				d.problem = u.calcProblem(err)
			} else {
				d.formula = src
			}
		}
	}
	if d.dlg.Dismissed(gtx) || d.cancel.Clicked(gtx) {
		return true
	}
	if (d.save.Clicked(gtx) || entered) && d.formula != "" {
		d.done(d.draft())
		return true
	}
	return false
}

// calcRow is a computed value in the form: its name, its formula, its band,
// and the buttons that change it and take it out.
func (u *ui) calcRow(gtx C, c *pollCalc) D {
	th, tr := u.th, u.tr
	col := th.C
	v := u.calcValue(c.draft)
	shown := u.formulaShown(c.draft.Formula)
	return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				parts := []func(C) D{th.Label(13, col.Text, v.Name).Bold().Layout}
				if v.Name != shown {
					parts = append(parts, th.Code(12, col.OID, shown).Layout)
				}
				if v.Unit != "" {
					parts = append(parts, th.Label(12, col.Muted, v.Unit).Layout)
				}
				return kit.Flow(gtx, 8, parts...)
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx C) D { return u.bandButton(gtx, &c.pollBand) }),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(func(gtx C) D {
				return th.Tip(&c.editTip, tr.T("common.edit")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &c.edit, "pencil", col.Muted) })
			}),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(func(gtx C) D {
				return th.Tip(&c.del, tr.T("common.remove")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &c.remove, "trash-2", col.Muted) })
			}),
		)
	})
}

// calcView draws the dialog over the page.
func (u *ui) calcView(gtx C, d *calcDialog) {
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	c := th.C
	ways := []string{tr.T("native.calc.percent"), tr.T("native.calc.bits"), tr.T("native.calc.sum"), tr.T("native.calc.difference"), tr.T("native.calc.formula")}
	type field struct {
		label, example string
		ed             *widget.Editor
	}
	var fields []field
	hint := ""
	switch d.way.Selected {
	case calcPercent:
		fields = []field{{tr.T("native.calc.part"), "hrStorageUsed.1", &d.a}, {tr.T("native.calc.total"), "hrStorageSize.1", &d.b}}
		hint = tr.T("native.calc.hintPercent")
	case calcBits:
		fields = []field{{tr.T("native.calc.counter"), "ifHCInOctets.3", &d.a}}
		hint = tr.T("native.calc.hintBits")
	case calcSum:
		fields = []field{{tr.T("native.calc.objects"), "tcpInSegs.0, udpInDatagrams.0", &d.a}}
		hint = tr.T("native.calc.hintSum")
	case calcDifference:
		fields = []field{{tr.T("native.calc.from"), "hrStorageSize.1", &d.a}, {tr.T("native.calc.subtract"), "hrStorageUsed.1", &d.b}}
		hint = tr.T("native.calc.hintDifference")
	default:
		fields = []field{{tr.T("native.calc.own"), "rate(ifHCInOctets.3) * 8 / (ifHighSpeed.3 * 1000000) * 100", &d.a}}
		hint = tr.T("native.calc.hintFormula")
	}
	if d.everyRow {
		for i := range fields {
			fields[i].example = strings.NewReplacer(".1", "", ".3", "").Replace(fields[i].example)
		}
		hint += " " + tr.T("native.calc.everyRow")
	}
	save := tr.T("common.add")
	if d.changing {
		save = tr.T("common.save")
	}
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	th.Dialog(&d.dlg, tr.T("native.calc.title")).WithIcon("zap").Wide(640).Fitted().Layout(gtx,
		func(gtx C) D {
			rows := []layout.FlexChild{layout.Rigid(func(gtx C) D {
				return u.inline(gtx, tr.T("native.calc.what"), th.Select(&d.way, ways...).Wide(240).Layout)
			}), gap}
			for _, f := range fields {
				rows = append(rows, layout.Rigid(func(gtx C) D {
					return u.inline(gtx, f.label, th.Field(f.ed, f.example).Code().Wrong(d.problem != "").Layout)
				}), gap)
			}
			said, col := hint, c.Muted
			switch {
			case d.problem != "":
				said, col = d.problem, c.Bad
			case d.formula != "":
				said = tr.T("native.calc.computes", "formula", u.formulaShown(d.formula))
			}
			rows = append(rows,
				layout.Rigid(func(gtx C) D { return u.inline(gtx, "", th.Label(12, col, said).Wrapped(4).Layout) }), gap,
				layout.Rigid(func(gtx C) D {
					return u.inline(gtx, tr.T("native.calc.name"), th.Field(&d.name, tr.T("native.calc.namePlaceholder")).Layout)
				}), gap,
				layout.Rigid(func(gtx C) D {
					return u.inline(gtx, tr.T("native.calc.unit"), func(gtx C) D {
						gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(120))
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return th.Field(&d.unit, "").Layout(gtx)
					})
				}),
			)
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) })
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&d.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&d.save, kit.Primary, save).Off(d.formula == "").Layout),
			)
		})
}
