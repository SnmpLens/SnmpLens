package native

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// What a person says of a cable, which no port says: its type, and the ID it has in their
// records and on its label (#438). It is kept by the port at one of its ends, as the real
// speed of a link is, and so is the same on every map; on a plan it is of the cable drawn.

// cablePage is what is said of the cables of the map shown, and the entry of it.
type cablePage struct {
	// said is what is said of each cable, by its link's key, worked out again when the map
	// is drawn again or rev moves; types are those people wrote themselves, the most used
	// first, and how many cables are of each.
	said   map[string]cableSaid
	types  []string
	many   map[string]int
	at     [2]int
	rev    int
	noneOf bool // nothing is said of any

	// of is the link the fields are of, and was what they were filled with.
	of          string
	open, focus bool
	was         app.CableNote
	kind, id    widget.Editor
	chips, rows map[string]*widget.Clickable
	edit, done  widget.Clickable

	bringing cableImport
}

// cableSaid is what is said of a cable, and what goes against it: what its ports say, and
// another cable of the same ID, by its link's key.
type cableSaid struct {
	app.CableNote
	against *topology.Mismatch
	twin    string
}

func (s *cableSaid) wrong() bool { return s.against != nil || s.twin != "" }

// cableEnds are the ports a cable is known by: those of the devices that are asked, the
// targets first, which somebody who sees some of them is allowed.
func (p *topoPage) cableEnds(l topology.Link) []app.CableEnd {
	var listed, others []app.CableEnd
	if !l.Wired() {
		return nil
	}
	for _, end := range [2][2]string{{l.A, l.APort}, {l.B, l.BPort}} {
		if end[1] == "" {
			continue
		}
		for _, address := range p.asked[end[0]] {
			e := app.CableEnd{Address: address, Port: end[1]}
			if _, ok := p.knownAt(address); ok {
				listed = append(listed, e)
			} else {
				others = append(others, e)
			}
		}
	}
	return append(listed, others...)
}

// noted says that something can be said of a link: it is a cable that has a port to be
// known by.
func (p *topoPage) noted(l topology.Link) bool {
	return l.Wired() && (p.planned() || len(p.cableEnds(l)) > 0)
}

func (p *topoPage) readCables() *cablePage {
	n := &p.cables
	if at := [2]int{p.drawings, n.rev}; n.said == nil || n.at != at {
		n.at = at
		n.said, n.many = map[string]cableSaid{}, map[string]int{}
		plan := p.shown().Plan
		first, last := map[string]string{}, map[string]string{}
		for i := range p.all.Links {
			l := &p.all.Links[i]
			var note app.CableNote
			if plan == nil {
				if len(p.doc.Cables) > 0 {
					note = p.doc.Cables.Of(p.cableEnds(*l)...)
				}
			} else if c := plan.cable(l.Key); c != nil {
				note = c.Said()
			}
			if note == (app.CableNote{}) {
				continue
			}
			key := linkKey(*l)
			n.said[key] = cableSaid{CableNote: note, against: l.Cable.Against(note.Type)}
			if id := strings.ToLower(note.ID); id != "" {
				if first[id] == "" {
					first[id] = key
				}
				last[id] = key
			}
		}
		n.noneOf = len(n.said) == 0
		for key, s := range n.said {
			id := strings.ToLower(s.ID)
			if id == "" || first[id] == last[id] {
				continue
			}
			if s.twin = first[id]; s.twin == key {
				s.twin = last[id]
			}
			n.said[key] = s
		}
		add := func(t string) {
			if _, of := topology.CableType(t); of == nil && t != "" {
				n.many[t]++
			}
		}
		for _, c := range p.doc.Cables {
			add(c.Type)
		}
		for _, m := range p.doc.Maps {
			if m.Plan != nil {
				for i := range m.Plan.Cables {
					add(m.Plan.Cables[i].CableType)
				}
			}
		}
		n.types = slices.SortedFunc(maps.Keys(n.many), func(a, b string) int {
			return cmp.Or(n.many[b]-n.many[a], naturalCompare(a, b), cmp.Compare(a, b))
		})
	}
	return n
}

// cableSaid is what is said of a cable of the map shown.
func (p *topoPage) cableSaid(l topology.Link) cableSaid {
	if p.graph == nil || p.readCables().noneOf {
		return cableSaid{}
	}
	return p.cables.said[linkKey(l)]
}

// sayCable keeps what is said of a cable of a map that is read. A plan has it with the rest
// of the cable.
func (u *ui) sayCable(n app.CableNote, ends ...app.CableEnd) bool {
	p := &u.network.topo
	if p.doc.Cables == nil {
		p.doc.Cables = app.CableNotes{}
	}
	if err := p.doc.Cables.Say(n, ends...); err != nil {
		u.m.tell(message{key: "native.cable.tooMany", args: []any{"count", app.MaxCables}}, kit.StateBad)
		return false
	}
	p.cables.rev++
	p.touch(nameSettles)
	return true
}

// mayCables says that whoever is here may say what the cables are.
func (u *ui) mayCables() bool { return u.may(accounts.Operator) && u.team.now.KeepsCables() }

// forCables is a button for whoever may, and for the others one that says why not.
func (u *ui) forCables(click *widget.Clickable, b kit.ButtonStyle) layout.Widget {
	if u.may(accounts.Operator) && !u.team.now.KeepsCables() {
		return u.notFor(click, u.reason(team.Earlier), b.Off(true).Layout)
	}
	return u.forRole(click, accounts.Operator, b)
}

// cablesBarred is why whoever is here may not, "" when they may.
func (u *ui) cablesBarred() string {
	if why := u.barredTo(accounts.Operator); why != "" || u.mayCables() {
		return why
	}
	return u.reason(team.Earlier)
}

func (u *ui) cablesUpdate(gtx C) {
	p := &u.network.topo
	n := &p.cables
	u.cableImportUpdate(gtx)
	for k, click := range n.rows {
		if click.Clicked(gtx) {
			p.goToCable(gtx.Now, k)
		}
	}
	l, _, ok := p.linkNow()
	if !ok || p.planned() || !p.noted(l) || !u.mayCables() {
		n.of, n.open = "", false
		return
	}
	n.kind.SingleLine, n.id.SingleLine = true, true
	n.kind.Submit, n.id.Submit = true, true
	now := p.cableSaid(l).CableNote
	if n.of != p.link {
		n.of, n.open = p.link, false
	}
	if n.edit.Clicked(gtx) {
		n.open, n.focus = true, true
		n.fill(now)
	}
	if !n.open {
		return
	}
	if now != n.was {
		n.fill(now) // somebody else says it another way
	}
	done := submitted(gtx, &n.kind, &n.id)
	for _, ed := range []*widget.Editor{&n.kind, &n.id} {
		for {
			e, ok := gtx.Event(key.Filter{Focus: ed, Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := e.(key.Event); ok && e.State == key.Press {
				done = true
			}
		}
	}
	if t := n.offered(gtx); t != "" {
		n.kind.SetText(t)
	}
	if is := (app.CableNote{Type: n.kind.Text(), ID: n.id.Text()}).Tidy(); is != now && u.sayCable(is, p.cableEnds(l)...) {
		n.was = is
	}
	if n.done.Clicked(gtx) || done {
		n.open = false
	}
	if n.focus {
		n.focus = false
		gtx.Execute(key.FocusCmd{Tag: &n.id})
	}
}

func (n *cablePage) fill(now app.CableNote) {
	n.was = now
	putText(&n.kind, now.Type)
	putText(&n.id, now.ID)
}

// goToCable goes to a cable of the map shown, by its link's key.
func (p *topoPage) goToCable(now time.Time, key string) bool {
	if _, ok := p.linkAt[key]; !ok {
		return false
	}
	p.choose(chosen{link: key})
	p.flyToLink(now, key)
	return true
}

// offered is the type that is pressed among those offered, "" when none is.
func (n *cablePage) offered(gtx C) (taken string) {
	for t, click := range n.chips {
		if click.Clicked(gtx) {
			taken = t
		}
	}
	return taken
}

// offering says that the keyboard is on one of them.
func (n *cablePage) offering(gtx C) bool {
	for _, click := range n.chips {
		if gtx.Focused(click) {
			return true
		}
	}
	return false
}

func (u *ui) familyWord(id string) string {
	tr := u.tr
	switch id {
	case topology.SingleMode:
		return tr.T("native.cable.singleMode")
	case topology.Multimode:
		return tr.T("native.cable.multimode")
	case topology.TwistedPair:
		return tr.T("native.cable.twistedPair")
	}
	return tr.T("native.cable.direct")
}

// ownTypes is how many of the types people wrote are offered.
const ownTypes = 6

// typeOffers are the types there are for a cable of a medium, a line a family, then those
// written on other cables. written is the type it is of.
func (u *ui) typeOffers(medium layers.Medium, written string) layout.Widget {
	n := u.network.topo.readCables()
	c := u.th.C
	line := func(name string, types []string) layout.Widget {
		chips := make([]func(C) D, len(types))
		for i, t := range types {
			click := clickAt(&n.chips, t)
			chips[i] = func(gtx C) D { return u.chip(gtx, click, t, t == written, c.Accent, false, nil) }
		}
		return func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(74)
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return layout.Inset{Top: 4}.Layout(gtx, u.th.Label(12, c.Muted, name).Layout)
				}),
				layout.Flexed(1, func(gtx C) D { return kit.Flow(gtx, 5, chips...) }))
		}
	}
	var rows []layout.Widget
	for i := range topology.CableFamilies {
		if f := &topology.CableFamilies[i]; medium == "" || f.Medium == medium || f.Medium == "" {
			rows = append(rows, line(u.familyWord(f.ID), f.Types))
		}
	}
	// Less the one that is being written, which would be offered letter by letter.
	own := slices.DeleteFunc(slices.Clone(n.types), func(t string) bool { return t == written && n.many[t] == 1 })
	if len(own) > 0 {
		rows = append(rows, line(u.tr.T("native.cable.own"), own[:min(len(own), ownTypes)]))
	}
	return func(gtx C) D { return u.rows(gtx, 6, rows...) }
}

// cableNoteRows are what is said of the cable described, under its two ends, or the entry
// of it.
func (u *ui) cableNoteRows(l topology.Link) []layout.Widget {
	p := &u.network.topo
	n := &p.cables
	th, tr := u.th, u.tr
	c := th.C
	s := p.cableSaid(l)
	open := n.open && n.of == linkKey(l)
	if !p.noted(l) || !open && s.CableNote == (app.CableNote{}) && !u.may(accounts.Operator) {
		return nil
	}
	rows := []layout.Widget{layout.Spacer{Height: 10}.Layout, th.Rule}
	add := func(space unit.Dp, w layout.Widget) { rows = append(rows, layout.Spacer{Height: space}.Layout, w) }
	head := func(button layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, c.Text, tr.T("native.cable.title")).Bold().Layout), layout.Rigid(button))
		}
	}
	medium := layers.Medium("")
	if l.Cable != nil {
		medium = l.Cable.Medium
	}
	switch {
	case open:
		u.anon.anonMask(&n.id)
		add(8, head(th.IconButton(&n.done, "check").Smaller().Layout))
		add(4, u.named(tr.T("native.cable.id"), th.Field(&n.id, "").Code().Layout))
		add(10, u.named(tr.T("native.cable.type"), th.Field(&n.kind, "").Layout))
		add(8, u.typeOffers(medium, s.Type))
	case s.CableNote == (app.CableNote{}):
		add(6, u.forCables(&n.edit, th.Button(&n.edit, kit.Tertiary, tr.T("native.cable.describe")).WithIcon("tag").Smaller()))
	default:
		edit := func(gtx C) D { return D{} }
		if u.may(accounts.Operator) {
			edit = u.forCables(&n.edit, th.IconButton(&n.edit, "pencil").Smaller())
		}
		add(6, head(edit))
		add(2, func(gtx C) D {
			var parts []func(C) D
			if s.ID != "" {
				parts = append(parts, th.Code(14, c.Text, u.anon.shownSecret(s.ID)).Bold().Layout)
			}
			if s.Type != "" {
				parts = append(parts, th.Label(13, c.TextLight, u.typeWords(s.Type)).Layout)
			}
			return kit.Flow(gtx, 10, parts...)
		})
	}
	for _, why := range u.cableAgainst(s) {
		add(6, func(gtx C) D { return u.statedLines(gtx, kit.StateWarn, why) })
	}
	return rows
}

// typeWords is a type with what kind of fibre it is, which its name says to few.
func (u *ui) typeWords(t string) string {
	if _, f := topology.CableType(t); f != nil && f.Medium == layers.Fibre {
		return t + " · " + strings.ToLower(u.familyWord(f.ID))
	}
	return t
}

// cableAgainst is what goes against what is said of a cable, in words. It is said and
// nothing more: whoever looks at the cable knows better.
func (u *ui) cableAgainst(s cableSaid) (why []string) {
	p := &u.network.topo
	tr := u.tr
	if m := s.against; m != nil {
		switch {
		case m.Module != "":
			why = append(why, tr.T("native.cable.otherFibre", "module", m.Module, "fibre", strings.ToLower(u.familyWord(m.Family))))
		case p.planned():
			_, f := topology.CableType(s.Type)
			why = append(why, tr.T("native.cable.isMedium", "type", s.Type, "medium", u.mediumWord(f.Medium)))
		default:
			why = append(why, tr.T("native.cable.otherMedium", "medium", u.mediumWord(m.Medium)))
		}
	}
	if s.twin != "" {
		for i := range p.all.Links {
			if l := &p.all.Links[i]; linkKey(*l) == s.twin {
				why = append(why, tr.T("native.cable.twice", "cable", u.linkEnds(l)))
			}
		}
	}
	return why
}

// linkEnds are the two ends of a link in a line.
func (u *ui) linkEnds(l *topology.Link) string {
	p := &u.network.topo
	end := func(id, port string) string { return strings.TrimSpace(p.label(id, &u.anon) + " " + port) }
	return end(l.A, l.APort) + " — " + end(l.B, l.BPort)
}

// noteWords is what is said of a cable in a line, as drawn: its type, then its ID.
func (u *ui) noteWords(n app.CableNote) string {
	return joinWords([]string{n.Type, u.anon.shownSecret(n.ID)})
}

// cablesListed is the list of the cables of the map, in the layer of the cabling: those
// something goes against first, those that have an ID, then the others.
func (u *ui) cablesListed() []layout.Widget {
	p := &u.network.topo
	n := &p.cables
	th, tr := u.th, u.tr
	c := th.C
	type cable struct {
		l    *topology.Link
		s    cableSaid
		rank int
	}
	var all []cable
	named := 0
	for i := range p.all.Links {
		l := &p.all.Links[i]
		if !p.noted(*l) {
			continue
		}
		k := cable{l: l, s: p.cableSaid(*l), rank: 2}
		if k.s.ID != "" {
			named++
			k.rank = 1
		}
		if k.s.wrong() {
			k.rank = 0
		}
		all = append(all, k)
	}
	if len(all) == 0 {
		return nil
	}
	slices.SortStableFunc(all, func(a, b cable) int { return cmp.Or(a.rank-b.rank, naturalCompare(a.s.ID, b.s.ID)) })
	rows := []layout.Widget{layout.Spacer{Height: 12}.Layout, th.Rule, layout.Spacer{Height: 8}.Layout, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, c.Text, tr.T("native.cable.found")).Bold().Layout),
					layout.Rigid(th.Label(12, c.Muted, tr.T("native.cable.list", "said", named, "all", len(all))).Wrapped(2).Layout))
			}),
			layout.Rigid(func(gtx C) D {
				if !u.may(accounts.Operator) {
					return D{}
				}
				return u.forCables(&n.bringing.open, th.Button(&n.bringing.open, kit.Tertiary, tr.T("native.cable.import")).WithIcon("upload").Smaller())(gtx)
			}))
	}}
	for _, k := range all[:min(len(all), rowsListed)] {
		words, state := u.noteWords(k.s.CableNote), kit.StateGood
		switch k.rank {
		case 0:
			state = kit.StateWarn
			words = joinWords(append([]string{words}, u.cableAgainst(k.s)...))
		case 2:
			state = kit.StateUnknown
			words = joinWords([]string{words, tr.T("native.cable.noID")})
		}
		rows = append(rows, layout.Spacer{Height: 4}.Layout, u.linkRow(k.l, words, state))
	}
	if more := len(all) - rowsListed; more > 0 {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

// cablesWrong says that something goes against what is said of one of them.
func (p *topoPage) cablesWrong() bool {
	for _, s := range p.readCables().said {
		if s.wrong() {
			return true
		}
	}
	return false
}

// cablesFound are the cables whose ID holds what is looked for, those it begins first.
func (u *ui) cablesFound() []*topology.Link {
	p := &u.network.topo
	text := p.findText()
	if len(text) < awayTyped || p.graph == nil || p.readCables().noneOf || u.anon.on {
		return nil
	}
	var found []*topology.Link
	ids := map[*topology.Link]string{}
	for i := range p.all.Links {
		l := &p.all.Links[i]
		if id := strings.ToLower(p.cableSaid(*l).ID); strings.Contains(id, text) {
			if _, ok := p.linkAt[linkKey(*l)]; !ok {
				continue // folded with its two ends, or hidden
			}
			found, ids[l] = append(found, l), id
		}
	}
	rank := func(l *topology.Link) int {
		switch {
		case ids[l] == text:
			return 0
		case strings.HasPrefix(ids[l], text):
			return 1
		}
		return 2
	}
	slices.SortStableFunc(found, func(a, b *topology.Link) int { return cmp.Or(rank(a)-rank(b), naturalCompare(ids[a], ids[b])) })
	return found
}

// cablesFoundRows are they in the list under the search field.
func (u *ui) cablesFoundRows(found []*topology.Link) []layout.Widget {
	th, tr := u.th, u.tr
	if len(found) == 0 {
		return nil
	}
	rows := []layout.Widget{th.Label(12, th.C.TextLight, tr.T("native.cable.found")).Medium().Layout, layout.Spacer{Height: 6}.Layout}
	for _, l := range found[:min(len(found), awayMost)] {
		rows = append(rows, u.cableFoundRow(l))
	}
	if more := len(found) - awayMost; more > 0 {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, th.Label(12, th.C.Muted, tr.T("native.map.more", "count", more)).Layout)
	}
	return rows
}

func (u *ui) cableFoundRow(l *topology.Link) layout.Widget {
	p := &u.network.topo
	th := u.th
	c := th.C
	at := linkKey(*l)
	click := clickAt(&p.cables.rows, at)
	s := p.cableSaid(*l)
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{link: at}, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 2}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "cable", 14, c.Muted) })
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return kit.Flow(gtx, 8, th.Code(13, c.Text, s.ID).Bold().Layout, th.Label(12, c.TextLight, s.Type).Layout)
							}),
							layout.Rigid(th.Label(12, c.Muted, u.linkEnds(l)).Wrapped(2).Layout))
					}))
			})
		})
	}
}

// notesDrawn are what is written on the links of the drawing, by their place in it: links
// that work as one have one text, on the first of them, with the IDs of two at most.
func (p *topoPage) notesDrawn() map[int]app.CableNote {
	if p.graph == nil || !p.planned() && !p.shown().layer(layers.Links) || p.readCables().noneOf {
		return nil
	}
	out := map[int]app.CableNote{}
	done := map[int]bool{}
	for _, links := range p.rings {
		var all app.CableNote
		var ids []string
		for k, i := range links {
			done[i] = true
			s := p.cableSaid(p.graph.Links[i])
			if k == 0 {
				all.Type = s.Type
			} else if all.Type != s.Type {
				all.Type = ""
			}
			if s.ID != "" && !slices.Contains(ids, s.ID) {
				ids = append(ids, s.ID)
			}
		}
		if len(ids) > 2 {
			ids = append(ids[:2:2], "+"+strconv.Itoa(len(ids)-2))
		}
		if all.ID = strings.Join(ids, ", "); all != (app.CableNote{}) {
			out[links[0]] = all
		}
	}
	for i := range p.graph.Links {
		if n := p.cableSaid(p.graph.Links[i]).CableNote; !done[i] && n != (app.CableNote{}) {
			out[i] = n
		}
	}
	return out
}
