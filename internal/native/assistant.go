package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/agentcli"
	"SnmpLens/internal/app"
	"SnmpLens/internal/assistant"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
)

// The Assistant is a panel at the right of the page (design/mcp.md): the
// person asks, and the agent they already have answers with SnmpLens's tools
// and no other (internal/assistant). It is offered where such an agent is
// installed, and nowhere else.
//
// The conversation is the window's and is written nowhere. It is held by the
// model, so that a window closed in background mode and opened again finds
// it.

type assistantSource interface {
	FindAssistant(context.Context) (agentcli.Program, bool)
	StartAssistant(path, language string, emit func(assistant.Event)) (app.AssistantSession, error)
	CheckPreset(preset.Preset) app.PresetDetail
	AddPreset(preset.Preset) (string, error)
	PlanSet(agent.SetProposal) (app.SetPlan, error)
	SendSet(app.SetPlan) error
	PlanIncident(agent.IncidentProposal) (app.IncidentPlan, error)
	KeepIncident(*app.IncidentPlan) (int64, error)
	PlanMaintenance(agent.MaintenanceProposal) (app.MaintenancePlan, error)
	KeepMaintenance(agent.MaintenanceProposal) (int64, error)
	PlanWatch(context.Context, agent.WatchProposal) ([]app.WatchPlan, error)
	PlanNetwork(agent.PlanProposal, []app.Plan) (app.Plan, error)
	PlanCables(agent.CablesProposal, app.CableNotes) ([]app.CablePlan, error)
	PlanSimulated(agent.SimulatorProposal) (app.SimulatedPlan, error)
	DoSimulated(app.SimulatedPlan) (string, error)
}

// chatKind is who wrote an entry.
type chatKind int

const (
	chatQuestion chatKind = iota
	chatAnswer
	chatCall
	chatProblem
	chatStopped
)

type chatEntry struct {
	kind chatKind
	text string
	// A call's: its ID, whether it ended, and whether it was refused.
	id           string
	done, failed bool
	// about is what a question was attached to.
	about string
	// screen is where the person was when they asked, "" when it was not sent.
	screen string
	copy   widget.Clickable
	// proposal is a call that proposes something (proposal.go).
	proposal *proposal

	// blocks are the answer read as Markdown, readFrom what it was read from.
	blocks   []noteBlock
	readFrom string
	// pages are its links to the documentation, which open it.
	pages []*pageLink
	// names are the devices the answer names, looked for once it is whole.
	names []*namedDevice
}

type assistantPanel struct {
	// looked says the agent was looked for, there that there is one, and found that
	// whoever is here may have it: of is who that is, "" with no server.
	looked, there, found bool
	of                   string
	program              agentcli.Program

	open bool
	// access is what Settings > Agent allows, read when the panel opens, when
	// the settings close and at each question.
	access       app.AgentSettings
	accessRead   bool
	settingsOpen bool

	session app.AssistantSession
	// gen tells a session's news from those of the one before it.
	gen                           int
	starting, answering, stopping bool
	entries                       []*chatEntry

	// attached is what the next question is about (assistantask.go).
	attached *attachment
	detach   widget.Clickable
	// screen is what goes with every question (assistantscreen.go).
	screen screenSeen
	// outcomes is what became of the proposals since the last question, and became says it
	// of one that came from outside.
	outcomes []string
	became   func(id, state, said string)

	question widget.Editor
	list     widget.List
	welcome  widget.List
	send     widget.Clickable
	stop     widget.Clickable
	fresh    widget.Clickable
	hide     widget.Clickable
	allow    widget.Clickable
	ready    [4]widget.Clickable
	freshTip kit.Tip
	focus    bool

	width   unit.Dp
	resize  gesture.Drag
	drawnAt int
	grab    float32
	// over says it is drawn over the page, which has no room beside it.
	over bool
}

func newAssistantPanel() *assistantPanel {
	p := &assistantPanel{}
	p.question.Submit = true
	p.list.Axis = layout.Vertical
	p.list.ScrollToEnd = true
	return p
}

// lookForAssistant finds the agent, once, after the window has started: it is
// a program to run, and nothing waits for it.
func (u *ui) lookForAssistant() {
	p := u.m.assist
	if who := u.team.now.Name; p.of != who {
		if p.of != "" {
			p.leave() // the conversation was somebody else's
		}
		p.of = who
	}
	if !u.team.now.MayAgent() {
		if p.found {
			p.leave()
		}
		p.found = false
		return
	}
	p.found = p.there
	if p.looked {
		return
	}
	p.looked = true
	src := u.app
	go func() {
		prog, ok := src.FindAssistant(context.Background())
		u.m.post(func() {
			p.program, p.there = prog, ok
		})
	}()
}

// leave closes the panel, and forgets the conversation.
func (p *assistantPanel) leave() {
	for _, pr := range p.offers() {
		pr.state = proposalRefused
		p.tell(pr, "who was there has left, with no answer to")
	}
	p.restart()
	p.open, p.focus = false, false
}

func (u *ui) readAssistantAccess() {
	p, src := u.m.assist, u.app
	go func() {
		s := src.AgentSettings()
		u.m.post(func() { p.access, p.accessRead = s, true })
	}()
}

func (u *ui) toggleAssistant() {
	p := u.m.assist
	if !p.found && !p.open && !p.hasOffers() {
		return
	}
	p.open = !p.open
	if p.open {
		p.focus = p.found
		u.readAssistantAccess()
	} else if !p.found {
		p.restart() // of the offers, those answered
	}
}

// takeOffer takes what an agent connected from outside proposes, on a goroutine of its own: it
// is a card of the panel, which is not opened over what the person is doing.
func (u *ui) takeOffer(o app.Offered) error {
	if t := u.m.teamOf(); t.Joined && t.Locked {
		return app.ErrOfferLocked
	}
	pr := proposalOf(o.Tool, o.Input)
	if pr == nil {
		return app.ErrOfferUnread
	}
	pr.offer, pr.from = o.ID, o.Client
	u.m.post(func() {
		p := u.m.assist
		p.add(&chatEntry{kind: chatCall, text: callLine(o.Tool, o.Input), done: true, proposal: pr})
		p.list.Position.BeforeEnd = false
		u.offerProposal(pr)
		if !p.open {
			u.m.tell(message{key: "native.assistant.offered", args: []any{"name", pr.from}}, kit.StateValue)
		}
	})
	return nil
}

// offers are the proposals from outside that wait for the person.
func (p *assistantPanel) offers() (out []*proposal) {
	for _, e := range p.entries {
		if pr := e.proposal; pr != nil && pr.waits() {
			out = append(out, pr)
		}
	}
	return out
}

func (p *assistantPanel) hasOffers() bool {
	return slices.ContainsFunc(p.entries, func(e *chatEntry) bool { return e.proposal != nil && e.proposal.offer != "" })
}

// waits says that it came from outside and was not answered yet.
func (pr *proposal) waits() bool {
	return pr.offer != "" && (pr.state == proposalChecking || pr.state == proposalOffered || pr.state == proposalApplying)
}

// updateAssistant reads the panel's input, before it is laid out.
func (u *ui) updateAssistant(gtx C) {
	p := u.m.assist
	if u.settings.open != p.settingsOpen {
		if p.settingsOpen = u.settings.open; !p.settingsOpen && p.open {
			u.readAssistantAccess()
		}
	}
	if u.hdr.assistant.Clicked(gtx) || p.hide.Clicked(gtx) {
		u.toggleAssistant()
	}
	if !p.open {
		return
	}
	for {
		ev, ok := p.question.Update(gtx)
		if !ok {
			break
		}
		if _, submit := ev.(widget.SubmitEvent); submit {
			u.askAssistant(p.question.Text())
		}
	}
	if p.send.Clicked(gtx) {
		u.askAssistant(p.question.Text())
	}
	if p.stop.Clicked(gtx) {
		p.halt()
	}
	u.screenUpdate(gtx)
	if p.detach.Clicked(gtx) {
		p.attached, p.focus = nil, true
	}
	if p.fresh.Clicked(gtx) {
		p.restart()
	}
	if p.allow.Clicked(gtx) {
		u.openSection("agent")
	}
	for i := range p.ready {
		if p.ready[i].Clicked(gtx) {
			u.askAssistant(u.readyQuestions()[i])
		}
	}
	u.entriesUpdate(gtx)
	if p.focus {
		p.focus = false
		gtx.Execute(key.FocusCmd{Tag: &p.question})
	}
}

// entriesUpdate reads what is pressed in the conversation, in the window that draws it.
func (u *ui) entriesUpdate(gtx C) {
	for _, e := range u.m.assist.entries {
		if e.copy.Clicked(gtx) {
			u.copyAs(gtx, e.text, u.tr.T("native.assistant.title"))
		}
		for _, l := range e.pages {
			if l.click.Clicked(gtx) {
				u.openDocsAt(l.to)
			}
		}
	}
	u.namesUpdate(gtx)
	u.updateProposals(gtx)
}

// restart forgets the conversation. What was proposed from outside and waits is no part of it.
func (p *assistantPanel) restart() {
	if s := p.session; s != nil {
		go s.Close()
	}
	p.session, p.attached, p.outcomes = nil, nil, nil
	p.entries = slices.DeleteFunc(p.entries, func(e *chatEntry) bool { return e.proposal == nil || !e.proposal.waits() })
	p.gen++
	p.starting, p.answering, p.stopping, p.focus = false, false, false, p.found
}

// halt has the agent stop answering.
func (p *assistantPanel) halt() {
	if p.answering && p.session != nil {
		p.stopping = true
		p.session.Stop()
	}
}

func (p *assistantPanel) add(e *chatEntry) { p.entries = append(p.entries, e) }

// ask sends a question, starting the agent when it is the first.
func (u *ui) askAssistant(question string) {
	p := u.m.assist
	question = strings.TrimSpace(question)
	if question == "" || p.answering || p.accessRead && !p.access.Enabled {
		return
	}
	p.question.SetText("")
	entry := &chatEntry{kind: chatQuestion, text: question}
	question = withAttached(question, p.attached)
	screen, seen := u.screenSent()
	question, entry.screen = withScreen(question, screen), seen
	if len(p.outcomes) > 0 {
		question, p.outcomes = strings.Join(p.outcomes, "\n")+"\n\n"+question, nil
	}
	// What the agent reads of the MIB in the editor is its draft.
	u.editorFlushDraft()
	if p.attached != nil {
		entry.about, p.attached = p.attached.label, nil
	}
	p.add(entry)
	p.answering, p.stopping = true, false
	p.list.Position.BeforeEnd = false
	u.readAssistantAccess()
	if p.session != nil {
		if err := p.session.Ask(question); err != nil {
			u.assistantSaid(p.gen, assistant.Event{Kind: assistant.Ended, Err: err})
		}
		return
	}
	p.starting = true
	p.gen++
	gen, src, path, language := p.gen, u.app, p.program.Path, i18n.Names[u.tr.Locale()]
	emit := func(e assistant.Event) { u.m.post(func() { u.assistantSaid(gen, e) }) }
	go func() {
		s, err := src.StartAssistant(path, language, emit)
		if err == nil {
			err = s.Ask(question)
		}
		u.m.post(func() {
			if p.gen != gen {
				// Forgotten while it started.
				if s != nil {
					go s.Close()
				}
				return
			}
			p.starting = false
			if err != nil {
				if s != nil {
					go s.Close()
				}
				u.assistantSaid(gen, assistant.Event{Kind: assistant.Ended, Err: err})
				return
			}
			p.session = s
		})
	}()
}

// assistantSaid takes what a session says.
func (u *ui) assistantSaid(gen int, e assistant.Event) {
	p := u.m.assist
	if p.gen != gen {
		return
	}
	switch e.Kind {
	case assistant.Text:
		if n := len(p.entries); n > 0 && p.entries[n-1].kind == chatAnswer {
			p.entries[n-1].text += e.Text
		} else if text := strings.TrimLeft(e.Text, "\n"); text != "" {
			p.add(&chatEntry{kind: chatAnswer, text: text})
		}
	case assistant.Call:
		p.add(&chatEntry{kind: chatCall, id: e.ID, text: callLine(e.Tool, e.Input), proposal: proposalOf(e.Tool, e.Input)})
	case assistant.CallDone:
		if i := slices.IndexFunc(p.entries, func(c *chatEntry) bool { return c.kind == chatCall && c.id == e.ID }); i >= 0 {
			c := p.entries[i]
			c.done, c.failed = true, e.Failed
			if c.proposal != nil && !e.Failed {
				u.offerProposal(c.proposal)
			}
		}
	case assistant.Done, assistant.Ended:
		p.answering, p.stopping = false, false
		for _, c := range p.entries {
			if c.kind == chatAnswer && !c.done {
				c.names = u.devicesIn(c.text)
			}
			c.done = true
		}
		if e.Kind == assistant.Ended {
			p.session, p.starting = nil, false
			p.gen++
		}
		if e.Stopped {
			p.add(&chatEntry{kind: chatStopped, text: u.tr.T("native.assistant.stopped")})
		}
		if e.Err != nil {
			p.add(&chatEntry{kind: chatProblem, text: u.assistantProblem(e.Err)})
		}
	}
}

// assistantProblem is what went wrong, in the window's language where it is
// one of what is known to.
func (u *ui) assistantProblem(err error) string {
	switch {
	case errors.Is(err, assistant.ErrSignedOut):
		return u.tr.T("native.assistant.signedOut", "name", u.m.assist.program.Name)
	case errors.Is(err, assistant.ErrTools):
		return u.tr.T("native.assistant.otherTools", "name", u.m.assist.program.Name)
	case errors.Is(err, assistant.ErrServer):
		return u.tr.T("native.assistant.noServer", "name", u.m.assist.program.Name)
	}
	return err.Error()
}

// callLine is a call as the panel shows it: the tool, whom it asks and what.
func callLine(tool, input string) string {
	var in map[string]any
	if json.Unmarshal([]byte(input), &in) != nil {
		return tool
	}
	line := []string{tool}
	take := func(k string) {
		switch v := in[k].(type) {
		case string:
			line = append(line, v)
		case []any:
			for i, x := range v {
				if i == 4 {
					line = append(line, "…")
					break
				}
				if s, ok := x.(string); ok {
					line = append(line, s)
				}
			}
		}
		delete(in, k)
	}
	for _, k := range []string{"target", "targets", "switch", "group", "table", "oid", "oids", "object", "objects", "query", "columns", "find"} {
		take(k)
	}
	rest := make([]string, 0, len(in))
	for k, v := range in {
		switch v.(type) {
		case string, float64, bool:
			rest = append(rest, fmt.Sprintf("%s=%v", k, v))
		}
	}
	slices.Sort(rest)
	out := []rune(strings.Join(append(line, rest...), " "))
	if len(out) > 160 {
		out = append(out[:160], '…')
	}
	return string(out)
}

func (u *ui) readyQuestions() [4]string {
	tr := u.tr
	return [4]string{tr.T("native.assistant.ready1"), tr.T("native.assistant.ready2"), tr.T("native.assistant.ready3"), tr.T("native.assistant.ready4")}
}

func grantedTargets(s app.AgentSettings) int {
	n := 0
	for _, t := range s.Targets {
		if t.Granted {
			n++
		}
	}
	return n
}
