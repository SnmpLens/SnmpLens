package native

import (
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"SnmpLens/internal/native/icon"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/storage"
)

// sessionAlerts is AlertTimeline's list: the threshold and reachability events
// the journal holds for a session, newest first, the newest page read when
// the card is first drawn and what is journalled after added as it comes.
type sessionAlerts struct {
	asked bool
	items []events.Event
}

// What the timeline keeps and lists: far more than anyone reads, and a
// ceiling all the same, since event:new comes at the network's rate.
const (
	maxIncidents = 500
	maxListed    = 12
)

// isIncident is whether an event belongs on a session's timeline.
func isIncident(e events.Event) bool {
	return e.SessionID != "" && (e.Category == "threshold" || e.Category == "reachability")
}

// incidentsLoad asks the journal for a card's incidents, once.
func (u *ui) incidentsLoad(id string, c *sessionCard) {
	if c.alerts.asked {
		return
	}
	c.alerts.asked = true
	go func() {
		page, err := u.app.EventsQuery(events.Filter{SessionID: id, Categories: []string{"threshold", "reachability"}, Limit: 50})
		if err != nil {
			return
		}
		u.m.post(func() {
			// What arrived while the page was read stays first.
			seen := map[string]bool{}
			for _, e := range c.alerts.items {
				seen[e.ID] = true
			}
			for _, e := range page.Items {
				if !seen[e.ID] {
					c.alerts.items = append(c.alerts.items, e)
				}
			}
			c.alerts.items = c.alerts.items[:min(len(c.alerts.items), maxIncidents)]
		})
	}()
}

// incidentsArrived adds what the journal wrote to the cards it is about.
func (u *ui) incidentsArrived(in []events.Event) {
	for _, e := range in {
		if !isIncident(e) {
			continue
		}
		c := u.monitor.cards[e.SessionID]
		if c == nil || !c.alerts.asked {
			continue
		}
		c.alerts.items = append([]events.Event{e}, c.alerts.items...)
		c.alerts.items = c.alerts.items[:min(len(c.alerts.items), maxIncidents)]
	}
}

// alertTimeline draws .alerts: the openings marked along the time the
// session's readings span, and the newest incidents listed.
func (u *ui) alertTimeline(gtx C, s storage.Session, c *sessionCard, all map[string][]point) D {
	items := c.alerts.items
	if len(items) == 0 {
		return D{}
	}
	th, tr := u.th, u.tr
	col := th.C
	labels := targetLabels(u.monitor.book)
	var first, last time.Time
	for _, ps := range all {
		if len(ps) == 0 {
			continue
		}
		if first.IsZero() || ps[0].at.Before(first) {
			first = ps[0].at
		}
		if ps[len(ps)-1].at.After(last) {
			last = ps[len(ps)-1].at
		}
	}
	strip := func(gtx C) D {
		size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(14))
		bar := image.Rect(0, size.Y/2-gtx.Dp(1), size.X, size.Y/2+gtx.Dp(1))
		paint.FillShape(gtx.Ops, col.Border, clip.Rect(bar).Op())
		if first.IsZero() {
			return D{Size: size}
		}
		span := last.Sub(first)
		if span <= 0 {
			span = time.Millisecond
		}
		for _, e := range items {
			if e.State == "resolved" {
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, e.Ts)
			if err != nil {
				continue
			}
			frac := min(1, max(0, float64(at.Sub(first))/float64(span)))
			x := int(frac * float64(size.X-gtx.Dp(3)))
			paint.FillShape(gtx.Ops, col.Warn, clip.UniformRRect(image.Rect(x, 0, x+gtx.Dp(3), size.Y), gtx.Dp(1)).Op(gtx.Ops))
		}
		return D{Size: size}
	}
	rows := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, col.Warn) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(13, col.Text, tr.T("monitor.alertsTitle", "count", len(items))).Bold().Layout),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(strip),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
	}
	for _, e := range items[:min(len(items), maxListed)] {
		e := e
		resolved := e.State == "resolved"
		textCol, glyph, glyphCol := col.Text, "triangle-alert", col.Warn
		if resolved {
			textCol, glyph, glyphCol = col.Muted, "check", col.Good
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
				who := "—"
				if e.Source != "" {
					who = u.anon.shownTarget(labels, e.Source)
				}
				fixed := func(w unit.Dp, wd layout.Widget) layout.FlexChild {
					return layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
						return wd(gtx)
					})
				}
				oid := func(gtx C) D { return D{} }
				if e.OID != "" {
					oid = th.Code(11, col.OID, u.eventOID(e).name).Layout
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					fixed(150, th.Label(12, col.Muted, eventTime(e.Ts)).Layout),
					fixed(140, th.Label(12, textCol, who).Layout),
					fixed(160, oid),
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 12, glyphCol) }),
							layout.Rigid(layout.Spacer{Width: 5}.Layout),
							layout.Flexed(1, th.Label(12, textCol, u.eventTitle(e)).Layout),
						)
					}),
				)
			})
		}))
	}
	if len(items) > maxListed {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 4}.Layout(gtx, th.Label(12, col.Muted, tr.T("monitor.alertsMore", "count", len(items)-maxListed)).Layout)
		}))
	}
	return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
		return recordCard(gtx, col.Bg, col.Border)(layout.UniformInset(10).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}))
	})
}
