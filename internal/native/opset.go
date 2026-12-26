package native

import (
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// The SET of the Operations tab (OperationsPanel.svelte, SetConfirmModal):
// a value for the object chosen in the tree, in the form its syntax calls for,
// sent as that syntax once confirmed.

// setForm is the SET's value and its confirmation.
type setForm struct {
	// value is the value as it is sent; the enumeration's list and the
	// switch of a two-valued one write it.
	value widget.Editor
	enum  kit.Select
	flag  kit.Choice
	// typ is the type the value is sent as: the MIB's syntax.
	typ string
	// asking is the SET waiting for its confirmation, nil when none is.
	asking         *app.Operation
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
	f.flag.Selected = 0
	if _, on, ok := flagOf(n); ok && v == strconv.FormatInt(on.value, 10) {
		f.flag.Selected = 1
	}
	f.enum.Selected = slices.IndexFunc(enumsOf(n), func(e enumOption) bool { return strconv.FormatInt(e.value, 10) == v })
}

// autoFilled is what a GET's first answer fills the SET with: the number of
// an enumeration, said with its name, or the value as it came.
func autoFilled(n *mib.Node, results []*snmp.BulkResult) (value, said string, ok bool) {
	if len(results) == 0 || results[0] == nil || results[0].Error != "" || results[0].Result == nil || results[0].Result.Value == nil {
		return "", "", false
	}
	raw := results[0].Result.Value
	if _, many := varbindsOf(results[0].Result); many {
		return "", "", false
	}
	if len(n.EnumValues) == 0 {
		v := rawText(raw)
		return v, v, true
	}
	num, isNum := numberOf(raw)
	if !isNum {
		return "NaN", "NaN", true
	}
	value = strconv.FormatFloat(num, 'f', -1, 64)
	said = value
	for _, e := range enumsOf(n) {
		if float64(e.value) == num {
			said = e.name + "(" + value + ")"
			break
		}
	}
	return value, said, true
}

// askSet is the SET button: refused for an object that cannot be written or
// with no target, sent at once when the settings say not to ask, asked
// otherwise.
func (u *ui) askSet() {
	o := &u.ops
	if o.busy {
		return
	}
	if !u.maySet(o.node) {
		u.m.tell(u.setRefusal(), kit.StateBad)
		return
	}
	var targets []string
	if b := u.app.Targets(); b != nil {
		for _, t := range b.List {
			if o.only == "" && t.Enabled || t.Address == o.only {
				targets = append(targets, t.Address)
			}
		}
	}
	if len(targets) == 0 && o.only != "" {
		u.m.tell(message{key: "native.operations.onlyGone", args: []any{"target", u.anon.shownAs(o.only, o.onlyName)}}, kit.StateBad)
		o.only = ""
		return
	}
	if len(targets) == 0 {
		u.m.tell(message{key: "operations.enterTarget"}, kit.StateBad)
		return
	}
	op := u.operation(opSet)
	if u.app.GeneralSettings().SkipSetConfirm {
		u.send(opSet, op)
		return
	}
	o.set.asking, o.set.askingTargets = &op, targets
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
	th.Dialog(&f.dlg, tr.T("operations.setConfirm.title")).WithIcon("triangle-alert").Wide(520).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				return u.rows(gtx, 10,
					th.Label(14, th.C.Text, tr.T("operations.setConfirm.message")).Wrapped(4).Layout,
					u.field(tr.T("common.oid"), th.Code(13, th.C.Text, oid).Wrapped(4).Layout, nil),
					u.field(tr.T("common.value"), th.Code(13, th.C.Text, op.Value).Wrapped(6).Layout, nil),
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
	if e := enumsOf(o.node); len(e) > 0 && f.enum.Update(gtx, len(e)) {
		if i := f.enum.Selected; i >= 0 && i < len(e) {
			f.value.SetText(strconv.FormatInt(e[i].value, 10))
		}
	}
	if off, on, ok := flagOf(o.node); ok && f.flag.Update(gtx) {
		f.value.SetText(strconv.FormatInt([2]enumOption{off, on}[f.flag.Selected].value, 10))
	}
	for {
		ev, ok := f.value.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok && o.tab.Selected == opSet {
			u.askSet()
		}
	}
}

// setRows are the SET form's rows below its OID: why it is not offered, the
// instance, the value as the syntax calls for it, the type.
func (u *ui) setRows() []layout.Widget {
	o := &u.ops
	th, tr := u.th, u.tr
	n := o.node
	off := !u.maySet(n)
	var rows []layout.Widget
	if off {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, th.C.Warn) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Flexed(1, th.Label(13, th.C.Warn, u.say(u.setRefusal())).Wrapped(4).Layout),
			)
		})
	}
	if n != nil && n.MibType == "Column" {
		rows = append(rows, u.instanceRow)
	}
	rows = append(rows, func(gtx C) D {
		return u.inline(gtx, tr.T("operations.valueLabel"), func(gtx C) D {
			if offSide, onSide, ok := flagOf(n); ok {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Segmented(&o.set.flag, offSide.name, onSide.name).Off(off).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(th.Code(13, th.C.Muted, "= "+o.set.value.Text()).Layout),
				)
			}
			if e := enumsOf(n); len(e) > 0 {
				names := make([]string, len(e))
				for i, x := range e {
					names[i] = x.name + " (" + strconv.FormatInt(x.value, 10) + ")"
				}
				return th.Select(&o.set.enum, names...).Off(off).Layout(gtx)
			}
			o.set.value.Filter = ""
			if n != nil && numeric(n.Syntax) {
				o.set.value.Filter = "-0123456789"
			}
			return th.Field(&o.set.value, "").Code().Off(off).Layout(gtx)
		})
	}, func(gtx C) D {
		return u.inline(gtx, tr.T("operations.typeLabel"), th.Code(13, th.C.Muted, o.set.typ).Layout)
	})
	return rows
}
