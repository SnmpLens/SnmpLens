package native

import (
	"fmt"
	"slices"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// What the Monitoring page keeps behind a "⋯", and what is asked over it.

// watchAction is an entry of one of its menus.
type watchAction struct {
	kit.MenuItem
	do func()
}

// watchActions are the page's own: what is said on the desktop, and everything at once.
func (u *ui) watchActions(f frame) []watchAction {
	tr := u.tr
	mark := func(on bool) string {
		if on {
			return "check"
		}
		return ""
	}
	set := func(on bool, write func(bool) error, change func(*deskPrefs, bool)) func() {
		return func() {
			u.m.changeNotify(func(n *deskPrefs) { change(n, on) })
			go func() {
				if err := write(on); err != nil {
					u.failed(err)
				}
				u.m.refreshHead()
			}()
		}
	}
	told, heard := f.head.notify.events, f.head.notify.sound
	list := []watchAction{
		{kit.MenuItem{Label: tr.T("monitor.systemNotifications"), Icon: mark(told)}, set(!told, u.app.SetMonitorNotifications, func(n *deskPrefs, on bool) { n.events = on })},
		{kit.MenuItem{Label: tr.T("monitor.alertSound"), Icon: mark(heard)}, set(!heard, u.app.SetAlertSound, func(n *deskPrefs, on bool) { n.sound = on })},
	}
	if !u.may(accounts.Operator) || len(f.monitor) == 0 {
		return list
	}
	all := make([]*storage.Session, 0, len(f.monitor))
	paused := 0
	for i := range f.monitor {
		all = append(all, &f.monitor[i])
		if !f.running[f.monitor[i].ID] {
			paused++
		}
	}
	return append(list, watchAction{MenuItem: kit.MenuItem{Line: true}},
		watchAction{kit.MenuItem{Label: tr.T("native.watch.pauseAll"), Icon: "pause", Off: paused == len(all)}, func() { u.pauseSessions(all, true) }},
		watchAction{kit.MenuItem{Label: tr.T("native.watch.resumeAll"), Icon: "play", Off: paused == 0}, func() { u.pauseSessions(all, false) }})
}

// deviceActions are those of the device opened.
func (u *ui) deviceActions(d *watchedDevice) (list []watchAction) {
	if u.m.assist.found {
		list = append(list, watchAction{kit.MenuItem{Label: u.tr.T("native.assistant.ask"), Icon: "message-square"}, func() { u.askAboutWatched(d) }})
	}
	for _, s := range d.sessions {
		if s.Follows() {
			list = append(list, watchAction{kit.MenuItem{Label: u.tr.T("native.watch.openModel", "model", u.anon.shownText(u.sessionModel(s))), Icon: "layers"},
				func() { u.openModels(s.Preset.File) }})
		}
	}
	if u.may(accounts.Operator) {
		if slices.ContainsFunc(d.sessions, func(s *storage.Session) bool { return s.Follows() }) {
			list = append(list, watchAction{kit.MenuItem{Label: u.tr.T("native.watch.again"), Icon: "refresh-cw"}, func() { u.watchAgain(d) }})
		}
		p := u.watching.pane
		list = append(list, watchAction{kit.MenuItem{Label: u.tr.T("native.maint.put") + "…", Icon: maintenanceIcon, Off: !u.canMaintain()}, func() { u.planMaintenance(false, d.address) }})
		list = append(list, watchAction{kit.MenuItem{Label: u.tr.T("native.watch.stop"), Icon: "trash-2"}, func() { p.removing = &watchRemoval{of: d.address} }})
	}
	return list
}

// watchOverlay is all that is over the page: its menus and what it asks.
func (u *ui) watchOverlay(gtx C, f frame) {
	p := &u.watching
	if p.adding != nil {
		defer func() {
			if a := p.adding; a != nil {
				u.watchAddView(gtx, a, f)
			}
		}()
	}
	if p.limits != nil {
		defer func() {
			if p.limits != nil {
				u.limitView(gtx, p.limits) // from the map too
			}
		}()
	}
	if m := p.library; m.modal() {
		if m.removing != nil {
			u.modelRemovalView(gtx, m.removing)
		} else {
			u.modelNamingView(gtx, m.naming)
		}
	}
	if tabs[u.tab.Selected].id != tabMonitor || p.library != nil {
		p.menu.Close()
		if p.pane != nil {
			p.pane.menu.Close()
		}
		return
	}
	u.watchMenu(gtx, &p.menu, func() []watchAction { return u.watchActions(f) })
	if p.pane != nil {
		if d := p.book.of[p.pane.address]; d != nil {
			u.watchMenu(gtx, &p.pane.menu, func() []watchAction { return u.deviceActions(d) })
		}
	}
	if p.pane != nil && p.pane.removing != nil {
		u.watchRemovalView(gtx, p.pane.removing)
	}
}

func (u *ui) watchMenu(gtx C, m *kit.Menu, of func() []watchAction) {
	if !m.IsOpen() {
		return
	}
	list := of()
	items := make([]kit.MenuItem, len(list))
	for i, a := range list {
		items[i] = a.MenuItem
	}
	u.th.Menu(m, items).Layout(gtx)
	if i, ok := m.Chosen(); ok && i < len(list) {
		list[i].do()
	}
}

// watchModal says that one of its dialogs is open, and watchBack is Escape there: back one
// thing at a time.
func (u *ui) watchModal() bool {
	p := &u.watching
	return p.adding != nil || p.limits != nil || p.library.modal() || tabs[u.tab.Selected].id == tabMonitor && p.pane != nil && p.pane.removing != nil
}

func (u *ui) watchBack() {
	p := &u.watching
	switch a := p.adding; {
	case a != nil && a.form != nil && a.form.calc != nil:
		a.form.calc = nil
	case a != nil:
		u.closeWatch()
	case p.limits != nil:
		p.limits = nil
	case p.library.modal():
		p.library.naming, p.library.removing = nil, nil
	case p.pane != nil:
		p.pane.removing = nil
	}
}

// watchEscapes is Escape on the page: the chart drawn alone goes back in its place, then
// the device's panel is closed. It says whether there was one.
func (u *ui) watchEscapes(e key.Event) bool {
	p := u.watching.pane
	if e.Name != key.NameEscape || tabs[u.tab.Selected].id != tabMonitor {
		return false
	}
	if m := u.watching.library; m != nil {
		if m.pane == nil {
			u.watching.library = nil
		}
		m.open, m.pane = "", nil
		return true
	}
	if p == nil {
		return false
	}
	if p.full != nil {
		p.full = nil
		return true
	}
	u.watching.pane = nil
	return true
}

// askAboutWatched attaches what is read of a device to the question put to the assistant,
// by its real names: what leaves the window is not masked.
func (u *ui) askAboutWatched(d *watchedDevice) {
	lines := []string{"what SnmpLens watches of the device " + d.address, "state: " + d.cond.String()}
	for _, s := range d.sessions {
		lines = append(lines, "monitoring session "+s.ID+", polled every "+cadence(s.IntervalMs))
	}
	for _, part := range d.parts {
		for _, v := range part.values {
			line := fmt.Sprintf("%s, %s (%s): %s", part.name, v.own, v.reading, u.valueNow(v))
			if said := u.limitSays(v); said != "" {
				line += " · " + said
			}
			if v.cond >= watch.Attention {
				line += " · " + v.cond.String()
			}
			lines = append(lines, line)
		}
	}
	u.askAbout(strings.TrimSpace(targetLabels(u.known.book)[d.address]+" "+d.address), lines)
}

// moreButton is the "⋯" that opens a menu.
func (u *ui) moreButton(click *widget.Clickable, m *kit.Menu) layout.Widget {
	return func(gtx C) D {
		if click.Clicked(gtx) {
			m.Open(u.th)
		}
		return u.th.Button(click, kit.Tertiary, "").WithIcon("ellipsis").Smaller().Layout(gtx)
	}
}
