package native

import (
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// fakeOps answers the Operations tab as a switch and an unreachable device
// would, and keeps what was asked.
type fakeOps struct {
	opsMu   sync.Mutex
	ran     []app.Operation
	autoGet []bool
	opErr   error
}

func (f *fakeOps) asked() []app.Operation {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	return slices.Clone(f.ran)
}

func (f *fakeOps) RunOperation(op app.Operation) (app.Ran, error) {
	f.opsMu.Lock()
	f.ran = append(f.ran, op)
	err := f.opErr
	f.opsMu.Unlock()
	targets := []string{"127.0.0.1", "10.9.0.1"}
	if err != nil {
		return app.Ran{Targets: targets}, err
	}
	down := &snmp.BulkResult{Target: "10.9.0.1", Error: "request timeout"}
	if op.Kind == app.OpWalk || op.Kind == app.OpGetBulk {
		vbs := []*snmp.Result{
			{Oid: ".1.3.6.1.2.1.2.2.1.3.1", Type: "Integer", Value: int64(6)},
			{Oid: ".1.3.6.1.2.1.2.2.1.10.1", Type: "Counter32", Value: uint64(1234567)},
			{Oid: ".1.3.6.1.4.1.99999.1.0", Type: "OctetString", Value: "x"},
		}
		return app.Ran{Results: []*snmp.BulkResult{
			{Target: "127.0.0.1", Result: &snmp.Result{Oid: op.OID, Type: "WalkResponse", Value: vbs}, ResponseTimeMs: 12}, down,
		}, Targets: targets, Total: len(vbs)}, nil
	}
	return app.Ran{Results: []*snmp.BulkResult{
		{Target: "127.0.0.1", Result: &snmp.Result{Oid: op.OID, Type: "TimeTicks", Value: uint64(8640123)}, ResponseTimeMs: 3}, down,
	}, Targets: targets}, nil
}

func (f *fakeOps) ResolveOids(oids []string) map[string]mib.OidInfo {
	out := map[string]mib.OidInfo{}
	for _, o := range oids {
		switch {
		case strings.HasSuffix(o, ".2.2.1.3.1"):
			out[o] = mib.OidInfo{Name: "ifType.1", Syntax: "IANAifType", EnumValues: map[string]int64{"other": 1, "ethernetCsmacd": 6}}
		case strings.HasSuffix(o, ".2.2.1.10.1"):
			out[o] = mib.OidInfo{Name: "ifInOctets.1", Syntax: "Counter32"}
		case strings.Contains(o, "99999"):
			out[o] = mib.OidInfo{Name: "enterprises.99999.1.0", Vendor: "Example Corp"}
		default:
			out[o] = mib.OidInfo{Name: "sysUpTime.0", Syntax: "TimeTicks"}
		}
	}
	return out
}

func (f *fakeOps) SetAutoGet(on bool) error {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	f.autoGet = append(f.autoGet, on)
	return nil
}

var (
	sysDescr = &mib.Node{Oid: "1.3.6.1.2.1.1.1", Name: "sysDescr", MibType: "Scalar", Access: "read-only"}
	ifDescr  = &mib.Node{Oid: "1.3.6.1.2.1.2.2.1.2", Name: "ifDescr", MibType: "Column", Access: "read-only"}
	ifTable  = &mib.Node{Oid: "1.3.6.1.2.1.2.2", Name: "ifTable", MibType: "Table"}
)

func (s *shell) fields() [4]string {
	var out [4]string
	for k := range out {
		out[k] = s.u.ops.oid[k].Text()
	}
	return out
}

// The webview's values, as formatValueWithEnum writes them: an enumeration
// by name, a TimeTicks as the time it counts, a number of five figures or
// more grouped as the window's language groups it.
func TestValuesAreWrittenAsTheWebviewWritesThem(t *testing.T) {
	ifType := mib.OidInfo{EnumValues: map[string]int64{"ethernetCsmacd": 6, "other": 1}}
	for _, c := range []struct {
		v      any
		info   mib.OidInfo
		typ    string
		locale string
		want   string
	}{
		{int64(6), ifType, "Integer", "en", "ethernetCsmacd(6)"},
		{"6", ifType, "OctetString", "en", "ethernetCsmacd(6)"},
		{int64(7), ifType, "Integer", "en", "7"},
		{uint64(8640123), mib.OidInfo{}, "TimeTicks", "en", "1d 0h 0m 1s (8,640,123)"},
		{uint64(359900), mib.OidInfo{}, "TimeTicks", "en", "59m 59s (359,900)"},
		{uint64(1234), mib.OidInfo{}, "TimeTicks", "en", "12s (1,234)"},
		{uint64(1234), mib.OidInfo{}, "TimeTicks", "es", "12s (1234)"},
		{int64(0), mib.OidInfo{}, "TimeTicks", "en", "0s (0)"},
		{int64(-5), mib.OidInfo{}, "TimeTicks", "en", "-5 (-5)"},
		{uint64(1234567), mib.OidInfo{}, "Counter32", "en", "1,234,567"},
		{uint64(1234567), mib.OidInfo{}, "Counter32", "fr", "1 234 567"},
		{uint64(1234567), mib.OidInfo{}, "Counter32", "de", "1.234.567"},
		{uint64(12345), mib.OidInfo{}, "Gauge32", "es", "12.345"},
		{int64(-123456), mib.OidInfo{}, "Integer", "zh", "-123,456"},
		{uint64(math.MaxUint64), mib.OidInfo{}, "Counter64", "en", "18,446,744,073,709,551,615"},
		{uint64(9999), mib.OidInfo{}, "Counter32", "en", "9999"},
		{"12345.6789", mib.OidInfo{}, "OpaqueDouble", "de", "12.345,679"},
		{"12345", mib.OidInfo{}, "OctetString", "en", "12345"},
		{"GigabitEthernet1/0/1", mib.OidInfo{}, "OctetString", "en", "GigabitEthernet1/0/1"},
		{"noSuchObject", mib.OidInfo{}, "NoSuchObject", "en", "noSuchObject"},
		{uint64(70000), mib.OidInfo{}, "", "en", "70000"},
	} {
		if got := valueText(c.v, c.info, c.typ, c.locale); got != c.want {
			t.Errorf("%v %s in %s: %q, want %q", c.v, c.typ, c.locale, got, c.want)
		}
	}
}

// The types grouped are the webview's: one list, in both languages.
func TestTheNumericTypesAreTheWebviews(t *testing.T) {
	src, err := os.ReadFile("../../frontend/src/utils/formatting.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)NUMERIC_TYPES = new Set\(\[(.*?)\]\)`).FindSubmatch(src)
	if m == nil {
		t.Fatal("NUMERIC_TYPES is not in utils/formatting.js")
	}
	js := map[string]bool{}
	for _, q := range regexp.MustCompile(`'([A-Za-z0-9]+)'`).FindAllSubmatch(m[1], -1) {
		js[string(q[1])] = true
	}
	if !maps.Equal(js, numericTypes) {
		t.Errorf("the webview groups %v, this window %v", js, numericTypes)
	}
}

// A node chosen in the tree fills the fields as the webview's selection
// does: GET and GETNEXT with the instance, the walks with the node; a field
// typed in is left alone once; a table's choice is the walk; a column's
// instance follows what is typed.
func TestANodeChosenFillsTheOperations(t *testing.T) {
	s := newShell(t, 1400)
	if tabs[s.u.tab.Selected].id != tabOperations {
		t.Fatalf("the window opened on tab %d, not the webview's first", s.u.tab.Selected)
	}
	s.u.mib.sel = sysDescr
	s.frame()
	if got, want := s.fields(), [4]string{"1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.1", "1.3.6.1.2.1.1.1"}; got != want {
		t.Fatalf("a scalar: %v", got)
	}
	s.u.ops.oid[opGet].SetText("1.3.6.1.2.1.1.5.0")
	s.u.mib.sel = ifDescr
	s.frame()
	if got, want := s.fields(), [4]string{"1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.2.2.1.2.0", "1.3.6.1.2.1.2.2.1.2", "1.3.6.1.2.1.2.2.1.2"}; got != want {
		t.Fatalf("a column after GET was typed in: %v", got)
	}
	s.u.ops.instance.SetText("10101")
	s.frame()
	if got := s.u.ops.oid[opGet].Text(); got != "1.3.6.1.2.1.2.2.1.2.10101" {
		t.Errorf("the instance typed: GET %s", got)
	}
	s.u.mib.sel = ifTable
	s.frame()
	if got := s.fields(); got[opGet] != "1.3.6.1.2.1.2.2" || got[opWalk] != "1.3.6.1.2.1.2.2" || s.u.ops.tab.Selected != opWalk {
		t.Errorf("a table: %v, operation %d", got, s.u.ops.tab.Selected)
	}
}

// The tree's menu opens the Operations tab on the operation asked, with the
// node's OID, and says so; a double click is a GET.
func TestTheTreesMenuAsksTheOperations(t *testing.T) {
	s := newShell(t, 1400)
	s.u.tab.Selected = indexOf(tabDashboard)
	s.u.act(s.gtx, actWalk, ifTable)
	s.frame()
	if tabs[s.u.tab.Selected].id != tabOperations || s.u.ops.tab.Selected != opWalk || s.u.ops.oid[opWalk].Text() != ifTable.Oid || s.u.mib.sel != ifTable {
		t.Errorf("WALK from the menu: tab %d, operation %d, %q", s.u.tab.Selected, s.u.ops.tab.Selected, s.u.ops.oid[opWalk].Text())
	}
	s.u.act(s.gtx, actGetNext, sysDescr)
	s.frame()
	if s.u.ops.tab.Selected != opGetNext || s.u.ops.oid[opGetNext].Text() != "1.3.6.1.2.1.1.1.0" {
		t.Errorf("GETNEXT from the menu: operation %d, %q", s.u.ops.tab.Selected, s.u.ops.oid[opGetNext].Text())
	}
	if s.u.toasts.Len() != 2 {
		t.Errorf("%d toasts, one per action", s.u.toasts.Len())
	}
}

// An operation runs when Return is pressed in its field, says what it did,
// and shows each target's answer: the value formatted, the name the MIBs
// give it, the error of the one that did not answer.
func TestAnOperationRunsAndShowsEachTargetsAnswer(t *testing.T) {
	s := newShell(t, 1400)
	ops := &s.app.fakeOps
	s.u.mib.sel = sysDescr
	s.frame()
	s.gtx.Execute(key.FocusCmd{Tag: &s.u.ops.oid[opGet]})
	s.frame()
	s.press(key.NameReturn, 0)
	said := s.settle("the GET", func() bool { return s.u.ops.shown != nil })
	if len(said) != 1 || said[0] != "GET operation completed for 2 target(s)." {
		t.Errorf("said %q", said)
	}
	if got := ops.asked(); len(got) != 1 || got[0] != (app.Operation{Kind: app.OpGet, OID: "1.3.6.1.2.1.1.1.0"}) {
		t.Fatalf("asked %+v", got)
	}
	cards := s.u.ops.shown.cards
	if len(cards) != 2 || cards[0].value != "1d 0h 0m 1s (8,640,123)" || cards[0].name != "sysUpTime.0" || cards[1].res.Error != "request timeout" {
		t.Fatalf("cards %q %q, %q", cards[0].value, cards[0].name, cards[1].res.Error)
	}

	s.u.ops.tab.Selected = opGetBulk
	s.u.ops.maxRep.SetText("25")
	s.u.ops.oid[opGetBulk].SetText("1.3.6.1.2.1.2.2.1")
	s.frame()
	s.u.runOperation(opGetBulk, "v2c")
	said = s.settle("the GETBULK", func() bool { return s.u.ops.shown != nil })
	if len(said) != 1 || said[0] != "GETBULK completed. Found 3 result(s)." {
		t.Errorf("said %q", said)
	}
	if got := ops.asked(); got[1].MaxRepetitions != 25 || got[1].NonRepeaters != 0 {
		t.Errorf("asked %+v", got[1])
	}
	walked := s.u.ops.shown.cards[0].walked
	want := []walkRow{
		{oid: ".1.3.6.1.2.1.2.2.1.3.1", name: "ifType.1", typ: "Integer", value: "ethernetCsmacd(6)", raw: "6"},
		{oid: ".1.3.6.1.2.1.2.2.1.10.1", name: "ifInOctets.1", typ: "Counter32", value: "1,234,567", raw: "1234567"},
		{oid: ".1.3.6.1.4.1.99999.1.0", name: "Example Corp", vendor: true, typ: "OctetString", value: "x", raw: "x"},
	}
	if !slices.Equal(walked, want) {
		t.Errorf("walked\n %+v\nwant\n %+v", walked, want)
	}
	// Drawn, the walk is a table of three rows, sorted by its value as the
	// device gave it: 6 before 1234567, where the text shown would put
	// "1,234,567" before "ethernetCsmacd(6)".
	s.frame()
	c := s.u.ops.shown.cards[0]
	if c.table.Shown() != 3 {
		t.Errorf("%d rows in the table", c.table.Shown())
	}
	c.table.Sort = kit.TableSort{On: true, Col: 3}
	s.frame()
	if got := c.table.Grid(c.model(s.u), nil); got[1][0] != "ifType.1" || got[2][0] != "ifInOctets.1" {
		t.Errorf("sorted by value: %v", got[1:])
	}

	// Nothing is loaded into GET until asked: a few frames leave the walk
	// as it is.
	for range 3 {
		s.frame()
	}
	if s.u.ops.tab.Selected != opGetBulk || s.u.ops.oid[opGet].Text() == walked[1].oid {
		t.Fatalf("unasked, operation %d, GET %q", s.u.ops.tab.Selected, s.u.ops.oid[opGet].Text())
	}

	// A row's OID loaded into GET, as a click on it does in the webview.
	s.u.useOID(walked[1].oid)
	said = s.settle("the OID loaded", func() bool { return true })
	if s.u.ops.tab.Selected != opGet || s.u.ops.oid[opGet].Text() != walked[1].oid || len(said) != 1 {
		t.Errorf("loaded into GET: operation %d, %q, said %q", s.u.ops.tab.Selected, s.u.ops.oid[opGet].Text(), said)
	}
}

// What cannot be sent says why: no target, and GETBULK in v1, which the
// button does not even offer.
func TestAnOperationThatCannotBeSentSaysWhy(t *testing.T) {
	s := newShell(t, 1400)
	s.app.fakeOps.opErr = app.ErrNoTargets
	s.u.mib.sel = sysDescr
	s.frame()
	s.u.runOperation(opGet, "v2c")
	said := s.settle("the GET", func() bool { return !s.u.ops.busy })
	if len(said) != 1 || said[0] != "Please enter at least one target IP." || s.u.ops.shown != nil {
		t.Errorf("said %q, shown %v", said, s.u.ops.shown)
	}
	s.u.ops.tab.Selected = opGetBulk
	if !s.u.canRun(frame{head: head{version: "v2c"}}) || s.u.canRun(frame{head: head{version: "v1"}}) {
		t.Error("GETBULK is offered in v1, or refused in v2c")
	}
	s.u.ops.maxRep.SetText("0")
	if s.u.canRun(frame{head: head{version: "v2c"}}) {
		t.Error("GETBULK with no repetitions is offered")
	}
}

// With Auto GET, choosing a scalar or a column reads it at once.
func TestAutoGetReadsWhatIsChosen(t *testing.T) {
	s := newShell(t, 1400)
	s.u.ops.autoGet.Value = true
	s.u.mib.sel = ifTable
	s.frame()
	s.u.mib.sel = ifDescr
	s.settle("the GET", func() bool { return s.u.ops.shown != nil })
	if got := s.app.fakeOps.asked(); len(got) != 1 || got[0].OID != "1.3.6.1.2.1.2.2.1.2.0" {
		t.Errorf("asked %+v", got)
	}
}
