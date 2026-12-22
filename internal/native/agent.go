package native

import (
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// The Agent section: what an AI agent may do through `SnmpLens mcp`
// (internal/mcpserver), how its program is connected, and what it has asked.
// Each change is written as it is made and holds from the agent's next
// question; Cancel does not undo it.

// agentSource is what the section asks of the application.
type agentSource interface {
	AgentSettings() app.AgentSettings
	AllowAgent(on bool) error
	GrantAgent(addresses []string, on bool) error
}

type agentForm struct {
	// gen tells an answer to this form from one to a form shown before it.
	gen int
	// state is nil until the section has read it.
	state           *app.AgentSettings
	reading, saving bool
	readAt          time.Time

	enabled                 widget.Bool
	targets                 map[string]*widget.Bool
	list                    widget.List
	all, none               widget.Clickable
	copyCommand, copyConfig widget.Clickable
}

// agentEvery is how often the section reads again while it is shown, for the
// calls made meanwhile.
const agentEvery = 3 * time.Second

func (u *ui) readAgent(now time.Time) {
	v := &u.settings.agent
	v.reading, v.readAt = true, now
	gen, src := v.gen, u.app
	go func() {
		st := src.AgentSettings()
		u.m.post(func() {
			if v.gen != gen {
				return
			}
			v.reading = false
			// A change being written answers for itself.
			if !v.saving {
				v.show(st)
			}
		})
	}()
}

func (v *agentForm) show(st app.AgentSettings) {
	v.state = &st
	v.enabled.Value = st.Enabled
	boxes := map[string]*widget.Bool{}
	for _, t := range st.Targets {
		b := v.targets[t.Address]
		if b == nil {
			b = &widget.Bool{}
		}
		b.Value = t.Granted
		boxes[t.Address] = b
	}
	v.targets = boxes
}

// changeAgent writes one change and shows what is then in force, which is
// what was there when it failed.
func (u *ui) changeAgent(change func(agentSource) error) {
	v := &u.settings.agent
	v.saving = true
	gen, src := v.gen, u.app
	go func() {
		err := change(src)
		st := src.AgentSettings()
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
		u.m.post(func() {
			if v.gen == gen {
				v.saving = false
				v.show(st)
			}
		})
	}()
}

func (u *ui) updateAgent(gtx C) {
	v := &u.settings.agent
	if !v.reading && !v.saving && gtx.Now.Sub(v.readAt) >= agentEvery {
		u.readAgent(gtx.Now)
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(agentEvery)})
	if v.state == nil {
		return
	}
	if v.enabled.Update(gtx) {
		on := v.enabled.Value
		u.changeAgent(func(src agentSource) error { return src.AllowAgent(on) })
	}
	var every []string
	for _, t := range v.state.Targets {
		every = append(every, t.Address)
		if b := v.targets[t.Address]; b.Update(gtx) {
			on := b.Value
			u.changeAgent(func(src agentSource) error { return src.GrantAgent([]string{t.Address}, on) })
		}
	}
	if v.all.Clicked(gtx) {
		u.changeAgent(func(src agentSource) error { return src.GrantAgent(every, true) })
	}
	if v.none.Clicked(gtx) {
		u.changeAgent(func(src agentSource) error { return src.GrantAgent(every, false) })
	}
	if v.copyCommand.Clicked(gtx) {
		u.copyAs(gtx, v.state.ClaudeCode, u.tr.T("native.agent.command"))
	}
	if v.copyConfig.Clicked(gtx) {
		u.copyAs(gtx, v.state.Config, u.tr.T("native.agent.configuration"))
	}
}

func (u *ui) agentSection(gtx C) D {
	v := &u.settings.agent
	th, tr := u.th, u.tr
	if v.state == nil {
		return th.Label(13, th.C.Muted, tr.T("common.loading")).Layout(gtx)
	}
	st := v.state
	gap := layout.Rigid(layout.Spacer{Height: 24}.Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			rows := []layout.Widget{th.Checkbox(&v.enabled, tr.T("native.agent.enable")).Off(v.saving).Layout}
			if st.Problem != "" {
				rows = append(rows, u.note(tr.T("native.agent.problem", "error", st.Problem), true))
			}
			rows = append(rows, u.note(tr.T("native.agent.privacy"), true))
			return u.block(gtx, tr.T("native.agent.title"), tr.T("native.agent.hint"), rows...)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("native.agent.targetsTitle"), tr.T("native.agent.targetsHint"), u.agentTargets)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("native.agent.connectTitle"), "",
				u.sub(tr.T("native.agent.claudeCode")), u.toCopy(&v.copyCommand, st.ClaudeCode),
				u.sub(tr.T("native.agent.config")), u.toCopy(&v.copyConfig, st.Config),
			)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("native.agent.callsTitle"), tr.T("native.agent.callsHint"), u.agentCalls)
		}),
	)
}

// agentTargetsTall is how much of the target list shows before it scrolls.
const agentTargetsTall = 240

// agentTargets are the target list's boxes, All, None and how many are
// granted.
func (u *ui) agentTargets(gtx C) D {
	v := &u.settings.agent
	th, tr, targets := u.th, u.tr, v.state.Targets
	if len(targets) == 0 {
		return u.sub(tr.T("native.agent.noTargets"))(gtx)
	}
	granted := 0
	for _, t := range targets {
		if t.Granted {
			granted++
		}
	}
	return u.rows(gtx, 8,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Button(&v.all, kit.Secondary, tr.T("native.agent.all")).Smaller().Off(v.saving || granted == len(targets)).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&v.none, kit.Secondary, tr.T("native.agent.none")).Smaller().Off(v.saving || granted == 0).Layout),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.agent.granted", "granted", strconv.Itoa(granted), "total", strconv.Itoa(len(targets)))).Layout),
			)
		},
		func(gtx C) D {
			return th.Card(gtx, 10, func(gtx C) D {
				v.list.Axis = layout.Vertical
				gtx.Constraints.Min.Y = 0
				gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(agentTargetsTall))
				return material.List(th.Material(), &v.list).Layout(gtx, len(targets), func(gtx C, i int) D {
					t := targets[i]
					name := u.anon.shownAddr(t.Address)
					if t.Label != "" && !u.anon.on {
						name = t.Label + " (" + t.Address + ")"
					}
					return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, th.Checkbox(v.targets[t.Address], name).Off(v.saving).Layout)
				})
			})
		},
	)
}

// toCopy is text to paste elsewhere, with the button that copies it.
func (u *ui) toCopy(b *widget.Clickable, s string) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return th.Card(gtx, 10, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, th.Code(12, th.C.Text, s).Wrapped(20).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(b, kit.Secondary, u.tr.T("common.copy")).WithIcon("copy").Smaller().Layout),
			)
		})
	}
}

// agentCalls are the newest calls: when, what became of each, by which
// program, and what it asked of which device.
func (u *ui) agentCalls(gtx C) D {
	th, tr, c := u.th, u.tr, u.th.C
	calls := u.settings.agent.state.Calls
	if len(calls) == 0 {
		return u.sub(tr.T("native.agent.noCalls"))(gtx)
	}
	rows := make([]layout.Widget, 0, len(calls))
	for _, call := range calls {
		rows = append(rows, func(gtx C) D {
			state, col := tr.T("native.agent.ok"), c.Good
			switch call.Outcome {
			case agent.Failed:
				state, col = tr.T("native.agent.error"), c.Bad
			case agent.Refused:
				state, col = tr.T("native.agent.refused"), c.Warn
			}
			what := call.Tool
			if call.Target != "" {
				what += "  " + u.anon.shownAddr(call.Target)
			}
			if call.Asked != "" {
				what += "  " + u.anon.shownText(call.Asked)
			}
			under := []layout.Widget{th.Code(12, c.Text, what).Wrapped(2).Layout}
			if call.Error != "" {
				under = append(under, th.Label(12, c.Muted, u.anon.shownText(call.Error)).Wrapped(2).Layout)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(140)
					return u.rows(gtx, 2,
						th.Label(12, c.Muted, call.Time.Local().Format("02/01/2006 15:04:05")).Layout,
						th.Label(12, c.Muted, call.Client).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(76)
					return th.Label(12, col, state).Layout(gtx)
				}),
				layout.Flexed(1, func(gtx C) D { return u.rows(gtx, 2, under...) }),
			)
		})
	}
	return u.rows(gtx, 8, rows...)
}
