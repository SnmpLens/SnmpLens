package native

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
)

// What the assistant proposes is a call of one of its tools that the panel
// draws as a card: what would change, and a button that changes it. The
// agent's process has written nothing, and nothing is written here before the
// button is pressed (internal/agent, design/mcp.md).

// proposalRows is how much of a correction a card shows before it is opened,
// proposalMost how much it ever does.
const (
	proposalRows = 14
	proposalMost = 400
)

// proposalState is what became of a proposal.
type proposalState int

const (
	proposalChecking proposalState = iota // its call has not ended
	proposalOffered
	proposalApplying
	proposalApplied
	proposalDeclined
	// proposalRefused is one that cannot be applied: problem says why.
	proposalRefused
)

type proposal struct {
	state   proposalState
	summary string
	// problem is why applying it failed.
	problem string

	mib  *agent.MibProposal
	rows []lineRow

	preset *preset.Preset
	detail app.PresetDetail
	file   string // what it was added as

	set  *agent.SetProposal
	plan app.SetPlan
	// armed is when the button that writes to a device answers: a card that
	// comes under the pointer must not take the click meant for something else.
	armed time.Time

	view *agent.MapViewProposal
	open *agent.OpenProposal
	// deed is any other (deeds.go), and said what came of it.
	deed deed
	said string

	// offer and from are of one from an agent connected from outside: what SnmpLens knows it
	// by, and whose it is.
	offer, from string

	all                      bool
	apply, decline, more, to widget.Clickable
}

// proposalOf reads a call as a proposal, nil when it is not one or cannot be
// read as one: it is then a call like another.
func proposalOf(tool, input string) *proposal {
	switch tool {
	case agent.ToolProposeMib:
		var in agent.MibProposal
		if json.Unmarshal([]byte(input), &in) != nil || in.File == "" {
			return nil
		}
		pr := &proposal{mib: &in, summary: in.Summary}
		add := func(before, after string) {
			if len(pr.rows) > 0 {
				pr.rows = append(pr.rows, lineRow{kind: "skip"})
			}
			for _, r := range diffLines(before, after, diffMaxEdits).rows {
				// Numbered in a passage, not in the file: not shown.
				r.a, r.b = 0, 0
				pr.rows = append(pr.rows, r)
			}
		}
		for _, e := range in.Edits {
			add(e.Old, e.New)
		}
		if in.Text != "" {
			for l := range strings.Lines(in.Text) {
				pr.rows = append(pr.rows, lineRow{kind: "add", text: strings.TrimRight(l, "\r\n")})
			}
		}
		return pr
	case agent.ToolProposePreset:
		var in agent.PresetProposal
		if json.Unmarshal([]byte(input), &in) != nil {
			return nil
		}
		return &proposal{preset: &in.Preset, summary: in.Summary}
	case agent.ToolProposeSet:
		var in agent.SetProposal
		if json.Unmarshal([]byte(input), &in) != nil || len(in.Changes) == 0 {
			return nil
		}
		return &proposal{set: &in, summary: in.Summary}
	case agent.ToolProposeView:
		var in agent.MapViewProposal
		if json.Unmarshal([]byte(input), &in) != nil || in.Check() != nil {
			return nil
		}
		return &proposal{view: &in, summary: in.Summary}
	case agent.ToolProposeOpen:
		var in agent.OpenProposal
		if json.Unmarshal([]byte(input), &in) != nil || in.Check() != nil {
			return nil
		}
		return &proposal{open: &in, summary: in.Summary}
	}
	if d, summary := deedOf(tool, input); d != nil {
		return &proposal{deed: d, summary: summary}
	}
	return nil
}

// armAfter is how long the button that writes to a device waits.
const armAfter = 700 * time.Millisecond

// offerProposal shows a proposal whose call ended well.
func (u *ui) offerProposal(pr *proposal) {
	if pr.offer != "" {
		pr.armed = time.Now().Add(armAfter) // nobody here asked for it
	}
	if pr.deed != nil {
		pr.deed.prepare(u, func(err error) {
			if pr.state = proposalOffered; err != nil {
				pr.state, pr.problem = proposalRefused, u.reason(err)
				u.m.assist.tell(pr, "was not asked about, since it cannot be done ("+err.Error()+"):")
			}
		})
		return
	}
	if pr.set != nil {
		// Worked out here from the proposal alone, with what the device answers
		// this window: what is shown is what will be sent.
		src, in := u.app, *pr.set
		go func() {
			plan, err := src.PlanSet(in)
			u.m.post(func() {
				pr.plan, pr.state, pr.armed = plan, proposalOffered, time.Now().Add(armAfter)
				switch {
				case err != nil:
					pr.state, pr.problem = proposalRefused, u.reason(err)
				case !u.team.now.MayWrite():
					pr.state, pr.problem = proposalRefused, u.tr.T("native.team.only.write")
				}
				if pr.state == proposalRefused && pr.offer != "" {
					u.m.assist.tell(pr, "was not asked about, since they cannot be sent ("+pr.problem+"):")
				}
			})
		}()
		return
	}
	if pr.preset != nil {
		pr.detail = u.app.CheckPreset(*pr.preset)
		if len(pr.detail.Errors) > 0 {
			// The agent's process refuses one that is not valid; so does the
			// library, and there would be nothing to press.
			if pr.offer != "" {
				pr.state = proposalRefused
				u.m.assist.tell(pr, "was not asked about, since it is not valid:")
			}
			return
		}
	}
	pr.state = proposalOffered
}

// updateProposals reads the cards' buttons.
func (u *ui) updateProposals(gtx C) {
	p := u.m.assist
	for _, e := range p.entries {
		pr := e.proposal
		if pr == nil {
			continue
		}
		if pr.more.Clicked(gtx) {
			pr.all = !pr.all
		}
		if pr.to.Clicked(gtx) && pr.state == proposalApplied {
			if pr.deed != nil {
				if _, open := pr.deed.after(u); open != nil {
					open()
				}
			} else {
				u.tab.Selected = indexOf(tabMonitor)
				u.openModels(pr.file)
			}
		}
		if pr.state != proposalOffered {
			continue
		}
		switch {
		case pr.decline.Clicked(gtx):
			pr.state = proposalDeclined
			p.tell(pr, "declined")
		case pr.apply.Clicked(gtx) && !gtx.Now.Before(pr.armed):
			switch {
			case pr.deed != nil:
				pr.problem = ""
				u.applyDeed(pr)
			case pr.mib != nil:
				pr.problem = ""
				u.applyMib(pr)
			case pr.preset != nil:
				pr.problem = ""
				u.applyPreset(pr)
			case pr.view != nil:
				pr.problem = ""
				u.applyView(pr)
			case pr.open != nil:
				u.openProposed(pr)
			default:
				pr.problem = ""
				u.sendSet(pr)
			}
		}
	}
}

// tell keeps what became of a proposal for the next question: the agent only
// knows that it was shown.
func (p *assistantPanel) tell(pr *proposal, what string) {
	name := "the preset " + strconv.Quote(cmpOr(pr.file, "proposed"))
	if pr.set != nil {
		name = "the values proposed for " + strconv.Quote(pr.set.Target)
	}
	if pr.view != nil {
		name = "the view of the map proposed"
	}
	if pr.open != nil {
		name = "the network tool " + strconv.Quote(pr.open.Tool)
		if placeNamed(pr.open.Tool) != nil {
			name = strconv.Quote(pr.open.Tool)
		}
	}
	if pr.mib != nil {
		name = "the proposal for " + strconv.Quote(pr.mib.File)
	}
	if pr.deed != nil {
		name = pr.deed.named()
	}
	if pr.offer != "" {
		state := app.OfferDone
		switch pr.state {
		case proposalDeclined:
			state = app.OfferDeclined
		case proposalRefused:
			state = app.OfferFailed
		}
		if p.became != nil {
			p.became(pr.offer, state, "the person "+what+" "+name)
		}
		return
	}
	p.outcomes = append(p.outcomes, fmt.Sprintf("[SnmpLens: the person %s %s.]", what, name))
}

// applyDeed does what a card says, off the window's goroutine.
func (u *ui) applyDeed(pr *proposal) {
	pr.state = proposalApplying
	pr.deed.do(u, func(said string, err error) {
		if err != nil {
			u.proposalFailed(pr, err)
			return
		}
		pr.state, pr.said = proposalApplied, said
		u.m.assist.tell(pr, "agreed to, and SnmpLens did,")
	})
}

func (u *ui) proposalFailed(pr *proposal, err error) {
	pr.state, pr.problem = proposalOffered, u.reason(err)
}

// applyMib puts a correction in the editor as one undoable edit, over the text
// as it is now: the file is opened when it is not, and a new module is a file
// nobody has saved yet.
func (u *ui) applyMib(pr *proposal) {
	e, in := &u.editor, pr.mib
	name := strings.TrimSpace(in.File)
	put := func() {
		text, err := in.Text, error(nil)
		if len(in.Edits) > 0 {
			if text, err = agent.ApplyEdits(e.buffer, in.Edits); err != nil {
				pr.state, pr.problem = proposalOffered, u.tr.T("native.assistant.moved", "name", name)
				return
			}
		}
		pr.state = proposalApplied
		u.showMibView(true)
		u.editorFix(text, message{key: "native.assistant.inEditor", args: []any{"name", name}})
		u.m.assist.tell(pr, "put in the editor, where it is not saved yet,")
	}
	if e.src != nil && !e.src.External && e.src.Name == name {
		put()
		return
	}
	pr.state = proposalApplying
	src := u.app
	go func() {
		_, err := src.MibEditorRead(name)
		u.m.post(func() {
			bad := err
			if err != nil && len(in.Edits) == 0 {
				// A new module: its name is a file's to be, not a path.
				_, bad = app.MibFileName(name)
			}
			if bad != nil {
				u.proposalFailed(pr, bad)
				return
			}
			// Asked about first when the file open has changes; answered no,
			// the proposal is still there to apply.
			pr.state = proposalOffered
			u.editorConfirmDiscard(func() {
				if err != nil {
					u.editorOpenSource(&mib.Source{Name: name, Encoding: "utf-8"})
					put()
					return
				}
				pr.state = proposalApplying
				u.editorRead(name, put)
			})
		})
	}()
}

func (u *ui) applyPreset(pr *proposal) {
	pr.state = proposalApplying
	src := u.app
	go func() {
		file, err := src.AddPreset(*pr.preset)
		u.m.post(func() {
			if err != nil {
				u.proposalFailed(pr, err)
				return
			}
			pr.state, pr.file = proposalApplied, file
			u.m.assist.tell(pr, "added to the library")
			u.m.tell(message{key: "preset.imported", args: []any{"file", file}}, kit.StateGood)
			u.readModels()
		})
	}()
}

func (u *ui) sendSet(pr *proposal) {
	pr.state = proposalApplying
	src, plan := u.app, pr.plan
	go func() {
		err := src.SendSet(plan)
		u.m.post(func() {
			if err != nil {
				// Not offered again: what the device did with a request it did
				// not answer is unknown, and the values shown may be old.
				pr.state, pr.problem = proposalRefused, u.reason(err)
				u.m.assist.tell(pr, "pressed Send, which ended in the error "+strconv.Quote(err.Error())+", for")
				return
			}
			pr.state = proposalApplied
			u.m.assist.tell(pr, "sent, and the device accepted,")
		})
	}()
}

// openProposed opens a tool of the Network tab, filled and not started, or another place of
// the window: what it sends, or changes, is the person's to do.
func (u *ui) openProposed(pr *proposal) {
	if place := placeNamed(pr.open.Tool); place != nil {
		if !u.clearWay(place.id) {
			pr.problem = u.tr.T("native.docs.go.busy")
			return
		}
		pr.problem = ""
		place.open(u, pr.open.What())
	} else if view, ok := viewOf(pr.open.Tool); ok {
		u.tab.Selected = indexOf(tabNetwork)
		u.network.ensure()
		u.network.view, u.network.list.open, u.network.list.known = view, false, true
		if text := pr.open.What(); text != "" {
			u.fillTool(view, text)
		}
	} else {
		return
	}
	pr.state = proposalApplied
	u.m.assist.tell(pr, "opened, and has not necessarily run,")
}

// proposalView is the card.
func (u *ui) proposalView(gtx C, pr *proposal) D {
	th, tr, c := u.th, u.tr, u.th.C
	title, glyph := "", "file-plus"
	switch {
	case pr.mib != nil:
		title = tr.T("native.assistant.correction", "name", pr.mib.File)
		if pr.mib.Text != "" {
			title = tr.T("native.assistant.wholeText", "name", pr.mib.File)
		}
	case pr.set != nil:
		title, glyph = tr.T("native.assistant.writeTo", "name", u.anon.shownTarget(map[string]string{pr.plan.Target: pr.plan.Label}, cmpOr(pr.plan.Target, pr.set.Target))), "pencil"
	case pr.view != nil:
		title, glyph = u.viewTitle(pr.view), "network"
	case pr.open != nil:
		if place := placeNamed(pr.open.Tool); place != nil {
			title, glyph = u.placePath(place), place.icon
		} else {
			view, _ := viewOf(pr.open.Tool)
			t := toolOf(view)
			title, glyph = u.say(t.name), t.icon
		}
	case pr.deed != nil:
		title, glyph = pr.deed.title(u)
	default:
		title, glyph = pr.preset.Name, "layers"
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 14, c.Accent) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(13, c.Text, title).Bold().Wrapped(2).Layout),
		)
	}}
	if pr.from != "" {
		rows = append(rows, th.Label(11, c.Muted, tr.T("native.assistant.offerFrom", "name", pr.from)).Wrapped(2).Layout)
	}
	if s := strings.TrimSpace(pr.summary); s != "" {
		rows = append(rows, th.Label(12.5, c.TextLight, u.anon.shownText(s)).Wrapped(6).Layout)
	}
	switch {
	case pr.mib != nil:
		rows = append(rows, func(gtx C) D { return u.proposalDiff(gtx, pr) })
		if n := len(pr.rows); n > proposalRows {
			label := tr.T("native.assistant.showAll", "count", n)
			if pr.all {
				label = tr.T("native.assistant.showLess")
			}
			rows = append(rows, th.Button(&pr.more, kit.Tertiary, label).Smaller().Layout)
		}
	case pr.set != nil:
		rows = append(rows, u.proposalSet(pr)...)
	case pr.view != nil:
		rows = append(rows, u.proposalLook(pr)...)
	case pr.open != nil:
		if text := pr.open.What(); text != "" {
			rows = append(rows, th.Code(12, c.Text, u.anon.shownText(text)).Wrapped(2).Layout)
		}
	case pr.deed != nil:
		rows = append(rows, pr.deed.rows(u)...)
	default:
		rows = append(rows, u.proposalPreset(pr)...)
	}
	if pr.problem != "" {
		rows = append(rows, u.note(pr.problem, true))
	}
	switch pr.state {
	case proposalApplied:
		said := tr.T("native.assistant.appliedMib")
		if pr.preset != nil {
			said = tr.T("native.assistant.appliedPreset")
		}
		if pr.set != nil {
			said = tr.T("native.assistant.appliedSet")
		}
		if pr.view != nil {
			said = tr.T("native.assistant.appliedView")
		}
		if pr.open != nil {
			said = tr.T("native.assistant.toolOpened")
			if placeNamed(pr.open.Tool) != nil {
				said = tr.T("native.assistant.placeOpened")
			}
		}
		if pr.deed != nil {
			said = pr.said
		}
		rows = append(rows, func(gtx C) D { return u.proposalOutcome(gtx, "check", said) })
		if pr.preset != nil {
			rows = append(rows, th.Button(&pr.to, kit.Secondary, tr.T("native.assistant.openPresets")).Smaller().Layout)
		}
		if pr.deed != nil {
			if label, open := pr.deed.after(u); open != nil {
				rows = append(rows, th.Button(&pr.to, kit.Secondary, label).Smaller().Layout)
			}
		}
	case proposalRefused:
	case proposalDeclined:
		rows = append(rows, func(gtx C) D { return u.proposalOutcome(gtx, "x", tr.T("native.assistant.declined")) })
	default:
		label := tr.T("native.assistant.putInEditor")
		if pr.preset != nil {
			label = tr.T("native.assistant.addPreset")
		}
		if pr.view != nil {
			label = tr.T("native.assistant.showView")
		}
		if pr.open != nil {
			label = tr.T("native.assistant.openTool")
		}
		off, kind, barred := pr.state != proposalOffered, kit.Primary, ""
		if pr.set != nil {
			label, kind = tr.T("native.assistant.send"), kit.Danger
		}
		if pr.deed != nil {
			label, barred = pr.deed.button(u)
		}
		if gtx.Now.Before(pr.armed) {
			off = true
			gtx.Execute(op.InvalidateCmd{At: pr.armed})
		}
		apply := th.Button(&pr.apply, kind, label).Smaller().Off(off)
		press := apply.Layout
		switch {
		case barred != "":
			press = u.notFor(&pr.apply, barred, apply.Off(true).Layout)
		case pr.mib != nil:
			press = u.forMibs(&pr.apply, apply)
		case pr.preset != nil:
			press = u.forRole(&pr.apply, accounts.Operator, apply)
		}
		rows = append(rows, func(gtx C) D {
			return kit.Flow(gtx, 8,
				press,
				th.Button(&pr.decline, kit.Secondary, tr.T("native.assistant.decline")).Smaller().Off(pr.state != proposalOffered).Layout,
			)
		})
	}
	return th.Card(gtx, 10, func(gtx C) D { return u.rows(gtx, 8, rows...) })
}

func (u *ui) proposalOutcome(gtx C, glyph, said string) D {
	c := u.th.C
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, c.Muted) }),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Flexed(1, u.th.Label(12, c.Muted, said).Wrapped(3).Layout),
	)
}

func (u *ui) proposalDiff(gtx C, pr *proposal) D {
	shown := pr.rows
	most := proposalRows
	if pr.all {
		most = proposalMost
	}
	left := max(len(shown)-most, 0)
	shown = shown[:len(shown)-left]
	rows := make([]layout.FlexChild, 0, len(shown)+1)
	for _, r := range shown {
		rows = append(rows, layout.Rigid(func(gtx C) D { return u.proposalLine(gtx, r) }))
	}
	if left > 0 {
		rows = append(rows, layout.Rigid(u.th.Label(11, u.th.C.Muted, u.tr.T("native.assistant.moreLines", "count", left)).Layout))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (u *ui) proposalLine(gtx C, r lineRow) D {
	c := u.th.C
	mark, col := "  ", c.TextLight
	switch r.kind {
	case "skip":
		mark, col = "⋯", c.Muted
	case "del":
		mark, col = "− ", c.Bad
	case "add":
		mark, col = "+ ", c.Good
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return u.th.Code(11, col, mark+strings.ReplaceAll(r.text, "\t", "    ")).Wrapped(3).Layout(gtx)
}

// proposalSet is each object that would be written, with what it has now.
func (u *ui) proposalSet(pr *proposal) []layout.Widget {
	th, tr, c := u.th, u.tr, u.th.C
	var rows []layout.Widget
	for _, ch := range pr.plan.Changes {
		now := ch.Current
		if ch.Absent {
			now = tr.T("native.assistant.absent")
		}
		rows = append(rows, func(gtx C) D {
			return u.rows(gtx, 2,
				th.Code(12, c.Text, ch.Name).Wrapped(2).Layout,
				th.Code(12, c.Bad, "− "+u.anon.shownText(now)).Wrapped(3).Layout,
				th.Code(12, c.Good, "+ "+u.anon.shownText(ch.Shown)).Wrapped(3).Layout,
			)
		})
	}
	return rows
}

// viewTitle is what a view of the map proposed is called.
func (u *ui) viewTitle(in *agent.MapViewProposal) string {
	if in.View != "" {
		name, _ := u.viewWords(in.View)
		return u.tr.T("native.assistant.viewOf", "name", name)
	}
	return u.tr.T("native.assistant.viewMap")
}

// proposalLook is what it sets: how the map would be drawn, and where it goes.
func (u *ui) proposalLook(pr *proposal) []layout.Widget {
	p, th, c := &u.network.topo, u.th, u.th.C
	var rows []layout.Widget
	if v, change := p.proposedView(pr.view); change {
		says := u.viewSays(v)
		if v.ready != "" && pr.view.View != "" {
			_, says = u.viewWords(v.ready)
		} else if pr.view.Shape != "" {
			says += " · " + u.shapeWords()[max(0, slices.Index(mapShapes, v.Shape))]
		}
		rows = append(rows, th.Label(12, c.Text, says).Wrapped(4).Layout)
	}
	if in := pr.view.Device; in != "" {
		name := in
		if id := p.namedDevice(in); id != "" {
			name = p.label(id, &u.anon)
		} else {
			name = u.anon.shownText(name)
		}
		rows = append(rows, th.Label(12, c.Text, u.tr.T("native.assistant.viewGoes", "name", name)).Wrapped(2).Layout)
	}
	return rows
}

// proposalPreset is what a preset shows and what it asks of a device.
func (u *ui) proposalPreset(pr *proposal) []layout.Widget {
	th, tr, c := u.th, u.tr, u.th.C
	cost := pr.detail.Cost
	rows := []layout.Widget{}
	for i, w := range pr.preset.Widgets {
		if i == proposalRows && len(pr.preset.Widgets) > proposalRows+1 {
			rows = append(rows, th.Label(12, c.Muted, tr.T("native.assistant.moreWidgets", "count", len(pr.preset.Widgets)-i)).Layout)
			break
		}
		line := tr.T(presetKey("preset.widget.", w.Kind)) + " · " + cmpOr(w.Title, "—")
		rows = append(rows, th.Label(12, c.Text, u.anon.shownText(line)).Wrapped(2).Layout)
	}
	widgets := []layout.Widget{func(gtx C) D { return u.rows(gtx, 3, rows...) }}
	if pr.state == proposalChecking {
		return widgets
	}
	widgets = append(widgets, th.Label(12, c.Muted, tr.T("preset.summaryLine",
		"widgets", len(pr.preset.Widgets), "oids", cost.OIDs, "cadence", cadence(cost.IntervalSec*1000))).Wrapped(2).Layout)
	if cost.Discovered > 0 {
		widgets = append(widgets, th.Label(12, c.Muted, tr.T("preset.costAtMost", "discovered", cost.Discovered)).Wrapped(4).Layout)
	}
	if cost.Alerting > 0 {
		widgets = append(widgets, th.Label(12, c.Warn, tr.T("preset.costAlerts", "alerting", cost.Alerting)).Wrapped(4).Layout)
	}
	return widgets
}

// askToMakePreset opens the panel on the question that makes a dashboard, for
// the person to say which.
func (u *ui) askToMakePreset() {
	p := u.m.assist
	if !p.found {
		return
	}
	p.attached = nil
	text := u.tr.T("native.assistant.makePreset") + " "
	p.question.SetText(text)
	n := len([]rune(text))
	p.question.SetCaret(n, n)
	if !p.open {
		u.toggleAssistant()
	}
	p.focus = true
}

// askAboutMib asks about the file in the editor, and about a word of it when
// one is given with its place.
func (u *ui) askAboutMib(word string, at int, here []mib.Diagnostic) {
	e := &u.editor
	if e.src == nil {
		return
	}
	// The agent reads the draft: what is on screen, not what was saved.
	u.editorFlushDraft()
	text := e.buffer
	name := e.src.Name
	lines := []string{"MIB file open in SnmpLens's editor: " + name}
	switch {
	case e.src.External:
		lines = append(lines, "it was opened from outside SnmpLens's MIB folder: mib_source cannot read it, and a correction can be proposed only once the person has saved it")
	case e.dirty():
		lines = append(lines, "it has changes not saved yet, which mib_source gives")
	}
	about := name
	all := strings.Split(text, "\n")
	diags := e.listed()
	if word != "" {
		about = word + " · " + name
		line := strings.Count(string([]rune(text)[:min(at, len([]rune(text)))]), "\n")
		from, to := max(line-12, 0), min(line+20, len(all))
		lines = append(lines, fmt.Sprintf("the question is about %q, on line %d", word, line+1),
			fmt.Sprintf("lines %d to %d of the file:", from+1, to))
		lines = append(lines, all[from:to]...)
		if len(here) > 0 {
			diags = here
		}
	}
	if len(diags) > 0 {
		lines = append(lines, "what SnmpLens finds wrong:")
		for i, d := range diags {
			if i == 40 {
				lines = append(lines, fmt.Sprintf("and %d more, which mib_check gives", len(diags)-i))
				break
			}
			lines = append(lines, fmt.Sprintf("line %d, %s, %s: %s", d.Line, d.Severity, d.Code, d.Message))
		}
	}
	if e.src.External {
		lines = append(append(lines, "the file:"), all...)
	}
	broken := false
	for _, d := range diags {
		broken = broken || d.Severity == mib.SevError || d.Severity == mib.SevWarning
	}
	begun := u.tr.T("native.assistant.explain")
	if broken && !e.src.External {
		begun = u.tr.T("native.assistant.correct")
	}
	u.askWith(about, lines, begun)
}
