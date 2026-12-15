package native

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// monitorChartHeight is the height of one OID's chart.
const monitorChartHeight = 220

// monitorPage is MonitorPanel.svelte: the form, then a card per session, the
// whole page scrolling as one.
func (u *ui) monitorPage(gtx C, f frame) D {
	u.monitorUpdate(gtx, f)
	p := &u.monitor
	items := []layout.Widget{func(gtx C) D { return u.monitorForm(gtx, f) }}
	if len(f.monitor) == 0 {
		items = append(items, u.monitorEmpty)
	}
	for _, s := range f.monitor {
		items = append(items, func(gtx C) D { return u.sessionCardView(gtx, f, s) })
	}
	return layout.Inset{Top: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
		return material.List(u.th.Material(), &p.list).Layout(gtx, len(items), func(gtx C, i int) D {
			return layout.Inset{Bottom: 12, Right: 6}.Layout(gtx, items[i])
		})
	})
}

func (u *ui) monitorEmpty(gtx C) D {
	th, tr := u.th, u.tr
	return th.Card(gtx, 28, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Center.Layout(gtx, th.Label(14, th.C.TextLight, tr.T("monitor.empty")).Layout)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Center.Layout(gtx, th.Label(12, th.C.Muted, tr.T("monitor.emptyHint")).Layout)
			}),
		)
	})
}

// monitorForm is .setup-form.
func (u *ui) monitorForm(gtx C, f frame) D {
	p := &u.monitor
	th, tr := u.th, u.tr
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	return th.Card(gtx, 14, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return u.inline(gtx, tr.T("monitor.nameLabel"), th.Field(&p.name, tr.T("monitor.namePlaceholder")).Layout)
			}),
			gap,
			layout.Rigid(func(gtx C) D { return u.inlineTop(gtx, tr.T("monitor.oidLabel"), 8, u.pollOIDRows) }),
			gap,
			layout.Rigid(func(gtx C) D { return u.inlineTop(gtx, tr.T("monitor.targetsToWatch"), 3, u.targetChips) }),
			gap,
			layout.Rigid(func(gtx C) D { return u.pollControls(gtx, f) }),
		)
	})
}

// inlineTop is inline for what is several rows high: the label beside the
// first, down by drop.
func (u *ui) inlineTop(gtx C, label string, drop unit.Dp, w layout.Widget) D {
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(90)
			return layout.Inset{Top: drop, Right: 10}.Layout(gtx, u.th.Label(13, u.th.C.TextLight, label).Layout)
		}),
		layout.Flexed(1, w),
	)
}

// pollOIDRows are .oid-rows: an OID per row with its band, and the button
// adding one.
func (u *ui) pollOIDRows(gtx C) D {
	p := &u.monitor
	th, tr := u.th, u.tr
	c := th.C
	var rows []layout.FlexChild
	for _, o := range p.oids {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Field(&o.ed, tr.T("monitor.oidPlaceholder")).Code().Layout),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D {
						return th.Tip(&o.bandTip, tr.T("monitor.thresholdsHint")).Layout(gtx,
							th.Button(&o.band, kit.Ghost, tr.T("monitor.thresholds")).WithIcon("triangle-alert").Smaller().On(o.threshold() != nil).Layout)
					}),
					layout.Rigid(func(gtx C) D {
						if len(p.oids) < 2 {
							return D{}
						}
						return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D {
							return th.Tip(&o.removeTip, tr.T("common.remove")).Layout(gtx, func(gtx C) D {
								return u.smallIcon(gtx, &o.remove, "trash-2", c.Muted)
							})
						})
					}),
				)
			})
		}))
		if o.bandOpen {
			rows = append(rows, layout.Rigid(func(gtx C) D { return u.bandEditor(gtx, o) }))
		}
	}
	rows = append(rows,
		layout.Rigid(func(gtx C) D {
			return th.Button(&p.addOID, kit.Ghost, tr.T("monitor.addOid")).WithIcon("plus").Smaller().Off(len(p.oids) >= maxPollOIDs).Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: 4}.Layout),
		layout.Rigid(th.Label(12, c.Muted, tr.T("monitor.multiOidHint")).Wrapped(2).Layout),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// bandEditor is .threshold-editor: the band an OID is watched with.
func (u *ui) bandEditor(gtx C, o *pollOID) D {
	th, tr := u.th, u.tr
	c := th.C
	field := func(label string, ed *widget.Editor, w unit.Dp, unitText string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 12}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(12, c.TextLight, label).Layout),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
						return th.Field(ed, "").Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						if unitText == "" {
							return D{}
						}
						return layout.Inset{Left: 4}.Layout(gtx, th.Label(12, c.Muted, unitText).Layout)
					}),
				)
			})
		})
	}
	return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
		m := recordCard(gtx, kit.Mix(c.Warn, c.Card, 0.08), kit.Mix(c.Warn, c.Card, 0.35))
		dims := layout.UniformInset(10).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return kit.Flow(gtx, 8,
						func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								field(tr.T("monitor.minLabel"), &o.min, 90, ""),
								field(tr.T("monitor.maxLabel"), &o.max, 90, ""),
								field(tr.T("monitor.thresholdFor"), &o.forSeconds, 70, "s"),
							)
						},
						th.Button(&o.clear, kit.Ghost, tr.T("common.clear")).Smaller().Layout,
					)
				}),
				layout.Rigid(layout.Spacer{Height: 6}.Layout),
				layout.Rigid(th.Label(12, c.Muted, tr.T("monitor.thresholdExplain")).Wrapped(3).Layout),
			)
		})
		return m(dims)
	})
}

// targetChips is .target-chips: the enabled targets, each on or left out,
// and the button that takes them all or none.
func (u *ui) targetChips(gtx C) D {
	p := &u.monitor
	th, tr := u.th, u.tr
	c := th.C
	avail := p.available()
	if len(avail) == 0 {
		return th.Label(12, c.Muted, tr.T("monitor.configureTarget")).Layout(gtx)
	}
	var chips []func(C) D
	for _, t := range avail {
		label := t.Address
		if t.Label != "" {
			label = t.Label
		}
		on := !p.excluded[t.Address]
		var check func(C) D
		if on {
			check = func(gtx C) D { return icon.Layout(gtx, "check", 12, c.Accent) }
		}
		chips = append(chips, func(gtx C) D { return u.chip(gtx, p.chips[t.Address], label, on, color.NRGBA{}, false, check) })
	}
	all := tr.T("monitor.targetsNone")
	if len(p.selected()) < len(avail) {
		all = tr.T("monitor.targetsAll")
	}
	chips = append(chips, th.Button(&p.allOrNone, kit.Ghost, all).Smaller().Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 6, chips...) }),
		layout.Rigid(func(gtx C) D {
			if !p.ownIDs {
				return D{}
			}
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "key-round", 12, c.Muted) }),
					layout.Rigid(layout.Spacer{Width: 5}.Layout),
					layout.Flexed(1, th.Label(12, c.Muted, tr.T("profiles.monitorOwnIdentity")).Wrapped(2).Layout),
				)
			})
		}),
	)
}

// pollControls is .form-row: the version, the interval, Start, and Stop All
// while anything polls.
func (u *ui) pollControls(gtx C, f frame) D {
	p := &u.monitor
	th, tr := u.th, u.tr
	c := th.C
	intervals := make([]string, len(pollIntervals))
	for i, ms := range pollIntervals {
		intervals[i] = strconv.Itoa(ms/1000) + "s"
	}
	anyRunning := false
	for _, s := range f.monitor {
		anyRunning = anyRunning || f.running[s.ID]
	}
	labelled := func(label string, w layout.Widget) func(C) D {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.TextLight, label).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(w),
			)
		}
	}
	parts := []func(C) D{
		func(gtx C) D {
			return th.Tip(&p.versionTip, tr.T("profiles.monitorVersionHint")).Layout(gtx,
				labelled(tr.T("monitor.versionLabel"), th.Select(&p.version, pollVersions...).Wide(100).Layout))
		},
		labelled(tr.T("monitor.intervalLabel"), th.Select(&p.interval, intervals...).Wide(100).Layout),
		th.Button(&p.start, kit.Primary, tr.T("monitor.startPolling")).WithIcon("play").Off(p.starting).Layout,
	}
	if anyRunning {
		parts = append(parts, th.Button(&p.stopAll, kit.Danger, tr.T("monitor.stopAll")).WithIcon("square").Layout)
	}
	return kit.Flow(gtx, 12, parts...)
}

// sessionCardView is .session-card.
func (u *ui) sessionCardView(gtx C, f frame, s storage.Session) D {
	p := &u.monitor
	card := p.card(s.ID)
	th := u.th
	byOID := f.all[s.ID]
	running := f.running[s.ID]
	var parts []layout.FlexChild
	parts = append(parts, layout.Rigid(func(gtx C) D { return u.sessionHeader(gtx, s, card, byOID, running) }))
	if o, ok := overrunOf(f, s.ID); ok {
		parts = append(parts, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.overrunBanner(gtx, o, &card.accept, &card.acceptTip) })
		}))
	}
	if !card.collapsed {
		if card.statsOpen && card.stats != nil {
			parts = append(parts, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.statsPanel(gtx, *card.stats) })
			}))
		}
		parts = append(parts, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
				if card.view.Selected == viewTable {
					return u.sessionTable(gtx, s, card, byOID)
				}
				return u.sessionCharts(gtx, s, card, byOID)
			})
		}))
	}
	return th.Card(gtx, 14, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...) })
}

// sessionHeader is .session-header: what the session is on the left, what
// can be done with it on the right.
func (u *ui) sessionHeader(gtx C, s storage.Session, card *sessionCard, byOID map[string][]point, running bool) D {
	th, tr := u.th, u.tr
	c := th.C
	oids := sessionOIDs(s)
	names := make([]string, len(oids))
	for i, o := range oids {
		names[i] = u.oidShownFor(o).name
	}
	chevron := "chevron-down"
	if card.collapsed {
		chevron = "chevron-right"
	}
	info := []func(C) D{
		func(gtx C) D { return u.smallIcon(gtx, &card.collapse, chevron, c.TextLight) },
	}
	if s.Name != "" {
		info = append(info, th.Label(14, c.Text, s.Name).Bold().Layout)
	}
	info = append(info,
		func(gtx C) D {
			col, size := c.Text, unit.Sp(14)
			if s.Name != "" {
				col, size = c.Muted, 12
			}
			return th.Tip(&card.oidTip, strings.Join(oids, "\n")).Layout(gtx, th.Code(size, col, strings.Join(names, ", ")).Layout)
		},
		func(gtx C) D {
			return th.Tip(&card.copyTip, tr.T("common.copy")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &card.copyOID, "copy", c.Muted) })
		},
		func(gtx C) D {
			if running {
				return u.pill(gtx, tr.T("monitor.running"), c.Good, kit.Mix(c.Good, c.Card, 0.15))
			}
			return u.pill(gtx, tr.T("monitor.stopped"), c.Muted, kit.Mix(c.Muted, c.Card, 0.15))
		},
		th.Label(12, c.Muted, fmt.Sprintf("%s / %s / %s", s.SnmpVersion, tr.T("app.status.targets", "count", len(s.Targets)), cadence(s.IntervalMs))).Layout,
		th.Label(12, c.Muted, tr.T("monitor.dataPoints", "count", pointCount(byOID))).Layout,
	)
	if n := len(s.Thresholds); n > 0 {
		info = append(info, func(gtx C) D {
			return th.Tip(&card.thTip, u.describeThresholds(s)).Layout(gtx, func(gtx C) D {
				return u.pill(gtx, fmt.Sprintf("%s (%d)", tr.T("monitor.thresholdsBadge"), n), c.Warn, kit.Mix(c.Warn, c.Card, 0.15))
			})
		})
	}
	var actions []func(C) D
	if !card.collapsed {
		actions = append(actions, th.Segmented(&card.view, tr.T("monitor.graph"), tr.T("monitor.table")).Layout)
		if card.view.Selected == viewGraph {
			actions = append(actions, th.Segmented(&card.mode, tr.T("monitor.raw"), tr.T("monitor.delta"), tr.T("monitor.rate"), tr.T("monitor.latency")).Layout)
		}
	}
	if running {
		actions = append(actions, th.Button(&card.stop, kit.Secondary, tr.T("common.stop")).Smaller().Off(card.busy).Layout)
	} else {
		actions = append(actions, th.Button(&card.resume, kit.Secondary, tr.T("monitor.resume")).Smaller().Off(card.busy).Layout)
	}
	actions = append(actions,
		th.Button(&card.remove, kit.Danger, tr.T("monitor.remove")).Smaller().Off(card.busy).Layout,
		th.Button(&card.statsBtn, kit.Secondary, tr.T("monitor.stats")).Smaller().On(card.statsOpen).Layout,
	)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			dims := kit.Flow(gtx, 10, info...)
			dims.Size.X = gtx.Constraints.Max.X
			return dims
		}),
		layout.Rigid(layout.Spacer{Width: 10}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(620))
			return kit.Flow(gtx, 6, actions...)
		}),
	)
}

// describeThresholds is the band badge's tooltip: one line per OID.
func (u *ui) describeThresholds(s storage.Session) string {
	var lines []string
	for _, oid := range sessionOIDs(s) {
		t := s.Thresholds[oid]
		if t == nil {
			continue
		}
		var parts []string
		if t.Min != nil {
			parts = append(parts, "min "+trim(*t.Min))
		}
		if t.Max != nil {
			parts = append(parts, "max "+trim(*t.Max))
		}
		if t.ForSeconds > 0 {
			parts = append(parts, strconv.Itoa(t.ForSeconds)+"s")
		}
		lines = append(lines, u.oidShownFor(oid).name+" : "+cmpOr(strings.Join(parts, " · "), "—"))
	}
	return strings.Join(lines, "\n")
}

// overrunBanner is .overrun-banner: a session that cannot keep its cadence,
// and the button that keeps it anyway.
func (u *ui) overrunBanner(gtx C, o monitor.Overrun, accept *widget.Clickable, tip *kit.Tip) D {
	th, tr := u.th, u.tr
	c := th.C
	body := tr.T("monitor.overrunBody", "interval", cadence(o.IntervalMs), "cycle", cadence(o.CycleMs), "effective", cadence(o.EffectiveMs))
	if o.Accepted {
		body = tr.T("monitor.overrunAccepted", "interval", cadence(o.IntervalMs), "cycle", cadence(o.CycleMs))
	}
	m := recordCard(gtx, kit.Mix(c.Warn, c.Card, 0.12), kit.Mix(c.Warn, c.Card, 0.45))
	dims := layout.UniformInset(10).Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, c.Warn) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, c.Text, tr.T("monitor.overrunTitle")).Bold().Layout),
					layout.Rigid(th.Label(12, c.TextLight, body).Wrapped(3).Layout),
				)
			}),
			layout.Rigid(func(gtx C) D {
				if o.Accepted {
					return D{}
				}
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
					return th.Tip(tip, tr.T("monitor.overrunAcceptHint")).Layout(gtx, th.Button(accept, kit.Secondary, tr.T("monitor.overrunAccept")).Smaller().Layout)
				})
			}),
		)
	})
	return m(dims)
}

// statsPanel is .stats-panel: what MonitorGetStats counted over the whole
// history.
func (u *ui) statsPanel(gtx C, st storage.SessionStats) D {
	th, tr := u.th, u.tr
	c := th.C
	orDash := func(v *float64, f func(float64) string) string {
		if v == nil {
			return "—"
		}
		return f(*v)
	}
	minute := func(ts string) string { return ts[:min(len(ts), 16)] }
	items := [][2]string{
		{tr.T("monitor.statsTotalPoints"), strconv.Itoa(st.TotalPoints)},
		{tr.T("monitor.statsDateRange"), minute(st.FirstTimestamp) + " — " + minute(st.LastTimestamp)},
		{tr.T("monitor.statsMinValue"), orDash(st.MinValue, trim)},
		{tr.T("monitor.statsMaxValue"), orDash(st.MaxValue, trim)},
		{tr.T("monitor.statsAvgValue"), orDash(st.AvgValue, func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) })},
		{tr.T("monitor.statsAvgLatency"), orDash(st.AvgLatency, func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + " ms" })},
		{tr.T("monitor.statsErrorCount"), strconv.Itoa(st.ErrorCount)},
	}
	m := recordCard(gtx, c.Cell, c.Border)
	dims := layout.UniformInset(10).Layout(gtx, func(gtx C) D {
		// .stats-grid: as many columns of at least 360 dp as fit, the date
		// range being one of them.
		cols := max(1, gtx.Constraints.Max.X/gtx.Dp(360))
		var rows []layout.FlexChild
		for at := 0; at < len(items); at += cols {
			var cells []layout.FlexChild
			for i := at; i < at+cols; i++ {
				if i >= len(items) {
					cells = append(cells, layout.Flexed(1, func(gtx C) D { return D{} }))
					continue
				}
				it := items[i]
				cells = append(cells, layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(th.Label(12, c.Muted, it[0]).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, th.Code(12, c.Text, it[1]).Layout),
					)
				}))
			}
			if at > 0 {
				rows = append(rows, layout.Rigid(layout.Spacer{Height: 6}.Layout))
			}
			rows = append(rows, layout.Rigid(func(gtx C) D { return layout.Flex{}.Layout(gtx, cells...) }))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
	return m(dims)
}

// sessionCharts draws a chart per OID, a line per target, in the reading the
// mode picks.
func (u *ui) sessionCharts(gtx C, s storage.Session, card *sessionCard, byOID map[string][]point) D {
	th := u.th
	c := th.C
	oids := sessionOIDs(s)
	labels := targetLabels(u.monitor.book)
	var rows []layout.FlexChild
	for i, oid := range oids {
		if len(oids) > 1 {
			shown := u.oidShownFor(oid)
			rows = append(rows, layout.Rigid(func(gtx C) D {
				top := unit.Dp(0)
				if i > 0 {
					top = 12
				}
				return layout.Inset{Top: top, Bottom: 4}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "route", 12, c.Muted) }),
						layout.Rigid(layout.Spacer{Width: 5}.Layout),
						layout.Rigid(th.Label(12, c.TextLight, shown.name).Bold().Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Code(11, c.Muted, oid).Layout),
					)
				})
			}))
		}
		st := card.charts[oid]
		if st == nil {
			st = &chartState{}
			card.charts[oid] = st
		}
		lines := u.monitorLines(s, oid, byOID[oid], card.mode.Selected, labels)
		var bands []*storage.Thresholds
		if th := s.Thresholds[oid]; th != nil && card.mode.Selected == modeRaw {
			bands = append(bands, th)
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(monitorChartHeight)))
			u.plot(gtx, st, lines, bands, chartWindow)
			return D{Size: gtx.Constraints.Max}
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// monitorLines are an OID's readings as one line per target, in the order
// the targets first answered — seriesPlan's rule — coloured by that order.
func (u *ui) monitorLines(s storage.Session, oid string, ps []point, mode int, labels map[string]string) []line {
	var order []string
	byTarget := map[string][]point{}
	for _, p := range ps {
		if _, seen := byTarget[p.target]; !seen {
			order = append(order, p.target)
		}
		byTarget[p.target] = append(byTarget[p.target], p)
	}
	if len(order) == 0 {
		order = s.Targets
	}
	obj, _ := u.names.of(oid)
	typ := ""
	if len(ps) > 0 {
		typ = ps[len(ps)-1].typ
	}
	var format func(float64) string
	switch mode {
	case modeRate:
		format = formatter(obj, typ, "", true)
	case modeLatency:
		format = func(v float64) string { return trim(v) + " ms" }
	case modeDelta:
		format = trim
	default:
		format = formatter(obj, typ, "", false)
	}
	lines := make([]line, 0, len(order))
	for i, t := range order {
		l := line{label: cmpOr(labels[t], t), colour: palette[i%len(palette)], format: format}
		for _, p := range byTarget[t] {
			var v *float64
			if p.err == "" {
				switch mode {
				case modeRaw:
					v = p.value
				case modeDelta:
					v = p.delta
				case modeRate:
					v = p.rate
				case modeLatency:
					lat := float64(p.latency)
					v = &lat
				}
			}
			l.points = append(l.points, sample{p.at, v})
		}
		lines = append(lines, l)
	}
	return lines
}

// sessionTable is the Table view: the newest hundred readings.
func (u *ui) sessionTable(gtx C, s storage.Session, card *sessionCard, byOID map[string][]point) D {
	th, tr := u.th, u.tr
	c := th.C
	rows, rowOIDs := card.tableRows(byOID)
	labels := targetLabels(u.monitor.book)
	multi := len(sessionOIDs(s)) > 1
	cols := []kit.TableColumn{
		{Title: tr.T("monitor.tableTime"), Width: 100, Mono: true},
		{Title: tr.T("monitor.tableTarget"), Width: 150},
		{Title: tr.T("monitor.tableValue"), Width: 130, Mono: true},
		{Title: tr.T("monitor.tableDelta"), Width: 110, Mono: true},
		{Title: tr.T("monitor.tableRate"), Width: 110, Mono: true},
		{Title: tr.T("monitor.tableLatency"), Width: 100, Mono: true},
		{Title: tr.T("monitor.tableError"), Width: 200, Grow: 1},
	}
	if multi {
		cols = append(cols[:2:2], append([]kit.TableColumn{{Title: tr.T("common.oid"), Width: 170, Mono: true}}, cols[2:]...)...)
	}
	num := func(v *float64, f func(float64) string) string {
		if v == nil {
			return "-"
		}
		return f(*v)
	}
	text := func(i, col int) string {
		p := rows[i]
		cells := []string{
			p.at.Local().Format(time.TimeOnly),
			cmpOr(labels[p.target], p.target),
			num(p.value, trim),
			num(p.delta, trim),
			num(p.rate, func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }),
			strconv.Itoa(p.latency),
			p.err,
		}
		if multi {
			cells = append(cells[:2:2], append([]string{u.oidShownFor(rowOIDs[i]).name}, cells[2:]...)...)
		}
		return cells[col]
	}
	model := kit.TableModel{
		Columns: cols,
		Rows:    len(rows),
		Version: card.version,
		Key:     func(i int) any { return fmt.Sprint(rows[i].at.UnixNano(), rows[i].target, rowOIDs[i]) },
		Text:    text,
		SortKey: func(i, col int) string {
			if col == 0 {
				return strconv.FormatInt(rows[i].at.UnixNano(), 10)
			}
			return text(i, col)
		},
		Tint: func(i int) (color.NRGBA, bool) {
			if rows[i].err != "" {
				return kit.Mix(c.Bad, c.Card, 0.1), true
			}
			return color.NRGBA{}, false
		},
	}
	total := pointCount(byOID)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(320)))
			th.Table(&card.table, model).Layout(gtx)
			return D{Size: gtx.Constraints.Max}
		}),
		layout.Rigid(func(gtx C) D {
			if total <= 100 {
				return D{}
			}
			return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, c.Muted, tr.T("monitor.showingLast", "count", total)).Layout)
		}),
	)
}

// recordCard draws a box of fill edged in edge behind what is laid out after
// it is called: hand it the dimensions of what was laid out.
func recordCard(gtx C, fill, edge color.NRGBA) func(D) D {
	m := op.Record(gtx.Ops)
	return func(dims D) D {
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		kit.Fill(gtx, fill, r, gtx.Dp(6))
		kit.Outline(gtx, edge, r, gtx.Dp(6), gtx.Dp(1))
		call.Add(gtx.Ops)
		return dims
	}
}
