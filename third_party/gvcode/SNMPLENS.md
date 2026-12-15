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

**What undo and redo have to do is reported** (`CanUndo` and `CanRedo` on the piece table and the text view): the
toolbar greys its buttons by them, as the webview's does by CodeMirror's history. `TestCanUndoAndRedo` holds it.

Its tests are a module of their own, so the repository's `go test ./...` does not reach them:
`cd third_party/gvcode && go test ./...`, which `ci.yml` runs beside the rest.
