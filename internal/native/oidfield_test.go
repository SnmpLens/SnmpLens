package native

import (
	"encoding/json"
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/theme"
)

// typing has the shell on operation k, the tree loaded and nothing in the field, which has
// the keyboard.
func (s *shell) typing(k int) *oidField {
	s.t.Helper()
	o := &s.u.ops
	if len(s.u.mib.whole) == 0 {
		s.u.mib = *hintTree()
	}
	o.tab.Selected = k
	o.oid[k].SetText("")
	// Gone to from elsewhere: the keyboard may be on it already.
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.hdr.settings})
	s.frame()
	s.gtx.Execute(key.FocusCmd{Tag: &o.oid[k]})
	s.frame()
	s.frame()
	return &o.hints
}

// types types at the caret, as a keyboard does.
func (s *shell) types(text string) {
	at, _ := s.u.ops.oid[s.u.ops.tab.Selected].Selection()
	to := at + len([]rune(text))
	s.r.Queue(key.EditEvent{Range: key.Range{Start: at, End: at}, Text: text}, key.SelectionEvent{Start: to, End: to})
	s.frame()
	s.frame()
}

func (s *shell) hinted() string { return hintWords(s.u.ops.hints.at, s.u.ops.hints.list) }

func (s *shell) hot() string {
	h := &s.u.ops.hints
	if all := h.flat(); h.open && h.hot >= 0 {
		return all[h.hot].n.Name
	}
	return ""
}

// The keyboard stays in the field while a list is open under it: whoever does not see the
// list is told what Return would take, once they stop typing, and where each arrow goes.
func TestWhatIsProposedIsSaid(t *testing.T) {
	s := newShell(t, 1400)
	s.ear.always = true
	h := s.typing(opGet)
	s.ear.told = nil
	s.types("sys")
	if len(h.flat()) < 2 || s.hot() == "" {
		t.Fatalf("it proposes %q", s.hinted())
	}
	if len(s.ear.told) != 0 {
		t.Errorf("told %q while it is typed", s.ear.told)
	}
	heard := func(name string) {
		t.Helper()
		s.settle("what is proposed", func() bool { return len(s.ear.told) > 0 })
		if len(s.ear.told) != 1 || !strings.HasPrefix(s.ear.told[0], name+", ") {
			t.Errorf("told %q, on %s", s.ear.told, name)
		}
		s.ear.told = nil
	}
	heard(s.hot())
	first := s.hot()
	s.press(key.NameDownArrow, 0)
	if len(s.ear.told) == 0 {
		t.Error("the arrow waits to say where it went")
	}
	if heard(s.hot()); s.hot() == first {
		t.Error("the arrow went nowhere")
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if len(s.ear.told) != 0 {
		t.Errorf("told %q of a list that is closed", s.ear.told)
	}
}

func TestANameIsTypedForItsOID(t *testing.T) {
	s := newShell(t, 1400)
	h := s.typing(opGet)
	if h.open {
		t.Error("a field nothing was asked in yet proposes something")
	}
	s.types("ifo")
	if !h.open || s.hinted() != "columns: ifOperStatus" || s.hot() != "ifOperStatus" {
		t.Fatalf("open %v, %q, on %q", h.open, s.hinted(), s.hot())
	}
	s.press(key.NameReturn, 0)
	s.frame()
	s.frame()
	o := &s.u.ops
	if h.open || o.oid[opGet].Text() != "1.3.6.1.2.1.2.2.1.8.0" || s.u.mib.sel.Name != "ifOperStatus" || len(s.app.fakeOps.asked()) != 0 {
		t.Fatalf("taken: open %v, %q, the tree on %v, asked %v", h.open, o.oid[opGet].Text(), s.u.mib.sel, s.app.fakeOps.asked())
	}
	// Which port is all that is left to say, and Enter there asks.
	if !s.gtx.Focused(&o.instance) {
		t.Error("the keyboard is not on the instance")
	}
	s.r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 1}, Text: "3"}, key.SelectionEvent{Start: 1, End: 1})
	s.frame()
	s.press(key.NameReturn, 0)
	s.settle("the GET", func() bool { return o.shown != nil && !o.busy })
	if got := s.app.fakeOps.asked(); len(got) != 1 || got[0].OID != "1.3.6.1.2.1.2.2.1.8.3" {
		t.Errorf("asked %+v", got)
	}
}

func TestATableIsWalked(t *testing.T) {
	s := newShell(t, 1400)
	s.typing(opGet)
	s.types("iftab")
	s.press(key.NameReturn, 0)
	s.frame()
	if o := &s.u.ops; o.tab.Selected != opWalk || o.oid[opWalk].Text() != "1.3.6.1.2.1.2.2" || !s.gtx.Focused(&o.oid[opWalk]) {
		t.Errorf("operation %d, %q", o.tab.Selected, o.oid[opWalk].Text())
	}
	s.press(key.NameReturn, 0)
	s.settle("the walk", func() bool { return s.u.ops.shown != nil && !s.u.ops.busy })
	if got := s.app.fakeOps.asked(); len(got) != 1 || got[0].Kind != app.OpWalk || got[0].OID != "1.3.6.1.2.1.2.2" {
		t.Errorf("asked %+v", got)
	}
}

func TestAnOIDIsTypedBranchByBranch(t *testing.T) {
	s := newShell(t, 1400)
	h := s.typing(opWalk)
	ed := &s.u.ops.oid[opWalk]
	s.types("1.3.6.1.2.1.")
	if s.hot() != "system" {
		t.Fatalf("on %q of %q", s.hot(), s.hinted())
	}
	s.press(key.NameDownArrow, 0)
	s.press(key.NameTab, 0)
	s.frame()
	if ed.Text() != "1.3.6.1.2.1.2." || !h.open || s.hinted() != "in interfaces; below: ifNumber ifTable" || !s.gtx.Focused(ed) {
		t.Fatalf("in the branch: %q, open %v, %q", ed.Text(), h.open, s.hinted())
	}
	s.press(key.NameUpArrow, 0)
	if s.hot() != "ifTable" {
		t.Errorf("up from the first: on %q", s.hot())
	}
	s.press(key.NameReturn, 0)
	s.frame()
	if ed.Text() != "1.3.6.1.2.1.2.2" || h.open || s.u.ops.tab.Selected != opWalk {
		t.Errorf("taken: %q, open %v", ed.Text(), h.open)
	}
}

// A whole OID is what was meant: Enter asks for it, whatever is proposed below it.
func TestAWholeOIDIsAskedForAsItIs(t *testing.T) {
	s := newShell(t, 1400)
	h := s.typing(opWalk)
	s.types("1.3.6.1.2.1.2")
	if !h.open || s.hot() != "" {
		t.Fatalf("open %v, on %q", h.open, s.hot())
	}
	s.press(key.NameReturn, 0)
	s.settle("the walk", func() bool { return s.u.ops.shown != nil && !s.u.ops.busy })
	if got := s.app.fakeOps.asked(); h.open || len(got) != 1 || got[0].OID != "1.3.6.1.2.1.2" {
		t.Errorf("open %v, asked %+v", h.open, got)
	}
}

func TestTheListClosesAndOpensAgain(t *testing.T) {
	s := newShell(t, 1400)
	h := s.typing(opGet)
	s.types("sys")
	s.press(key.NameEscape, 0)
	if h.open {
		t.Fatal("Escape left it open")
	}
	s.press(key.NameDownArrow, 0)
	if !h.open || s.hot() != "sysName" {
		t.Fatalf("the arrow: open %v, on %q", h.open, s.hot())
	}
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.ops.instance})
	s.frame()
	s.frame()
	if h.open {
		t.Error("open with the keyboard elsewhere")
	}
	// What is put in the field by a click in the tree is not typed.
	s.typing(opGet)
	s.u.mib.choose(s.u.mib.byOID["1.3.6.1.2.1.1.1"], true)
	s.frame()
	s.frame()
	if h.open || s.u.ops.oid[opGet].Text() != "1.3.6.1.2.1.1.1.0" {
		t.Errorf("open %v, %q", h.open, s.u.ops.oid[opGet].Text())
	}
}

func TestAClickTakesAProposalAndOneElsewhereIsNotLost(t *testing.T) {
	s := newShell(t, 1400)
	h := s.typing(opGet)
	s.types("sys")
	click := func(r image.Rectangle) {
		s.t.Helper()
		if r.Empty() {
			s.t.Fatal("not drawn")
		}
		at := f32.Pt(float32(r.Min.X+3), float32(r.Min.Y+6))
		s.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		s.frame()
		s.frame()
		s.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		s.frame()
		s.frame()
	}
	click(s.textAt("Descr"))
	if got := s.u.ops.oid[opGet].Text(); h.open || got != "1.3.6.1.2.1.1.1.0" {
		t.Fatalf("open %v, %q", h.open, got)
	}
	// Over the button that asks there is no list, and what it is pressed for is done.
	s.typing(opGet)
	s.types("1.3.6.1.2.1.1")
	if !h.open {
		t.Fatal("nothing is proposed")
	}
	click(s.textAt("Execute"))
	s.settle("the GET", func() bool { return s.u.ops.shown != nil && !s.u.ops.busy })
	if h.open {
		t.Error("the list is still over what was read")
	}
}

func TestSeveralAreTypedForAGet(t *testing.T) {
	s := newShell(t, 1400)
	s.typing(opGet)
	s.types("1.3.6.1.2.1.1.1.0, sysn")
	if s.hinted() != "values: sysName" {
		t.Fatalf("proposed %q", s.hinted())
	}
	s.press(key.NameReturn, 0)
	s.frame()
	ed := &s.u.ops.oid[opGet]
	if ed.Text() != "1.3.6.1.2.1.1.1.0, 1.3.6.1.2.1.1.5.0" {
		t.Fatalf("the field holds %q", ed.Text())
	}
	if s.press(key.NameReturn, 0); true {
		s.settle("the GET", func() bool { return s.u.ops.shown != nil && !s.u.ops.busy })
	}
	if got := s.app.fakeOps.asked(); len(got) != 1 || got[0].OID != "1.3.6.1.2.1.1.1.0, 1.3.6.1.2.1.1.5.0" {
		t.Errorf("asked %+v", got)
	}
}

// A name typed whole is understood without choosing it, instance and module included.
func TestANameIsAskedForAsItIsWritten(t *testing.T) {
	for _, c := range []struct {
		k          int
		text, want string
	}{
		{opGet, "sysname", "1.3.6.1.2.1.1.5.0"},
		{opGet, "sysName.0", "1.3.6.1.2.1.1.5.0"},
		{opGet, "IF-MIB::ifDescr.10.0.0.1", "1.3.6.1.2.1.2.2.1.2.10.0.0.1"},
		{opGet, "sysName ifDescr.2, 1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.5.0, 1.3.6.1.2.1.2.2.1.2.2, 1.3.6.1.2.1.1.1.0"},
		{opGetNext, "interfaces.ifNumber", "1.3.6.1.2.1.2.1.0"},
		{opWalk, "interfaces", "1.3.6.1.2.1.2"},
		{opGetBulk, "ifTable", "1.3.6.1.2.1.2.2"},
		{opGet, "sysNam", ""},
		{opGet, "sysName.x", ""},
		{opGet, "sysName, nothing", ""},
	} {
		s := newShell(t, 1400)
		s.typing(c.k)
		s.u.ops.oid[c.k].SetText(c.text)
		s.u.runOperation(c.k, "v2c")
		if c.want == "" {
			s.frame()
			s.frame()
			if got := s.app.fakeOps.asked(); len(got) != 0 || !strings.Contains(strings.Join(s.said, " "), "No object called") || s.u.ops.oid[c.k].Text() != c.text {
				t.Errorf("%q: asked %+v, said %q, the field %q", c.text, got, s.said, s.u.ops.oid[c.k].Text())
			}
			continue
		}
		s.settle(c.text, func() bool { return s.u.ops.shown != nil && !s.u.ops.busy })
		if got := s.app.fakeOps.asked(); len(got) != 1 || got[0].OID != c.want || got[0].Kind != opKinds[c.k] || s.u.ops.oid[c.k].Text() != c.want {
			t.Errorf("%q: asked %+v, the field %q", c.text, got, s.u.ops.oid[c.k].Text())
		}
	}
}

// A SET whose object was named and not chosen is not sent: the form was another's.
func TestASetIsLookedAtBeforeAnotherObjectIsWritten(t *testing.T) {
	s := newShell(t, 1400)
	s.typing(opSet)
	o := &s.u.ops
	s.u.mib.choose(s.u.mib.byOID["1.3.6.1.2.1.2.2.1.7"], true)
	s.frame()
	o.oid[opSet].SetText("sysName")
	s.u.askSet()
	s.frame()
	if (o.set.asking != nil) || o.node.Name != "sysName" || o.oid[opSet].Text() != "1.3.6.1.2.1.1.5.0" {
		t.Fatalf("asking %v, the form is for %s, %q", (o.set.asking != nil), o.node.Name, o.oid[opSet].Text())
	}
	o.oid[opSet].SetText("sysName")
	s.u.askSet()
	if !(o.set.asking != nil) {
		t.Error("named again, it is not asked")
	}
}

func TestAnUnknownNameLeadsToTheSources(t *testing.T) {
	s := newShell(t, 1400)
	h := s.typing(opGet)
	s.types("humidity")
	s.settle("the descriptions read", func() bool { return h.none == "humidity" && h.open })
	s.push(&h.sources)
	s.frame()
	if h.open || tabs[s.u.tab.Selected].id != tabMIB || s.u.lib.text.Text() != "humidity" || !s.u.lib.sourcesOn {
		t.Errorf("open %v, tab %d, %q, sources %v", h.open, s.u.tab.Selected, s.u.lib.text.Text(), s.u.lib.sourcesOn)
	}
	// What says it in its description is proposed, once it is read.
	s.u.tab.Selected = indexOf(tabOperations)
	h = s.typing(opGet)
	s.types("temperature")
	s.settle("the descriptions read", func() bool { return h.open })
	if s.hinted() != "said: sysDescr" || s.hot() != "sysDescr" {
		t.Errorf("proposed %q", s.hinted())
	}
}

// Emptied, the field offers what was asked last, with its instance, then the favourites.
func TestAnEmptyFieldOffersWhatWasUsed(t *testing.T) {
	s := newShell(t, 1400)
	s.typing(opGet)
	s.send(opGet, "1.3.6.1.2.1.1.5.0")
	s.send(opWalk, "1.3.6.1.2.1.2.2")
	s.send(opGet, "1.3.6.1.2.1.1.1.0, 1.3.6.1.2.1.1.5.0")
	s.settle("the recent ones", func() bool { return len(s.u.ops.recent.rows) == 3 })
	s.u.mib.favs = []favourite{{OID: "1.3.6.1.2.1.2.1"}, {OID: "1.3.6.1.9.9"}}
	h := s.typing(opGet)
	if !h.open || s.hinted() != "last: ifTable sysName; favourites: ifNumber" || s.hot() != "" {
		t.Fatalf("open %v, %q, on %q", h.open, s.hinted(), s.hot())
	}
	s.press(key.NameDownArrow, 0)
	s.press(key.NameDownArrow, 0)
	s.press(key.NameReturn, 0)
	if got := s.u.ops.oid[opGet].Text(); got != "1.3.6.1.2.1.1.5.0" {
		t.Errorf("taken %q", got)
	}
}

// The name of an operation is read on its colour in every theme, and its colour is still the
// history's.
func TestAnOperationsNameIsReadOnItsColour(t *testing.T) {
	s := newShell(t, 1400)
	rgb := func(r, g, b uint8) uint32 { return uint32(r)<<16 | uint32(g)<<8 | uint32(b) }
	for _, dark := range []bool{true, false} {
		s.u.th.SetDark(dark)
		on := s.u.th.C.OnFill
		seen := []any{}
		for _, name := range opKinds {
			fill := s.u.opFill(name)
			if c := theme.Contrast(rgb(on.R, on.G, on.B), rgb(fill.R, fill.G, fill.B)); c < theme.TextRatio {
				t.Errorf("dark %v, %s: %.2f", dark, name, c)
			}
			if slices.Contains(seen, any(fill)) || fill == s.u.th.C.Fill {
				t.Errorf("dark %v, %s has another's colour", dark, name)
			}
			seen = append(seen, fill)
		}
	}
}

// What was unfolded and the node chosen come back when SnmpLens is opened again, whichever
// of the MIBs and the document is there first, and nothing is sent for it.
func TestTheTreeIsFoundAsItWasLeft(t *testing.T) {
	s := newShell(t, 1400)
	s.u.mib = *hintTree()
	s.u.adoptLayout(nativeLayout{})
	s.frame()
	s.u.mib.choose(s.u.mib.byOID["1.3.6.1.2.1.2.2.1.8"], true)
	var kept nativeLayout
	s.settle("the tree written", func() bool {
		s.app.stateMu.Lock()
		defer s.app.stateMu.Unlock()
		return json.Unmarshal([]byte(s.app.state[nativeLayoutKey]), &kept) == nil && kept.MibAt != ""
	})
	if kept.MibAt != "1.3.6.1.2.1.2.2.1.8" || !slices.Contains(kept.MibOpen, "1.3.6.1.2.1.2") {
		t.Fatalf("written: %q, %v", kept.MibAt, kept.MibOpen)
	}
	// Closed the moment another is chosen, it is that one.
	s.u.mib.choose(s.u.mib.byOID["1.3.6.1.2.1.1.5"], true)
	s.frame()
	s.u.mib.choose(s.u.mib.byOID["1.3.6.1.2.1.2.2.1.8"], true)
	s.frame()
	s.u.mib.choose(s.u.mib.byOID["1.3.6.1.2.1.2.1"], true)
	s.u.keepLayoutNow()
	if now := readNativeLayout(s.app.stateOf(nativeLayoutKey)); now.MibAt != "1.3.6.1.2.1.2.1" {
		t.Errorf("closed at once, on %q", now.MibAt)
	}
	s.u.mib.choose(s.u.mib.byOID["1.3.6.1.2.1.2.2.1.8"], true)
	s.u.keepLayoutNow()
	doc := s.app.stateOf(nativeLayoutKey)
	for _, first := range []string{"document", "MIBs"} {
		other := newShell(t, 1400)
		other.u.ops.autoGet.Value = true
		loaded := hintTree()
		if first == "MIBs" {
			other.u.mib = *loaded
			other.frame()
		}
		other.u.adoptLayout(readNativeLayout(doc))
		other.frame()
		if first == "document" {
			other.u.mibsLoaded(respOf(loaded))
		}
		other.frame()
		other.frame()
		tr := &other.u.mib
		if tr.sel == nil || tr.sel.Name != "ifOperStatus" || !tr.open["1.3.6.1.2.1.2.2.1"] || other.u.ops.oid[opGet].Text() != "1.3.6.1.2.1.2.2.1.8.0" {
			t.Errorf("the %s first: on %v, GET %q", first, tr.sel, other.u.ops.oid[opGet].Text())
		}
		if got := other.app.fakeOps.asked(); len(got) != 0 {
			t.Errorf("the %s first: asked %+v by itself", first, got)
		}
		// Chosen by the person, it is read.
		tr.choose(tr.byOID["1.3.6.1.2.1.1.5"], true)
		other.settle("the GET", func() bool { return len(other.app.fakeOps.asked()) == 1 })
	}
}

func TestATreeUnfoldedWholeIsNotWrittenWhole(t *testing.T) {
	tr := hintTree()
	tr.choose(tr.byOID["1.3.6.1.2.1.2.2.1.8"], true)
	for i := range maxKeptOpen {
		tr.open["9."+string(rune('a'+i%26))+strings.Repeat("x", i/26)] = true
	}
	tr.flatten()
	if len(tr.kept) != 9 || !slices.Contains(tr.kept, "1.3.6.1.2.1.2.2.1") {
		t.Errorf("%d kept: %v", len(tr.kept), tr.kept)
	}
	// Before the MIBs are loaded, and when what was chosen is there no more, what was kept
	// stays written.
	var none mibTree
	none.init()
	none.takeUp([]string{"1.3"}, "1.3.6.1.9")
	none.flatten()
	if len(none.kept) != 1 || none.keptAt() != "1.3.6.1.9" {
		t.Errorf("not loaded yet: %v, %q", none.kept, none.keptAt())
	}
	none.load(respOf(tr))
	if none.sel != nil || none.keptAt() != "1.3.6.1.9" {
		t.Errorf("its MIB is gone: on %v, %q", none.sel, none.keptAt())
	}
}

// Divided by module, it goes back to the node under the module it was chosen in.
func TestTheTreeIsFoundInItsModule(t *testing.T) {
	tr := hintTree()
	tr.byModule = true
	tr.divide()
	tr.show()
	tr.choose(tr.inModule("SNMPv2-MIB", tr.byOID["1.3.6.1.2.1.1.5"]), true)
	tr.flatten()
	if tr.keptAt() != "SNMPv2-MIB|1.3.6.1.2.1.1.5" {
		t.Fatalf("written %q", tr.keptAt())
	}
	var other mibTree
	other.init()
	other.byModule = true
	other.takeUp(tr.kept, tr.keptAt())
	other.load(respOf(tr))
	other.flatten()
	if other.sel == nil || other.owner[other.sel] != "SNMPv2-MIB" || rowNamed(&other, "sysName") < 0 {
		t.Errorf("on %v in %q", other.sel, other.owner[other.sel])
	}
}

// respOf is a load that gives a tree.
func respOf(t *mibTree) mib.MibLoadResponse { return mib.MibLoadResponse{Tree: t.whole} }

// fromTreeMenu opens what the button over the tree opens, and chooses an entry.
func (s *shell) fromTreeMenu(label string) {
	s.t.Helper()
	m := &s.u.mib.more
	s.push(&m.btn)
	if !m.menu.IsOpen() {
		s.t.Fatal("the button opened nothing")
	}
	items := s.u.treeMoreItems()
	i := slices.IndexFunc(items, func(it kit.MenuItem) bool { return it.Label == s.u.tr.T(label) })
	if i < 0 || items[i].Off {
		s.t.Fatalf("no entry %q", label)
	}
	for m.menu.Hot() != i {
		s.press(key.NameDownArrow, 0)
	}
	s.press(key.NameReturn, 0)
	s.frame()
}

func TestTheTreesButtonDoesWhatIsDoneToTheWholeTree(t *testing.T) {
	s := newShell(t, 1400)
	s.u.mib = *hintTree()
	s.frame()
	tr := &s.u.mib
	s.fromTreeMenu("mib.expandAll")
	if rowNamed(tr, "ifOperStatus") < 0 {
		t.Error("nothing was unfolded")
	}
	s.fromTreeMenu("mib.collapseAll")
	if len(tr.open) != 0 {
		t.Errorf("%d are still unfolded", len(tr.open))
	}
	s.fromTreeMenu("native.mib.compact")
	s.fromTreeMenu("native.mib.byModule")
	s.fromTreeMenu("keyboard.title")
	if tr.compact || !tr.byModule || !tr.help {
		t.Errorf("compact %v, by module %v, help %v", tr.compact, tr.byModule, tr.help)
	}
}
