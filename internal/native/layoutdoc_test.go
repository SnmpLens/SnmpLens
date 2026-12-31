package native

import (
	"encoding/json"
	"testing"
	"time"

	"gioui.org/unit"
)

func TestTheSizesKeptAreReadWithinTheirBounds(t *testing.T) {
	for raw, want := range map[string]nativeLayout{
		``:  {},
		`{`: {},
		`{"mibPanelWidth":420,"problemsHeight":260}`:              {MibPanelWidth: 420, ProblemsHeight: 260},
		`{"mibPanelWidth":90,"problemsHeight":10}`:                {},
		`{"mibPanelWidth":9000}`:                                  {},
		`{"problemsHeight":72}`:                                   {ProblemsHeight: 72},
		`{"targetsSide":260,"targetsPane":500}`:                   {TargetsSide: 260, TargetsPane: 500},
		`{"targetsSide":20,"targetsPane":5000}`:                   {},
		`{"targetsColumns":{"name":300,"address":3,"other":200}}`: {TargetsColumns: map[string]unit.Dp{"name": 300}},
	} {
		if got := readNativeLayout(raw); !got.equal(want) {
			t.Errorf("readNativeLayout(%q) = %+v, want %+v", raw, got, want)
		}
	}
}

func TestTheSizesDraggedAreKeptOnceTheySettle(t *testing.T) {
	s := newShell(t, 1280)
	// Nothing is written before what was kept is read.
	s.u.panel.width = 500
	s.frame()
	if _, ok := s.app.state[nativeLayoutKey]; ok {
		t.Fatal("the sizes were written before the document was read")
	}
	s.u.adoptLayout(readNativeLayout(`{"mibPanelWidth":420}`))
	if s.u.panel.width != 420 || s.u.editor.table.height != 0 {
		t.Fatalf("adopted %v and %v", s.u.panel.width, s.u.editor.table.height)
	}
	s.u.panel.width, s.u.editor.table.height = 480, unit.Dp(260)
	s.u.targets.left.width, s.u.targets.right.width = 260, 500
	s.u.targets.table.SetWidths(map[string]unit.Dp{"name": 300})
	s.u.setByModule(true)
	s.u.ops.view = viewRaw
	s.frame()
	s.app.stateMu.Lock()
	_, early := s.app.state[nativeLayoutKey]
	s.app.stateMu.Unlock()
	if early {
		t.Fatal("a size still moving was written")
	}
	s.gtx.Now = time.Now().Add(layoutSettle)
	s.u.keepLayout(s.gtx)
	var kept nativeLayout
	s.settle("the sizes written", func() bool {
		s.app.stateMu.Lock()
		defer s.app.stateMu.Unlock()
		return json.Unmarshal([]byte(s.app.state[nativeLayoutKey]), &kept) == nil
	})
	if !kept.equal(nativeLayout{MibPanelWidth: 480, ProblemsHeight: 260, TargetsSide: 260, TargetsPane: 500, MibByModule: true, ResultsView: viewRaw, TargetsColumns: map[string]unit.Dp{"name": 300}}) {
		t.Errorf("kept %+v", kept)
	}
}
