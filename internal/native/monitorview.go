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

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// monitorPage is MonitorPanel.svelte: the form, then a card per session, the
// whole page scrolling as one; or the chart put full screen; and the
// channels dialog over it.
func (u *ui) monitorPage(gtx C, f frame) D {
	u.monitorUpdate(gtx, f)
	u.channelsUpdate(gtx, f)
	p := &u.monitor
	defer u.persistMonitor(gtx, f)
	if p.full != nil {
		if d, ok := u.fullChart(gtx, f); ok {
			return d
		}
		p.full = nil
	}
	gap := func(w layout.Widget) layout.Widget {
		return func(gtx C) D { return layout.Inset{Bottom: 12}.Layout(gtx, w) }
	}
	items := []layout.Widget{gap(func(gtx C) D { return u.monitorForm(gtx, f) })}
	of := []int{0} // the session each is of, and the one whose turn comes before any
	if len(f.monitor) == 0 {
		items = append(items, gap(u.monitorEmpty))
	}
	// A card is laid out in pieces, a chart each: the list lays out only those
	// on screen, and a session a preset bound polls a hundred readings — drawn
	// whole, the first frame of the tab cost 190 MB, and every frame 40 more.
	for i, s := range f.monitor {
		pieces := u.sessionCardPieces(f, s)
		pieces[len(pieces)-1] = gap(pieces[len(pieces)-1])
		items = append(items, pieces...)
		for range pieces {
			of = append(of, i)
		}
	}
	d := layout.Inset{Top: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
		return material.List(u.th.Material(), &p.list).Layout(gtx, len(items), func(gtx C, i int) D {
			// Its readings, and those of the next one, which scrolling shows.
			if k := of[min(i, len(of)-1)]; k < len(f.monitor) {
				for _, s := range f.monitor[k:min(k+2, len(f.monitor))] {
					u.m.want(s.ID)
				}
			}
			return layout.Inset{Right: 6}.Layout(gtx, items[i])
		})
	})
	u.channelsView(gtx, f)
	u.calcView(gtx, u.monitor.calc)
	return d
}

// fullChart draws the chart put full screen over the whole page, as the
// webview's .chart-shell.fullscreen covers the window; its button or Escape
// brings it back. It is false when that chart is no longer drawn.
func (u *ui) fullChart(gtx C, f frame) (D, bool) {
	p := &u.monitor
	s, ok := sessionOf(f, p.fullID)
	c := p.cards[p.fullID]
	if !ok || c == nil {
		return D{}, false
	}
	u.m.want(s.ID)
	var found *chartView
	var ch shownChart
	var sc *scope
	for _, lc := range u.liveCharts(s, c, f.all[s.ID]) {
		if c.views[lc.key] == p.full {
			found, ch, sc = p.full, lc.ch(), &c.live
		}
	}
	if found == nil && c.hist.info != nil {
		for _, oid := range s.Series() {
			if c.views["hist|"+oid] == p.full {
				found, ch, sc = p.full, u.historyLines(s, c, oid, f.all[s.ID], c.mode.Selected), &c.past
			}
		}
	}
	if found == nil {
		return D{}, false
	}
	return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return u.th.Card(gtx, 14, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return u.monitorChart(gtx, c, found, sc, ch)
		})
	}), true
}

func (u *ui) monitorEmpty(gtx C) D {
	th, tr := u.th, u.tr
	hint := tr.T("monitor.emptyHint")
	if !u.may(accounts.Operator) {
		hint = tr.T("native.monitor.theyStart")
	}
	return th.Card(gtx, 28, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Center.Layout(gtx, th.Label(14, th.C.TextLight, tr.T("monitor.empty")).Layout)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Center.Layout(gtx, th.Label(12, th.C.Muted, hint).Layout)
			}),
		)
	})
}

// monitorForm is .setup-form; for whoever starts no session, what their own desktop
// is told is left of it.
func (u *ui) monitorForm(gtx C, f frame) D {
	p := &u.monitor
	th, tr := u.th, u.tr
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	// .notification-options: what the desktop is told of an alert.
	told := func(gtx C) D {
		return kit.Flow(gtx, 18,
			th.Checkbox(&p.sysNotify, tr.T("monitor.systemNotifications")).Layout,
			th.Checkbox(&p.alertSound, tr.T("monitor.alertSound")).Layout,
		)
	}
	if !u.may(accounts.Operator) {
		return th.Card(gtx, 14, told)
	}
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
			gap,
			layout.Rigid(told),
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
					layout.Rigid(func(gtx C) D { return u.bandButton(gtx, &o.pollBand) }),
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
			rows = append(rows, layout.Rigid(func(gtx C) D { return u.bandEditor(gtx, &o.pollBand) }))
		}
	}
	for _, v := range p.calcs {
		rows = append(rows, layout.Rigid(func(gtx C) D { return u.calcRow(gtx, v) }))
		if v.bandOpen {
			rows = append(rows, layout.Rigid(func(gtx C) D { return u.bandEditor(gtx, &v.pollBand) }))
		}
	}
	rows = append(rows,
		layout.Rigid(func(gtx C) D {
			return kit.Flow(gtx, 8,
				th.Button(&p.addOID, kit.Ghost, tr.T("monitor.addOid")).WithIcon("plus").Smaller().Off(len(p.oids) >= maxPollOIDs).Layout,
				func(gtx C) D {
					return th.Tip(&p.addCalcTip, tr.T("native.calc.addHint")).Layout(gtx,
						th.Button(&p.addCalc, kit.Ghost, tr.T("native.calc.add")).WithIcon("zap").Smaller().Off(len(p.calcs) >= maxPollOIDs).Layout)
				},
			)
		}),
		layout.Rigid(layout.Spacer{Height: 4}.Layout),
		layout.Rigid(th.Label(12, c.Muted, tr.T("monitor.multiOidHint")).Wrapped(2).Layout),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// bandButton shows and hides a row's band, marked when it sets one.
func (u *ui) bandButton(gtx C, o *pollBand) D {
	return u.th.Tip(&o.bandTip, u.tr.T("monitor.thresholdsHint")).Layout(gtx,
		u.th.Button(&o.band, kit.Ghost, u.tr.T("monitor.thresholds")).WithIcon("triangle-alert").Smaller().On(o.threshold() != nil).Layout)
}

// bandEditor is .threshold-editor: the band a reading is watched with.
func (u *ui) bandEditor(gtx C, o *pollBand) D {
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
	labels := targetLabels(p.book)
	chosen := func(t string) bool { return !p.excluded[t] }
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.targetChooserView(gtx, &p.choose, p.book, p.addresses(), func(t string) string { return u.anon.shownTarget(labels, t) }, chosen)
		}),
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

// sessionCardPieces is .session-card, in the pieces the page's list lays out:
// the whole card when it shows no charts, else its head with the tiles, a
// piece per chart, and its foot with the alerts.
func (u *ui) sessionCardPieces(f frame, s storage.Session) []layout.Widget {
	p := &u.monitor
	card := p.card(s.ID)
	th := u.th
	byOID := f.all[s.ID]
	running := f.running[s.ID]
	u.incidentsLoad(s.ID, card)
	var parts []layout.FlexChild
	parts = append(parts, layout.Rigid(func(gtx C) D { return u.sessionHeader(gtx, s, card, byOID, running, f.waits[s.ID]) }))
	if o, ok := overrunOf(f, s.ID); ok {
		parts = append(parts, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.overrunBanner(gtx, o, &card.accept, &card.acceptTip) })
		}))
	}
	whole := func(gtx C) D {
		return th.Card(gtx, 14, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...) })
	}
	if card.collapsed {
		return []layout.Widget{whole}
	}
	if card.statsOpen && card.stats != nil {
		parts = append(parts, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.statsPanel(gtx, *card.stats) })
		}))
	}
	parts = append(parts,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.historyControls(gtx, card) })
		}),
		layout.Rigid(func(gtx C) D { return u.historyBlock(gtx, s, card, byOID) }),
	)
	if card.view.Selected == viewTable {
		parts = append(parts, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.sessionTable(gtx, s, card, byOID) })
		}))
		return []layout.Widget{whole}
	}
	tiles, charts := u.sessionCharts(s, card, byOID)
	parts = append(parts, layout.Rigid(func(gtx C) D { return layout.Inset{Top: 10}.Layout(gtx, tiles) }))
	pieces := []layout.Widget{func(gtx C) D {
		return th.CardPart(gtx, 14, kit.CardTop, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...) })
	}}
	for _, ch := range charts {
		pieces = append(pieces, func(gtx C) D { return th.CardPart(gtx, 14, kit.CardMiddle, ch) })
	}
	return append(pieces, func(gtx C) D {
		return th.CardPart(gtx, 14, kit.CardBottom, func(gtx C) D { return u.alertTimeline(gtx, s, card, byOID) })
	})
}

// sessionHeader is .session-header: what the session is on the left, what
// can be done with it on the right.
func (u *ui) sessionHeader(gtx C, s storage.Session, card *sessionCard, byOID map[string][]point, running, waits bool) D {
	th, tr := u.th, u.tr
	c := th.C
	oids := s.Series()
	names, tips := make([]string, len(oids)), make([]string, len(oids))
	for i, o := range oids {
		names[i], tips[i] = u.shownIn(s, o).name, o
		if c, ok := s.Calc(o); ok {
			tips[i] = names[i] + " = " + u.formulaShown(c.Formula)
		}
	}
	chevron := "chevron-down"
	if card.collapsed {
		chevron = "chevron-right"
	}
	read := tr.T("monitor.dataPoints", "count", pointCount(byOID))
	if waits {
		read = tr.T("common.loading")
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
			return th.Tip(&card.oidTip, strings.Join(tips, "\n")).Layout(gtx, th.Code(size, col, strings.Join(names, ", ")).Layout)
		},
		func(gtx C) D {
			return th.Tip(&card.copyTip, tr.T("common.copy")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &card.copyOID, "copy", c.Muted) })
		},
		func(gtx C) D { return u.askButton(gtx, &card.ask, &card.askTip) },
		func(gtx C) D {
			if running {
				return u.pill(gtx, tr.T("monitor.running"), c.Good, kit.Mix(c.Good, c.Card, 0.15))
			}
			return u.pill(gtx, tr.T("monitor.stopped"), c.Muted, kit.Mix(c.Muted, c.Card, 0.15))
		},
		th.Label(12, c.Muted, fmt.Sprintf("%s / %s / %s", s.SnmpVersion, tr.T("app.status.targets", "count", len(s.Targets)), cadence(s.IntervalMs))).Layout,
		th.Label(12, c.Muted, read).Layout,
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
			if len(oids) > 1 {
				actions = append(actions, th.Segmented(&card.layout, tr.T("monitor.layoutSeparate"), tr.T("monitor.layoutStacked")).Layout)
			}
			actions = append(actions,
				func(gtx C) D {
					return th.Tip(&card.chanTip, tr.T("monitor.channelsHintShort")).Layout(gtx,
						th.Button(&card.channels, kit.Secondary, tr.T("monitor.channels")).WithIcon("activity").Smaller().Layout)
				},
				func(gtx C) D {
					return th.Tip(&card.latTip, tr.T("monitor.latencyCompanionHint")).Layout(gtx,
						th.Button(&card.latencyBtn, kit.Secondary, "+ "+tr.T("monitor.latency")).Smaller().On(card.showLatency).Layout)
				},
			)
		}
	}
	switch {
	case !u.may(accounts.Operator):
	case running:
		actions = append(actions, th.Button(&card.stop, kit.Secondary, tr.T("common.stop")).Smaller().Off(card.busy).Layout)
	default:
		actions = append(actions, th.Button(&card.resume, kit.Secondary, tr.T("monitor.resume")).Smaller().Off(card.busy).Layout)
	}
	if u.may(accounts.Admin) {
		actions = append(actions, th.Button(&card.remove, kit.Danger, tr.T("monitor.remove")).Smaller().Off(card.busy).Layout)
	}
	actions = append(actions, th.Button(&card.statsBtn, kit.Secondary, tr.T("monitor.stats")).Smaller().On(card.statsOpen).Layout)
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
	for _, oid := range s.Series() {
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
		lines = append(lines, u.shownIn(s, oid).name+" : "+cmpOr(strings.Join(parts, " · "), "—"))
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
				if o.Accepted || !u.may(accounts.Operator) {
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

// sessionCharts is what a card draws under its history: the tiles, then a
// chart per OID, a line per target, in the reading the mode picks — each chart
// a piece of its own, with the OID's heading before it.
func (u *ui) sessionCharts(s storage.Session, card *sessionCard, byOID map[string][]point) (layout.Widget, []layout.Widget) {
	th, tr := u.th, u.tr
	oids := s.Series()
	stacked := len(oids) > 1 && card.layout.Selected == 1
	charts := u.liveCharts(s, card, byOID)
	card.liveKeys = card.liveKeys[:0]
	for _, lc := range charts {
		if lc.companion == "" {
			card.liveKeys = append(card.liveKeys, lc.key)
		}
	}
	tiles := func(gtx C) D {
		return u.metricTiles(gtx, card, u.tilesOf(s, card, byOID, oids, stacked), len(oids) > 1)
	}
	var pieces []layout.Widget
	for i, lc := range charts {
		var rows []layout.FlexChild
		if lc.oid != "" && len(oids) > 1 {
			rows = append(rows, layout.Rigid(func(gtx C) D { return u.oidFacet(gtx, s, lc.oid, true) }))
		}
		if lc.companion != "" {
			rows = append(rows, layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 12, Bottom: 4}.Layout(gtx, th.Label(12, th.C.TextLight, tr.T("monitor.latencyCompanion")).Bold().Layout)
			}))
		}
		top := unit.Dp(10)
		if i == 0 || lc.oid != "" && len(oids) > 1 || lc.companion != "" {
			top = 4
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			cv := card.chartOf(lc.key, lc.optsKey)
			if u.monitor.full == cv {
				return D{}
			}
			return layout.Inset{Top: top}.Layout(gtx, func(gtx C) D { return u.monitorChart(gtx, card, cv, &card.live, lc.ch()) })
		}))
		pieces = append(pieces, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) })
	}
	return tiles, pieces
}

// liveChart is one of a card's live charts: its key and the key its options
// are kept under, the OID it is about when the charts are separate, whether
// it is the response time beside them, and what it draws, worked out when it is
// drawn: a page of forty sessions shows two of their charts, and going through
// the readings of every one took 40 ms a frame.
type liveChart struct {
	key, optsKey string
	oid          string
	companion    string
	ch           func() shownChart
}

// liveCharts are what MonitorPanel draws under the tiles: a chart per OID, or
// one with an axis per OID when stacked, and the response time beside them
// when asked.
func (u *ui) liveCharts(s storage.Session, c *sessionCard, byOID map[string][]point) []liveChart {
	oids := s.Series()
	mode := c.mode.Selected
	var out []liveChart
	if len(oids) > 1 && c.layout.Selected == 1 {
		out = append(out, liveChart{key: s.ID, optsKey: s.ID, ch: func() shownChart { return u.stackedChart(s, c, byOID, oids, mode) }})
	} else {
		for _, oid := range oids {
			key := s.ID + "|" + oid
			if c.opts[key] == nil && c.opts[s.ID] != nil {
				cp := *c.opts[s.ID]
				c.opts[key] = &cp
			}
			out = append(out, liveChart{key: key, optsKey: key, oid: oid, ch: func() shownChart { return u.separateChart(s, c, byOID, oid, mode, true) }})
		}
	}
	if c.showLatency && mode != modeLatency && len(oids) > 0 {
		out = append(out, liveChart{key: "lat|" + s.ID, optsKey: "lat|" + s.ID, companion: "latency",
			ch: func() shownChart { return u.separateChart(s, c, byOID, oids[0], modeLatency, false) }})
	}
	return out
}

// stackedChart is every OID of a session in one chart, with an axis each.
func (u *ui) stackedChart(s storage.Session, c *sessionCard, byOID map[string][]point, oids []string, mode int) shownChart {
	dark := u.m.dark()
	labels := targetLabels(u.monitor.book)
	name := func(target string) string { return u.anon.shownTarget(labels, target) }
	typeOf := func(oid string) string {
		for _, p := range byOID[oid] {
			if p.typ != "" {
				return p.typ
			}
		}
		return ""
	}
	ch := shownChart{mode: modeNames[mode], live: true}
	var all []point
	for _, oid := range oids {
		all = append(all, byOID[oid]...)
	}
	ch.spec.outages = outagesOf(all)
	plan := seriesPlan(s, byOID, oids, true)
	for _, oid := range oids {
		var items, drawable []planned
		for _, it := range plan {
			if it.oid == oid {
				items = append(items, it)
				if !it.capped {
					drawable = append(drawable, it)
				} else {
					ch.capped++
				}
			}
		}
		if len(drawable) == 0 {
			continue
		}
		label, format := u.measureOf(s, oid, typeOf(oid), mode)
		if len(ch.spec.axes) == 0 {
			ch.unit = label
		}
		axis := len(ch.spec.axes)
		ch.spec.axes = append(ch.spec.axes, plotAxis{colour: seriesColour(drawable[0].slot, dark), format: format})
		oidName := u.shownIn(s, oid).name
		if th := s.Thresholds[oid]; th != nil && bandApplies(oid, mode) {
			ch.spec.bands = append(ch.spec.bands, plotBand{th: th, axis: axis, label: oidName})
		}
		for _, it := range drawable {
			if c.hidden[it.key()] {
				continue
			}
			l := line{label: oidName, colour: seriesColour(it.slot, dark), format: format, axis: axis}
			if len(items) > 1 {
				l.label = name(it.target) + " · " + oidName
			}
			for _, p := range byOID[oid] {
				if p.target == it.target {
					l.points = append(l.points, sample{at: p.at, v: chartValue(p, mode)})
				}
			}
			ch.lines = append(ch.lines, l)
		}
	}
	return ch
}

// separateChart is an OID's chart: a line per target the plan takes, the
// channels left out unless every series is drawn, its band in the raw mode
// and its outages.
func (u *ui) separateChart(s storage.Session, c *sessionCard, byOID map[string][]point, oid string, mode int, hide bool) shownChart {
	dark := u.m.dark()
	labels := targetLabels(u.monitor.book)
	ps := byOID[oid]
	typ := ""
	for _, p := range ps {
		if p.typ != "" {
			typ = p.typ
		}
	}
	label, format := u.measureOf(s, oid, typ, mode)
	ch := shownChart{mode: modeNames[mode], unit: label, live: true}
	for _, it := range seriesPlan(s, byOID, []string{oid}, false) {
		if it.capped {
			ch.capped++
			continue
		}
		if hide && c.hidden[it.key()] {
			continue
		}
		l := line{label: u.anon.shownTarget(labels, it.target), colour: seriesColour(it.slot, dark), format: format}
		for _, p := range ps {
			if p.target == it.target {
				l.points = append(l.points, sample{at: p.at, v: chartValue(p, mode)})
			}
		}
		ch.lines = append(ch.lines, l)
	}
	ch.spec.outages = outagesOf(ps)
	if th := s.Thresholds[oid]; th != nil && bandApplies(oid, mode) {
		ch.spec.bands = []plotBand{{th: th}}
	}
	return ch
}

// sessionTable is the Table view: the newest hundred readings.
func (u *ui) sessionTable(gtx C, s storage.Session, card *sessionCard, byOID map[string][]point) D {
	th, tr := u.th, u.tr
	rows, rowOIDs := card.tableRows(byOID)
	total := pointCount(byOID)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.readingsTable(gtx, s, &card.table, card.version, rows, rowOIDs)
		}),
		layout.Rigid(func(gtx C) D {
			if total <= 100 {
				return D{}
			}
			return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, th.C.Muted, tr.T("monitor.showingLast", "count", total)).Layout)
		}),
	)
}

// readingsTable is .data-table of readings: the time, the target, the OID
// when the session polls several, the value, its delta and rate, the
// response time and the error.
func (u *ui) readingsTable(gtx C, s storage.Session, tbl *kit.Table, version int, rows []point, rowOIDs []string) D {
	th, tr := u.th, u.tr
	multi := len(s.Series()) > 1
	c := th.C
	labels := targetLabels(u.monitor.book)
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
			u.anon.shownTarget(labels, p.target),
			num(p.value, trim),
			num(p.delta, trim),
			num(p.rate, func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }),
			strconv.Itoa(p.latency),
			p.err,
		}
		if multi {
			cells = append(cells[:2:2], append([]string{u.shownIn(s, rowOIDs[i]).name}, cells[2:]...)...)
		}
		return cells[col]
	}
	model := kit.TableModel{
		Columns: cols,
		Rows:    len(rows),
		Version: version,
		Key:     func(i int) any { return fmt.Sprint(rows[i].at.UnixNano(), rows[i].target, rowOIDs[i]) },
		Text:    text,
		SortKey: func(i, col int) string {
			if col == 0 {
				return strconv.FormatInt(rows[i].at.UnixNano(), 10)
			}
			return text(i, col)
		},
		Tint: func(i int) (color.NRGBA, bool) {
			if rows[i].err != "" && !rows[i].absent() {
				return kit.Mix(c.Bad, c.Card, 0.1), true
			}
			return color.NRGBA{}, false
		},
	}
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(320)))
	th.Table(tbl, model).Layout(gtx)
	return D{Size: gtx.Constraints.Max}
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
