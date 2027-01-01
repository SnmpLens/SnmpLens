package native

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	gioapp "gioui.org/app"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/guide"
)

func (f *fakeApp) KeptIn() string { return "/home/ops/.config/SnmpLens" }

// docsShell drives the documentation's window beside SnmpLens's own, as sideLoop does.
type docsShell struct {
	*shell
	r      input.Router
	g      C
	raised int
	hear   listener
}

func (w *docsShell) Perform(system.Action)   { w.raised++ }
func (w *docsShell) Invalidate()             {}
func (w *docsShell) Option(...gioapp.Option) {}

// readDocs opens the documentation with F1, at a width, over the site's own pages.
func readDocs(t *testing.T, width int) *docsShell {
	t.Helper()
	w := &docsShell{shell: newShell(t, 1400)}
	w.size.X = width
	w.g = layout.Context{Ops: new(op.Ops), Source: w.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	w.u.docs.pages = os.DirFS("../../docs")
	w.u.docs.begin = func(string) {}
	w.u.docs.raise = func() { w.raised++ }
	w.press(key.NameF1, 0)
	if !w.u.docs.open {
		t.Fatal("F1 opened nothing")
	}
	w.until(func() bool { return w.u.docs.book != nil || w.u.docs.failed != "" })
	if w.u.docs.failed != "" {
		t.Fatal(w.u.docs.failed)
	}
	w.page()
	return w
}

func (w *docsShell) until(done func() bool) {
	w.t.Helper()
	for end := time.Now().Add(30 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			w.t.Fatal("never came")
		}
		w.page()
	}
}

// page lays out a frame of it.
func (w *docsShell) page() {
	w.g.Reset()
	w.g.Now = time.Now()
	w.g.Constraints = layout.Exact(w.size)
	w.hear.hears(w.u.docs.th, w.g)
	w.u.docsFrame(w.g)
	w.r.Frame(w.g.Ops)
	w.hear.heard(w.t, w.u.docs.th, &w.r, w.g, w.size)
	asked := w.u.docs.sideWindow.asked
	w.u.docs.sideWindow.asked = nil
	for _, f := range asked {
		f(w)
	}
}

func (w *docsShell) hit(name key.Name, mods key.Modifiers) {
	w.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	w.page()
	w.page()
}

func (w *docsShell) pushIn(c *widget.Clickable) {
	w.g.Execute(key.FocusCmd{Tag: c})
	w.page()
	w.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	w.page()
	w.page()
}

func (w *docsShell) search(text string) {
	w.u.docs.find.SetText(text)
	w.page()
	w.page()
}

// titles is what a search gave, in order.
func (w *docsShell) titles() string {
	var out []string
	for _, h := range w.u.docs.hits {
		switch {
		case h.place != nil:
			out = append(out, "> "+w.u.placePath(h.place))
		case h.node != nil:
			out = append(out, "# "+h.node.Name)
		case h.ask:
			out = append(out, "?")
		default:
			out = append(out, h.found.Page.Title+" / "+h.found.Title)
		}
	}
	return strings.Join(out, "\n")
}

// Everything in SnmpLens is explained somewhere, and what the pages name is in it: a tab, a
// tool or a section of the settings added without a word in the documentation fails here.
func TestEveryPlaceIsExplained(t *testing.T) {
	b, err := guide.Load(os.DirFS("../../docs"), guide.English)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range docPlaces {
		if explained(b, p.id) == nil {
			t.Errorf("no section of docs/ has data-for=%q", p.id)
		}
	}
	used := map[string]bool{}
	for _, s := range b.Sections() {
		for _, id := range strings.Fields(s.For) {
			if placeNamed(id) == nil {
				t.Errorf("%s explains %q, which is nowhere", s.Address(), id)
			}
		}
		if s.Here != "" && docsHereKinds[s.Here] == nil {
			t.Errorf("%s: data-here=%q", s.Address(), s.Here)
		}
		used[s.Here] = true
		for _, bl := range s.Blocks {
			for _, sp := range bl.Spans {
				if sp.Go != "" && placeNamed(sp.Go) == nil {
					t.Errorf("%s: data-go=%q", s.Address(), sp.Go)
				}
			}
		}
	}
	for kind := range docsHereKinds {
		if !used[kind] {
			t.Errorf("no section shows how %q is here", kind)
		}
	}
	var tools []string
	for _, k := range netKinds {
		for _, tool := range k.tools {
			tools = append(tools, netPlace(tool.view))
		}
	}
	for _, id := range tools {
		if s := explained(b, id); s != nil && !slices.Contains(strings.Fields(s.For), id) {
			t.Errorf("%s has no words of its own", id)
		}
	}
}

// A link goes where it says, from wherever one is, and asks nothing of any device.
func TestALinkOpensItsPlace(t *testing.T) {
	w := readDocs(t, 1000)
	eng := engine.New(engine.Options{DataDir: t.TempDir()})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	w.app.ntRules = eng
	for _, p := range docPlaces {
		if p.id == "settings/server" || p.id == "assistant" {
			continue // offered where there can be one: below
		}
		w.u.settings.open = false
		w.u.goPlace(w.g, p.id, "")
		w.frame()
		w.frame()
		now := w.u.placeNow()
		if want := p.id; now != want && now != p.in {
			t.Errorf("%s opened %s", want, now)
		}
	}
	if len(w.app.fakeOps.asked()) > 0 {
		t.Errorf("a link asked a device: %v", w.app.fakeOps.asked())
	}
}

func TestALinkFillsThePlaceIn(t *testing.T) {
	w := readDocs(t, 1000)
	w.u.goPlace(w.g, "network/ping", "192.0.2.7")
	w.frame()
	if now := w.u.placeNow(); now != "network/ping" {
		t.Fatal(now)
	}
	if got := w.u.network.ping.target.Text(); got != "192.0.2.7" {
		t.Errorf("the ping is of %q", got)
	}
	if w.u.network.ping.running {
		t.Error("it began by itself")
	}
}

// A link to the Monitor with an object opens "Watch…" on it. Nothing is chosen there by
// another link, so that one is let go of; once a device is, it stays.
func TestALinkWatchesAnObject(t *testing.T) {
	w := readDocs(t, 1000)
	w.u.goPlace(w.g, "monitor", "ifOperStatus")
	w.frame()
	a := w.u.watching.adding
	if a == nil || !a.object || a.form == nil || w.u.placeNow() != "monitor/watch" {
		t.Fatalf("at %s: %+v", w.u.placeNow(), a)
	}
	w.u.goPlace(w.g, "traps", "")
	if w.frame(); w.u.placeNow() != "monitor/watch" {
		t.Errorf("the form was let go of, at %s", w.u.placeNow())
	}
	w.u.closeWatch()
	w.u.goPlace(w.g, "monitor/watch", "")
	w.frame()
	w.u.goPlace(w.g, "monitor/models", "")
	if w.frame(); w.u.watching.adding != nil || w.u.placeNow() != "monitor/models" {
		t.Errorf("at %s", w.u.placeNow())
	}
	w.u.goPlace(w.g, "monitor", "")
	if w.frame(); w.u.placeNow() != "monitor" {
		t.Errorf("at %s", w.u.placeNow())
	}
	w.u.openWatch("192.0.2.1")
	w.frame()
	w.u.goPlace(w.g, "traps", "")
	if w.frame(); w.u.placeNow() != "monitor/watch" {
		t.Error("a device had been chosen")
	}
}

// What is being written in SnmpLens is never closed for a link.
func TestALinkClosesNothingThatIsBeingWritten(t *testing.T) {
	w := readDocs(t, 1000)
	goes := func(id string) bool {
		t.Helper()
		w.frame()
		w.u.goPlace(w.g, id, "")
		w.frame()
		return w.u.placeNow() == id
	}
	// Nothing was written in them.
	w.u.openSection("general")
	if !goes("traps") {
		t.Errorf("the settings nobody changed stay: at %s", w.u.placeNow())
	}
	w.u.welcome.open = true
	if !goes("events") || w.u.welcome.open {
		t.Error("the welcome stays")
	}
	// Something was.
	w.u.openSection("general")
	w.u.settings.general.timeout.SetText("9")
	if goes("traps") || !w.u.settings.open {
		t.Error("the settings were closed over a change")
	}
	if !goes("settings/agent") {
		t.Error("another section of them cannot be shown")
	}
	w.u.settings.open = false
	w.u.settings.resetting = false
	w.u.openTargets(false)
	w.u.targets.question = &targetQuestion{}
	if goes("traps") {
		t.Error("a question was closed")
	}
	w.u.targets.question = nil
	w.u.targets.adding = true
	w.u.targets.add.text.SetText("192.0.2.1")
	if goes("traps") {
		t.Error("the addresses being added were let go of")
	}
	if n := w.u.docs.toasts.Len() + w.u.toasts.Len(); n == 0 {
		t.Error("nothing says why")
	}
}

// F1 opens on where one is, and the switch has the pages go where one goes.
func TestThePagesFollow(t *testing.T) {
	w := readDocs(t, 1000)
	d := &w.u.docs
	if d.at.page == nil || d.at.page.File != "snmp-operations.html" {
		t.Fatalf("opened on %+v", d.at.page)
	}
	w.press("2", key.ModShortcut)
	w.frame()
	w.page()
	if d.at.page.File != "snmp-operations.html" {
		t.Fatal("it followed before it was asked to")
	}
	d.follow.Value = true
	w.page()
	if d.at.page.File != "snmp-trap-receiver.html" {
		t.Fatalf("at %s", d.at.page.File)
	}
	// What is opened by hand stays until one goes somewhere else.
	w.u.docsShow(d.book.Page("snmpv3-errors.html").Sections[0])
	w.page()
	w.page()
	if d.at.page.File != "snmpv3-errors.html" {
		t.Errorf("the page went back to %s", d.at.page.File)
	}
	w.press("6", key.ModShortcut)
	w.frame()
	w.page()
	if d.at.page.File != "snmp-alerting.html" {
		t.Errorf("at %s", d.at.page.File)
	}
	// F1 again, on another place, with the window open.
	d.follow.Value = false
	w.press("4", key.ModShortcut)
	w.frame()
	raised := w.raised
	w.press(key.NameF1, 0)
	w.page()
	if d.at.page.File != "snmp-monitoring.html" || w.raised != raised+1 {
		t.Errorf("F1: %s, raised %d", d.at.page.File, w.raised-raised)
	}
}

func TestTheWayBack(t *testing.T) {
	w := readDocs(t, 1000)
	d := &w.u.docs
	first := d.at.page
	w.u.docsShow(d.book.Page("snmp-alerting.html").Section("sinks"))
	w.page()
	if s := d.section(); s == nil || s.ID != "sinks" {
		t.Fatalf("at %+v", s)
	}
	w.hit(key.NameLeftArrow, key.ModAlt)
	if d.at.page != first {
		t.Errorf("back at %s", d.at.page.File)
	}
	w.hit(key.NameRightArrow, key.ModAlt)
	if d.at.page.File != "snmp-alerting.html" || d.section().ID != "sinks" {
		t.Errorf("ahead at %s#%s", d.at.page.File, d.section().ID)
	}
}

// The contents are beside the page where there is room, and a button away where there is not.
func TestTheWindowTakesTheShapeOfItsWidth(t *testing.T) {
	for _, c := range []struct {
		width int
		want  docsShape
	}{{1400, docsBook}, {980, docsBook}, {979, docsReader}, {620, docsReader}, {619, docsGuide}, {320, docsGuide}} {
		if got := docsShapeOf(unit.Dp(c.width)); got != c.want {
			t.Errorf("%d: %d", c.width, got)
		}
	}
	w := readDocs(t, 1100)
	d := &w.u.docs
	chapter := func() bool {
		c := d.chapter("snmp-tables.html")
		w.g.Execute(key.FocusCmd{Tag: c})
		w.page()
		return w.g.Focused(c)
	}
	if !chapter() {
		t.Error("no contents beside the page")
	}
	w.size.X = 700
	w.page()
	if chapter() {
		t.Error("the contents take the room of the page")
	}
	w.pushIn(&d.menu)
	if !chapter() {
		t.Error("the button does not show the contents")
	}
	w.pushIn(d.chapter("snmp-tables.html"))
	if d.at.page.File != "snmp-tables.html" || d.aside {
		t.Errorf("at %s, contents %v", d.at.page.File, d.aside)
	}
}

// A space typed in a field is one, and elsewhere a page further.
func TestASpaceGoesDownThePage(t *testing.T) {
	w := readDocs(t, 1000)
	d := &w.u.docs
	top := d.list.Position
	w.g.Execute(key.FocusCmd{Tag: &d.find})
	w.page()
	w.hit(key.NameSpace, 0)
	if d.list.Position.First != top.First || d.list.Position.Offset != top.Offset {
		t.Error("the page moved under what is typed")
	}
	w.g.Execute(key.FocusCmd{})
	w.page()
	w.hit(key.NameSpace, 0)
	if d.list.Position.First == top.First && d.list.Position.Offset == top.Offset {
		t.Error("the page stays")
	}
}

// Whoever has to sign in reads the pages, and nothing of what SnmpLens holds.
func TestThePagesAreReadWhileSnmpLensIsClosed(t *testing.T) {
	w := readDocs(t, 1000)
	d := &w.u.docs
	w.u.m.assist.found = true
	w.u.m.assist.entries = []*chatEntry{{kind: chatQuestion, text: "what is on core-sw"}, {kind: chatAnswer, text: "a switch"}}
	d.answer = 1
	w.page()
	w.u.shut = true
	w.u.docsShow(d.book.About("traps"))
	w.page()
	links := len(d.here.links)
	w.u.docsAsk("and now?")
	w.u.goPlace(w.g, "events", "")
	if len(w.u.m.assist.entries) != 2 || w.u.placeNow() == "events" || links != 0 {
		t.Errorf("%d entries, at %s, %d facts", len(w.u.m.assist.entries), w.u.placeNow(), links)
	}
	// The way back leads to the answer the page was opened from.
	w.u.shut = false
	w.u.docsStep(false)
	if d.answer != 1 {
		t.Errorf("answer %d", d.answer)
	}
}

func TestASearchIsRead(t *testing.T) {
	w := readDocs(t, 420)
	d := &w.u.docs
	w.search("dark mode")
	if got := w.titles(); !strings.HasPrefix(got, "> Settings › General\nSettings, files and privacy / General settings") {
		t.Fatalf("found:\n%s", got)
	}
	w.g.Execute(key.FocusCmd{Tag: &d.find})
	w.page()
	w.hit(key.NameDownArrow, 0)
	w.hit(key.NameReturn, 0)
	if d.at.page == nil || d.at.page.File != "settings-and-files.html" || d.section().ID != "general" {
		t.Fatalf("Enter opened %+v", d.at.page)
	}
	if d.find.Len() != 0 || len(d.lit) == 0 {
		t.Error("the page is still under the results, or nothing in it is lit")
	}
	w.search("zzqx")
	if got := w.titles(); got != "" {
		t.Errorf("found:\n%s", got)
	}
	w.hit(key.NameEscape, 0)
	if d.find.Len() != 0 {
		t.Error("Escape leaves what was typed")
	}
}

// In the window's language a place is found by its name there, and by its English one.
func TestAPlaceIsFoundInBothLanguages(t *testing.T) {
	w := readDocs(t, 1000)
	tr := inWords(t, "fr")
	w.u.tr = tr
	w.until(func() bool { return w.u.docs.book.Lang == "fr" })
	for _, q := range []string{"sauvegarde", "backup"} {
		w.search(q)
		if got := w.titles(); !strings.HasPrefix(got, "> Paramètres › Sauvegarde") {
			t.Errorf("%q finds:\n%s", q, got)
		}
	}
}

func (w *docsShell) speak(locale string) {
	w.t.Helper()
	tr, err := i18n.Load(w.u.locales, locale)
	if err != nil {
		w.t.Fatal(err)
	}
	w.u.tr = tr
	w.until(func() bool { return w.u.docs.book.Lang == locale && !w.u.docs.reading })
	w.page()
	w.page()
}

// drawn is every text of the documentation's window.
func (w *docsShell) drawn() string {
	var texts []string
	for _, n := range w.r.AppendSemantics(nil) {
		if n.Desc.Label != "" {
			texts = append(texts, n.Desc.Label)
		}
	}
	return strings.Join(texts, "\n")
}

// What is in SnmpLens is called in the pages as in the window: another language chosen
// there changes them where they are, and the way back with them.
func TestThePagesFollowTheWindowsLanguage(t *testing.T) {
	w := readDocs(t, 1000)
	d := &w.u.docs
	w.u.docsShow(d.book.Page("snmp-traps-not-received.html").Sections[0])
	w.u.docsShow(d.book.About("settings/notify"))
	w.page()
	english := d.section()
	if english == nil || english.ID != "sinks" {
		t.Fatalf("at %+v", english)
	}
	if s := w.drawn(); strings.Contains(s, "Settings › Notifications") {
		t.Errorf("in English the heading says twice where it is:\n%s", s)
	}
	w.speak("fr")
	if s := d.section(); s == nil || s.ID != "sinks" || s == english || s.Page != d.book.Page("snmp-alerting.html") {
		t.Errorf("at %+v", s)
	}
	if s := w.drawn(); !strings.Contains(s, "Paramètres › Notifications") || strings.Contains(s, "English") {
		t.Errorf("the heading does not say where it is:\n%s", s)
	}
	w.u.docsStep(false)
	w.page()
	if d.at.page != d.book.Page("snmp-traps-not-received.html") {
		t.Errorf("back is a page of the book before: %+v", d.at.page)
	}
	w.speak("en")
	w.u.docsStep(true)
	w.page()
	if d.at.page != d.book.Page("snmp-alerting.html") {
		t.Errorf("ahead is a page of the book before: %+v", d.at.page)
	}
}

// Once some of the pages are translated, what is not says that it is in English.
func TestWhatIsNotTranslatedSaysSo(t *testing.T) {
	const hub = `<section class="doc-group"><h2>One</h2><ul><li><a href="a.html">A</a><span>says</span></li></ul></section>`
	const page = `<div class="doc-body"><h1>Alerting</h1><section id="x"><h2>Listening</h2><p>It listens.</p></section></div>`
	pages := fstest.MapFS{"documentation.html": {Data: []byte(hub)}, "a.html": {Data: []byte(page)}}
	b, err := guide.Load(pages, guide.English)
	if err != nil {
		t.Fatal(err)
	}
	pages["fr/a.html"] = &fstest.MapFile{Data: []byte(`<div class="doc-body"><section id="x" data-from="` + b.Pages[0].Section("x").Sum() +
		`"><h2>Écouter</h2><p>Il écoute.</p></section></div>`)}
	w := readDocs(t, 1000)
	d := &w.u.docs
	d.pages, d.book, d.at, d.back = pages, nil, docsAt{}, nil
	tr := inWords(t, "fr")
	w.u.tr = tr
	w.until(func() bool { return d.book != nil })
	w.u.docsShow(d.book.Pages[0].Sections[0])
	w.page()
	w.page()
	if s := w.drawn(); !strings.Contains(s, "Écouter") || !strings.Contains(s, "écoute.") || strings.Contains(s, "listens") || strings.Count(s, "English") != 1 {
		t.Errorf("drawn:\n%s", s)
	}
}

// How things are here is said under the headings that ask for it, and hides what Anonymous
// Mode hides.
func TestHowThingsAreHere(t *testing.T) {
	w := readDocs(t, 1000)
	d := &w.u.docs
	w.u.docsShow(d.book.About("traps"))
	w.page()
	facts := func(kind string) string {
		var out []string
		for _, f := range docsHereKinds[kind](w.u, &d.here, w.u.m.headNow()) {
			out = append(out, f.text)
			if f.at != "" && placeNamed(f.at) == nil {
				t.Errorf("%s leads to %q", kind, f.at)
			}
		}
		return strings.Join(out, "\n")
	}
	w.u.m.mu.Lock()
	w.u.m.head.listening, w.u.m.head.trapPort, w.u.m.head.targets = true, 1162, 3
	w.u.m.mu.Unlock()
	if got := facts("traps"); !strings.Contains(got, "port 1162") {
		t.Errorf("%q", got)
	}
	if got := facts("targets"); got != "3 targets are on" {
		t.Errorf("%q", got)
	}
	w.until(func() bool { return d.here.dir != "" })
	if got := facts("files"); !strings.Contains(got, "/home/ops") {
		t.Errorf("%q", got)
	}
	w.u.anon.on = true
	if got := facts("files"); got != "" {
		t.Errorf("Anonymous Mode shows %q", got)
	}
	for kind := range docsHereKinds {
		facts(kind)
	}
	// A line leads to where it is put right.
	w.u.anon.on = false
	w.page()
	for key, click := range d.here.links {
		if strings.HasPrefix(key, "traps") {
			w.pushIn(click)
			break
		}
	}
	w.frame()
	if now := w.u.placeNow(); now != "traps" {
		t.Errorf("at %s", now)
	}
}

// Every page can be read at every width.
func TestEveryPageIsDrawn(t *testing.T)                { everyPageIsDrawn(t, 1000) }
func TestEveryPageIsDrawnInANarrowWindow(t *testing.T) { everyPageIsDrawn(t, 320) }

func everyPageIsDrawn(t *testing.T, width int) {
	w := readDocs(t, 1000)
	d := &w.u.docs
	w.size.X = width
	for _, p := range d.book.Pages {
		w.u.docsShow(p.Sections[0])
		for i := 0; i < len(d.page.items); i += max(d.list.Position.Count, 1) {
			d.list.Position = layout.Position{First: i, BeforeEnd: true}
			w.page()
		}
	}
}

// An agent's answer leads to the pages it read, and to nothing else.
func TestAnAnswersLinksOpenThePages(t *testing.T) {
	w := readDocs(t, 1000)
	blocks := parseNotes("See [the pace](https://snmplens.com/snmp-alerting.html#pace) and [this](https://192.0.2.1/x).")
	links := pageLinks(blocks)
	if len(links) != 1 || links[0].to != "https://snmplens.com/snmp-alerting.html#pace" {
		t.Fatalf("%+v", links)
	}
	w.u.openDocsAt(links[0].to)
	w.page()
	if s := w.u.docs.section(); s == nil || s.ID != "pace" {
		t.Errorf("at %+v", s)
	}
	// Asked for before the pages are read, it is shown once they are.
	again := &docsShell{shell: newShell(t, 1400)}
	again.g = layout.Context{Ops: new(op.Ops), Source: again.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	again.u.docs.pages = os.DirFS("../../docs")
	again.u.docs.begin = func(string) {}
	again.u.openDocsAt(links[0].to)
	again.until(func() bool { return again.u.docs.book != nil })
	again.page()
	if s := again.u.docs.section(); s == nil || s.ID != "pace" {
		t.Errorf("at %+v", s)
	}
}

// In a browser there is one canvas: the pages cover SnmpLens, and go when a link leads
// under them.
func TestThePagesCoverSnmpLensWhereThereIsOneWindow(t *testing.T) {
	s := newShell(t, 1400)
	d := &s.u.docs
	d.pages = os.DirFS("../../docs")
	s.press(key.NameF1, 0)
	s.settle("the pages", func() bool { return d.book != nil })
	s.frame()
	if !d.open || !d.over || d.at.page == nil {
		t.Fatalf("open %v, over %v", d.open, d.over)
	}
	s.u.goPlace(s.gtx, "network/dns", "")
	s.frame()
	if d.open || s.u.placeNow() != "network/dns" {
		t.Errorf("open %v, at %s", d.open, s.u.placeNow())
	}
	s.press(key.NameF1, 0)
	s.frame()
	if !d.open || d.section() == nil || d.section().ID != "dns" {
		t.Fatal("F1 again shows nothing of the lookup")
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if d.open {
		t.Error("Escape leaves it")
	}
}
