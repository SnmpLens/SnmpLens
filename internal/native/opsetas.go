package native

import (
	"errors"
	"strconv"
	"strings"

	"gioui.org/layout"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/textual"
)

// What the value of a SET goes as: a MAC address typed is six octets and not its letters, by
// what the MIB says of the object (mib.ObjectInfo.Typed). The form says it, and asks only when
// a value may be a text as well as octets.

// setObject is what the MIBs say of the object the SET is for.
func (u *ui) setObject() mib.ObjectInfo {
	f, oid := &u.ops.set, strings.TrimSpace(u.ops.oid[opSet].Text())
	if f.about != oid || f.loads != u.mib.loads {
		f.about, f.loads = oid, u.mib.loads
		f.object, _ = u.app.DescribeObject(oid)
	}
	return f.object
}

// forgotten has the value be one that was typed, and no longer one that was read.
func (f *setForm) forgotten() { f.read, f.octets, f.as.Selected = "", nil, 0 }

// wasRead keeps the octets that the value, just filled, was read of.
func (u *ui) wasRead(octets []byte) {
	f := &u.ops.set
	f.read, f.octets = f.value.Text(), octets
	// Changed, what is shown in hexadecimal is still meant so.
	sent, err := u.setObject().Typed(f.read, "")
	if why := (*mib.TypedError)(nil); errors.As(err, &why) && why.Why == mib.TwoWays || err == nil && sent.Octets == nil {
		if f.read != string(octets) && f.read == textual.Hex(octets) {
			f.as.Selected = 1
		}
	}
}

// setValue is the value of the form as it goes.
type setValue struct {
	text    string
	reading mib.Reading
	// octets are those it was read of, when it is as it was read.
	octets []byte
	sent   mib.Sent
	// either says that it may be a text or octets, which the person settles.
	either bool
	err    error
}

// written is how the value goes as the form stands.
func (u *ui) written() setValue {
	f, object := &u.ops.set, u.setObject()
	v := setValue{text: f.value.Text()}
	if object.Writing.Bits && v.text == separatorOf(u.tr.Locale()).none {
		v.text = "none"
	}
	v.sent, v.err = object.Typed(v.text, "")
	if f.octets != nil && f.read == f.value.Text() {
		if v.err != nil || v.sent.Octets != nil || v.sent.Value != string(f.octets) {
			v.octets, v.sent, v.err = f.octets, mib.Sent{Octets: f.octets}, nil
		}
		return v
	}
	why := (*mib.TypedError)(nil)
	if v.either = f.as.Selected == 1 || errors.As(v.err, &why) && why.Why == mib.TwoWays; v.either {
		v.reading = []mib.Reading{mib.AsText, mib.AsHex}[f.as.Selected]
		v.sent, v.err = object.Typed(v.text, v.reading)
	}
	return v
}

// mostOctets is how many are written out of those that go.
const mostOctets = 24

// said is how it goes, "" for a value that goes as it is typed.
func (v setValue) said(u *ui) string {
	tr := u.tr
	b := v.sent.Octets
	shown := textual.Hex(b[:min(len(b), mostOctets)])
	if len(b) > mostOctets {
		shown += ":…"
	}
	switch {
	case v.octets != nil && len(b) == 0:
		return tr.T("native.set.readEmpty")
	case v.octets != nil:
		return tr.T("native.set.read", "octets", shown, "count", len(b))
	case b != nil:
		return tr.T("native.set.octets", "octets", shown, "count", len(b))
	case v.either && v.err == nil:
		return tr.T("native.set.letters")
	}
	return ""
}

// notTyped is why a value typed is not sent.
func (u *ui) notTyped(e *mib.TypedError) string {
	tr := u.spoken.Load()
	switch e.Why {
	case mib.WrongSize:
		return tr.T("native.set.no.size", "count", strconv.Itoa(e.Octets), "allowed", e.Allowed, "name", e.Name)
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

// setNote is under the value: what it goes as, or why it cannot, with the choice when there is
// one. It is nil for a value that goes as it is typed.
func (u *ui) setNote() layout.Widget {
	th, tr, v := u.th, u.tr, u.written()
	said, ink := v.said(u), th.C.Muted
	if v.err != nil && v.text != "" {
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
			layout.Rigid(th.Segmented(&u.ops.set.as, tr.T("native.set.asText"), tr.T("native.set.asHex")).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, line),
		)
	}
}
