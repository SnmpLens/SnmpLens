package native

import (
	"encoding/json"
	"log"
	"maps"
	"slices"
	"time"

	"gioui.org/op"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
)

// The sizes a person drags in this window — the MIB panel's width, the problem table's
// height, the sides of the Targets window and its table's columns, the details of a VPN, the
// panels of an incident and of a watched device —, whether the documentation follows, how the
// MIB tree is shown, what of it is unfolded and the node chosen, how a walk of tables is
// shown, and the tool the Network tab was left on are kept from one session to the next, as the
// webview keeps its own in localStorage: a document of this window's, which
// the webview neither reads nor writes, since its pixels are not these.

// nativeLayoutKey is the document's name among the interface's documents.
const nativeLayoutKey = "snmplens_native_layout"

// nativeLayout is what the document holds, in dp; zero is the default.
type nativeLayout struct {
	MibPanelWidth  float32 `json:"mibPanelWidth,omitempty"`
	ProblemsHeight float32 `json:"problemsHeight,omitempty"`
	TargetsSide    float32 `json:"targetsSide,omitempty"`
	TargetsPane    float32 `json:"targetsPane,omitempty"`
	VPNPane        float32 `json:"vpnPane,omitempty"`
	IncidentPane   float32 `json:"incidentPane,omitempty"`
	WatchPane      float32 `json:"watchPane,omitempty"`
	// WatchBy is what the Monitoring page gathers the devices by, and WatchOpen the groups
	// that were opened, or folded, there.
	WatchBy   string          `json:"watchBy,omitempty"`
	WatchOpen map[string]bool `json:"watchOpen,omitempty"`
	// DocsFollow has the documentation follow the person.
	DocsFollow bool `json:"docsFollow,omitempty"`
	// MibByModule divides the MIB tree by module.
	MibByModule bool `json:"mibByModule,omitempty"`
	// MibOpen is what is unfolded in the tree and MibAt the node chosen (mibkept.go), and
	// MibWhole that no node is folded into the row of its only child.
	MibOpen  []string `json:"mibOpen,omitempty"`
	MibAt    string   `json:"mibAt,omitempty"`
	MibWhole bool     `json:"mibWhole,omitempty"`
	// ResultsView is how a walk of tables is shown, ResultsZeros and ResultsFlat what
	// goes with an instance and with the varbinds.
	ResultsView  resultsView `json:"resultsView,omitempty"`
	ResultsZeros bool        `json:"resultsZeros,omitempty"`
	ResultsFlat  bool        `json:"resultsFlat,omitempty"`
	// NetworkTool is the tool the Network tab was left on, "" until its list was seen.
	NetworkTool string `json:"networkTool,omitempty"`
	// TargetsColumns is the width given to each column of the table of targets,
	// by targetColumnIDs.
	TargetsColumns map[string]unit.Dp `json:"targetsColumns,omitempty"`
	// TargetsShown are the columns of it a person chose, by the same IDs, none for the
	// usual ones.
	TargetsShown []string `json:"targetsShown,omitempty"`
}

func (l nativeLayout) equal(o nativeLayout) bool {
	return l.MibAt == o.MibAt && l.MibWhole == o.MibWhole && slices.Equal(l.MibOpen, o.MibOpen) && l.NetworkTool == o.NetworkTool && l.DocsFollow == o.DocsFollow && l.MibByModule == o.MibByModule && l.ResultsView == o.ResultsView && l.ResultsZeros == o.ResultsZeros && l.ResultsFlat == o.ResultsFlat && l.MibPanelWidth == o.MibPanelWidth && l.ProblemsHeight == o.ProblemsHeight &&
		l.TargetsSide == o.TargetsSide && l.TargetsPane == o.TargetsPane && l.VPNPane == o.VPNPane && l.IncidentPane == o.IncidentPane && l.WatchPane == o.WatchPane && l.WatchBy == o.WatchBy &&
		maps.Equal(l.WatchOpen, o.WatchOpen) && maps.Equal(l.TargetsColumns, o.TargetsColumns) && slices.Equal(l.TargetsShown, o.TargetsShown)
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
	if w := l.TargetsSide; w < minTargetsSide || w > maxTargetsSide {
		l.TargetsSide = 0
	}
	if w := l.TargetsPane; w < minTargetsPane || w > maxTargetsPane {
		l.TargetsPane = 0
	}
	if w := unit.Dp(l.VPNPane); w < minVPNPane || w > maxVPNPane {
		l.VPNPane = 0
	}
	if w := unit.Dp(l.IncidentPane); w < minIncidentPane || w > maxIncidentPane {
		l.IncidentPane = 0
	}
	if w := unit.Dp(l.WatchPane); w < minWatchPane || w > maxWatchPane {
		l.WatchPane = 0
	}
	if !slices.Contains(resultsViews[:], l.ResultsView) {
		l.ResultsView = viewTable
	}
	if !slices.Contains(watchGroupings, l.WatchBy) {
		l.WatchBy = ""
	}
	if len(l.MibOpen) > maxKeptOpen {
		l.MibOpen = nil
	}
	if len(l.WatchOpen) > maxWatchOpen {
		l.WatchOpen = nil
	}
	if _, ok := viewOf(l.NetworkTool); !ok {
		l.NetworkTool = ""
	}
	l.TargetsShown = slices.DeleteFunc(l.TargetsShown, func(id string) bool { return !slices.Contains(targetColumnIDs[:], id) })
	maps.DeleteFunc(l.TargetsColumns, func(id string, w unit.Dp) bool {
		return !slices.Contains(targetColumnIDs[:], id) || w < kit.MinColumnWidth || w > kit.MaxColumnWidth
	})
	return l
}

// maxWatchOpen is how many groups of the Monitoring page are remembered at most.
const maxWatchOpen = 1000

// layoutKeeper writes the sizes once they have stopped moving.
type layoutKeeper struct {
	// read says the document was read: nothing is written before, or the
	// defaults drawn in the meantime would replace what was kept.
	read    bool
	saved   nativeLayout
	pending nativeLayout
	since   time.Time
	writing chan struct{} // the last write, closed once it is done
}

// layoutSettle is how long a size stays put before it is written: a drag
// moves it every frame.
const layoutSettle = 600 * time.Millisecond

// adoptLayout takes the sizes kept, on the window's goroutine.
func (u *ui) adoptLayout(l nativeLayout) {
	u.panel.width = unit.Dp(l.MibPanelWidth)
	u.editor.table.height = unit.Dp(l.ProblemsHeight)
	u.targets.left.width, u.targets.right.width = unit.Dp(l.TargetsSide), unit.Dp(l.TargetsPane)
	u.targets.table.SetWidths(l.TargetsColumns)
	u.targets.columns.adopt(l.TargetsShown)
	u.network.vpn.side.width = unit.Dp(l.VPNPane)
	u.incidents.side.width = unit.Dp(l.IncidentPane)
	u.watching.side.width = unit.Dp(l.WatchPane)
	u.watching.ensure()
	u.watching.by.Selected = max(slices.Index(watchGroupings, l.WatchBy), 0)
	maps.Copy(u.watching.open, l.WatchOpen)
	u.docs.follow.Value = l.DocsFollow
	u.setByModule(l.MibByModule)
	u.mib.compact = !l.MibWhole
	u.mib.takeUp(l.MibOpen, l.MibAt)
	u.ops.view, u.ops.zeros.Value, u.ops.grouped.Value = l.ResultsView, l.ResultsZeros, !l.ResultsFlat
	if view, ok := viewOf(l.NetworkTool); ok {
		u.network.view, u.network.list.known = view, true
	}
	u.layoutDoc = layoutKeeper{read: true, saved: l, pending: l}
}

// keepLayout writes the sizes when they changed and have settled.
func (u *ui) keepLayout(gtx C) {
	k := &u.layoutDoc
	if !k.read {
		return
	}
	cur := u.layoutNow()
	if cur.equal(k.saved) {
		return
	}
	if !cur.equal(k.pending) {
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
	src, done := u.app, make(chan struct{})
	k.writing = done
	go func() {
		defer close(done)
		if err := src.StateSave(nativeLayoutKey, string(raw)); err != nil {
			u.failed(err)
		}
	}()
}

// keepLayoutNow writes what has not settled yet, before the window is gone: the last node
// chosen is most often chosen just before it is closed.
func (u *ui) keepLayoutNow() {
	k := &u.layoutDoc
	if !k.read {
		return
	}
	u.mib.kept = u.mib.keptOpen()
	cur := u.layoutNow()
	if cur.equal(k.saved) {
		return
	}
	if k.saved = cur; k.writing != nil {
		<-k.writing // or it could be written over this one
	}
	if raw, err := json.Marshal(cur); err == nil {
		if err := u.app.StateSave(nativeLayoutKey, string(raw)); err != nil {
			log.Printf("native: how the window was laid out could not be written: %v", err)
		}
	}
}

// layoutNow is how the window is laid out.
func (u *ui) layoutNow() nativeLayout {
	d := &u.targets
	cur := nativeLayout{MibPanelWidth: float32(u.panel.width), ProblemsHeight: float32(u.editor.table.height),
		TargetsSide: float32(d.left.width), TargetsPane: float32(d.right.width), TargetsColumns: d.table.Widths(), TargetsShown: d.columns.kept(),
		VPNPane: float32(u.network.vpn.side.width), IncidentPane: float32(u.incidents.side.width), DocsFollow: u.docs.follow.Value, MibByModule: u.mib.byModule, MibOpen: u.mib.kept, MibAt: u.mib.keptAt(), MibWhole: !u.mib.compact, ResultsView: u.ops.view, ResultsZeros: u.ops.zeros.Value, ResultsFlat: !u.ops.grouped.Value,
		WatchPane: float32(u.watching.side.width), WatchOpen: maps.Clone(u.watching.open)}
	if by := u.watching.grouping(); by != watchBySite {
		cur.WatchBy = by
	}
	if u.network.list.known || u.network.view != netDiscovery {
		cur.NetworkTool = toolOf(u.network.view).id
	}
	return cur
}
