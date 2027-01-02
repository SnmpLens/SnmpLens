package native

import (
	"image"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// The SNMP debug panel is DebugPanel.svelte's: opened under the pages from the Diagnostic
// of the settings, it switches the client's debug log on and reads it every second while it
// is shown.

// debugSource is the client's debug log.
type debugSource interface {
	SnmpSetDebug(enabled bool)
	SnmpGetDebugLog() []snmp.DebugEntry
	SnmpClearDebugLog()
}

type debugPanel struct {
	shown bool
	// enabled is the client's debug mode, which the webview's panel starts
	// with off each time it is shown, as this one does.
	enabled                bool
	toggle, refresh, clear widget.Clickable
	hide                   widget.Clickable
	hideTip                kit.Tip
	entries                []snmp.DebugEntry
	list                   widget.List
	// stop ends the reading every second; nil while nothing reads.
	stop chan struct{}
}

// debugEvery is how often the log is read while the panel shows it.
var debugEvery = time.Second

// showDebug shows or hides the panel. Hidden, nothing reads the log, as
// DebugPanel.svelte stops when it is destroyed.
func (u *ui) showDebug(on bool) {
	d := &u.debug
	if d.shown == on {
		return
	}
	d.shown = on
	d.list.Axis, d.list.ScrollToEnd = layout.Vertical, true
	if !on {
		u.stopDebugReading()
		d.enabled = false
	}
}

func (u *ui) stopDebugReading() {
	if u.debug.stop != nil {
		close(u.debug.stop)
		u.debug.stop = nil
	}
}

// readDebugLog reads the log off the window's goroutine.
func (u *ui) readDebugLog() {
	src := u.app
	go func() {
		entries := src.SnmpGetDebugLog()
		u.m.post(func() { u.debug.entries = entries })
	}()
}

// updateDebug reads the panel's buttons.
func (u *ui) updateDebug(gtx C) {
	d := &u.debug
	if !d.shown {
		return
	}
	if d.toggle.Clicked(gtx) {
		d.enabled = !d.enabled
		src, on := u.app, d.enabled
		go src.SnmpSetDebug(on)
		u.stopDebugReading()
		if on {
			stop := make(chan struct{})
			d.stop = stop
			u.readDebugLog()
			go func() {
				t := time.NewTicker(debugEvery)
				defer t.Stop()
				for {
					select {
					case <-stop:
						return
					case <-t.C:
						u.readDebugLog()
					}
				}
			}()
		}
	}
	if d.refresh.Clicked(gtx) && d.enabled {
		u.readDebugLog()
	}
	if d.hide.Clicked(gtx) {
		u.showDebug(false)
		return
	}
	if d.clear.Clicked(gtx) {
		d.entries = nil
		go u.app.SnmpClearDebugLog()
	}
}

// debugView is the panel: its bar, then the entries, 250 dp tall as the
// webview's.
func (u *ui) debugView(gtx C) D {
	d := &u.debug
	if !d.shown {
		return D{}
	}
	th, tr, c := u.th, u.tr, u.th.C
	height := gtx.Dp(250)
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, min(height, gtx.Constraints.Max.Y)))
	kit.Fill(gtx, c.Bg, image.Rectangle{Max: gtx.Constraints.Max}, 0)
	kit.Fill(gtx, c.Accent, image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(2))}, 0)
	toggle := tr.T("debug.enable")
	if d.enabled {
		toggle = tr.T("debug.disable")
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(layout.Spacer{Height: 2}.Layout),
		layout.Rigid(func(gtx C) D {
			m := layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}
			dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(func(gtx C) D {
				return m.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(12, c.Text, tr.T("debug.title")).Bold().Layout),
						layout.Rigid(th.Button(&d.toggle, kit.Secondary, toggle).Smaller().On(d.enabled).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Button(&d.refresh, kit.Secondary, tr.T("debug.refresh")).Smaller().Off(!d.enabled).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Button(&d.clear, kit.Secondary, tr.T("debug.clear")).Smaller().Layout),
						layout.Rigid(layout.Spacer{Width: 14}.Layout),
						layout.Rigid(th.Label(12, c.Muted, strconv.Itoa(len(d.entries))+" "+tr.T("debug.entries")).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D {
							return th.Tip(&d.hideTip, tr.T("common.close")).Layout(gtx, th.IconButton(&d.hide, "x").Smaller().Layout)
						}),
					)
				})
			}))
			kit.Fill(gtx, c.Border, image.Rect(0, dims.Size.Y-gtx.Dp(1), gtx.Constraints.Max.X, dims.Size.Y), 0)
			return dims
		}),
		layout.Flexed(1, func(gtx C) D {
			if len(d.entries) == 0 {
				return layout.Center.Layout(gtx, th.Label(12, c.Muted, tr.T("debug.empty")).Layout)
			}
			return layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return material.List(th.Material(), &d.list).Layout(gtx, len(d.entries), func(gtx C, i int) D {
					e := d.entries[i]
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Dp(85)
							return th.Code(12, c.Muted, e.Timestamp).Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, th.Code(12, c.Text, u.debugText(e.Message)).Wrapped(20).Layout),
					)
				})
			})
		}),
	)
	return D{Size: gtx.Constraints.Max}
}

// debugText is a message as the panel shows it: every address in it masked
// in Anonymous Mode, as DebugPanel.svelte masks them.
func (u *ui) debugText(s string) string { return u.anon.shownText(s) }
