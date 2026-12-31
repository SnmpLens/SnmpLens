package native

import (
	"bytes"
	"encoding/json"
	"image"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/snmp"
)

// trialBeside is the width from which the alert and what becomes of it are
// drawn side by side.
const trialBeside unit.Dp = 820

func (u *ui) ruleTesterOverlay(gtx C) {
	u.updateRuleTester(gtx)
	t := u.trial
	if t == nil {
		return
	}
	th, tr := u.th, u.tr
	u.anon.anonMask(&t.source, &t.text, &t.carries)
	th.Dialog(&t.dlg, tr.T("native.trial.title")).WithIcon("route").Wide(1080).Layout(gtx,
		func(gtx C) D {
			if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < trialBeside {
				parts := append(u.trialFormParts(), u.trialResultParts()...)
				return trialColumn(gtx, th, &t.page, parts)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = gtx.Dp(400)
					gtx.Constraints.Min = gtx.Constraints.Max
					kit.Fill(gtx, th.C.Cell, image.Rectangle{Max: gtx.Constraints.Max}, 0)
					return trialColumn(gtx, th, &t.page, u.trialFormParts())
				}),
				layout.Flexed(1, func(gtx C) D { return trialColumn(gtx, th, &t.result, u.trialResultParts()) }),
			)
		},
		func(gtx C) D {
			n := len(t.sendable())
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.sub(tr.T("native.trial.marked"))),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(func(gtx C) D {
					if n < 2 {
						return D{}
					}
					return layout.Inset{Right: 10}.Layout(gtx,
						th.Button(&t.sendAll, kit.Secondary, tr.T("native.trial.sendAll")).WithIcon("zap").Off(!t.ready()).Layout)
				}),
				layout.Rigid(th.Button(&t.done, kit.Primary, tr.T("common.close")).Layout),
			)
		})
}

func trialColumn(gtx C, th *kit.Theme, list *widget.List, parts []layout.Widget) D {
	return material.List(th.Material(), list).Layout(gtx, len(parts), func(gtx C, i int) D {
		in := layout.Inset{Left: 18, Right: 18, Top: 6, Bottom: 6}
		if i == 0 {
			in.Top = 16
		}
		if i == len(parts)-1 {
			in.Bottom = 16
		}
		return in.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return parts[i](gtx)
		})
	})
}

// trialFormParts is the alert: what it begins from, then what is said of it.
func (u *ui) trialFormParts() []layout.Widget {
	t := u.trial
	th, tr := u.th, u.tr
	kind := t.base.Kind
	parts := []layout.Widget{
		th.Segmented(&t.from, tr.T("native.trial.fromExample"), tr.T("native.trial.fromJournal")).Stretched().Layout,
	}
	if t.from.Selected == 0 {
		var names []string
		for _, x := range trialExamples {
			names = append(names, tr.T(x.key))
		}
		parts = append(parts, u.fld(tr.T("native.trial.what"), th.Select(&t.example, names...).Layout, ""))
	} else {
		parts = append(parts, u.trialJournal)
	}
	if hasDevice(kind) {
		parts = append(parts, u.fld(tr.T("native.trial.device"), th.Field(&t.source, "10.0.0.1").Code().Layout, ""))
	}
	sevs := make([]string, len(routeSeverities))
	for i, s := range routeSeverities {
		sevs[i] = u.vocabulary(severityKeys, s)
	}
	parts = append(parts, u.fld(tr.T("native.trial.severity"), th.Select(&t.severity, sevs...).Layout, ""))
	if hasOID(kind) {
		label, example := tr.T("native.trial.object"), "ifInOctets.3"
		if isTrapKind(kind) {
			label, example = tr.T("native.trial.trap"), "linkDown"
		}
		parts = append(parts, u.fld(label, th.Field(&t.oid, example).Code().Layout, ""))
	}
	if isTrapKind(kind) {
		parts = append(parts, u.fld(tr.T("native.trial.carries"), th.Field(&t.carries, "ifIndex.3 = INTEGER: 3").Code().Rows(4).Layout,
			tr.T("native.trial.carriesHint")))
	}
	if hasValue(kind) {
		parts = append(parts, u.fld(tr.T("native.trial.value"), th.Field(&t.value, "").Code().Layout, ""))
	}
	if hasSession(kind) {
		parts = append(parts, u.fld(tr.T("native.trial.session"), th.Field(&t.session, "").Layout, ""))
	}
	text := ""
	if t.outcome != nil {
		text = u.anon.shownText(t.outcome.Event.Summary)
	}
	return append(parts,
		u.fld(tr.T("native.trial.text"), th.Field(&t.text, text).Layout, ""),
		u.fld(tr.T("native.trial.hours"), th.Field(&t.hours, "HH:MM").Code().Wide(110).Layout, tr.T("native.trial.hoursHint")))
}

// trialJournal is the events of the journal to choose from.
func (u *ui) trialJournal(gtx C) D {
	t := u.trial
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{th.Field(&t.search, tr.T("native.trial.search")).WithIcon("search").Layout}
	if t.found != nil && len(t.found) == 0 { // nil until the journal has answered
		rows = append(rows, u.sub(tr.T("native.trial.noneFound")))
	}
	for _, e := range t.found {
		click := t.picks[e.ID]
		rows = append(rows, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				edge, fill := c.Border, c.Card
				if t.picked == e.ID {
					edge, fill = c.Accent, kit.Mix(c.Accent, c.Card, 0.12)
				}
				return boxed(gtx, fill, edge, 5, func(gtx C) D {
					return layout.UniformInset(7).Layout(gtx, func(gtx C) D {
						return u.rows(gtx, 2,
							th.Label(12, c.Text, u.eventTitle(e)).Wrapped(2).Layout,
							th.Label(11, c.Muted, eventTime(e.Ts)+" · "+u.vocabulary(severityKeys, e.Severity)).Layout)
					})
				})
			})
		})
	}
	return u.rows(gtx, 6, rows...)
}

// trialResultParts is what becomes of it: in a word, rule by rule, then what
// each destination would be sent.
func (u *ui) trialResultParts() []layout.Widget {
	t := u.trial
	th, tr := u.th, u.tr
	c := th.C
	if t.wrong != nil {
		return []layout.Widget{u.note(u.say(*t.wrong), true)}
	}
	out := t.outcome
	if out == nil {
		return []layout.Widget{u.sub(tr.T("common.loading"))}
	}
	var told []string
	for _, s := range out.Sends {
		if s.Skip == "" {
			told = append(told, sinkName(s.SinkID, t.sinks))
		}
	}
	verdict, state := tr.T("native.trial.goesTo", "names", strings.Join(told, ", ")), c.Good
	switch {
	case len(out.Rules) == 0:
		verdict, state = tr.T("native.trial.noRules"), c.Warn
	case len(told) == 0:
		verdict, state = tr.T("native.trial.goesNowhere"), c.Warn
	}
	h4 := func(s string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, th.Label(15, c.Text, s).Bold().Layout)
		}
	}
	parts := []layout.Widget{func(gtx C) D {
		return boxed(gtx, kit.Mix(state, c.Card, 0.1), kit.Mix(state, c.Card, 0.5), 5, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.UniformInset(12).Layout(gtx, th.Label(14, c.Text, verdict).Bold().Wrapped(4).Layout)
		})
	}}
	if len(out.Rules) > 0 {
		parts = append(parts, h4(tr.T("native.trial.rules")),
			u.notifyList(len(out.Rules), func(i int) layout.Widget { return u.readingRow(out.Rules[i]) }))
	}
	if len(out.Sends) > 0 {
		parts = append(parts, h4(tr.T("native.trial.sends")),
			u.notifyList(len(out.Sends), func(i int) layout.Widget { return u.trialSendRow(out.Sends[i]) }))
	}
	return parts
}

// readingRow is what one rule makes of the alert, and what is in the way.
func (u *ui) readingRow(r notify.RuleReading) layout.Widget {
	t := u.trial
	th, tr := u.th, u.tr
	c := th.C
	word, state := tr.T("native.trial.takes"), kit.StateGood
	switch r.Fate {
	case notify.RuleMisses:
		word, state = tr.T("native.trial.misses"), kit.StateUnknown
	case notify.RuleOff:
		word, state = tr.T("native.trial.off"), kit.StateUnknown
	case notify.RuleUnread:
		word, state = tr.T("native.trial.unread"), kit.StateUnknown
	}
	var why []layout.Widget
	say := func(s string) { why = append(why, th.Label(12, c.Muted, s).Wrapped(3).Layout) }
	if t.draft != nil && (r.Rule.ID == t.draft.ID || r.Rule.ID == engine.DraftRule) {
		why = append(why, th.Label(12, c.Accent, tr.T("native.trial.draft")).Wrapped(2).Layout)
	}
	if r.Fate == notify.RuleUnread {
		say(tr.T("native.trial.unreadWhy"))
	}
	for _, name := range r.Unmet {
		say(u.unmetText(name, r.Rule.Match))
	}
	if r.AsEnd {
		say(tr.T("native.trial.asEnd"))
	}
	if len(r.Already) > 0 {
		say(tr.T("native.trial.already", "names", u.sinkNames(r.Already)))
	}
	if r.Fate == notify.RuleTakes && len(r.Rule.SinkIDs) == 0 {
		say(tr.T("native.trial.noSinks"))
	}
	name := cmpOr(strings.TrimSpace(r.Rule.Name), "—")
	head := func(gtx C) D {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(26)
				return th.Label(12, c.Muted, strconv.Itoa(r.Rule.Priority)).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(13, c.Text, name).Medium().Layout),
		}
		if r.Rule.Stop && r.Fate == notify.RuleTakes {
			children = append(children, layout.Rigid(th.Badge(tr.T("notify.stops")).WithState(kit.StateWarn).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, append(children,
			layout.Rigid(th.Badge(word).WithState(state).Layout))...)
	}
	return func(gtx C) D {
		return u.rows(gtx, 4, head, func(gtx C) D {
			if len(why) == 0 {
				return D{}
			}
			return layout.Inset{Left: 34}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 2, why...) })
		})
	}
}

func (u *ui) sinkNames(ids []string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = sinkName(id, u.trial.sinks)
	}
	return strings.Join(names, ", ")
}

// unmetText says what a rule asks for that the alert has not.
func (u *ui) unmetText(condition string, m notify.RouteMatch) string {
	tr := u.tr
	switch condition {
	case notify.OnCategory:
		var asked []string
		for _, k := range m.Categories {
			asked = append(asked, u.vocabulary(categoryKeys, k))
		}
		return tr.T("native.trial.unmetCategory", "wanted", strings.Join(asked, ", "))
	case notify.OnKind:
		return tr.T("native.trial.unmetKind", "wanted", strings.Join(m.Kinds, ", "))
	case notify.OnSession:
		return tr.T("native.trial.unmetSession")
	case notify.OnState:
		return tr.T("native.trial.unmetState", "wanted", strings.Join(m.States, ", "))
	case notify.OnSeverity:
		return tr.T("native.trial.unmetSeverity", "wanted", u.vocabulary(severityKeys, m.MinSeverity))
	case notify.OnSource:
		return tr.T("native.trial.unmetSource", "wanted", u.anon.shownText(strings.Join(m.Sources, " ")))
	case notify.OnOID:
		return tr.T("native.trial.unmetOid", "wanted", u.writtenOf(m.OIDPrefix))
	case notify.OnText:
		return tr.T("native.trial.unmetText", "wanted", m.Contains)
	case notify.OnQuiet:
		if q := m.QuietHours; q != nil {
			return tr.T("native.trial.unmetQuiet", "from", q.From, "to", q.To)
		}
	}
	return condition
}

// paceTexts is what a destination's rule makes the alert wait for.
func (u *ui) paceTexts(s engine.TrialSend) []string {
	tr := u.tr
	var out []string
	if s.Pace.WaitSec > 0 {
		switch {
		case s.Begins:
			out = append(out, tr.T("native.trial.waits", "minutes", minutesText(s.Pace.WaitSec)))
		case s.Ends:
			out = append(out, tr.T("native.trial.endsWaiting"))
		default:
			out = append(out, tr.T("native.trial.neverEnds"))
		}
	}
	if s.Pace.EverySec > 0 {
		about := tr.T("notify.pace.byDevice")
		switch s.Pace.By {
		case notify.ByRepeat:
			about = tr.T("notify.pace.byRepeat")
		case notify.ByAll:
			about = tr.T("notify.pace.byAll")
		}
		out = append(out, tr.T("native.trial.grouped", "minutes", minutesText(s.Pace.EverySec), "about", about))
		if s.Pace.First && (s.Pace.WaitSec == 0 || !s.Begins) { // or it waits first
			out = append(out, tr.T("native.trial.firstLeaves"))
		}
	}
	if len(out) == 0 {
		out = append(out, tr.T("native.trial.atOnce"))
	}
	return out
}

// skipText is why a destination a rule chose is sent nothing.
func (u *ui) skipText(why string) string {
	switch why {
	case engine.SkipGone:
		return u.tr.T("native.trial.skipGone")
	case engine.SkipOff:
		return u.tr.T("native.trial.skipOff")
	case engine.SkipNotTrap:
		return u.tr.T("native.trial.skipNotTrap")
	case engine.SkipItself:
		return u.tr.T("native.trial.skipItself")
	case engine.SkipMaintenance:
		return u.tr.T("native.trial.skipMaintenance")
	}
	return why
}

// trialSendRow is one destination: when it would be told, the message, and a
// test to send it.
func (u *ui) trialSendRow(s engine.TrialSend) layout.Widget {
	t := u.trial
	th, tr := u.th, u.tr
	c := th.C
	rule, kind := "", ""
	for _, r := range t.outcome.Rules {
		if r.Rule.ID == s.RuleID {
			rule = r.Rule.Name
		}
	}
	for _, k := range t.sinks {
		if k.ID == s.SinkID {
			kind = k.Kind
		}
	}
	name := func(gtx C) D {
		return u.rows(gtx, 2, th.Label(14, c.Text, sinkName(s.SinkID, t.sinks)).Bold().Layout,
			th.Label(11, c.Muted, tr.T("native.trial.byRule", "rule", cmpOr(rule, "—"))).Layout)
	}
	if s.Skip != "" {
		return func(gtx C) D { return u.rows(gtx, 6, name, u.note(u.skipText(s.Skip), true)) }
	}
	sent := t.sent[s.SinkID]
	busy := sent != nil && sent.busy
	toggle := tr.T("native.trial.see")
	if t.open[s.SinkID] {
		toggle = tr.T("native.trial.hide")
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, name),
			layout.Rigid(th.Button(t.toggles[s.SinkID], kit.Tertiary, toggle).Smaller().Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Button(t.sends[s.SinkID], kit.Secondary, tr.T("native.trial.send")).WithIcon("zap").Smaller().
				Off(busy || s.Refused != "" || !t.ready()).Layout),
		)
	}}
	for _, p := range u.paceTexts(s) {
		rows = append(rows, u.sub(p))
	}
	switch kind {
	case notify.SinkProgram:
		rows = append(rows, u.note(tr.T("native.trial.programRuns"), true))
	case notify.SinkTrap:
		rows = append(rows, u.sub(tr.T("native.trial.trapStands")))
	}
	if s.Refused != "" {
		rows = append(rows, u.note(u.anon.shownText(s.Refused), true))
	}
	switch {
	case busy:
		rows = append(rows, u.sub(tr.T("native.trial.sending")))
	case sent != nil && sent.run.Error != "":
		rows = append(rows, th.Label(12, c.Bad, tr.T("notify.testFailed", "error", u.anon.shownText(sent.run.Error))).Wrapped(6).Layout)
	case sent != nil:
		rows = append(rows, th.Label(12, c.Good, tr.T("native.trial.sent", "ms", sent.run.TookMs)).Wrapped(2).Layout)
	}
	if sent != nil && sent.run.Output != "" {
		rows = append(rows, th.Code(11, c.TextLight, u.anon.shownText(sent.run.Output)).Wrapped(8).Layout)
	}
	if t.open[s.SinkID] {
		rows = append(rows, u.trialMessage(s.Message))
	}
	return func(gtx C) D { return u.rows(gtx, 6, rows...) }
}

// trialMessage is a message as it goes on the wire.
func (u *ui) trialMessage(p engine.TemplatePreview) layout.Widget {
	th := u.th
	c := th.C
	body := u.anon.shownText(p.Body)
	rows := []layout.Widget{th.Label(12, c.Text, u.anon.shownText(p.Subject)).Bold().Wrapped(3).Layout}
	switch p.Format {
	case "", "text":
		rows = append(rows, th.Label(12, c.Text, body).Wrapped(60).Layout)
	case "trap":
		if pdus, err := snmp.TrapCarries(p.Body); err == nil {
			body = u.anon.shownText(u.namedLines(simulator.SnmpwalkLines(pdus)))
		}
		fallthrough
	default:
		var indented bytes.Buffer
		if json.Indent(&indented, []byte(body), "", "  ") == nil {
			body = indented.String()
		}
		rows = append(rows, th.Code(11, c.Text, body).Wrapped(60).Layout)
	}
	return func(gtx C) D {
		return boxed(gtx, c.Bg, c.Border, 5, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.UniformInset(10).Layout(gtx, func(gtx C) D { return u.rows(gtx, 8, rows...) })
		})
	}
}
