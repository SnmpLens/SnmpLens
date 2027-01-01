# gvcode, as SnmpLens carries it

A copy of [github.com/oligo/gvcode](https://github.com/oligo/gvcode) v0.8.2 (MIT, `LICENSE`), the editing
surface the native window's MIB editor is drawn with, behind a `replace` in SnmpLens's `go.mod`. It is carried
rather than required because of a change that cannot wait for a release, and it goes back to the module path
the day upstream has an answer to it. Nothing but what is described below differs from the tag; `example/`, `screenshot.png` and
`.github/` are left out.

**The bracket search is bounded** (`textview/bracket.go`, `NearestMatchingBrackets`). Every frame the editor
highlights the brackets matching the caret, and the search read the text a rune at a time — each read under the
buffer's lock — back to the start of the file and on to its end when nothing matched: measured on 2026-12-15,
30 ms a frame at the end of IP-MIB (181 KB) and 175 ms at the end of a 1 MB file, colours or none, nothing
turning it off. It now reads `bracketWindow` runes either side of the caret in one read and searches those,
finding within them what it found before. `TestNearestMatchingBracketsAtTheEndOfALargeText` holds both halves —
by what it finds, nothing past the window, and not by a clock, which the race detector stretches past any bound.

**What is typed goes where the caret is** (`internal/buffer/piecetable.go`, `tryAppendToLastPiece`). The piece list
remembers where the piece looked up last begins. A letter typed after another makes their piece longer, and what was
remembered of the text after it was kept, so the next lookup there was off by what had been typed: "one two" typed in
front of `IF-MIB` was written `oneI two F-MIB` as soon as a frame had looked past the caret, which each one does. It is
forgotten now, as it is after any other edit. `TestATableAgreesWithAPlainText` holds the table to a slice of runes over
random edits and lookups.

**What undo and redo have to do is reported** (`CanUndo` and `CanRedo` on the piece table and the text view): the
toolbar greys its buttons by them, as the webview's does by CodeMirror's history. `TestCanUndoAndRedo` holds it.

**A decoration's background is painted under the text** (`internal/painter/painter.go`). The painter drew a
line's text, then its decorations whole, so a decoration with a background — the search's matches — covered the
glyphs it was there to mark. A line's decorations are now split once and painted in two passes, the backgrounds
before the text and the underlines, borders and squiggles after it. `TestADecorationsBackgroundIsUnderTheText`
draws one off screen and fails when the text is gone; it is skipped where there is no GPU to draw with.

**What is highlighted by itself is looked for on the screen** (`highlighter.go`, `textview/word.go`, `Visible` in
`textview/text.go`). The word under the caret and the text selected are highlighted wherever else they are written, and
at each move of the caret or of the selection the whole text was read for them, a rune at a time as above, then
decorated where nobody saw it. Only the lines on the screen are, in one read, and again when they are others: scrolled,
edited. `TestWhatIsOnTheScreenIsHighlighted` holds what is seen to what the whole text has, on `mibs/IP-MIB`. A text set
in the place of another had the last one's word highlighted at the same offsets: `SetText` has none left.

Its tests are a module of their own, so the repository's `go test ./...` does not reach them:
`cd third_party/gvcode && go test ./...`, which `ci.yml` runs beside the rest.
