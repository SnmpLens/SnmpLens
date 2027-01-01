// Package a11y says the window to a screen reader.
//
// Gio draws, and at each frame knows where every text, button and field it drew is
// (gioui.org/io/semantic). It gives that to Android and to no desktop. This package takes
// it (Reader), adds what the components say of themselves (Said), and hands the tree it
// makes to the system the way each has of asking for one (Bridge).
//
// Nothing of it runs while no screen reader does.
package a11y

import (
	"image"
	"strings"

	"gioui.org/io/event"
)

// Role is what something is, for whoever does not see it.
type Role uint8

const (
	// Nothing is no node of its own: it names what it holds, as a tip does.
	Nothing Role = iota
	// Hidden is left out, with nothing said of it: what is behind a dialog and
	// closes it when it is pressed.
	Hidden
	Window
	Group
	Dialog
	Text
	Heading
	Alert
	Button
	Toggle
	Checkbox
	TabList
	Tab
	Entry
	Password
	Combo
	List
	Option
	Menu
	MenuItem
	Tree
	TreeItem
	Table
	Header
	Row
	Cell
	Slider
	Image
	roles
)

// holds says that a node of this role is read with what is in it. The others are read
// whole, by their name.
func (r Role) holds() bool {
	switch r {
	case Window, Group, Dialog, TabList, List, Menu, Tree, Table, Row:
		return true
	}
	return false
}

// typed says that somebody gives it a value, and that its name is written beside it.
func (r Role) typed() bool {
	switch r {
	case Entry, Password, Combo, Slider:
		return true
	}
	return false
}

// State is how something is.
type State uint16

const (
	// Active is where the keyboard is.
	Active State = 1 << iota
	// Off takes no input.
	Off
	// Ticks can be ticked, Ticked is, and Some is for a part of what it stands for.
	Ticks
	Ticked
	Some
	// Selects can be the one chosen among others, and Selected is.
	Selects
	Selected
	// Opens has something to show, and Open shows it.
	Opens
	Open
	// Fixed is read and copied, and not changed.
	Fixed
	// Wrong is not what is wanted there.
	Wrong
	// Lines has several lines.
	Lines
)

// Has says whether all of these are set.
func (s State) Has(o State) bool { return s&o == o }

// When is o when on, and no state otherwise.
func (s State) When(on bool) State {
	if on {
		return s
	}
	return 0
}

// Typed is what a field holds, and where the caret is, in characters. A secret is never
// in it: only how long it is.
type Typed struct {
	Text       string
	Caret      int
	Start, End int
}

// Range is where a slider is, and between what.
type Range struct{ Min, Max, Step, At float64 }

// Place is where one of several is: the third of twelve, two levels down.
type Place struct{ At, Of, Level int }

// Said is what a component says of itself.
type Said struct {
	// Key is what it is from one frame to the next, when its handler does not say it.
	Key any
	// Takes is the handler that has the keyboard for it, when what is pressed does not:
	// a tree's rows are pressed, and the tree has the keys.
	Takes event.Tag
	Role  Role
	State State
	// Name is what it is called: what is written on it when it is left out. About is
	// more, read after.
	Name, About string
	// Picture is what its picture says it is, when nothing written names it better.
	Picture string
	// Value is what is chosen, for what holds no text.
	Value string
	Typed *Typed
	Range *Range
	Place Place
	// size is the component's, whose area is larger (Margin).
	size image.Point
}

// Margin is how much larger than the component the area is that carries what it says:
// an area cuts what is drawn in it, and a shadow or a ring goes past the edge.
const Margin = 256

// Sized gives it the component's size.
func (s Said) Sized(size image.Point) Said { s.size = size; return s }

var roleWords = [roles]string{
	Nothing: "nothing", Hidden: "hidden", Window: "window", Group: "group", Dialog: "dialog", Text: "text",
	Heading: "heading", Alert: "alert", Button: "button", Toggle: "toggle", Checkbox: "checkbox", TabList: "tabs",
	Tab: "tab", Entry: "entry", Password: "password", Combo: "combo", List: "list", Option: "option", Menu: "menu",
	MenuItem: "menu item", Tree: "tree", TreeItem: "tree item", Table: "table", Header: "header", Row: "row",
	Cell: "cell", Slider: "slider", Image: "image",
}

func (r Role) String() string { return roleWords[r] }

var stateWords = []string{"active", "off", "ticks", "ticked", "some", "selects", "selected", "opens", "open", "fixed", "wrong", "lines"}

func (s State) String() string {
	var out []string
	for i, w := range stateWords {
		if s&(1<<i) != 0 {
			out = append(out, w)
		}
	}
	return "[" + strings.Join(out, " ") + "]"
}
