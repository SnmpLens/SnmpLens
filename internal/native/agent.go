package native

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/agentcli"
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
	AllowWrites(on bool) error
	AllowProposals(on bool) error
	GrantAgent(addresses []string, on bool) error
	AllowTests(on bool) error
	ListPlaces(text string) error
	UnlistPlace(place string) error
	AgentPrograms(context.Context) (programs []agentcli.Program, seen bool)
	ConnectAgent(ctx context.Context, id string) error
	DisconnectAgent(ctx context.Context, id string) error
}

type agentForm struct {
	// gen tells an answer to this form from one to a form shown before it.
	gen int
	// state is nil until the section has read it.
	state           *app.AgentSettings
	reading, saving bool
	readAt          time.Time

	enabled, writes         widget.Bool
	proposes                widget.Bool
	targets                 map[string]*widget.Bool
	list                    widget.List
	all, none               widget.Clickable
	copyCommand, copyConfig widget.Clickable

	tests agentTests

	programs agentPrograms
}

// agentTests is the switch of the network tests, and what the person lists for them.
type agentTests struct {
	on     widget.Bool
	typed  widget.Editor
	add    widget.Clickable
	remove map[string]*placeButton
	// wrong is why what was typed is not listed.
	wrong string
}

type placeButton struct {
	click widget.Clickable
	tip   kit.Tip
}

// agentPrograms are the agents installed on this computer.
type agentPrograms struct {
	asked, reading bool
	// read says the list is one that was looked for; seen that there was a
	// computer to look at, which a Flatpak has not.
	read, seen bool
	list       []agentcli.Program
	// busy is the program being connected or disconnected.
	busy    string
	buttons map[string]*programButtons
	again   widget.Clickable
}

type programButtons struct{ connect, disconnect widget.Clickable }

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
	v.enabled.Value, v.writes.Value, v.tests.on.Value = st.Enabled, st.Writes, st.Tests
	v.proposes.Value = st.Proposes
	places := map[string]*placeButton{}
	for _, p := range st.Places {
		if places[p] = v.tests.remove[p]; places[p] == nil {
			places[p] = &placeButton{}
		}
	}
	v.tests.remove = places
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
			u.m.tell(message{text: u.reason(err)}, kit.StateBad)
		}
		u.m.post(func() {
			if v.gen == gen {
				v.saving = false
				v.show(st)
			}
		})
	}()
}

// listPlaces lists what was typed for the network tests, all of it or none: what is wrong with
// it is said under the field, which keeps it.
func (u *ui) listPlaces() {
	v := &u.settings.agent
	text := strings.TrimSpace(v.tests.typed.Text())
	if text == "" {
		return
	}
	v.saving = true
	gen, src := v.gen, u.app
	go func() {
		err := src.ListPlaces(text)
		st := src.AgentSettings()
		wrong := ""
		if err != nil {
			wrong = u.reason(err)
			if bad := (*agent.PlaceError)(nil); errors.As(err, &bad) && bad.Place != "" {
				wrong = bad.Place + ": " + wrong
			}
		}
		u.m.post(func() {
			if v.gen != gen {
				return
			}
			v.saving, v.tests.wrong = false, wrong
			if err == nil {
				v.tests.typed.SetText("")
			}
			v.show(st)
		})
	}()
}

func (u *ui) updateTests(gtx C) {
	t := &u.settings.agent.tests
	if t.on.Update(gtx) {
		on := t.on.Value
		u.changeAgent(func(src agentSource) error { return src.AllowTests(on) })
	}
	t.typed.SingleLine, t.typed.Submit = true, true
	enter := false
	for {
		e, ok := t.typed.Update(gtx)
		if !ok {
			break
		}
		switch e.(type) {
		case widget.SubmitEvent:
			enter = true
		case widget.ChangeEvent:
			t.wrong = ""
		}
	}
	if t.add.Clicked(gtx) || enter {
		u.listPlaces()
	}
	for place, b := range t.remove {
		if b.click.Clicked(gtx) {
			u.changeAgent(func(src agentSource) error { return src.UnlistPlace(place) })
		}
	}
}

// readPrograms looks for the agents installed. Each is started to say its
// version and what it is configured with, so it is done once, when the section
// opens, and again when asked.
func (u *ui) readPrograms() {
	p := &u.settings.agent.programs
	p.asked, p.reading = true, true
	gen, src := u.settings.agent.gen, u.app
	go func() {
		list, seen := src.AgentPrograms(context.Background())
		u.m.post(func() {
			if u.settings.agent.gen == gen {
				p.show(list, seen)
			}
		})
	}()
}

func (p *agentPrograms) show(list []agentcli.Program, seen bool) {
	p.reading, p.read, p.busy = false, true, ""
	p.list, p.seen = list, seen
	if p.buttons == nil {
		p.buttons = map[string]*programButtons{}
	}
	for _, prog := range list {
		if p.buttons[prog.ID] == nil {
			p.buttons[prog.ID] = &programButtons{}
		}
	}
}

// changeProgram connects a program, or disconnects it, then shows how each is.
func (u *ui) changeProgram(prog agentcli.Program, connect bool) {
	v := &u.settings.agent
	v.programs.busy = prog.ID
	gen, src := v.gen, u.app
	done := u.tr.T("native.agent.disconnected", "name", prog.Name)
	if connect {
		done = u.tr.T("native.agent.connected", "name", prog.Name)
	}
	go func() {
		ctx := context.Background()
		change := src.DisconnectAgent
		if connect {
			change = src.ConnectAgent
		}
		if err := change(ctx, prog.ID); err != nil {
			u.m.tell(message{text: prog.Name + ": " + err.Error()}, kit.StateBad)
		} else {
			u.m.tell(message{text: done}, kit.StateGood)
		}
		list, seen := src.AgentPrograms(ctx)
		u.m.post(func() {
			if v.gen == gen {
				v.programs.show(list, seen)
			}
		})
	}()
}

func (u *ui) updatePrograms(gtx C) {
	p := &u.settings.agent.programs
	if !p.asked || p.again.Clicked(gtx) && !p.reading && p.busy == "" {
		u.readPrograms()
	}
	for _, prog := range p.list {
		b := p.buttons[prog.ID]
		if b.connect.Clicked(gtx) && p.busy == "" {
			u.changeProgram(prog, true)
		}
		if b.disconnect.Clicked(gtx) && p.busy == "" {
			u.changeProgram(prog, false)
		}
	}
}

func (u *ui) updateAgent(gtx C) {
	v := &u.settings.agent
	if !u.team.now.MayAgent() {
		return
	}
	u.updatePrograms(gtx)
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
	if v.writes.Update(gtx) {
		on := v.writes.Value
		u.changeAgent(func(src agentSource) error { return src.AllowWrites(on) })
	}
	if v.proposes.Update(gtx) {
		on := v.proposes.Value
		u.changeAgent(func(src agentSource) error { return src.AllowProposals(on) })
	}
	u.updateTests(gtx)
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
	th, tr, team := u.th, u.tr, u.team.now
	if !team.MayAgent() {
		return u.block(gtx, tr.T("native.agent.title"), tr.T("native.agent.hint"), u.note(tr.T("native.agent.notAllowed"), false))
	}
	if v.state == nil {
		return th.Label(13, th.C.Muted, tr.T("common.loading")).Layout(gtx)
	}
	st := v.state
	gap := layout.Rigid(layout.Spacer{Height: 24}.Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			// The server gives what the agent comes in with; switched off, it need not be there.
			rows := []layout.Widget{th.Checkbox(&v.enabled, tr.T("native.agent.enable")).Off(v.saving || u.away() && !st.Enabled).Layout}
			if team.Joined {
				rows = append(rows, u.note(tr.T("native.agent.onServer"), false))
			}
			if st.Problem != "" {
				rows = append(rows, u.note(tr.T("native.agent.problem", "error", st.Problem), true))
			}
			rows = append(rows, u.note(tr.T("native.agent.privacy"), true))
			return u.block(gtx, tr.T("native.agent.title"), tr.T("native.agent.hint"), rows...)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			box := th.Checkbox(&v.writes, tr.T("native.agent.writes"))
			write := box.Off(v.saving || !st.Enabled).Layout
			if !team.MayWrite() {
				write = u.notFor(&v.writes, tr.T("native.team.only.write"), box.Off(true).Layout)
			}
			return u.block(gtx, tr.T("native.agent.writesTitle"), tr.T("native.agent.writesHint"), write)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("native.agent.proposesTitle"), tr.T("native.agent.proposesHint"),
				th.Checkbox(&v.proposes, tr.T("native.agent.proposes")).Off(v.saving || !st.Enabled).Layout)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("native.agent.targetsTitle"), tr.T("native.agent.targetsHint"), u.agentTargets)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("native.agent.testsTitle"), tr.T("native.agent.testsHint"), u.agentTests()...)
		}),
		gap,
		layout.Rigid(func(gtx C) D {
			return u.block(gtx, tr.T("native.agent.connectTitle"), tr.T("native.agent.programsHint"), u.agentPrograms, u.subhead(tr.T("native.agent.byHand")),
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

// agentTests are the switch of the network tests and what they may reach besides the targets.
func (u *ui) agentTests() []layout.Widget {
	v := &u.settings.agent
	t, st, th, tr := &v.tests, v.state, u.th, u.tr
	off := v.saving || !st.Enabled
	rows := []layout.Widget{th.Checkbox(&t.on, tr.T("native.agent.tests")).Off(off).Layout}
	if !st.Tests && len(st.Places) == 0 {
		return rows // nothing to list for what is off
	}
	rows = append(rows, u.subhead(tr.T("native.agent.places")), u.sub(tr.T("native.agent.placesHint")))
	if len(st.Places) > 0 {
		rows = append(rows, func(gtx C) D {
			chips := make([]func(C) D, len(st.Places))
			for i, place := range st.Places {
				b := t.remove[place]
				chips[i] = func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(th.Code(12.5, th.C.Text, u.anon.shownText(place)).Layout),
						layout.Rigid(func(gtx C) D {
							return th.Tip(&b.tip, tr.T("native.agent.placeRemove", "place", u.anon.shownText(place))).Layout(gtx, th.IconButton(&b.click, "x").Smaller().Off(v.saving).Layout)
						}),
					)
				}
			}
			return kit.Flow(gtx, 12, chips...)
		})
	}
	rows = append(rows, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Field(&t.typed, "192.0.2.0/24, corp.example").Code().Wrong(t.wrong != "").Off(off).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Button(&t.add, kit.Secondary, tr.T("common.add")).WithIcon("plus").Off(off || strings.TrimSpace(t.typed.Text()) == "").Layout),
		)
	})
	if t.wrong != "" {
		rows = append(rows, u.note(t.wrong, true))
	}
	return rows
}

// agentPrograms are the agents found, each with how it is connected and the
// button that changes it.
func (u *ui) agentPrograms(gtx C) D {
	v := &u.settings.agent
	p, th, tr, c := &v.programs, u.th, u.tr, u.th.C
	if !p.read {
		return u.sub(tr.T("native.agent.searching"))(gtx)
	}
	if !p.seen {
		return u.sub(tr.T("native.agent.sandboxed"))(gtx)
	}
	var rows []layout.Widget
	if len(p.list) == 0 {
		rows = append(rows, u.sub(tr.T("native.agent.noPrograms")))
	}
	connected := false
	for _, prog := range p.list {
		b := p.buttons[prog.ID]
		state, col := tr.T("native.agent.stateAbsent"), c.Muted
		connect, label := true, tr.T("native.agent.connect")
		switch prog.State {
		case agentcli.Connected:
			state, col, connect, connected = tr.T("native.agent.stateConnected"), c.Good, false, true
		case agentcli.Elsewhere:
			state, col, label = tr.T("native.agent.stateElsewhere"), c.Warn, tr.T("native.agent.reconnect")
		case agentcli.Unknown:
			state, col = tr.T("native.agent.stateUnknown"), c.Warn
		}
		rows = append(rows, func(gtx C) D {
			return th.Card(gtx, 10, func(gtx C) D {
				off := p.busy != "" || p.reading
				children := []layout.FlexChild{
					layout.Flexed(1, func(gtx C) D {
						name := prog.Name
						if prog.Version != "" {
							name += "  " + prog.Version
						}
						return u.rows(gtx, 2, th.Label(13, c.Text, name).Medium().Layout, th.Label(12, col, state).Layout)
					}),
				}
				switch {
				case connect:
					children = append(children, layout.Rigid(th.Button(&b.connect, kit.Primary, label).WithIcon("plug").Smaller().Off(off).Layout))
				case prog.CanRemove:
					children = append(children, layout.Rigid(th.Button(&b.disconnect, kit.Secondary, tr.T("native.agent.disconnect")).Smaller().Off(off).Layout))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			})
		})
	}
	if connected && !v.state.Enabled {
		rows = append(rows, u.note(tr.T("native.agent.offNote"), true))
	}
	again := func(gtx C) D {
		return layout.Flex{}.Layout(gtx, layout.Rigid(th.Button(&p.again, kit.Secondary, tr.T("native.agent.again")).WithIcon("refresh-cw").Smaller().Off(p.reading || p.busy != "").Layout))
	}
	return u.rows(gtx, 8, append(rows, again)...)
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
