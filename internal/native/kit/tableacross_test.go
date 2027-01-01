package kit

import (
	"image"
	"slices"
	"testing"

	"gioui.org/io/key"
	"gioui.org/widget/material"
)

// titled is a walk of three lots, each under a title drawn across: rows 0, 4 and 7.
func titled(h *harness, w *walkTable) func() TableModel {
	across := func(i int) bool { return i == 0 || i == 4 || i == 7 }
	return func() TableModel {
		m := w.model()
		m.Across = across
		m.Heading = func(gtx C, i int) D {
			gtx.Constraints.Min.Y = 28
			return material.Body2(h.th.mat, "title").Layout(gtx)
		}
		return m
	}
}

// A title stays over its own rows: sorted, each lot is by itself; searched, it goes when
// none of its own is kept; and it is neither selected, ticked nor copied.
func TestATablesRowsAcross(t *testing.T) {
	h := newHarness(500)
	w := walkOf(10)
	var tab Table
	model := titled(h, w)
	var events []TableEvent
	page := func(gtx C) D {
		events = append(events, tab.Update(gtx)...)
		return h.th.Table(&tab, model()).Layout(gtx)
	}
	h.frame(page)
	tab.Sort = TableSort{On: true, Col: 0, Desc: true}
	h.frame(page)
	if want := []int{0, 3, 2, 1, 4, 6, 5, 7, 9, 8}; !slices.Equal(tab.Rows(), want) {
		t.Fatalf("sorted, the rows are %v, want each lot by itself, %v", tab.Rows(), want)
	}
	tab.Sort = TableSort{}
	tab.Search.SetText("Gi1/0/6")
	h.frame(page)
	if want := []int{4, 5}; !slices.Equal(tab.Rows(), want) {
		t.Fatalf("searched, the rows are %v, want the one found under its title, %v", tab.Rows(), want)
	}
	tab.Search.SetText("")
	h.frame(page)
	h.frame(page)

	events = nil
	h.click(image.Pt(100, rowY(0)))
	h.frame(page)
	if len(events) != 1 || events[0].Kind != TableClick || events[0].Row != 0 || events[0].Col != -1 || len(tab.Selection()) != 0 {
		t.Fatalf("a title pressed: %+v, selected %v; want it said and nothing selected", events, tab.Selection())
	}
	h.rightClick(image.Pt(100, rowY(4)))
	h.frame(page)
	if len(events) != 1 {
		t.Fatalf("a title pressed with the other button: %+v", events[1:])
	}

	// The keys step over them.
	h.click(image.Pt(100, rowY(3)))
	h.frame(page)
	var at []int
	for range 3 {
		h.r.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
		h.frame(page)
		at = append(at, tab.Cursor())
	}
	h.r.Queue(key.Event{Name: key.NameHome, State: key.Press})
	h.frame(page)
	at = append(at, tab.Cursor())
	h.r.Queue(key.Event{Name: key.NameUpArrow, State: key.Press})
	h.frame(page)
	if at = append(at, tab.Cursor()); !slices.Equal(at, []int{5, 6, 8, 1, 1}) {
		t.Fatalf("Down three times, Home, Up go to %v", at)
	}
	h.r.Queue(key.Event{Name: "A", Modifiers: key.ModShortcut, State: key.Press})
	h.frame(page)
	if got := tab.Selection(); !slices.Equal(got, []int{1, 2, 3, 5, 6, 8, 9}) {
		t.Fatalf("Ctrl+A selects %v", got)
	}
	if got := tab.Grid(model(), nil); len(got) != 8 {
		t.Fatalf("a copy has %d lines, want the headers and the seven rows", len(got))
	}
}

// The columns' titles may be under one row across, and not over the table: they sort all
// the same.
func TestATablesTitlesUnderARow(t *testing.T) {
	h := newHarness(500)
	w := walkOf(10)
	var tab Table
	model := titled(h, w)
	page := func(gtx C) D {
		m := model()
		m.Titled = func(i int) bool { return i == 4 }
		return h.th.Table(&tab, m).Layout(gtx)
	}
	h.frame(page)
	h.frame(page)
	// Nothing is over the first title; four rows of 29 are over the second, and its own.
	h.click(image.Pt(60, 5*29+14))
	h.frame(page)
	h.frame(page)
	if !tab.Sort.On || tab.Sort.Col != 0 {
		t.Fatalf("the first column's title, pressed, sorts nothing: %+v", tab.Sort)
	}
}

// Titles that fold are gone to by the arrows, and pressed from the keyboard; they are
// still chosen by nobody.
func TestTheArrowsStopOnWhatFolds(t *testing.T) {
	h := newHarness(500)
	var tab Table
	model := titled(h, walkOf(10))
	var events []TableEvent
	page := func(gtx C) D {
		events = append(events, tab.Update(gtx)...)
		m := model()
		m.Open = func(i int) (bool, bool) { return i == 0, i != 7 } // the second is closed, the third does not fold
		return h.th.Table(&tab, m).Layout(gtx)
	}
	press := func(name key.Name) {
		h.r.Queue(key.Event{Name: name, State: key.Press})
		h.frame(page)
	}
	h.frame(page)
	h.click(image.Pt(100, rowY(3)))
	h.frame(page)
	press(key.NameDownArrow)
	if tab.cursor != tab.keyOf(4) || tab.Cursor() != -1 || len(tab.Selection()) != 0 {
		t.Fatalf("Down goes to %v, and %v is chosen", tab.cursor, tab.Selection())
	}
	for _, c := range []struct {
		name key.Name
		does bool
	}{{key.NameLeftArrow, false}, {key.NameRightArrow, true}, {key.NameReturn, true}, {key.NameSpace, true}, {key.NameDeleteForward, false}} {
		events = nil
		press(c.name)
		if did := len(events) == 1 && events[0].Kind == TableClick && events[0].Row == 4; did != c.does || len(events) > 1 {
			t.Errorf("%s on a closed title: %+v", c.name, events)
		}
	}
	for range 3 {
		press(key.NameDownArrow)
	}
	if tab.Cursor() != 8 {
		t.Errorf("the title that does not fold is not stepped over: %d", tab.Cursor())
	}
}
