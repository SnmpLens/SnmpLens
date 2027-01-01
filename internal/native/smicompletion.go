package native

import (
	"image"
	"strings"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// The editor's completion: CodeEditor.svelte's symbolCompletions under
// gvcode's Completion. gvcode tells it what was typed and where the caret is;
// it decides from the loaded tree's names and draws its list with the kit.

// completionMax is the webview's: fifty names at most.
const completionMax = 50

// completionWord is matchBefore(/[A-Za-z][A-Za-z0-9_-]*/): where the word
// that ends at the caret starts — at its first letter — or -1.
func completionWord(text []rune, caret int) int {
	caret = min(max(caret, 0), len(text))
	start := caret
	for start > 0 && wordRune(text[start-1]) {
		start--
	}
	for start < caret && !asciiLetter(text[start]) {
		start++
	}
	if start == caret {
		return -1
	}
	return start
}

func asciiLetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

func wordRune(r rune) bool {
	return asciiLetter(r) || r >= '0' && r <= '9' || r == '_' || r == '-'
}

// completionOptions are the names that start with the word, whatever their
// case, in the catalogue's order — the word itself left out, since it is
// already there.
func completionOptions(symbols []mib.Symbol, word string) []mib.Symbol {
	prefix := strings.ToLower(word)
	var out []mib.Symbol
	for _, sy := range symbols {
		if sy.Name != word && strings.HasPrefix(strings.ToLower(sy.Name), prefix) {
			out = append(out, sy)
			if len(out) == completionMax {
				break
			}
		}
	}
	return out
}

// inProse is the webview's: a position in a string or a comment, where a
// name is prose and Enter, pressed to start a line, must not accept one.
func inProse(toks []smiToken, at int) bool {
	for _, t := range toks {
		if t.start > at {
			break
		}
		if at < t.end {
			return t.class == smiString || t.class == smiComment
		}
	}
	return false
}

// smiCompletion is one surface's completion.
type smiCompletion struct {
	s       *smiSurface
	th      *kit.Theme
	symbols func() []mib.Symbol

	open, explicit bool
	// at is the caret in the document, from, where the word starts.
	at    image.Point
	from  int
	items []mib.Symbol
	hot   int
	rows  []widget.Clickable
	list  widget.List
	// keys says whether the arrows, Enter and Escape are the list's.
	keys  bool
	offer kit.Offer
	moved bool
}

var _ gvcode.Completion = (*smiCompletion)(nil)

func newSMICompletion(s *smiSurface, th *kit.Theme) *smiCompletion {
	c := &smiCompletion{s: s, th: th, symbols: func() []mib.Symbol { return nil }}
	c.list.Axis = layout.Vertical
	// Ctrl+Space asks whatever the word's length, as CodeMirror's
	// startCompletion does. It is the surface's key, not the list's, which
	// come and go with it.
	s.ed.RegisterCommand(s, key.Filter{Name: key.NameSpace, Required: key.ModCtrl}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		c.explicit = true
		c.suggest(s.ed.GetCompletionContext(), true)
		return nil
	})
	return c
}

func (c *smiCompletion) AddCompletor(gvcode.Completor, gvcode.CompletionPopup) error { return nil }

// OnText is told of every change and every caret move: typing opens the list,
// anything else only follows an open one.
func (c *smiCompletion) OnText(ctx gvcode.CompletionContext) {
	if ctx.Input == "" && !c.open {
		return
	}
	c.suggest(ctx, ctx.Input != "")
}

func (c *smiCompletion) suggest(ctx gvcode.CompletionContext, typed bool) {
	text := []rune(c.s.ed.Text())
	caret := ctx.Position.Runes
	from := completionWord(text, caret)
	switch {
	case from < 0,
		caret-from < 2 && !c.explicit,
		c.open && !typed && from != c.from,
		// The text up to the word: whether it is in a string or a
		// comment is decided by what comes before it, and the surface's
		// tokens are coloured after gvcode has told of the change.
		inProse(tokeniseSMI(string(text[:from+1])), from):
		c.Cancel()
		return
	}
	items := completionOptions(c.symbols(), string(text[from:caret]))
	if len(items) == 0 {
		c.Cancel()
		return
	}
	if !c.open || from != c.from {
		c.hot = 0
		c.list.Position = layout.Position{}
	}
	// Under the caret's line, clear of an underline: Coords is the
	// baseline.
	box, _ := c.s.ed.TextView().TextLayout().ClosestToRune(caret)
	c.open, c.from, c.items = true, from, items
	c.at = ctx.Coords.Add(image.Pt(0, box.Descent.Ceil()+2))
	c.hot = min(c.hot, len(items)-1)
	c.takeKeys()
}

// takeKeys gives the list the keys it moves and accepts with, ahead of the
// editor's own, while it is open.
func (c *smiCompletion) takeKeys() {
	if c.keys {
		return
	}
	c.keys = true
	move := func(by int) gvcode.CommandHandler {
		return func(gtx C, _ key.Event) gvcode.EditorEvent {
			c.move(by)
			return nil
		}
	}
	ed := c.s.ed
	ed.RegisterCommand(c, key.Filter{Name: key.NameUpArrow}, move(-1))
	ed.RegisterCommand(c, key.Filter{Name: key.NameDownArrow}, move(1))
	ed.RegisterCommand(c, key.Filter{Name: key.NamePageUp}, move(-8))
	ed.RegisterCommand(c, key.Filter{Name: key.NamePageDown}, move(8))
	accept := func(gtx C, _ key.Event) gvcode.EditorEvent {
		if c.accept(c.hot) {
			return gvcode.ChangeEvent{}
		}
		return nil
	}
	ed.RegisterCommand(c, key.Filter{Name: key.NameReturn}, accept)
	ed.RegisterCommand(c, key.Filter{Name: key.NameEnter}, accept)
	ed.RegisterCommand(c, key.Filter{Name: key.NameEscape}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		c.Cancel()
		return nil
	})
}

// move is CodeMirror's moveCompletionSelection: round at either end by one,
// stopped there by a page.
func (c *smiCompletion) move(by int) {
	n := len(c.items)
	if n == 0 {
		return
	}
	switch next := c.hot + by; {
	case by == 1 || by == -1:
		c.hot = (next + n) % n
	default:
		c.hot = min(max(next, 0), n-1)
	}
	c.list.ScrollTo(max(c.hot-3, 0))
	c.moved = true
}

// accept writes the name chosen over the word, as one edit.
func (c *smiCompletion) accept(i int) bool {
	if !c.open || i < 0 || i >= len(c.items) {
		return false
	}
	name, from := c.items[i].Name, c.from
	c.Cancel()
	_, caret := c.s.ed.Selection()
	c.s.ed.SetCaret(from, max(caret, from))
	c.s.ed.Insert(name)
	return true
}

func (c *smiCompletion) OnConfirm(i int) {
	if c.accept(i) {
		c.s.completed = true
	}
}

func (c *smiCompletion) Cancel() {
	c.open, c.explicit, c.items, c.offer = false, false, nil, kit.Offer{}
	if c.keys {
		c.keys = false
		c.s.ed.RemoveCommands(c)
	}
}

func (c *smiCompletion) IsActive() bool { return c.open }

func (c *smiCompletion) Offset() image.Point { return c.at }

// Layout is the list: each name and its module, the one chosen washed, and
// what it says of itself under the list, as CodeMirror's info.
func (c *smiCompletion) Layout(gtx C) D {
	if !c.open || len(c.items) == 0 {
		return D{}
	}
	th := c.th
	col := th.C
	th.Offers(gtx, &c.offer, c.items[c.hot].Name+", "+c.items[c.hot].Module, c.moved)
	c.moved = false
	for len(c.rows) < len(c.items) {
		c.rows = append(c.rows, widget.Clickable{})
	}
	for i := range c.items {
		if c.rows[i].Clicked(gtx) {
			c.OnConfirm(i)
			gtx.Execute(key.FocusCmd{Tag: c.s.ed})
			gtx.Execute(op.InvalidateCmd{})
			return D{}
		}
	}
	w := gtx.Dp(340)
	gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Dp(260))}
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(3).Layout(gtx, func(gtx C) D {
		list := func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(180))
			return material.List(th.Material(), &c.list).Layout(gtx, len(c.items), func(gtx C, i int) D {
				sy := c.items[i]
				return c.rows[i].Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					rm := op.Record(gtx.Ops)
					d := layout.Inset{Top: 3, Bottom: 3, Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
							layout.Flexed(1, th.Code(12, col.Text, sy.Name).Layout),
							layout.Rigid(th.Label(11, col.Muted, sy.Module).Layout),
						)
					})
					call := rm.Stop()
					r := image.Rectangle{Max: d.Size}
					switch {
					case i == c.hot:
						kit.Fill(gtx, kit.Mix(col.Accent, col.Card, 0.25), r, gtx.Dp(3))
					case c.rows[i].Hovered():
						kit.Fill(gtx, kit.Mix(col.Text, col.Card, 0.06), r, gtx.Dp(3))
					}
					call.Add(gtx.Ops)
					pointer.CursorPointer.Add(gtx.Ops)
					return d
				})
			})
		}
		info := c.items[c.hot].Description
		if info == "" {
			return list(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(list),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 4, Left: 8, Right: 8, Bottom: 4}.Layout(gtx,
					th.Label(11, col.TextLight, strings.Join(strings.Fields(info), " ")).Wrapped(3).Layout)
			}),
		)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, col.Card, r, gtx.Dp(6))
	kit.Outline(gtx, col.Border, r, gtx.Dp(6), gtx.Dp(1))
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return dims
}
