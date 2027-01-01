package kit

import (
	"strconv"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
)

// A list whose lines a page draws is one stop of the keyboard: the arrows go from line to
// line, those that are not drawn included, and Tab through what else there is on the line
// they are on, then out of the list.
func TestTheArrowsGoThroughTheLinesOfAList(t *testing.T) {
	h := newHarness(600)
	var before, after widget.Clickable
	lines, more := make([]widget.Clickable, 60), make([]widget.Clickable, 60)
	var rows Rows
	rows.Axis = layout.Vertical
	page := func(gtx C) D {
		defer h.th.Root(gtx).Pop()
		dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(h.th.Button(&before, Secondary, "Before").Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.Y = 200
				return h.th.Rows(gtx, &rows, len(lines)+1, func(i int) event.Tag {
					if i == 0 {
						return nil // what scrolls above them
					}
					return &lines[i-1]
				}, func(gtx C, i int) D {
					if i == 0 {
						return h.th.Label(13, h.th.C.Text, "Above").Layout(gtx)
					}
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(h.th.Button(&lines[i-1], Secondary, "Line "+strconv.Itoa(i)).Layout),
						layout.Rigid(h.th.Button(&more[i-1], Secondary, "More").Layout))
				})
			}),
			layout.Rigid(h.th.Button(&after, Secondary, "After").Layout),
		)
		h.th.KeepKeyboard(gtx)
		return dims
	}
	names := map[event.Tag]string{&before: "before", &after: "after"}
	for i := range lines {
		names[&lines[i]], names[&more[i]] = "line "+strconv.Itoa(i+1), "more "+strconv.Itoa(i+1)
	}
	press := func(name key.Name, mods key.Modifiers, want string) {
		t.Helper()
		h.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		at := ""
		for range 6 { // one that had to be scrolled to is there a few frames later
			h.frame(page)
			at = ""
			for tag, name := range names {
				if h.gtx.Focused(tag) {
					at = name
				}
			}
			if at == want {
				h.frame(page) // the next key is asked for where it is now
				return
			}
		}
		t.Fatalf("%s goes to %q, want %q", name, at, want)
	}
	h.frame(page)
	h.frame(page)
	press(key.NameTab, 0, "before")
	press(key.NameTab, 0, "line 1")
	press(key.NameTab, 0, "more 1")
	press(key.NameTab, 0, "after")
	press(key.NameTab, key.ModShift, "line 1") // to the line, and not to what it has
	for i := 2; i <= 20; i++ {
		press(key.NameDownArrow, 0, "line "+strconv.Itoa(i))
	}
	press(key.NameTab, 0, "more 20")
	press(key.NameTab, 0, "after")
	press(key.NameTab, key.ModShift, "line 20") // the one it was on
	press(key.NameEnd, 0, "line 60")
	press(key.NameDownArrow, 0, "line 60")
	press(key.NameUpArrow, 0, "line 59")
	press(key.NameHome, 0, "line 1")
	press(key.NameUpArrow, 0, "line 1")
	if rows.Position.First != 0 {
		t.Error("what is above the lines is not seen again")
	}
	press(key.NameTab, key.ModShift, "before")
}

// What a page draws among several is one stop of the keyboard, the one chosen, and the
// arrows go to the others.
func TestTheArrowsGoAmongWhatAPageDraws(t *testing.T) {
	h := newHarness(600)
	cards := make([]widget.Clickable, 4)
	var before, after widget.Clickable
	page := func(gtx C) D {
		defer h.th.Root(gtx).Pop()
		children := []layout.FlexChild{layout.Rigid(h.th.Button(&before, Secondary, "Before").Layout)}
		for i := range cards {
			children = append(children, layout.Rigid(func(gtx C) D {
				return h.th.Among(gtx, &cards, &cards[i], "", i == 2, h.th.Label(13, h.th.C.Text, "Card").Layout)
			}))
		}
		children = append(children, layout.Rigid(h.th.Button(&after, Secondary, "After").Layout))
		dims := layout.Flex{}.Layout(gtx, children...)
		h.th.KeepKeyboard(gtx)
		return dims
	}
	h.frame(page)
	h.frame(page)
	for i, step := range []struct {
		name key.Name
		mods key.Modifiers
		want event.Tag
	}{
		{key.NameTab, 0, &before}, {key.NameTab, 0, &cards[2]}, {key.NameRightArrow, 0, &cards[3]}, {key.NameHome, 0, &cards[0]},
		{key.NameTab, 0, &after}, {key.NameTab, key.ModShift, &cards[2]}, {key.NameTab, key.ModShift, &before},
	} {
		h.r.Queue(key.Event{Name: step.name, Modifiers: step.mods, State: key.Press})
		h.frame(page)
		h.frame(page)
		if !h.gtx.Focused(step.want) {
			t.Fatalf("step %d, %s: the keyboard is not where it should be", i+1, step.name)
		}
	}
}
