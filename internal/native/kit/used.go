package kit

import "time"

// use is when somebody last did something in the windows, as far as what they press, move
// over and type in says. The window is told nothing of a key nobody asks for, so each part
// that reads some says that it did.
type use struct {
	last time.Time
	// The field that has the keyboard, and where its caret was.
	field      any
	caret, len int
	// hears says that a screen reader is told of the windows (heard.go).
	hears bool
}

// Use says that somebody did something at that moment, in this window or its twin.
func (th *Theme) Use(at time.Time) {
	if at.After(th.used.last) {
		th.used.last = at
	}
}

// LastUse is when they last did, the zero time when they did nothing yet.
func (th *Theme) LastUse() time.Time { return th.used.last }

// Typing is told where the caret is in the text that has the keyboard, and how long that is:
// one that moved, or a text that is another length, is somebody typing.
func (th *Theme) Typing(field any, caret, length int, at time.Time) {
	u := th.used
	if u.field == field && (u.caret != caret || u.len != length) {
		th.Use(at)
	}
	u.field, u.caret, u.len = field, caret, length
}
