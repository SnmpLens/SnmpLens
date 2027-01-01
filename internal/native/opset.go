package native

import (
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// The SET of the Operations tab (OperationsPanel.svelte, SetConfirmModal):
// a value for the object chosen in the tree, in the form its syntax calls for,
// sent as that syntax once confirmed.

// setForm is the SET's value and its confirmation.
type setForm struct {
	// value is the value as it is typed; the enumeration's list and the
	// switch of a two-valued one write it.
	value valueField
	enum  kit.Select
	flag  kit.Choice
	// typ is the MIB's syntax, and the type the value is sent as when no loaded MIB
	// describes the object.
	typ string
	// of is the node the value is for, without the names of a BITS: several go at
	// once, which a list does not offer.
	of *mib.Node
	// object is what the MIBs say of the OID about (setObject).
	object mib.ObjectInfo
	about  string
	loads  int
	// asking is the SET waiting for its confirmation, nil when none is, and askingValue
	// and askingSaid its value as it was typed and what that goes as.
	asking         *app.Operation
	askingValue    string
	askingSaid     string
	askingTargets  []string
	dlg            kit.Dialog
	dontAsk        widget.Bool
	confirm, abort widget.Clickable
}

// canWrite says whether the object chosen can be SET: the webview's
// isNodeWritable, which wants a node and an access that writes.
func canWrite(n *mib.Node) bool {
	return n != nil && strings.Contains(strings.ToLower(n.Access), "write")
}

// maySet says that whoever is here may write to it as well.
func (u *ui) maySet(n *mib.Node) bool { return canWrite(n) && u.team.now.MayWrite() }

// enumOption is a named value of an enumeration.
type enumOption struct {
	name  string
	value int64
}

// enumsOf is a node's enumeration in the order the webview lists it: its
// names in alphabetical order, as the bridge's JSON gives them.
func enumsOf(n *mib.Node) []enumOption {
	if n == nil {
		return nil
	}
	out := make([]enumOption, 0, len(n.EnumValues))
	for name, v := range n.EnumValues {
		out = append(out, enumOption{name, v})
	}
	slices.SortFunc(out, func(a, b enumOption) int { return strings.Compare(a.name, b.name) })
	return out
}

// firstEnumValue is what the SET starts on: the enumeration's first value,
// or nothing.
func firstEnumValue(n *mib.Node) string {
	if e := enumsOf(n); len(e) > 0 {
		return strconv.FormatInt(e[0].value, 10)
	}
	return ""
}

// The pairs a two-valued enumeration is drawn as a switch for, and the name
// that is its "on" side (isBooleanEnum).
var (
	flagPairs = [][2]string{{"false", "true"}, {"disabled", "enabled"}, {"down", "up"}, {"off", "on"}, {"no", "yes"}, {"active", "inactive"}}
	onNames   = []string{"true", "enabled", "up", "on", "yes", "active"}
)

// flagOf is a two-valued enumeration's off and on sides, and whether it is
// one.
func flagOf(n *mib.Node) (off, on enumOption, ok bool) {
	e := enumsOf(n)
	if len(e) != 2 {
		return off, on, false
	}
	pair := [2]string{strings.ToLower(e[0].name), strings.ToLower(e[1].name)}
	slices.Sort(pair[:])
	if !slices.Contains(flagPairs, pair) {
		return off, on, false
	}
	if slices.Contains(onNames, strings.ToLower(e[0].name)) {
		return e[1], e[0], true
	}
	return e[0], e[1], true
}

// numeric says whether the value is typed as a number: a syntax that reads
// as an integer or a gauge.
func numeric(syntax string) bool {
	s := strings.ToLower(syntax)
	return strings.Contains(s, "int") || strings.Contains(s, "gauge")
}

// to gives the form value v for node n, the list or the switch following:
// the switch is on for its "on" value and off for anything else, as the
// webview's isBooleanTrue reads it, and the list chooses nothing for a value
// it does not name.
func (f *setForm) to(n *mib.Node, v string) {
	f.value.SetText(v)
	f.value.forget()
	f.flag.Selected = 0
	if _, on, ok := flagOf(n); ok && v == strconv.FormatInt(on.value, 10) {
		f.flag.Selected = 1
	}
	f.enum.Selected = slices.IndexFunc(enumsOf(n), func(e enumOption) bool { return strconv.FormatInt(e.value, 10) == v })
}

// autoFilled is what a GET's first answer fills the SET with: the number of
// an enumeration, said with its name, octets as their MIB writes them, with them, or
// the value as it came.
func autoFilled(n *mib.Node, results []*snmp.BulkResult, resolve func(string) mib.OidInfo, locale string) (value, said string, octets []byte, ok bool) {
	if len(results) == 0 || results[0] == nil || results[0].Error != "" || results[0].Result == nil || results[0].Result.Value == nil {
		return "", "", nil, false
	}
	raw := results[0].Result.Value
	if _, many := varbindsOf(results[0].Result); many {
		return "", "", nil, false
	}
	if b, is := results[0].Result.Octets(); is {
		v, written := resolve(results[0].Result.Oid).Octets(b, separatorOf(locale).none)
		if !written {
			v = rawText(raw)
		}
		return v, v, b, true
	}
	if len(n.EnumValues) == 0 {
		v := rawText(raw)
		return v, v, nil, true
	}
	num, isNum := numberOf(raw)
	if !isNum {
		return "NaN", "NaN", nil, true
	}
	value = strconv.FormatFloat(num, 'f', -1, 64)
	said = value
	for _, e := range enumsOf(n) {
		if float64(e.value) == num {
			said = e.name + "(" + value + ")"
			break
		}
	}
	return value, said, nil, true
}

// setTargets are the devices a SET goes to.
func (u *ui) setTargets() (targets []string) {
	if b := u.app.Targets(); b != nil {
		for _, t := range b.List {
			if !u.isolated.on() && t.Enabled || u.isolated.has(t.Address) {
				targets = append(targets, t.Address)
			}
		}
	}
	return targets
}

// askSet is the SET button: refused for an object that cannot be written or
// with no target, sent at once when the settings say not to ask, asked
// otherwise.
func (u *ui) askSet() {
	o := &u.ops
	if o.busy || !u.inFigures(opSet) {
		return
	}
	if !u.maySet(o.node) {
		u.m.tell(u.setRefusal(), kit.StateBad)
		return
	}
	targets := u.setTargets()
	if len(targets) == 0 && u.isolated.on() {
		u.isolationGone(u.isolatedNames())
		return
	}
	if len(targets) == 0 {
		u.m.tell(message{key: "operations.enterTarget"}, kit.StateBad)
		return
	}
	v := u.written()
	if v.err != nil {
		o.set.value.tried = true
		u.failed(v.err)
		return
	}
	op := u.operation(opSet)
	if u.app.GeneralSettings().SkipSetConfirm {
		u.send(opSet, op)
		return
	}
	object := u.setObject()
	o.set.asking, o.set.askingValue, o.set.askingSaid, o.set.askingTargets = &op, v.shown(object), v.said(u, object), targets
	o.set.dontAsk.Value = false
}

// setRefusal is why a SET is not offered.
func (u *ui) setRefusal() message {
	if !u.team.now.MayWrite() {
		return message{key: "native.team.only.write"}
	}
	if n := u.ops.node; n != nil {
		return message{key: "operations.setNotWritable", args: []any{"access", cmpOr(n.Access, "read-only")}}
	}
	return message{key: "operations.selectNodeFirst"}
}

// confirmUpdate reads the confirmation's answer.
func (u *ui) confirmUpdate(gtx C) {
	f := &u.ops.set
	if f.asking == nil {
		return
	}
	if f.dlg.Dismissed(gtx) || f.abort.Clicked(gtx) {
		f.asking = nil
		return
	}
	if f.confirm.Clicked(gtx) {
		op := *f.asking
		f.asking = nil
		if f.dontAsk.Value {
			src := u.app
			go func() {
				if err := src.SkipSetConfirm(); err != nil {
					u.failed(err)
				}
			}()
		}
		u.send(opSet, op)
	}
}

// confirmDialog is SetConfirmModal.svelte: what is about to be written, and
// where, before it is.
func (u *ui) confirmDialog(gtx C) {
	f := &u.ops.set
	th, tr := u.th, u.tr
	op := f.asking
	oid := op.OID
	if n := u.ops.node; n != nil && n.Name != "" {
		oid += " (" + n.Name + ")"
	}
	value := th.Code(13, th.C.Text, f.askingValue).Wrapped(6).Layout
	if f.askingSaid != "" {
		value = func(gtx C) D {
			return u.rows(gtx, 3, th.Code(13, th.C.Text, f.askingValue).Wrapped(6).Layout, th.Label(12, th.C.Muted, f.askingSaid).Wrapped(4).Layout)
		}
	}
	th.Dialog(&f.dlg, tr.T("operations.setConfirm.title")).WithIcon("triangle-alert").Wide(520).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				return u.rows(gtx, 10,
					th.Label(14, th.C.Text, tr.T("operations.setConfirm.message")).Wrapped(4).Layout,
					u.field(tr.T("common.oid"), th.Code(13, th.C.Text, oid).Wrapped(4).Layout, nil),
					u.field(tr.T("common.value"), value, nil),
					u.field(tr.T("common.type"), th.Label(13, th.C.Text, op.ValueType).Layout, nil),
					u.field(tr.T("operations.setConfirm.targets"), th.Code(13, th.C.Text, strings.Join(mapStrings(f.askingTargets, u.anon.shownAddr), ", ")).Wrapped(6).Layout, nil),
					th.Checkbox(&f.dontAsk, tr.T("operations.setConfirm.dontAskAgain")).Layout,
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&f.abort, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&f.confirm, kit.Primary, tr.T("operations.setConfirm.confirm")).WithIcon("upload").Layout),
			)
		})
}

// setUpdate reads the value's list and switch.
func (u *ui) setUpdate(gtx C) {
	o := &u.ops
	f := &o.set
	if e := enumsOf(f.of); len(e) > 0 && f.enum.Update(gtx, len(e)) {
		if i := f.enum.Selected; i >= 0 && i < len(e) {
			f.value.SetText(strconv.FormatInt(e[i].value, 10))
		}
	}
	if off, on, ok := flagOf(f.of); ok && f.flag.Update(gtx) {
		f.value.SetText(strconv.FormatInt([2]enumOption{off, on}[f.flag.Selected].value, 10))
	}
	object := u.setObject()
	send := u.valueUpdate(gtx, &f.value, object)
	if o.tab.Selected != opSet {
		f.value.help.close()
		return
	}
	u.readHelped(&f.value, object, strings.TrimSpace(o.oid[opSet].Text()))
	if send {
		u.askSet()
	}
}

// setLine is the value to write, as the object's syntax calls for it, and its type.
func (u *ui) setLine(gtx C) D {
	o := &u.ops
	th, tr := u.th, u.tr
	n, object := o.set.of, u.setObject()
	before, end := 0, 0 // where the field ends
	value := func(gtx C) D {
		field := u.valueInput(&o.set.value, object, u.written())
		if object.WireType == "" && n != nil && numeric(n.Syntax) {
			o.set.value.Filter = "-0123456789"
		}
		dims := field.Tall().Layout(gtx)
		end = before + dims.Size.X
		return dims
	}
	said := o.set.typ
	if offSide, onSide, ok := flagOf(n); ok {
		value = func(gtx C) D {
			return layout.W.Layout(gtx, th.Segmented(&o.set.flag, offSide.name, onSide.name).Layout)
		}
		said = "= " + o.set.value.Text() + "  " + said
	} else if e := enumsOf(n); len(e) > 0 {
		names := make([]string, len(e))
		for i, x := range e {
			names[i] = x.name + " (" + strconv.FormatInt(x.value, 10) + ")"
		}
		value = th.Select(&o.set.enum, names...).Tall().Layout
	}
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			dims := layout.Inset{Right: 10}.Layout(gtx, th.Label(13, th.C.Muted, tr.T("operations.valueLabel")).Layout)
			before = dims.Size.X
			return dims
		}),
		layout.Flexed(1, value),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(th.Code(12, th.C.Muted, said).Layout),
	)
	u.helpUnder(gtx, &o.set.value, object, dims.Size, end, gtx.Constraints.Max.Y-o.bar.lines[0].Max.Y)
	return dims
}
