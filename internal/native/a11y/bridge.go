package a11y

import "sync/atomic"

// Deed is what somebody asks for through their screen reader rather than the keyboard.
type Deed struct {
	Node uint32
	Kind DeedKind
	// To is where a slider is put.
	To float64
}

type DeedKind int

const (
	Press DeedKind = iota
	Focus
	Put
)

// Bridge gives the windows of the application to the system, which screen readers ask.
type Bridge interface {
	// Show is told of a window each time it was drawn anew, by its name for the program,
	// and Gone that it was closed. Neither waits for anybody.
	Show(window string, p *Page, front bool)
	Gone(window string)
	Close()
}

// Attach, which each system has, is told the handle the system gave a window as soon as it
// has one: where a reader asks the window itself, it is answered from then on.

// numbers are those of the nodes of every window: a system knows one by its number alone.
type numbers struct{ last atomic.Uint32 }

func (n *numbers) next() uint32 { return n.last.Add(1) }

var shared numbers
