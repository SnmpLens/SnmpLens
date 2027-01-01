package gvcode

import (
	stdColor "image/color"

	"github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/oligo/gvcode/textview"
)

const (
	wordHighlightSource      = "_word_highlight"
	selectionHighlightSource = "_selection_highlight"
)

// wordHighlighter finds the word at the current caret position and highlights
// all occurrences of that word on the screen. If there's a text selection, no
// highlighting is performed.
//
// The highlightColor parameter sets the background color for the word occurrences.
// If highlightColor is zero, a default color will be used.
type wordHighlighter struct {
	editor       *Editor
	lastCaretPos int
	active       bool
	// word is the one highlighted, if any, and visible where it was looked for.
	word    []rune
	visible textview.Visible
}

func (wh *wordHighlighter) HighlightAtCaret(highlightColor color.Color) error {
	// Clear previous word highlights
	word := wh.word
	wh.Clear()

	if wh.caretMoved() {
		// No highlighting if there's a selection
		if wh.editor.SelectionLen() > 0 {
			return nil
		}

		caretStart, _ := wh.editor.Selection()
		wh.lastCaretPos = caretStart
		wh.active = false
		// None when the caret is on a separator or the document empty.
		word = []rune(wh.editor.text.ReadTextBetween(wh.editor.text.WordBoundariesAt(caretStart, false)))
	}

	wh.word, wh.visible = word, wh.editor.text.Visible()
	occurrences := wh.editor.text.FindWordOccurrences(word, wh.visible.From, wh.visible.To, false)
	if len(occurrences) == 0 {
		return nil
	}

	// Use provided color or default
	if !highlightColor.IsSet() {
		// Fallback to a light gray
		highlightColor = color.MakeColor(stdColor.NRGBA{R: 0xDD, G: 0xDD, B: 0xDD, A: 0x80})
	}

	decos := make([]decoration.Decoration, 0, len(occurrences))
	for _, occ := range occurrences {
		decos = append(decos, decoration.Decoration{
			Source: wordHighlightSource,
			Start:  occ[0],
			End:    occ[1],
			Background: &decoration.Background{
				Color: highlightColor,
			},
			Priority: 0, // use lowest priority.
		})
	}

	return wh.editor.AddDecorations(decos...)
}

// IsDirty reports whether there is another word to highlight, or something else on the screen.
func (wh *wordHighlighter) IsDirty() bool {
	return wh.caretMoved() || len(wh.word) > 0 && wh.visible != wh.editor.text.Visible()
}

func (wh *wordHighlighter) caretMoved() bool {
	caretStart, _ := wh.editor.Selection()
	return caretStart != wh.lastCaretPos && wh.active
}

// Clear removes all word highlight decorations.
func (wh *wordHighlighter) Clear() {
	wh.word = nil
	wh.editor.ClearDecorations(wordHighlightSource)
}

// MarkActive marks that word highlighting needs to be updated or not.
func (wh *wordHighlighter) MarkActive(active bool) {
	wh.active = active
	if !active {
		wh.Clear()
	}
}

// selectionHighlighter finds the currently selected text and highlights
// all occurrences of that text on the screen. If there's no text selection,
// no highlighting is performed.
//
// The highlightColor parameter sets the background color for the text occurrences.
// If highlightColor is zero, a default color will be used.
type selectionHighlighter struct {
	editor          *Editor
	lastSelection   string
	lastSelectionID int // track selection changes by comparing start/end positions
	dirty           bool
	// visible is where it was looked for.
	visible textview.Visible
}

func (sh *selectionHighlighter) HighlightSelection(highlightColor color.Color) error {
	// Clear previous selection highlights
	sh.editor.ClearDecorations(selectionHighlightSource)

	// Compute selection ID for state tracking
	start, end := sh.editor.Selection()
	selectionID := start<<32 | end

	defer func() {
		sh.lastSelectionID = selectionID
		sh.lastSelection = sh.editor.SelectedText()
		sh.dirty = false
	}()

	// No highlighting if there's no selection
	if sh.editor.SelectionLen() == 0 {
		return nil
	}

	sh.visible = sh.editor.text.Visible()
	occurrences := sh.editor.text.FindTextOccurrences(start, end, sh.visible.From, sh.visible.To)
	if len(occurrences) == 0 {
		return nil
	}

	// Use provided color or default
	if !highlightColor.IsSet() {
		// Default to a lighter version of selection color
		selectColor := sh.editor.colorPalette.SelectColor
		if selectColor.IsSet() {
			// Use 30% alpha (lighter than selection's default 60%)
			highlightColor = selectColor.MulAlpha(0x30)
		} else {
			// Fallback to a light gray with some transparency
			highlightColor = color.MakeColor(stdColor.NRGBA{R: 0xDD, G: 0xDD, B: 0xDD, A: 0x60})
		}
	}

	decos := make([]decoration.Decoration, 0, len(occurrences))
	for _, occ := range occurrences {
		// Exclude the current selection.
		if min(start, end) == occ[0] && max(start, end) == occ[1] {
			continue
		}

		decos = append(decos, decoration.Decoration{
			Source: selectionHighlightSource,
			Start:  occ[0],
			End:    occ[1],
			Background: &decoration.Background{
				Color: highlightColor,
			},
			Priority: 0, // use lowest priority
		})
	}

	return sh.editor.AddDecorations(decos...)
}

func (sh *selectionHighlighter) IsDirty() bool {
	// Check if selection changed (text or position)
	start, end := sh.editor.Selection()
	selectionID := start<<32 | end // simple hash of selection positions
	if selectionID != sh.lastSelectionID {
		return true
	}
	return sh.dirty || start != end && sh.visible != sh.editor.text.Visible()
}

// Clear removes all selection highlight decorations.
func (sh *selectionHighlighter) Clear() {
	sh.editor.ClearDecorations(selectionHighlightSource)
}

// MarkDirty marks that selection highlighting needs to be updated.
func (sh *selectionHighlighter) MarkDirty() {
	sh.dirty = true
}
