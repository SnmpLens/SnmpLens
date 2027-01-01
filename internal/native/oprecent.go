package native

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/theme"
)

// The recent history is operations/RecentHistory.svelte: the last five
// entries of the history, under the operations, each opening the History
// tab.

// recentCount is how many entries the Operations tab lists.
const recentCount = 5

// recentRow is one entry of the history as the list shows it.
type recentRow struct {
	id, op, oid, when, value string
	by                       string // who ran it, on a server
	// found is how many varbinds a walk or a GETBULK found, "" for none.
	found    string
	ok       bool
	targets  int
	duration int64
	click    widget.Clickable
	tip      kit.Tip
}

// recentHistory is the list, and the link to the History tab.
type recentHistory struct {
	rows    []*recentRow
	viewAll widget.Clickable
}

// recentRows reads the entries as RecentHistory.svelte reads them: the date
// as formatTimestamp writes it, whatever the language, and the value of a
// GET, a SET or a GETNEXT as the first target answered it, or how many
// varbinds a walk found.
func recentRows(entries []map[string]any, resolve func(string) mib.OidInfo, locale string) []*recentRow {
	rows := make([]*recentRow, 0, len(entries))
	for _, e := range entries {
		r := &recentRow{id: rawOr(e["id"]), op: rawOr(e["operation"]), oid: rawOr(e["oid"]), ok: e["success"] == true, by: rawOr(e["by"])}
		if ts, err := time.Parse(time.RFC3339Nano, rawOr(e["timestamp"])); err == nil {
			r.when = ts.Local().Format("02/01/2006 15:04:05")
		}
		if ts, ok := e["targets"].([]any); ok {
			r.targets = len(ts)
		}
		if d, ok := e["duration"].(float64); ok {
			r.duration = int64(d)
		}
		switch r.op {
		case "GET", "SET", "GETNEXT":
			if rs, ok := e["results"].([]any); ok && len(rs) > 0 {
				if first, ok := rs[0].(map[string]any); ok {
					if res, ok := first["result"].(map[string]any); ok {
						switch v := res["value"].(type) {
						case nil:
						case []any: // of several objects
							r.found = strconv.Itoa(len(v))
						default:
							x := resultOf(res)
							r.value = resultText(x, resolve(x.Oid), locale)
						}
					}
				}
			}
		case "WALK", "GETBULK":
			if n, ok := e["totalResults"].(float64); ok && n != 0 {
				r.found = strconv.FormatFloat(n, 'f', -1, 64)
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// rawOr is a field of an entry as text, "" when it has none.
func rawOr(v any) string {
	if v == nil {
		return ""
	}
	return rawText(v)
}

// loadRecent reads the newest entries again, off the window's goroutine.
func (u *ui) loadRecent() {
	src, locale := u.app, u.tr.Locale()
	go func() {
		entries, err := src.RecentHistory(recentCount)
		if err != nil {
			return
		}
		rows := recentRows(entries, src.ResolveOid, locale)
		u.m.post(func() { u.ops.recent.rows = rows })
	}()
}

// recentUpdate opens the History tab from the link, or on an entry, which
// it opens and marks as HistoryPanel's highlightId does.
func (u *ui) recentUpdate(gtx C) {
	h := &u.ops.recent
	open := h.viewAll.Clicked(gtx)
	for _, r := range h.rows {
		if r.click.Clicked(gtx) {
			open = true
			u.revealEntry(r.id)
		}
	}
	if open {
		u.tab.Selected = indexOf(tabHistory)
	}
}

// opColours are shared.css's --op-color, one an operation.
var opColours = map[string]color.NRGBA{
	"GET":     kit.RGB(0x2563eb),
	"GETNEXT": kit.RGB(0x0891b2),
	"GETBULK": kit.RGB(0x7c3aed),
	"WALK":    kit.RGB(0x16a34a),
	"SET":     kit.RGB(0xd97706),
}

// opColour is an operation's colour, the accent for one it does not know.
func (u *ui) opColour(name string) color.NRGBA {
	if c, ok := opColours[name]; ok {
		return u.th.C.Reads(c, theme.TextRatio)
	}
	return u.th.C.Accent
}

// opBadge is .op-badge: the operation's name in its colour, washed and
// edged in it over bg, as color-mix washes it.
func (u *ui) opBadge(gtx C, name string, bg color.NRGBA) D {
	th := u.th
	col := u.opColour(name)
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, th.Label(11, th.C.OnTint(col, kit.Mix(col, bg, 0.14)), name).Bold().Layout)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(col, bg, 0.14), r, gtx.Dp(4))
	kit.Outline(gtx, kit.Mix(col, bg, 0.34), r, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// pressable is a row that is one button: filled, edged, lit when pointed
// at, and with a stripe of edge's colour down its left side when it has one.
func (u *ui) pressable(gtx C, click *widget.Clickable, fill, edge color.NRGBA, w layout.Widget) D {
	th := u.th
	return click.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := w(gtx)
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		radius := gtx.Dp(4)
		kit.Fill(gtx, fill, r, radius)
		border := th.C.Border
		if click.Hovered() {
			kit.Fill(gtx, th.C.Hover(), r, radius)
			if edge.A == 0 {
				border = th.C.Accent
			}
		}
		kit.Outline(gtx, border, r, radius, gtx.Dp(1))
		if edge.A > 0 {
			kit.Fill(gtx, edge, image.Rect(0, 0, gtx.Dp(3), dims.Size.Y), 0)
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// recentView is .history-section.
func (u *ui) recentView(gtx C) D {
	h := &u.ops.recent
	th, tr := u.th, u.tr
	header := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "history", 15, th.C.Text) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, th.Label(15, th.C.Text, tr.T("recentHistory.title")).Bold().Layout),
			layout.Rigid(th.Button(&h.viewAll, kit.Ghost, tr.T("recentHistory.viewAll")).WithIcon("arrow-right-to-line").Smaller().Layout),
		)
	}
	rows := []layout.Widget{header, th.Rule}
	if len(h.rows) == 0 {
		rows = append(rows, func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return th.Label(13, th.C.Muted, tr.T("recentHistory.empty")).Aligned(text.Middle).Wrapped(3).Layout(gtx)
			})
		})
	}
	for _, r := range h.rows {
		rows = append(rows, func(gtx C) D {
			return th.Tip(&r.tip, tr.T("recentHistory.clickToView")).Layout(gtx, func(gtx C) D { return u.recentRowView(gtx, r) })
		})
	}
	return th.Card(gtx, 12, func(gtx C) D { return u.rows(gtx, 8, rows...) })
}

// recentRowView is .history-item: the date, the operation, how it went, the
// object, what it read, and to how many targets and in how long.
func (u *ui) recentRowView(gtx C, r *recentRow) D {
	th, tr := u.th, u.tr
	fill := th.C.Bg
	if !r.ok {
		fill = kit.Mix(th.C.Bad, fill, 0.1)
	}
	status, colour := "circle-check", th.C.Good
	if !r.ok {
		status, colour = "circle-x", th.C.Bad
	}
	name := r.oid
	if n := u.mib.byOID[strings.TrimSuffix(r.oid, ".0")]; n != nil {
		name = n.Name
	} else if n := u.mib.byOID[r.oid]; n != nil {
		name = n.Name
	}
	value := r.value
	if r.found != "" {
		value = tr.T("recentHistory.nResults", "count", r.found)
	}
	// The washes are the stylesheet's, mixed over the row as it mixes them.
	box := func(bg, edge color.NRGBA, w layout.Widget) func(C) D {
		return func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 7, Right: 7, Top: 2, Bottom: 2}.Layout(gtx, w)
			call := m.Stop()
			r := image.Rectangle{Max: dims.Size}
			kit.Fill(gtx, bg, r, gtx.Dp(3))
			if edge.A > 0 {
				kit.Outline(gtx, edge, r, gtx.Dp(3), gtx.Dp(1))
			}
			call.Add(gtx.Ops)
			return dims
		}
	}
	pill := func(glyph, text string) func(C) D {
		return box(kit.Mix(th.C.Text, fill, 0.05), color.NRGBA{}, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 12, th.C.TextLight) }),
				layout.Rigid(layout.Spacer{Width: 3}.Layout),
				layout.Rigid(th.Label(12, th.C.TextLight, text).Layout),
			)
		})
	}
	return u.pressable(gtx, &r.click, fill, u.opColour(r.op), func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Left: 12, Right: 10, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
			parts := []func(C) D{
				th.Label(12, th.C.Muted, r.when).Layout,
				func(gtx C) D { return u.opBadge(gtx, r.op, fill) },
				func(gtx C) D { return icon.Layout(gtx, status, 14, colour) },
				box(kit.Mix(th.C.Accent, fill, 0.08), color.NRGBA{}, th.Code(unit.Sp(th.TextSize-1), th.C.Accent, name).Medium().Layout),
			}
			if value != "" {
				parts = append(parts, box(kit.Mix(th.C.Accent, fill, 0.1), kit.Mix(th.C.Accent, fill, 0.3),
					th.Label(13, th.C.Accent, "→ "+value).Bold().Layout))
			}
			meta := []func(C) D{pill("target", strconv.Itoa(r.targets))}
			if r.by != "" {
				meta = append([]func(C) D{th.Label(12, th.C.TextLight, u.person(r.by)).Layout}, meta...)
			}
			if r.duration != 0 {
				meta = append(meta, pill("timer", strconv.FormatInt(r.duration, 10)+"ms"))
			}
			// The targets and the time are kept to the right, as
			// .history-meta's margin-left: auto keeps them.
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					dims := kit.Flow(gtx, 10, parts...)
					dims.Size.X = gtx.Constraints.Max.X
					return dims
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 8, meta...) }),
			)
		})
	})
}
