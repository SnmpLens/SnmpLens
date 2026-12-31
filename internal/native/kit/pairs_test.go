package kit

import (
	"image"
	"slices"
	"testing"

	"gioui.org/io/key"
)

// A sheet of pairs is laid in as many columns as it has room for, each pair under the
// title it follows; the arrows go from one to the next as they are laid, over the titles.
func TestPairsAreGoneThroughByTheArrows(t *testing.T) {
	h := newHarness(700)
	th := h.th
	var p Pairs
	pair := func(k string) Pair {
		return Pair{Key: k, Name: k, Value: th.Label(13, th.C.Text, "value of "+k).Layout}
	}
	pairs := []Pair{pair("a"), pair("b"), pair("c"), {Title: true, Name: "title"}, pair("d"), pair("e")}
	draw := func(gtx C) D { return th.Pairs(&p, pairs).Layout(gtx) }
	h.frame(draw)
	h.frame(draw)
	h.click(image.Pt(20, 12))
	said := p.Update(h.gtx)
	h.frame(draw)
	if p.Chosen() != "a" || len(said) != 1 || said[0].Kind != TreeClick {
		t.Fatalf("pressed: %v, %+v", p.Chosen(), said)
	}
	for _, x := range []struct {
		name key.Name
		want string
	}{
		{key.NameRightArrow, "b"}, {key.NameRightArrow, "b"}, {key.NameDownArrow, "c"}, {key.NameDownArrow, "d"},
		{key.NameRightArrow, "e"}, {key.NameUpArrow, "c"}, {key.NameUpArrow, "a"}, {key.NameUpArrow, "a"},
	} {
		h.r.Queue(key.Event{Name: x.name, State: key.Press})
		p.Update(h.gtx)
		h.frame(draw)
		if p.Chosen() != x.want {
			t.Errorf("%s: on %v, want %s", x.name, p.Chosen(), x.want)
		}
	}
	h.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: "C", Modifiers: key.ModShortcut, State: key.Press})
	said = p.Update(h.gtx)
	if want := []TreeEvent{{Key: "a", Kind: TreeKey, Name: key.NameReturn}, {Key: "a", Kind: TreeKey, Name: "C"}}; !slices.Equal(said, want) {
		t.Errorf("said %+v", said)
	}
}
