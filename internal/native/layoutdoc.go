package native

import (
	"encoding/json"
	"time"

	"gioui.org/op"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
)

// The sizes a person drags in this window — the MIB panel's width, the
// problem table's height — are kept from one session to the next, as the
// webview keeps its own in localStorage: a document of this window's, which
// the webview neither reads nor writes, since its pixels are not these.

// nativeLayoutKey is the document's name among the interface's documents.
const nativeLayoutKey = "snmplens_native_layout"

// nativeLayout is what the document holds, in dp; zero is the default.
type nativeLayout struct {
	MibPanelWidth  float32 `json:"mibPanelWidth,omitempty"`
	ProblemsHeight float32 `json:"problemsHeight,omitempty"`
}

// readNativeLayout reads the document, each size within the bounds its
// handle gives it, and anything else as the default.
func readNativeLayout(raw string) nativeLayout {
	var l nativeLayout
	if raw == "" || json.Unmarshal([]byte(raw), &l) != nil {
		return nativeLayout{}
	}
	if w := unit.Dp(l.MibPanelWidth); w < minPanelWidth || w > maxPanelWidth {
		l.MibPanelWidth = 0
	}
	if h := unit.Dp(l.ProblemsHeight); h < problemsMin || h > 4000 {
		l.ProblemsHeight = 0
	}
	return l
}

// layoutKeeper writes the sizes once they have stopped moving.
type layoutKeeper struct {
	// read says the document was read: nothing is written before, or the
	// defaults drawn in the meantime would replace what was kept.
	read    bool
	saved   nativeLayout
	pending nativeLayout
	since   time.Time
}

// layoutSettle is how long a size stays put before it is written: a drag
// moves it every frame.
const layoutSettle = 600 * time.Millisecond

// adoptLayout takes the sizes kept, on the window's goroutine.
func (u *ui) adoptLayout(l nativeLayout) {
	u.panel.width = unit.Dp(l.MibPanelWidth)
	u.editor.table.height = unit.Dp(l.ProblemsHeight)
	u.layoutDoc = layoutKeeper{read: true, saved: l, pending: l}
}

// keepLayout writes the sizes when they changed and have settled.
func (u *ui) keepLayout(gtx C) {
	k := &u.layoutDoc
	if !k.read {
		return
	}
	cur := nativeLayout{MibPanelWidth: float32(u.panel.width), ProblemsHeight: float32(u.editor.table.height)}
	if cur == k.saved {
		return
	}
	if cur != k.pending {
		k.pending, k.since = cur, gtx.Now
	}
	if due := k.since.Add(layoutSettle); gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	k.saved = cur
	raw, err := json.Marshal(cur)
	if err != nil {
		return
	}
	src := u.app
	go func() {
		if err := src.StateSave(nativeLayoutKey, string(raw)); err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
	}()
}
