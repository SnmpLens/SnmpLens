package native

import (
	"slices"
	"strings"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// The menu of the Targets window's rows: about the target pressed, or about all those
// ticked when it is one of them.

const (
	menuIsolate = iota
	menuTest
	menuSheet
	menuWatch
	menuMaint
	_
	menuCopy
	_
	menuSwitch
	menuDelete
)

// openTargetMenu opens it on a row.
func (u *ui) openTargetMenu(row int) {
	d := &u.targets
	if row < 0 || row >= len(d.rows) {
		return
	}
	of := d.rows[row].Address
	d.menuOf = []string{of}
	if d.table.Ticked(of) {
		d.menuOf = targetAddresses(d.chosen())
	}
	d.menu.Open(u.th)
}

// menuTargets are those it is about, as the list has them now.
func (d *targetsDialog) menuTargets() []app.Target {
	var out []app.Target
	for _, a := range d.menuOf {
		if t, ok := d.find(a); ok {
			out = append(out, t)
		}
	}
	return out
}

// isolatedAlready says that the menu is about what is isolated, neither more nor less.
func (u *ui) isolatedAlready(of []string) bool {
	return len(of) == len(u.isolated.list) && !slices.ContainsFunc(of, func(a string) bool { return !u.isolated.has(a) })
}

func (u *ui) targetMenuItems(f frame) []kit.MenuItem {
	tr := u.tr
	of := u.targets.menuTargets()
	n := len(of)
	on := slices.ContainsFunc(of, func(t app.Target) bool { return t.Enabled })
	say := func(one, several string) string {
		if n == 1 {
			return tr.T(one)
		}
		return tr.T(several, "count", n)
	}
	items := []kit.MenuItem{
		menuIsolate:   {Label: say("native.isolate.this", "native.isolate.these"), Icon: "target"},
		menuTest:      {Label: tr.T("common.test"), Icon: "plug", Off: !f.started || !on},
		menuSheet:     {Label: tr.T("native.targets.sheet"), Icon: sheetIcon, Off: !f.started || n != 1},
		menuWatch:     {Label: tr.T("native.results.watch"), Icon: "activity", Off: !f.started || u.away() || !u.may(accounts.Operator)},
		menuMaint:     {Label: tr.T("native.maint.put") + "…", Icon: maintenanceIcon, Off: !u.canMaintain()},
		menuMaint + 1: {Line: true},
		menuCopy:      {Label: say("native.targets.menu.copy", "native.targets.menu.copyAll"), Icon: "copy"},
		menuCopy + 1:  {Line: true},
		menuSwitch:    {Label: tr.T("common.disable"), Icon: "eye-off"},
		menuDelete:    {Label: tr.T("common.delete") + "…", Icon: "trash-2", Off: !u.may(accounts.Admin)},
	}
	if u.isolatedAlready(u.targets.menuOf) {
		items[menuIsolate] = kit.MenuItem{Label: tr.T("native.isolate.end"), Icon: "x"}
	}
	if !on {
		items[menuSwitch] = kit.MenuItem{Label: tr.T("common.enable"), Icon: "check"}
	}
	return items
}

// updateTargetMenu reads it before the table does, which takes the arrows too.
func (u *ui) updateTargetMenu(gtx C, f frame) {
	d := &u.targets
	if d.menu.IsOpen() {
		d.menu.Update(gtx, u.targetMenuItems(f))
	}
	i, chosen := d.menu.Chosen()
	of := d.menuTargets()
	if !chosen || len(of) == 0 {
		return
	}
	at := targetAddresses(of)
	u.keepTarget()
	switch i {
	case menuIsolate:
		if u.isolatedAlready(at) {
			u.endIsolation()
			return
		}
		u.isolateFrom(at...)
	case menuTest:
		u.testTargets(targetAddresses(slices.DeleteFunc(of, func(t app.Target) bool { return !t.Enabled }))...)
	case menuSheet:
		u.openSheet(at[0], "")
	case menuWatch:
		u.closeTargets()
		u.openWatch(at...)
	case menuMaint:
		u.planMaintenance(false, at...)
	case menuCopy:
		u.copyAs(gtx, strings.Join(mapStrings(at, u.anon.shownAddr), "\n"), u.tr.T("native.targets.address"))
	case menuSwitch:
		on := !slices.ContainsFunc(of, func(t app.Target) bool { return t.Enabled })
		_ = u.changeTargets(func(b *app.TargetBook) error { b.SetEnabledAll(on, at...); return nil })
	case menuDelete:
		d.question = &targetQuestion{doomed: at}
	}
}

// isolateFrom isolates targets from their window, which closes on a tab that asks
// something of them.
func (u *ui) isolateFrom(at ...string) {
	u.isolate(at...)
	u.closeTargets()
	if id := tabs[u.tab.Selected].id; id != tabNetwork {
		u.tab.Selected = indexOf(tabOperations)
	}
}
