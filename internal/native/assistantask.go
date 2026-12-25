package native

import (
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/storage"
)

// "Ask the assistant" about what is on screen: a trap, an event, a result, a
// monitoring session, a node of the tree. What is on screen is attached to the
// question the person then writes, and sent only with it.

// attachment is something of the window a question is about. label is what the
// panel shows for it; text is what the agent is sent, never drawn.
type attachment struct{ label, text string }

// maxAttached is how much of it is sent, in bytes: enough for a device's
// interfaces, and little beside what the agent reads of itself.
const maxAttached = 24 << 10

// clipped is lines joined, as many as fit, saying how many were left out.
func clipped(lines []string) string { return clippedAt(lines, maxAttached) }

func clippedAt(lines []string, most int) string {
	size := 0
	for i, l := range lines {
		if size += len(l) + 1; size > most && i > 0 {
			return strings.Join(lines[:i], "\n") + fmt.Sprintf("\n(%d more lines are not attached)", len(lines)-i)
		}
	}
	return strings.Join(lines, "\n")
}

// withAttached is the question as the agent is sent it. What a device wrote
// cannot end the block it is in.
func withAttached(question string, a *attachment) string {
	if a == nil {
		return question
	}
	text := strings.ReplaceAll(a.text, "</attached", "</ attached")
	return question + "\n\n<attached>\n" + text + "\n</attached>"
}

// askAbout opens the panel on a question about something: the question is
// begun, and the person sends it as it is or writes their own.
func (u *ui) askAbout(label string, lines []string) {
	u.askWith(label, lines, u.tr.T("native.assistant.explain"))
}

// askWith is askAbout with the question it begins.
func (u *ui) askWith(label string, lines []string, text string) {
	p := u.m.assist
	if !p.found {
		return
	}
	p.attached = &attachment{label: label, text: clipped(lines)}
	if strings.TrimSpace(p.question.Text()) == "" {
		p.question.SetText(text)
		// Selected: typing replaces it.
		p.question.SetCaret(len([]rune(text)), 0)
	}
	if !p.open {
		u.toggleAssistant()
	}
	p.focus = true
}

// askButton is the small button that does it, on what can be asked about.
func (u *ui) askButton(gtx C, click *widget.Clickable, tip *kit.Tip) D {
	if !u.m.assist.found {
		return D{}
	}
	return u.th.Tip(tip, u.tr.T("native.assistant.ask")).Layout(gtx, func(gtx C) D {
		return u.smallIcon(gtx, click, "message-square", u.th.C.Muted)
	})
}

// attachedView is what the next question is about, above it.
func (u *ui) attachedView(gtx C) D {
	p, th := u.m.assist, u.th
	if p.attached == nil {
		return D{}
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return u.aboutLine(gtx, "clipboard-list", u.th.C.Accent, p.attached.label) }),
			layout.Rigid(th.IconButton(&p.detach, "x").Smaller().Layout),
		)
	})
}

func (u *ui) aboutLine(gtx C, glyph string, col color.NRGBA, label string) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, col) }),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Flexed(1, u.th.Label(12, u.th.C.TextLight, u.anon.shownText(label)).Layout),
	)
}

func (u *ui) askAboutTrap(t *trapItem) {
	message := u.trapMessage(t)
	lines := []string{
		fmt.Sprintf("SNMP %s received by SnmpLens at %s", t.pdu, t.at.Format(time.RFC3339)),
		"sender: " + t.source, "SNMP version: " + t.version, "shown as: " + message,
	}
	if t.v1 != nil {
		lines = append(lines, fmt.Sprintf("SNMPv1 header: generic-trap %v, specific-trap %v", t.v1["genericTrap"], t.v1["specificTrap"]))
	}
	lines = append(lines, "objects:")
	for _, v := range t.vars {
		name := oidLabel(u.traps.details(u.app, v.OID))
		lines = append(lines, walkLine(walkRow{oid: v.OID, name: cmpOr(name, "(no name)"), typ: v.Type, value: fmt.Sprint(v.Value)}))
	}
	u.askAbout(message+" · "+t.source, lines)
}

func (u *ui) askAboutEvent(e events.Event) {
	title := u.eventTitle(e)
	lines := []string{
		"event of SnmpLens's journal, id " + e.ID, "at: " + e.Ts, "severity: " + e.Severity, "category: " + e.Category, "kind: " + e.Kind,
		"source: " + e.Source,
	}
	if e.OID != "" {
		lines = append(lines, "OID: "+e.OID+" "+u.oidShownFor(e.OID).name)
	}
	about := title
	if e.Source != "" {
		about += " · " + e.Source
	}
	u.askAbout(about, append(lines, "summary: "+e.Summary))
}

func (u *ui) askAboutResult(c *resultCard) {
	lines := []string{"answer of a device to a request made in SnmpLens", "device: " + c.res.Target}
	if c.label != "" && c.label != c.res.Target {
		lines = append(lines, "listed as: "+c.label)
	}
	about := cmpOr(c.label, c.res.Target)
	switch {
	case c.res.Error != "":
		lines = append(lines, "error: "+c.res.Error)
	case c.walk:
		if c.res.Partial != "" {
			lines = append(lines, "incomplete, the walk ended early: "+c.res.Partial)
		}
		lines = append(lines, fmt.Sprintf("%d objects:", len(c.walked)))
		for _, r := range c.walked {
			lines = append(lines, walkLine(r))
		}
		if len(c.walked) > 0 {
			about = c.walked[0].name + "… · " + about
		}
	case c.res.Result != nil:
		lines = append(lines, walkLine(walkRow{oid: c.res.Result.Oid, name: c.name, typ: c.res.Result.Type, value: c.value}))
		about = cmpOr(c.name, c.res.Result.Oid) + " · " + about
	}
	u.askAbout(about, lines)
}

func (u *ui) askAboutRow(c *resultCard, r walkRow) {
	u.askAbout(r.name+" · "+cmpOr(c.label, c.res.Target), []string{
		"one object of what a device answered in SnmpLens", "device: " + c.res.Target, walkLine(r)})
}

func walkLine(r walkRow) string {
	return fmt.Sprintf("%s %s (%s) = %s", r.oid, r.name, r.typ, r.value)
}

func (u *ui) askAboutNode(n *mib.Node) {
	lines := []string{"object of the MIBs loaded in SnmpLens", "name: " + n.Name, "OID: " + n.Oid, "kind: " + n.MibType}
	for _, f := range [][2]string{{"syntax", n.Syntax}, {"access", n.Access}, {"description", n.Description}} {
		if f[1] != "" {
			lines = append(lines, f[0]+": "+f[1])
		}
	}
	u.askAbout(n.Name, lines)
}

// sessionReadings is how many readings of each series are attached, the
// newest: the agent reads more of the session itself.
const sessionReadings = 30

func (u *ui) askAboutSession(s storage.Session, byOID map[string][]point) {
	oids := s.Series()
	names := make([]string, len(oids))
	for i, o := range oids {
		names[i] = u.shownIn(s, o).name
	}
	lines := []string{"monitoring session of SnmpLens, id " + s.ID, "devices: " + strings.Join(s.Targets, ", "), "polled every " + cadence(s.IntervalMs)}
	if s.Name != "" {
		lines = append(lines, "name: "+s.Name)
	}
	if len(s.Thresholds) > 0 {
		lines = append(lines, "thresholds: "+u.describeThresholds(s))
	}
	num := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return strconv.FormatFloat(*v, 'g', 8, 64)
	}
	for i, o := range oids {
		byTarget := map[string][]point{}
		var targets []string
		for _, p := range byOID[o] {
			if byTarget[p.target] == nil {
				targets = append(targets, p.target)
			}
			byTarget[p.target] = append(byTarget[p.target], p)
		}
		slices.Sort(targets)
		for _, t := range targets {
			points := byTarget[t]
			points = points[max(0, len(points)-sessionReadings):]
			lines = append(lines, fmt.Sprintf("%s %s on %s, the newest %d readings (time, value, change, per second, ms to answer):", o, names[i], t, len(points)))
			for _, p := range points {
				line := fmt.Sprintf("%s %s %s %s %d", p.at.Format(time.RFC3339), num(p.value), num(p.delta), num(p.rate), p.latency)
				if p.err != "" {
					line += " error: " + p.err
				}
				lines = append(lines, line)
			}
		}
	}
	u.askAbout(cmpOr(s.Name, strings.Join(names, ", ")), lines)
}
