package a11y

import (
	"image"
	"testing"
)

// The example of a field is said while it is there to be seen, and names a field that has no
// other name whatever is typed in it.
func TestAFieldSaysItsExampleWhileItIsEmpty(t *testing.T) {
	field := func(y int, example, text string) *Node {
		return &Node{Role: Entry, About: example, Typed: &Typed{Text: text}, Box: image.Rect(100, y, 200, y+20)}
	}
	empty, filled, alone := field(0, "123", ""), field(100, "123", "10123"), field(200, "Filter by name", "sys")
	label(&Node{Role: Window, Kids: []*Node{
		{Role: Text, Name: "Port:", Box: image.Rect(50, 0, 90, 20)}, empty,
		{Role: Text, Name: "Port:", Box: image.Rect(50, 100, 90, 120)}, filled, alone,
	}}, "")
	for _, tc := range []struct {
		n           *Node
		name, about string
	}{{empty, "Port", "123"}, {filled, "Port", ""}, {alone, "Filter by name", ""}} {
		if tc.n.Name != tc.name || tc.n.About != tc.about {
			t.Errorf("%q typed: it is %q, %q and not %q, %q", tc.n.Typed.Text, tc.n.Name, tc.n.About, tc.name, tc.about)
		}
	}
}
