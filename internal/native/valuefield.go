package native

import (
	"bytes"
	"errors"
	"math"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/textual"
)

// A value typed for an object, wherever one is: the SET's form, a cell of a table, a row that is
// created. What it may be is said at the end of its field, and what it goes as under it, both by
// what its MIB says of the object (mib.ObjectInfo); a button opens what writes one without typing
// it (valuehelp.go). The text is what is sent, and the only thing that is kept.

// valueField is the field of one.
type valueField struct {
	widget.Editor
	// was is what filled it, when something did.
	was *wasValue
	// as is what a value that may be either is: a text, or octets in hexadecimal.
	as kit.Choice
	// tried says that it was sent as it is: what is not whole is wrong from then on.
	tried bool
	help  valueHelp
}

// wasValue is what an object had when it was read, or what a query kept.
type wasValue struct {
	// oid is where, from the device it is of when it was read for the panel alone.
	oid, from string
	// raw is the value as it is sent, or octets are, and text how the field writes it.
	text, raw string
	octets    []byte
}

// setValue is a value as it goes.
type setValue struct {
	// typed is what is in the field, and text what is sent for it, octets when they are known.
	typed, text string
	reading     mib.Reading
	octets      []byte
	sent        mib.Sent
	// read says that it is as it was read, and either that it may be a text or octets, which the
	// person settles.
	read, either bool
	// begun says that it is none yet, and may become one as it is typed on.
	begun bool
	err   error
}

// forget empties what it remembers of what filled it.
func (f *valueField) forget() { f.was, f.as.Selected, f.tried = nil, 0, false }

// fill puts in it what an object has: raw as it is sent, or the octets written is made of.
func (u *ui) fill(f *valueField, o mib.ObjectInfo, oid, written string, octets []byte) {
	w := &wasValue{oid: oid, raw: written, octets: octets, text: written}
	if octets == nil {
		w.text = rawShown(o, written, u.tr.Locale())
	}
	f.forget()
	f.Filter = "" // that of what was there
	f.SetText(w.text)
	w.text, f.was = f.Text(), w // on one line
	if octets == nil {
		return
	}
	// Changed, what is shown in hexadecimal is still meant so.
	sent, err := o.Typed(w.text, "")
	if why := (*mib.TypedError)(nil); errors.As(err, &why) && why.Why == mib.TwoWays || err == nil && sent.Octets == nil {
		if w.text != string(octets) && w.text == textual.Hex(octets) {
			f.as.Selected = 1
		}
	}
}

// rawShown is how the field writes a number that is sent so: in the unit it is shown in
// everywhere else, and a length of time as one.
func rawShown(o mib.ObjectInfo, raw, locale string) string {
	switch o.Form() {
	case mib.FormNumber:
		if _, err := strconv.ParseInt(raw, 10, 64); err == nil && o.Writing.Scaled() {
			return shifted(raw, o.Writing.Measure().Power, locale)
		}
	case mib.FormSpan:
		if n, err := strconv.ParseUint(raw, 10, 32); err == nil {
			return textual.SpanText(uint32(n))
		}
	}
	return raw
}

// shifted is a number in the unit it is shown in, with the language's own decimal mark.
func shifted(digits string, power int, locale string) string {
	before, after := mib.Shift(digits, power)
	if after = strings.TrimRight(after, "0"); after == "" {
		return before
	}
	return before + separatorOf(locale).decimal + after
}

// typedIn is how what is in f goes for the object.
func (u *ui) typedIn(f *valueField, o mib.ObjectInfo) setValue {
	v := setValue{typed: f.Text()}
	v.text = v.typed
	form, scaled := o.Form(), false
	if w := f.was; w != nil && w.text == v.typed {
		v.text = w.raw
		if w.octets != nil {
			v.sent, v.err = o.Typed(v.text, "")
			if v.err != nil || v.sent.Octets != nil || v.sent.Value != string(w.octets) {
				v.octets, v.read, v.sent, v.err = w.octets, true, mib.Sent{Octets: w.octets}, nil
			}
			return v
		}
	} else if form == mib.FormNumber && o.Writing.Scaled() {
		raw, ok := o.Writing.Raw(v.typed)
		if scaled = true; ok {
			v.text = raw
		} else {
			v.err = &mib.TypedError{Why: mib.NotNumber, Name: o.Name, Allowed: u.countedIn(o)}
		}
	}
	if form == mib.FormBits && v.text == separatorOf(u.tr.Locale()).none {
		v.text = "none"
	}
	if v.err == nil {
		v.sent, v.err = o.Typed(v.text, "")
	}
	why := (*mib.TypedError)(nil)
	if v.either = f.as.Selected == 1 || errors.As(v.err, &why) && why.Why == mib.TwoWays; v.either {
		v.reading = []mib.Reading{mib.AsText, mib.AsHex}[f.as.Selected]
		v.sent, v.err = o.Typed(v.text, v.reading)
	}
	if v.err != nil {
		v.begun = !f.tried && o.Begun(v.text)
		if errors.As(v.err, &why) {
			if why.Text = v.typed; why.Why == mib.WrongRange {
				why.Allowed = u.rangesSaid(o)
			}
		}
		if scaled {
			v.text = v.typed // which a query keeps
		}
		return v
	}
	switch form {
	case mib.FormNumber, mib.FormSpan, mib.FormIPv4:
		v.text = v.sent.Value
	case mib.FormPorts:
		if ports, ok := mib.ParsePorts(v.typed); ok {
			// As long as what the device has: one may refuse a set that is shorter than its own.
			if least := f.was; least != nil {
				v.sent.Octets = mib.PortOctets(ports, len(least.octets))
			}
			v.octets = v.sent.Octets
		}
	}
	return v
}

// wrong says that it is to be told so.
func (v setValue) wrong() bool { return v.err != nil && !v.begun && v.typed != "" }

// differs says that what goes is not what was there.
func (v setValue) differs(was *wasValue) bool {
	switch {
	case was == nil || v.err != nil:
		return true
	case was.octets == nil:
		return v.text != was.raw
	case v.sent.Octets != nil:
		return !bytes.Equal(v.sent.Octets, was.octets)
	}
	return v.text != string(was.octets)
}

// inRow is the value as a row is written with it, where nobody asks any more whether it is a
// text or octets.
func (v setValue) inRow() snmp.SetVar {
	s := snmp.SetVar{Value: v.text, Octets: v.octets}
	if v.either {
		if s.Octets = v.sent.Octets; s.Octets == nil {
			s.Octets = []byte(v.text)
		}
	}
	return s
}

// mostOctets is how many are written out of those that go.
const mostOctets = 24

// said is how it goes, "" for a value that goes as it is typed.
func (v setValue) said(u *ui, o mib.ObjectInfo) string {
	tr := u.tr
	if v.err != nil {
		return ""
	}
	b := v.sent.Octets
	shown := textual.Hex(b[:min(len(b), mostOctets)])
	if len(b) > mostOctets {
		shown += ":…"
	}
	switch form := o.Form(); {
	case form == mib.FormNumber && v.text != v.typed && o.Writing.Scaled():
		return tr.T("native.set.counted", "raw", v.text, "unit", u.countedIn(o))
	case form == mib.FormSpan && v.text != v.typed:
		return tr.T("native.set.ticks", "raw", v.text)
	case form == mib.FormSpan && v.text != "":
		return "= " + rawShown(o, v.text, tr.Locale())
	case form == mib.FormPorts && b != nil && !strings.HasPrefix(strings.ToLower(v.typed), "port"):
		return u.portsSaid(mib.PortsIn(b))
	case v.read && len(b) == 0:
		return tr.T("native.set.readEmpty")
	case v.read:
		return tr.T("native.set.read", "octets", shown, "count", len(b))
	case b != nil:
		return tr.T("native.set.octets", "octets", shown, "count", len(b))
	case v.either:
		return tr.T("native.set.letters")
	}
	return ""
}

// shown is the value for whoever is asked whether to send it, or told that it was.
func (v setValue) shown(o mib.ObjectInfo) string {
	if o.Form() == mib.FormNumber && v.err == nil {
		return strings.TrimSpace(v.typed + " " + o.Writing.Measure().Unit)
	}
	return v.typed
}

// countedIn is what one of the object's numbers is as it is sent: 0.1 dBmV.
func (u *ui) countedIn(o mib.ObjectInfo) string {
	said := o.Writing.Counted()
	if after, tenth := strings.CutPrefix(said, "0."); tenth {
		return "0" + separatorOf(u.tr.Locale()).decimal + after
	}
	return said
}

func (u *ui) portsSaid(ports []int) string {
	if len(ports) == 0 {
		return u.tr.T("native.set.noPort")
	}
	return u.tr.T("native.set.ports", "ports", mib.PortsText(ports))
}

// mostRanges is how many ranges are written out.
const mostRanges = 3

// rangesSaid is what a number of the object may be, in the unit it is shown in, or the unit
// alone: from 1 to 4094. What its type holds anyway is not said.
func (u *ui) rangesSaid(o mib.ObjectInfo) string {
	m, power := o.Writing.Measure(), 0
	if o.Writing.Scaled() {
		power = m.Power
	}
	figure := func(n int64) string { return shifted(strconv.FormatInt(n, 10), power, u.tr.Locale()) }
	var parts []string
	for _, r := range o.Ranges {
		switch {
		case r.Min == r.Max:
			parts = append(parts, figure(r.Min))
		case r.Max < math.MaxInt32:
			parts = append(parts, u.tr.T("native.set.from", "min", figure(r.Min), "max", figure(r.Max)))
		case r.Min > 0 || o.WireType == "Integer":
			parts = append(parts, u.tr.T("native.set.atLeast", "min", figure(r.Min)))
		}
	}
	if len(parts) > mostRanges {
		parts = append(parts[:mostRanges], "…")
	}
	return strings.TrimSpace(strings.Join(parts, ", ") + " " + m.Unit)
}

// fieldSays is at the end of the field: what it may be, or how much there is of it.
func (u *ui) fieldSays(o mib.ObjectInfo, v setValue) string {
	tr := u.tr
	switch have, of := o.SoFar(v.text); o.Form() {
	case mib.FormNumber:
		return u.rangesSaid(o)
	case mib.FormCard:
		switch {
		case v.typed == "":
		case v.err == nil && v.sent.Octets != nil:
			return u.cardMaker(textual.Hex(v.sent.Octets))
		case v.err == nil:
			return u.cardMaker(textual.Hex([]byte(v.sent.Value)))
		case have <= of:
			return tr.T("native.set.octetsOf", "count", have, "of", of)
		}
	case mib.FormIPv4:
		if v.typed != "" && v.err != nil && have < of {
			return tr.T("native.set.numbersOf", "count", have, "of", of)
		}
	case mib.FormText, mib.FormOctets:
		most := o.Longest()
		if most <= 0 || most >= math.MaxUint16 || v.either && v.err != nil {
			return ""
		}
		count := len(v.typed)
		if v.sent.Octets != nil {
			count = len(v.sent.Octets)
		} else if o.Form() == mib.FormOctets && v.err != nil {
			return ""
		}
		return strconv.Itoa(count) + " / " + strconv.Itoa(most)
	}
	return ""
}

// formExamples are what an empty field shows.
var formExamples = map[mib.Form]string{
	mib.FormCard: "00:00:00:00:00:00", mib.FormIPv4: "0.0.0.0", mib.FormDate: "2027-01-31 09:05:00", mib.FormSpan: "00:05:30", mib.FormPorts: "ports 1-8, 24",
}

// valueInput is the field, with the button of its panel.
func (u *ui) valueInput(f *valueField, o mib.ObjectInfo, v setValue) kit.FieldStyle {
	f.Filter = ""
	if o.Form() == mib.FormNumber {
		f.Filter = "0123456789"
		if o.WireType == "Integer" && (len(o.Ranges) == 0 || o.Ranges[0].Min < 0) {
			f.Filter += "-"
		}
		if o.Writing.Scaled() {
			f.Filter += ".,"
		}
	}
	field := u.th.Field(&f.Editor, formExamples[o.Form()]).Code().Saying(u.fieldSays(o, v)).Wrong(v.wrong())
	if glyph, name := helpOf(o); glyph != "" {
		field = field.Ending(func(gtx C) D {
			return u.th.Tip(&f.help.tip, u.say(name)).Layout(gtx, u.th.IconButton(&f.help.btn, glyph).Smaller().Telling(true).On(f.help.isOpen()).Layout)
		})
	}
	return field
}

// valueNote is under the field: what the value goes as, or why it cannot, with the choice when
// there is one. It is nil for a value that goes as it is typed.
func (u *ui) valueNote(f *valueField, o mib.ObjectInfo, v setValue) layout.Widget {
	th, tr := u.th, u.tr
	said, ink := v.said(u, o), th.C.Muted
	if v.wrong() {
		said, ink = u.reason(v.err), th.C.Bad
	}
	line := th.Label(13, ink, said).Wrapped(3).Layout
	if !v.either {
		if said == "" {
			return nil
		}
		return line
	}
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Segmented(&f.as, tr.T("native.set.asText"), tr.T("native.set.asHex")).Called(tr.T("native.set.as")).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, line),
		)
	}
}

// valueUpdate reads what was typed and pressed, and says whether it is to be sent.
func (u *ui) valueUpdate(gtx C, f *valueField, o mib.ObjectInfo) (send bool) {
	f.as.Update(gtx)
	for {
		ev, ok := f.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			f.tried = false
		case widget.SubmitEvent:
			send = true
		}
	}
	u.helpUpdate(gtx, f, o)
	return send
}

// notTyped is why a value typed is not sent.
func (u *ui) notTyped(e *mib.TypedError) string {
	tr := u.spoken.Load()
	switch e.Why {
	case mib.WrongSize:
		return tr.T("native.set.no.size", "count", strconv.Itoa(e.Octets), "allowed", e.Allowed, "name", e.Name)
	case mib.WrongRange:
		return tr.T("native.set.no.range", "value", e.Text, "allowed", e.Allowed, "name", e.Name)
	case mib.NotNumber:
		if e.Allowed != "" {
			return tr.T("native.set.no.step", "value", e.Text, "unit", e.Allowed, "name", e.Name)
		}
		return tr.T("native.set.no.number", "value", e.Text, "name", e.Name)
	case mib.NotSpan:
		return tr.T("native.set.no.span", "value", e.Text, "name", e.Name)
	case mib.NotIPv4:
		return tr.T("native.set.no.ipv4", "value", e.Text, "name", e.Name)
	case mib.NotPorts:
		return tr.T("native.set.no.ports", "value", e.Text, "name", e.Name)
	case mib.NotDate:
		return tr.T("native.set.no.date", "value", e.Text, "name", e.Name)
	case mib.NotAddress:
		return tr.T("native.set.no.address", "value", e.Text, "name", e.Name)
	case mib.NotBits:
		return tr.T("native.set.no.bits", "value", e.Text, "allowed", e.Allowed, "none", separatorOf(tr.Locale()).none, "name", e.Name)
	case mib.NotHint:
		return tr.T("native.set.no.hint", "value", e.Text, "allowed", e.Allowed, "name", e.Name)
	case mib.TwoWays:
		return tr.T("native.set.no.twoWays", "value", e.Text, "name", e.Name)
	}
	return tr.T("native.set.no.octets", "value", e.Text, "name", e.Name)
}
