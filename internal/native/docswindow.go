package native

import (
	"io/fs"
	"slices"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/guide"
	"SnmpLens/pkg/mib"
)

// The documentation is the site's pages, which the executable carries, in a window of its
// own beside SnmpLens (design/offline-docs.md): it finds what is asked in the person's own
// words, shows how things are here at this moment (docshere.go), and its links open the
// very place they speak of (docsplaces.go).

// docsWindow is what the interface keeps of it.
type docsWindow struct {
	sideWindow
	// over says that it is drawn over SnmpLens, where there can be no other window.
	over    bool
	overDlg kit.Dialog

	// pages are the files, and book what they say, nil until they have been read.
	pages  fs.FS
	book   *guide.Book
	finder *guide.Finder
	// translated says that some of the book is in the window's language, not English.
	translated bool
	places     *guide.Index
	spoken     string // the language places was made in
	reading    bool
	failed     string
	// english is what a place is also found by.
	english *i18n.Catalog

	// at is what is shown, and back and ahead what the arrows show again.
	at          docsAt
	back, ahead []docsAt
	page        docsPage
	list        widget.List
	contents    widget.List
	home        widget.List
	results     widget.List
	// chapters are the contents as they are drawn, by the address of what each opens.
	chapters map[string]*widget.Clickable
	// shown is the page the contents were last moved to.
	shown *guide.Page
	// aside has the contents shown over the page, where they have no room beside it.
	aside bool

	find  widget.Editor
	focus bool
	// query is what was last looked for, hits what was found and on the one Enter opens.
	query string
	hits  []*docsHit
	read  []guide.Reading
	on    int
	// lit are the words to be seen in the page a search opened.
	lit map[string]bool

	follow widget.Bool
	// followed is the place last shown for where the person is.
	followed string
	// wanted is the address to show once the pages are read.
	wanted string
	// placed is where they were as of the last frame of SnmpLens's own window.
	placed string

	// answer is, less one, the entry of the Assistant's conversation shown in the place of
	// the page.
	answer int
	again  widget.Editor
	talk   widget.List
	here   docsHere

	goBack, goAhead, menu, clear, where, site, ask, send, stop, panel, leave widget.Clickable
	backTip, aheadTip, menuTip, followTip                                    kit.Tip
}

// docsAt is a page and how far down it, or what the Assistant answered; no page is the
// start.
type docsAt struct {
	page   *guide.Page
	pos    layout.Position
	answer int
}

// docsHit is something found: a place, a section, or an object of the loaded MIBs, or the
// question itself, for the Assistant.
type docsHit struct {
	click widget.Clickable
	place *docPlace
	found *guide.Found
	node  *mib.Node
	ask   bool
}

// The shapes the window takes with its width: the contents beside the page, the page with
// what is found beside it, the page alone.
type docsShape int

const (
	docsGuide docsShape = iota
	docsReader
	docsBook
)

func docsShapeOf(width unit.Dp) docsShape {
	switch {
	case width >= 980:
		return docsBook
	case width >= 620:
		return docsReader
	}
	return docsGuide
}

// tongues are the languages a place is found in.
func (d *docsWindow) tongues(tr *i18n.Catalog) []*i18n.Catalog {
	if d.english == nil || tr.Locale() == "en" {
		return []*i18n.Catalog{tr}
	}
	return []*i18n.Catalog{tr, d.english}
}

// openDocs shows the documentation, about a place when it is given one, as it was left
// otherwise.
func (u *ui) openDocs(place string) {
	d := &u.docs
	d.init()
	if place != "" {
		d.followed = place
		u.docsAbout(place)
	}
	if u.m.assist.found {
		u.readAssistantAccess()
	}
	switch {
	case d.begin == nil:
		d.open, d.over = true, true
		d.focus = place == ""
	case d.open:
		d.front()
	default:
		d.focus = place == ""
		d.start(u.th, u.tr.T("native.docs.title"))
	}
}

// openDocsAt shows the page that has an address on the site.
func (u *ui) openDocsAt(address string) {
	d := &u.docs
	if !d.drawing { // where it is asked for in the documentation, it is there
		u.openDocs("")
		d.focus = false
	}
	if d.book == nil {
		d.wanted = address
		return
	}
	u.docsFollowLink(nil, address)
}

// pageLink is a link to a page of the documentation in what an agent wrote.
type pageLink struct {
	click widget.Clickable
	to    string
}

// pageLinks makes the links of a text to the documentation ones that can be pressed. Any
// other stays its words: an answer may repeat what a device sent.
func pageLinks(blocks []noteBlock) []*pageLink {
	var out []*pageLink
	each := func(spans []kit.Span) {
		for i := range spans {
			if s := &spans[i]; strings.HasPrefix(s.Link, guide.Site) {
				l := &pageLink{to: s.Link}
				s.Click = &l.click
				out = append(out, l)
			}
		}
	}
	for i := range blocks {
		each(blocks[i].spans)
		for _, r := range blocks[i].rows {
			for _, c := range r {
				each(c)
			}
		}
	}
	return out
}

func (d *docsWindow) init() {
	if d.chapters != nil {
		return
	}
	d.chapters = map[string]*widget.Clickable{}
	d.find.SingleLine, d.find.Submit = true, true
	d.again.SingleLine, d.again.Submit = true, true
	for _, l := range []*widget.List{&d.list, &d.contents, &d.home, &d.results, &d.talk} {
		l.Axis = layout.Vertical
	}
}

// docsRead reads the pages the first time they are wanted, and again in another language.
func (u *ui) docsRead() {
	d := &u.docs
	if d.reading || d.failed != "" || d.book != nil && d.book.Lang == u.tr.Locale() {
		return
	}
	if d.pages == nil {
		d.failed = u.tr.T("native.docs.none")
		return
	}
	d.reading = true
	pages, locales, in := d.pages, u.locales, guide.Tongue{Code: u.tr.Locale(), Say: u.tr.Name}
	go func() {
		book, err := guide.Load(pages, in)
		var finder *guide.Finder
		var english *i18n.Catalog
		if err == nil {
			finder = book.Finder()
			english, err = i18n.Load(locales, "en")
		}
		u.m.post(func() {
			d.reading = false
			if err != nil {
				d.failed = err.Error()
				return
			}
			d.book, d.finder, d.english, d.translated = book, finder, english, book.Translated()
			d.query, d.shown = "", nil
			// The same pages, in the language it is now.
			for _, l := range [][]docsAt{d.back, d.ahead} {
				for i := range l {
					l[i].page = pageOf(book, l[i].page)
				}
			}
			d.at.page = pageOf(book, d.at.page)
			switch {
			case d.wanted != "":
				u.docsFollowLink(nil, d.wanted)
				d.wanted = ""
			case d.followed != "" && d.at.page == nil:
				u.docsAbout(d.followed)
			}
		})
	}()
}

// pageOf is a page as a book has it, nil for none.
func pageOf(b *guide.Book, p *guide.Page) *guide.Page {
	if p == nil {
		return nil
	}
	return b.Page(p.File)
}

// docsAbout shows what the pages say of a place.
func (u *ui) docsAbout(place string) {
	d := &u.docs
	if d.book == nil {
		return // once they are read
	}
	if s := explained(d.book, place); s != nil {
		u.docsShow(s)
	}
}

// docsShow opens a section, and keeps the way back.
func (u *ui) docsShow(s *guide.Section) {
	d := &u.docs
	d.aside = false
	if d.at.page != s.Page || d.answer != 0 {
		d.leaveFor(docsAt{page: s.Page})
	}
	d.build(u)
	d.list.Position = layout.Position{First: d.page.heads[s], BeforeEnd: true}
	if d.page.heads[s] <= 1 {
		d.list.Position.First = 0
	}
}

// leaveFor changes what is shown, and keeps where the last was left.
func (d *docsWindow) leaveFor(to docsAt) {
	d.at.pos, d.at.answer = d.list.Position, d.answer
	d.back = append(d.back, d.at)
	if len(d.back) > 100 {
		d.back = slices.Delete(d.back, 0, 1)
	}
	d.ahead = nil
	d.at, d.answer = to, to.answer
	d.list.Position = to.pos
}

// docsStep goes back to what was shown before, or ahead again.
func (u *ui) docsStep(ahead bool) {
	d := &u.docs
	if d.answer != 0 {
		d.answer = 0
		return
	}
	from, to := &d.back, &d.ahead
	if ahead {
		from, to = to, from
	}
	if len(*from) == 0 {
		return
	}
	d.at.pos = d.list.Position
	*to = append(*to, d.at)
	d.at = (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	d.list.Position, d.answer = d.at.pos, d.at.answer
	d.build(u)
}

// docsFollowLink opens where a link of a page leads: another section, or the browser.
func (u *ui) docsFollowLink(from *guide.Page, link string) {
	if s, outside := u.docs.book.Follow(from, link); s != nil {
		u.docsShow(s)
	} else if outside != "" {
		u.browse(outside)
	}
}

// docsSay says something in the window's corner.
func (u *ui) docsSay(gtx C, key string, state kit.State) {
	u.saysHere().Add(u.tr.T(key), state, gtx.Now)
	gtx.Execute(op.InvalidateCmd{})
}

// docsSearch looks for what is typed among the places, the pages and the names of the
// loaded MIBs.
func (u *ui) docsSearch() {
	d := &u.docs
	text := strings.TrimSpace(d.find.Text())
	if text == d.query && (d.spoken == u.tr.Locale() || d.book == nil) {
		return
	}
	if d.places == nil || d.spoken != u.tr.Locale() {
		if d.english == nil {
			return // the pages first
		}
		d.places, d.spoken = u.placeIndex(), u.tr.Locale()
	}
	d.query, d.hits, d.read, d.on = text, nil, nil, 0
	d.results.Position = layout.Position{}
	if text == "" {
		d.lit = nil
		return
	}
	pages := d.finder.Search(text, 14)
	places := d.places.Search(text)
	for i, p := range places {
		// Those that answer the whole of it, and are not far behind the first.
		if i == 3 || p.Score < places[0].Score*0.6 || p.Share < 0.7 {
			break
		}
		d.hits = append(d.hits, &docsHit{place: &docPlaces[p.Doc]})
	}
	for _, n := range u.mib.namedLike(text, 3) {
		d.hits = append(d.hits, &docsHit{node: n})
	}
	for i := range pages {
		if pages[i].Score < pages[0].Score*0.25 {
			break
		}
		d.hits = append(d.hits, &docsHit{found: &pages[i]})
	}
	if len(pages) > 0 {
		d.read = pages[0].Read
	}
	if u.m.assist.found {
		d.hits = append(d.hits, &docsHit{ask: true})
	}
}

// take opens what was found.
func (u *ui) take(gtx C, h *docsHit, narrow bool) {
	d := &u.docs
	switch {
	case h.place != nil:
		u.goPlace(gtx, h.place.id, "")
	case h.node != nil:
		u.goPlace(gtx, "mib/library", h.node.Name)
	case h.ask:
		u.docsAsk(d.find.Text())
		d.clearFind()
	case h.found != nil:
		d.lit = h.found.Words
		u.docsShow(h.found.Section)
		if narrow {
			lit := d.lit
			d.clearFind()
			d.lit = lit
		}
	}
}

func (d *docsWindow) clearFind() {
	d.find.SetText("")
	d.query, d.hits, d.read, d.lit = "", nil, nil, nil
}

// docsAsk has the Assistant answer here, in the conversation it has with this person: what
// is being typed to it in its own panel is left alone.
func (u *ui) docsAsk(question string) {
	d, p := &u.docs, u.m.assist
	question = strings.TrimSpace(question)
	if question == "" || p.answering || u.closed() {
		return
	}
	typed, about := p.question.Text(), p.attached
	p.attached = nil
	if s := d.section(); s != nil {
		p.attached = &attachment{label: s.Page.Title, text: "The person is reading SnmpLens's documentation: " + s.Address() + " (" + s.Title + ")."}
	}
	from := len(p.entries)
	u.askAssistant(question)
	p.question.SetText(typed)
	p.attached = about
	d.answer = from + 1
	d.talk.Position = layout.Position{}
}

// section is the one at the top of the page being read.
func (d *docsWindow) section() *guide.Section {
	if d.at.page == nil || d.page.of != d.at.page {
		return nil
	}
	return d.page.at(d.list.Position.First)
}

// closed says that SnmpLens shows nothing to whoever is there: they have to sign in, or
// another window has it. The pages are anybody's to read, and nothing else.
func (u *ui) closed() bool { return u.team.covered() || u.shut }

// docsFrame lays out the documentation's window.
func (u *ui) docsFrame(gtx C) {
	d := &u.docs
	defer u.sideFrame(gtx, &d.sideWindow)()
	gtx = u.zoomed(gtx)
	u.takeMessages(gtx)
	u.teamRead()
	u.watchIdle(gtx)
	paint.FillShape(gtx.Ops, u.th.C.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.sideBar(gtx, u.tr.T("native.docs.title")) }),
		layout.Flexed(1, u.docsBody))
	u.th.Toasts(&d.toasts).Layout(gtx)
	u.docsKeys(gtx)
	d.called(u.tr.T("native.docs.title"))
}

// docsOverlay is the documentation over SnmpLens, where there is no other window.
func (u *ui) docsOverlay(gtx C) {
	d := &u.docs
	if !d.open || !d.over {
		return
	}
	if d.overDlg.Dismissed(gtx) {
		d.open, d.over = false, false
		return
	}
	u.th.Dialog(&d.overDlg, u.tr.T("native.docs.title")).WithIcon("book-open").Wide(1100).Large().Layout(gtx, u.docsBody, nil)
	u.docsKeys(gtx)
}

// docsFollows has the documentation's window look at where the person went, at the end of
// a frame of SnmpLens's own.
func (u *ui) docsFollows() {
	d := &u.docs
	if d.open && !d.over && d.wake != nil && d.placed != u.placeNow() {
		d.placed = u.placeNow()
		d.wake()
	}
}

func (u *ui) docsUpdate(gtx C, shape docsShape) {
	d := &u.docs
	u.docsRead()
	if now := u.placeNow(); d.follow.Value && now != d.followed && !u.closed() {
		d.followed = now
		u.docsAbout(now)
	}
	if d.follow.Update(gtx) {
		if d.follow.Value {
			d.followed = u.placeNow()
			u.docsAbout(d.followed)
		}
		u.m.invalidate() // SnmpLens's own window is what keeps it (layoutdoc.go)
	}
	if d.goBack.Clicked(gtx) {
		u.docsStep(false)
	}
	if d.goAhead.Clicked(gtx) {
		u.docsStep(true)
	}
	if d.menu.Clicked(gtx) {
		d.aside = !d.aside
	}
	if d.where.Clicked(gtx) {
		d.followed = u.placeNow()
		u.docsAbout(d.followed)
	}
	if d.site.Clicked(gtx) {
		if s := d.section(); s != nil {
			u.browse(s.Address())
		} else {
			u.browse(guide.Site + "documentation.html")
		}
	}
	if d.clear.Clicked(gtx) {
		d.clearFind()
		d.focus = true
	}
	for address, click := range d.chapters {
		for click.Clicked(gtx) {
			file, id, _ := strings.Cut(address, "#")
			if p := d.book.Page(file); p != nil {
				if s := p.Section(id); s != nil {
					u.docsShow(s)
				}
			}
		}
	}
	for _, l := range d.page.links {
		if l.click.Clicked(gtx) {
			if l.span.Go != "" {
				u.goPlace(gtx, l.span.Go, l.span.With)
			} else {
				u.docsFollowLink(d.at.page, l.span.Link)
			}
			break // the page may be another
		}
	}
	for _, c := range d.page.codes {
		if c.copy.Clicked(gtx) {
			u.copyAs(gtx, c.text, u.tr.T("native.docs.code"))
		}
	}
	u.docsHereUpdate(gtx)
	u.docsTalkUpdate(gtx)
	u.docsFindUpdate(gtx, shape)
}

func (u *ui) docsFindUpdate(gtx C, shape docsShape) {
	d := &u.docs
	// The arrows and Escape before the field, which reads them too.
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &d.find, Name: key.NameDownArrow}, key.Filter{Focus: &d.find, Name: key.NameUpArrow}, key.Filter{Focus: &d.find, Name: key.NameEscape})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch {
		case e.Name == key.NameEscape && d.find.Text() == "":
			gtx.Execute(key.FocusCmd{})
			d.escape(u)
		case e.Name == key.NameEscape:
			d.clearFind()
		case len(d.hits) > 0:
			step := 1
			if e.Name == key.NameUpArrow {
				step = -1
			}
			d.on = min(max(d.on+step, 0), len(d.hits)-1)
			if p := &d.results.Position; d.on < p.First || d.on >= p.First+p.Count-1 {
				d.results.ScrollTo(max(d.on-1, 0))
			}
		}
	}
	enter := submitted(gtx, &d.find)
	u.docsSearch()
	if enter && d.on < len(d.hits) {
		u.take(gtx, d.hits[d.on], shape == docsGuide)
	}
	for _, h := range slices.Clone(d.hits) {
		if h.click.Clicked(gtx) {
			d.on = max(slices.Index(d.hits, h), 0)
			u.take(gtx, h, shape == docsGuide)
			break
		}
	}
	if d.focus {
		d.focus = false
		gtx.Execute(key.FocusCmd{Tag: &d.find})
	}
}

// docsTalkUpdate reads what is asked of the Assistant from here.
func (u *ui) docsTalkUpdate(gtx C) {
	d, p := &u.docs, u.m.assist
	if d.ask.Clicked(gtx) {
		s := d.section()
		if s != nil && p.found && !u.closed() {
			d.answer = len(p.entries) + 1
			d.again.SetText(u.tr.T("native.docs.askAbout", "title", s.Title))
			d.again.SetCaret(d.again.Len(), 0)
			gtx.Execute(key.FocusCmd{Tag: &d.again})
		}
	}
	if d.answer == 0 || u.closed() {
		return
	}
	if d.answer > len(p.entries)+1 {
		d.answer = 0 // the conversation was begun again
		return
	}
	if submitted(gtx, &d.again) || d.send.Clicked(gtx) {
		from, text := d.answer, d.again.Text()
		if strings.TrimSpace(text) != "" && !p.answering {
			u.docsAsk(text)
			d.answer = from // what was said before stays above
			d.again.SetText("")
			d.talk.Position.BeforeEnd = false
		}
	}
	if d.stop.Clicked(gtx) {
		p.halt()
	}
	if d.leave.Clicked(gtx) {
		d.answer = 0
	}
	if d.panel.Clicked(gtx) {
		u.goPlace(gtx, "assistant", "")
	}
	if p.allow.Clicked(gtx) {
		u.goPlace(gtx, "settings/agent", "")
	}
	u.entriesUpdate(gtx)
}

// escape steps back one thing at a time.
func (d *docsWindow) escape(u *ui) {
	switch {
	case d.find.Text() != "":
		d.clearFind()
	case d.aside:
		d.aside = false
	case d.answer != 0:
		d.answer = 0
	case d.lit != nil:
		d.lit = nil
	case d.over:
		d.open, d.over = false, false
	}
}

// docsKeys reads the keys of the window, once everything in it is laid out.
func (u *ui) docsKeys(gtx C) {
	d := &u.docs
	for {
		filters := []event.Filter{
			key.Filter{Required: key.ModShortcut, Name: "F"},
			key.Filter{Required: key.ModShortcut, Name: "K"},
			key.Filter{Required: key.ModShortcut | key.ModShift, Name: "A"},
			key.Filter{Required: key.ModAlt, Name: key.NameLeftArrow},
			key.Filter{Required: key.ModAlt, Name: key.NameRightArrow},
			key.Filter{Name: key.NameF1},
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NamePageDown},
			key.Filter{Name: key.NamePageUp},
			key.Filter{Name: key.NameHome},
			key.Filter{Name: key.NameEnd},
			key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameUpArrow},
		}
		if !gtx.Focused(&d.find) && !gtx.Focused(&d.again) { // where it is a space
			filters = append(filters, key.Filter{Name: key.NameSpace, Optional: key.ModShift})
		}
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		gtx.Execute(op.InvalidateCmd{})
		u.th.Use(gtx.Now)
		page := gtx.Constraints.Max.Y - gtx.Dp(160)
		scroll := func(by int) {
			d.list.Position.Offset += by
			d.list.Position.BeforeEnd = true
		}
		switch e.Name {
		case "F", "K":
			d.focus = true
		case "A":
			u.setAnonymous(!u.anon.on)
		case key.NameLeftArrow:
			u.docsStep(false)
		case key.NameRightArrow:
			u.docsStep(true)
		case key.NameF1:
			d.followed = u.placeNow()
			u.docsAbout(d.followed)
		case key.NameEscape:
			d.escape(u)
		case key.NamePageDown:
			scroll(page)
		case key.NamePageUp:
			scroll(-page)
		case key.NameSpace:
			if e.Modifiers.Contain(key.ModShift) {
				page = -page
			}
			scroll(page)
		case key.NameDownArrow:
			scroll(gtx.Dp(60))
		case key.NameUpArrow:
			scroll(-gtx.Dp(60))
		case key.NameHome:
			d.list.Position = layout.Position{BeforeEnd: true}
		case key.NameEnd:
			d.list.Position = layout.Position{BeforeEnd: false}
		}
	}
}

// namedLike are the objects whose name begins as typed, the one called exactly so first.
func (t *mibTree) namedLike(text string, most int) []*mib.Node {
	if len(text) < 3 || strings.ContainsAny(text, " \t") {
		return nil
	}
	var out []*mib.Node
	for _, n := range t.byOID {
		if len(n.Name) >= len(text) && strings.EqualFold(n.Name[:len(text)], text) || n.Oid == strings.TrimPrefix(text, ".") {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b *mib.Node) int {
		if len(a.Name) != len(b.Name) {
			return len(a.Name) - len(b.Name)
		}
		return strings.Compare(a.Oid, b.Oid)
	})
	return out[:min(len(out), most)]
}

// docsHereEvery is how often what is here is read again while a page shows it.
const docsHereEvery = 5 * time.Second
