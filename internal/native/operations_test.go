package native

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"
	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// fakeOps answers the Operations tab as a switch and an unreachable device
// would, and keeps what was asked.
type fakeOps struct {
	opsMu       sync.Mutex
	ran         []app.Operation
	autoGet     []bool
	autoFill    []bool
	skipConfirm bool
	opErr       error
	// The rows written, and what a device answers them.
	rowsWritten []writtenRow
	rowRefusal  string
	rowWrong    error
	// vendorNamed names the enterprise's OID down to an object, as a MIB
	// the finder fetched does once it is loaded.
	vendorNamed bool
	// history is what each operation left, as JSON reads it back, and keeps why nothing
	// is taken out of it.
	history []map[string]any
	keeps   error
	// reply answers in place of the fake's own answers, when it says it does.
	reply func(app.Operation) (app.Ran, bool)
	// hold runs an operation in place of the fake, which answers at once.
	hold func(app.Operation, *app.OpRun) (app.Ran, error)
	// opened is what a walk's file holds, by path.
	opened map[string]app.OpenedWalk
	// otherTables are the tables it knows besides the example.
	otherTables []mib.TableInfo
}

func (f *fakeOps) OpenWalk(path string) (app.OpenedWalk, error) {
	w, ok := f.opened[path]
	if !ok {
		return app.OpenedWalk{}, errors.New("notes.txt: neither a .snmprec nor the output of snmpwalk")
	}
	return w, nil
}

func (f *fakeOps) asked() []app.Operation {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	return slices.Clone(f.ran)
}

// RunOperation answers op and remembers it in the history, as the
// application does.
func (f *fakeOps) RunOperation(op app.Operation, run *app.OpRun) (app.Ran, error) {
	f.opsMu.Lock()
	hold := f.hold
	f.opsMu.Unlock()
	if hold != nil {
		return hold(op, run)
	}
	ran, err := f.answer(op)
	if op.Quiet {
		return ran, err
	}
	f.opsMu.Lock()
	id := fmt.Sprintf("run-%d", len(f.ran))
	f.opsMu.Unlock()
	entry := map[string]any{"id": id, "operation": op.Kind, "oid": op.OID, "targets": ran.Targets, "success": err == nil,
		"results": ran.Results, "duration": 12, "timestamp": "2026-12-15T09:30:05.000Z"}
	if op.Kind == app.OpWalk || op.Kind == app.OpGetBulk {
		entry["totalResults"] = ran.Total
	}
	var read map[string]any
	doc, _ := json.Marshal(entry)
	_ = json.Unmarshal(doc, &read)
	f.opsMu.Lock()
	f.history = append([]map[string]any{read}, f.history...)
	f.opsMu.Unlock()
	return ran, err
}

// RecentHistory lists every walk without its results, as the history lists a long one.
func (f *fakeOps) RecentHistory(n int) ([]map[string]any, error) {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	if n < 0 {
		n = len(f.history)
	}
	list := slices.Clone(f.history[:min(n, len(f.history))])
	for i, e := range list {
		if e["totalResults"] != nil {
			list[i] = maps.Clone(e)
			delete(list[i], "results")
			list[i][storage.HistoryCut] = true
		}
	}
	return list, nil
}

func (f *fakeOps) HistoryEntry(id string) (map[string]any, error) {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	for _, e := range f.history {
		if e["id"] == id {
			return e, nil
		}
	}
	return nil, nil
}

func (f *fakeOps) answer(op app.Operation) (app.Ran, error) {
	f.opsMu.Lock()
	f.ran = append(f.ran, op)
	err, reply := f.opErr, f.reply
	f.opsMu.Unlock()
	if reply != nil && err == nil {
		if ran, ok := reply(op); ok {
			return ran, nil
		}
	}
	targets := []string{"127.0.0.1", "10.9.0.1"}
	if err != nil {
		return app.Ran{Targets: targets}, err
	}
	down := &snmp.BulkResult{Target: "10.9.0.1", Error: "request timeout"}
	if op.Kind == app.OpGet && strings.HasPrefix(op.OID, "1.3.6.1.2.1.2.2.1.7.") {
		return app.Ran{Results: []*snmp.BulkResult{
			{Target: "127.0.0.1", Result: &snmp.Result{Oid: op.OID, Type: "Integer", Value: int64(1)}, ResponseTimeMs: 3}, down,
		}, Targets: targets}, nil
	}
	if strings.HasPrefix(op.OID, compared) {
		return app.Ran{Results: comparedResults(op.Kind), Targets: targets, Total: 7}, nil
	}
	if (op.Kind == app.OpWalk || op.Kind == app.OpGetBulk) && strings.HasPrefix(op.OID, exampleTable) {
		vbs := exampleWalk()
		return app.Ran{Results: []*snmp.BulkResult{
			{Target: "127.0.0.1", Result: &snmp.Result{Oid: op.OID, Type: "WalkResponse", Value: vbs}}, down,
		}, Targets: targets, Total: len(vbs)}, nil
	}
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
		case strings.Contains(o, "99999") && f.namedVendor():
			out[o] = mib.OidInfo{Name: "acmeName.0", Syntax: "DisplayString"}
		case strings.Contains(o, "99999"):
			out[o] = mib.OidInfo{Name: "enterprises.99999.1.0", Vendor: "Example Corp"}
		case strings.HasSuffix(o, ".25.1.2.0"):
			out[o] = mib.OidInfo{Name: "hrSystemDate.0", Syntax: "DateAndTime", Writing: mib.Writing{Hint: "2d-1d-1d,1d:1d:1d.1d,1a1d:1d"}}
		default:
			out[o] = mib.OidInfo{Name: "sysUpTime.0", Syntax: "TimeTicks"}
		}
	}
	return out
}

func (f *fakeOps) ResolveOid(oid string) mib.OidInfo { return f.ResolveOids([]string{oid})[oid] }

func (f *fakeOps) SetAutoGet(on bool) error {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	f.autoGet = append(f.autoGet, on)
	return nil
}

func (f *fakeOps) SetAutoFillSet(on bool) error {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	f.autoFill = append(f.autoFill, on)
	return nil
}

func (f *fakeOps) SkipSetConfirm() error {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	f.skipConfirm = true
	return nil
}

var (
	sysDescr = &mib.Node{Oid: "1.3.6.1.2.1.1.1", Name: "sysDescr", MibType: "Scalar", Access: "read-only"}
	ifDescr  = &mib.Node{Oid: "1.3.6.1.2.1.2.2.1.2", Name: "ifDescr", MibType: "Column", Access: "read-only"}
	ifTable  = &mib.Node{Oid: "1.3.6.1.2.1.2.2", Name: "ifTable", MibType: "Table"}
)

func (s *shell) fields() [5]string {
	var out [5]string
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
		{12345.6789, mib.OidInfo{}, "OpaqueDouble", "de", "12.345,679"},
		{0.35, mib.OidInfo{}, "OpaqueFloat", "en", "0.35"},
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

// What a value is written as where its MIB says how: octets read, figures in their unit.
func TestValuesAreWrittenAsTheirMibSays(t *testing.T) {
	octets := func(s string) *snmp.Result {
		return snmp.ResultOf(gosnmp.SnmpPDU{Name: ".1", Type: gosnmp.OctetString, Value: []byte(s)})
	}
	number := func(typ string, v any) *snmp.Result { return &snmp.Result{Type: typ, Value: v} }
	in := func(units, hint string) mib.OidInfo {
		return mib.OidInfo{Writing: mib.Writing{Units: units, Hint: hint}}
	}
	date := in("", "2d-1d-1d,1d:1d:1d.1d,1a1d:1d")
	caps := mib.OidInfo{EnumValues: map[string]int64{"other": 0, "bridge": 2, "router": 4}, Writing: mib.Writing{Bits: true}}
	for _, c := range []struct {
		r            *snmp.Result
		info         mib.OidInfo
		locale, want string
	}{
		{octets("\x07\xe6\x0c\x1f\x0c\x00\x00\x00"), date, "fr", "2022-12-31 12:00:00"},
		{octets("\x00\x00\x00\x00\x00\x00\x00\x00"), date, "en", "00:00:00:00:00:00:00:00"},
		{octets("\x28"), caps, "en", "bridge(2), router(4)"},
		{octets("\x00"), caps, "fr", "aucun"},
		{octets(""), caps, "de", "keine"}, // and no value 0 of an enumeration
		{octets("TRON12"), in("", "1x:"), "en", "54:52:4F:4E:31:32"},
		{octets("TRON12"), mib.OidInfo{}, "en", "TRON12"},
		{number("Integer", int64(-235)), in("0.1 dBm", ""), "fr", "-23,5 dBm (-235)"},
		{number("Integer", int64(5)), in("hundredths of a volt", ""), "en", "0.05 V (5)"},
		{number("Gauge32", uint64(1234567)), in("0.01 V", ""), "en", "12,345.67 V (1,234,567)"},
		{number("Integer", int64(2150)), in("volts", "d-1"), "en", "215.0 V (2150)"},
		{number("Integer", int64(12)), in("", "d-2"), "en", "0.12 (12)"},
		{number("Integer", int64(12)), in("100 bps", ""), "en", "1200 bit/s (12)"},
		{number("Integer", int64(12)), in("500ms", ""), "en", "12 (500ms)"},
		{number("Integer", int64(31)), in("", "x"), "en", "0x1F (31)"},
		{number("Gauge32", uint64(42)), in("percent", ""), "en", "42 %"},
		{number("Gauge32", uint64(45)), in("seconds", ""), "en", "45 s"},
		{number("Gauge32", uint64(3600)), in("seconds", ""), "en", "3600 s (1h)"},
		{number("Gauge32", uint64(93784)), in("seconds", ""), "en", "93,784 s (1d 2h 3m 4s)"},
		{number("Gauge32", uint64(372)), in("minutes", ""), "en", "372 min (6h 12m)"},
		{number("Gauge32", uint64(20)), in("hours", ""), "en", "20 h"},
		{number("Counter64", uint64(18446744073709551615)), in("packets", ""), "en", "18,446,744,073,709,551,615 packets"},
		{number("TimeTicks", uint64(8640123)), in("hundredths of a second", ""), "en", "1d 0h 0m 1s (8,640,123)"},
		{number("OpaqueFloat", 0.35), in("", ""), "en", "0.35"},
		{number("OpaqueFloat", 21.5), in("degrees Celsius", ""), "en", "21.5 °C"},
		{octets("21.5"), in("degrees Celsius", "255a"), "en", "21.5 °C"},
		{octets("21.5"), in("degrees Celsius", ""), "en", "21.5 °C"},
		{octets("21.5 C"), in("degrees Celsius", ""), "en", "21.5 C"},
		{number("Integer", int64(1)), mib.OidInfo{EnumValues: map[string]int64{"up": 1}, Writing: mib.Writing{Units: "seconds"}}, "en", "up(1)"},
		{number("NoSuchInstance", nil), in("seconds", ""), "en", "null"},
	} {
		if got := resultText(c.r, c.info, c.locale); got != c.want {
			t.Errorf("%v of %+v in %s: %q, want %q", c.r.Value, c.info.Writing, c.locale, got, c.want)
		}
	}
}

// Where one value is looked at, what the device sent is beside what it means, unless it is
// said already.
func TestWhatWasSentIsBesideWhatItMeans(t *testing.T) {
	info := map[string]mib.OidInfo{
		"date": {Writing: mib.Writing{Hint: "2d-1d-1d,1d:1d:1d.1d,1a1d:1d"}},
		"mac":  {Writing: mib.Writing{Hint: "1x:"}},
		"temp": {Writing: mib.Writing{Units: "degrees Celsius"}},
		"caps": {EnumValues: map[string]int64{"bridge": 2, "router": 4}, Writing: mib.Writing{Bits: true}},
	}
	for _, c := range []struct{ of, octets, want string }{
		{"date", "\x07\xe6\x0c\x1f\x0c\x00\x00\x00", "2022-12-31 12:00:00 (07:E6:0C:1F:0C:00:00:00)"},
		{"mac", "\x00\x1a\x2b\x3c\x4d\x5e", "00:1A:2B:3C:4D:5E"},
		{"temp", "21.5", "21.5 °C"},
		{"caps", "\x28", "bridge(2), router(4) (28)"}, // the octet is the sign ( too
		{"caps", "", "none"},
		{"text", "core", "core"},
	} {
		r := snmp.ResultOf(gosnmp.SnmpPDU{Name: c.of, Type: gosnmp.OctetString, Value: []byte(c.octets)})
		if got := walkRowOf(r, info, "en").full(); got != c.want {
			t.Errorf("%s: % x is said %q, not %q", c.of, c.octets, got, c.want)
		}
	}
}

// Read back from the history, a value is written as it was when it came.
func TestWhatTheHistoryKeepsIsWrittenTheSame(t *testing.T) {
	caps := mib.OidInfo{EnumValues: map[string]int64{"repeater": 1, "bridge": 2}, Writing: mib.Writing{Bits: true}}
	for _, sent := range []string{"\xa0", "A0", "\x28", "\x00\x1a", "00:1A", ""} {
		r := snmp.ResultOf(gosnmp.SnmpPDU{Name: ".1", Type: gosnmp.OctetString, Value: []byte(sent)})
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if sent == "A0" {
			continue // the letters, or the octet an earlier version kept so: left as they are
		}
		if got, want := resultText(resultOf(m), caps, "en"), resultText(r, caps, "en"); got != want {
			t.Errorf("% x came as %q and is kept as %q, %s", sent, want, got, raw)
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
	if got, want := s.fields(), [5]string{"1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.1", "1.3.6.1.2.1.1.1"}; got != want {
		t.Fatalf("a scalar: %v", got)
	}
	s.u.ops.oid[opGet].SetText("1.3.6.1.2.1.1.5.0")
	s.u.mib.sel = ifDescr
	s.frame()
	if got, want := s.fields(), [5]string{"1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.2.2.1.2.0", "1.3.6.1.2.1.2.2.1.2.0", "1.3.6.1.2.1.2.2.1.2", "1.3.6.1.2.1.2.2.1.2"}; got != want {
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
	if got := ops.asked(); len(got) != 1 || !reflect.DeepEqual(got[0], app.Operation{Kind: app.OpGet, OID: "1.3.6.1.2.1.1.1.0"}) {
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
		{oid: ".1.3.6.1.4.1.99999.1.0", name: "Example Corp", vendor: true, short: true, typ: "OctetString", value: "x", raw: "x"},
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

// One GETBULK after another until the subtree ends is a walk, asked for as many values at once
// as the form says (issue #388); so is a WALK, which left alone asks as the target's settings
// say.
func TestAWalkAsksForAsManyValuesAsTheFormSays(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	const fdb = "1.3.6.1.2.1.17.7.1.2.2.1"
	v2c := frame{head: head{version: "v2c"}}
	send := func(k int) app.Operation {
		t.Helper()
		o.shown = nil
		s.u.runOperation(k, "v2c")
		s.settle("the operation", func() bool { return o.shown != nil })
		asked := s.app.fakeOps.asked()
		return asked[len(asked)-1]
	}
	o.tab.Selected = opGetBulk
	o.oid[opGetBulk].SetText(fdb)
	o.maxRep.SetText("20")
	s.frame()
	if got := send(opGetBulk); !reflect.DeepEqual(got, app.Operation{Kind: app.OpGetBulk, OID: fdb, MaxRepetitions: 20}) {
		t.Errorf("one: %+v", got)
	}
	o.bar.show(panelAsk)
	s.tick(&o.toEnd)
	o.bar.pop.Close()
	o.nonRep.SetText("99") // no part of a walk
	s.frame()
	if !s.u.canRun(v2c) || s.u.canRun(frame{head: head{version: "v1"}}) {
		t.Error("it is refused in v2c, or offered in v1")
	}
	if got := send(opGetBulk); !reflect.DeepEqual(got, app.Operation{Kind: app.OpWalk, OID: fdb, MaxRepetitions: 20}) || o.shown.kind != opWalk || o.tab.Selected != opGetBulk {
		t.Errorf("to the end: %+v, shown as %d on tab %d", got, o.shown.kind, o.tab.Selected)
	}

	o.tab.Selected = opWalk
	o.oid[opWalk].SetText(fdb)
	s.frame()
	if got := send(opWalk); !reflect.DeepEqual(got, app.Operation{Kind: app.OpWalk, OID: fdb}) {
		t.Errorf("a walk told nothing: %+v", got)
	}
	o.walkRep.SetText("10")
	if got := send(opWalk); got.MaxRepetitions != 10 || o.shown.op.MaxRepetitions != 10 {
		t.Errorf("a walk told ten: %+v", got)
	}
	for text, good := range map[string]bool{"": true, "1": true, "100": true, "0": false, "101": false} {
		if o.walkRep.SetText(text); s.u.canRun(v2c) != good {
			t.Errorf("%q at once is offered: %v", text, !good)
		}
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

var (
	sysContact    = &mib.Node{Oid: "1.3.6.1.2.1.1.4", Name: "sysContact", MibType: "Scalar", Access: "read-write", Syntax: "DisplayString"}
	ifAdminStatus = &mib.Node{Oid: "1.3.6.1.2.1.2.2.1.7", Name: "ifAdminStatus", MibType: "Column", Access: "read-write", Syntax: "INTEGER",
		EnumValues: map[string]int64{"up": 1, "down": 2, "testing": 3}}
	exampleOn = &mib.Node{Oid: "1.3.6.1.4.1.99999.2", Name: "exampleEnabled", MibType: "Scalar", Access: "read-write", Syntax: "TruthValue",
		EnumValues: map[string]int64{"true": 1, "false": 2}}
)

// A SET is asked before it is sent, as SetConfirmModal asks; Escape sends
// nothing; confirmed, it goes with the value typed and the MIB's syntax as
// its type, and "don't ask again" is written.
func TestASetIsConfirmedThenSent(t *testing.T) {
	s := newShell(t, 1400)
	s.u.tab.Selected = indexOf(tabDashboard)
	s.u.act(s.gtx, actSet, sysContact)
	s.frame()
	o := &s.u.ops
	if tabs[s.u.tab.Selected].id != tabOperations || o.tab.Selected != opSet || o.oid[opSet].Text() != "1.3.6.1.2.1.1.4.0" || o.set.typ != "DisplayString" {
		t.Fatalf("SET from the menu: tab %d, operation %d, %q as %q", s.u.tab.Selected, o.tab.Selected, o.oid[opSet].Text(), o.set.typ)
	}
	o.set.value.SetText("noc@example.net")
	s.push(&o.run)
	if o.set.asking == nil || len(s.app.fakeOps.asked()) != 0 {
		t.Fatalf("asked %v, sent %v", o.set.asking, s.app.fakeOps.asked())
	}
	s.press(key.NameEscape, 0)
	if o.set.asking != nil || len(s.app.fakeOps.asked()) != 0 {
		t.Fatal("Escape did not cancel the SET")
	}

	s.push(&o.run)
	if o.set.asking == nil || o.set.askingTargets[0] != "127.0.0.1" {
		t.Fatalf("asked again: %v", o.set.askingTargets)
	}
	o.set.dontAsk.Value = true
	s.push(&o.set.confirm)
	said := s.settle("the SET", func() bool {
		s.app.opsMu.Lock()
		defer s.app.opsMu.Unlock()
		return !o.busy && s.app.skipConfirm
	})
	want := app.Operation{Kind: app.OpSet, OID: "1.3.6.1.2.1.1.4.0", Value: "noc@example.net", ValueType: "DisplayString"}
	if got := s.app.fakeOps.asked(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("sent %+v", got)
	}
	if o.set.asking != nil || len(said) != 1 || said[0] != "SET operation completed for 2 target(s)." {
		t.Errorf("still asking %v, said %q", o.set.asking, said)
	}

	// Once the settings say not to ask, a SET goes at once.
	s.app.general.SkipSetConfirm = true
	s.push(&o.run)
	s.settle("the second SET", func() bool { return !o.busy && len(s.app.fakeOps.asked()) == 2 })
	if o.set.asking != nil {
		t.Error("asked when told not to")
	}
}

// What cannot be written is not offered, and says why; with no target, the
// SET is refused before it is asked.
func TestASetThatCannotBeSentSaysWhy(t *testing.T) {
	s := newShell(t, 1400)
	s.u.mib.sel = sysDescr
	s.frame()
	o := &s.u.ops
	o.tab.Selected = opSet
	s.frame()
	if s.u.canRun(frame{head: head{version: "v2c"}}) {
		t.Error("SET offered on a read-only object")
	}
	from := len(s.said)
	s.u.askSet()
	s.frame()
	if said := s.said[from:]; len(said) != 1 || said[0] != "This object is read-only and cannot be modified" || o.set.asking != nil {
		t.Errorf("a read-only object: said %q, asking %v", said, o.set.asking)
	}

	s.u.mib.sel = sysContact
	s.frame()
	s.app.book.List[0].Enabled = false
	from = len(s.said)
	s.u.askSet()
	s.frame()
	if said := s.said[from:]; len(said) != 1 || said[0] != "Please enter at least one target IP." || o.set.asking != nil {
		t.Errorf("no target: said %q, asking %v", said, o.set.asking)
	}
	if len(s.app.fakeOps.asked()) != 0 {
		t.Error("sent")
	}
}

// With Auto-fill SET, a GET of a writable object fills the SET with what it
// read: an enumeration by its number, said with its name.
func TestAGetFillsTheSet(t *testing.T) {
	s := newShell(t, 1400)
	o := &s.u.ops
	o.autoFill.Value = true
	s.u.mib.sel = ifAdminStatus
	s.frame()
	if o.set.value.Text() != "2" || o.set.enum.Selected != 0 {
		t.Fatalf("the first value of the enumeration: %q, chosen %d", o.set.value.Text(), o.set.enum.Selected)
	}
	o.instance.SetText("3")
	s.frame()
	s.u.runOperation(opGet, "v2c")
	said := s.settle("the GET", func() bool { return !o.busy })
	if o.set.value.Text() != "1" || o.set.enum.Selected != 2 || len(said) != 1 || said[0] != "GET completed. SET value auto-filled with: up(1)" {
		t.Errorf("filled %q, chosen %d, said %q", o.set.value.Text(), o.set.enum.Selected, said)
	}

	// Of an object that cannot be written, nothing.
	s.u.mib.sel = sysDescr
	s.frame()
	o.set.value.SetText("kept")
	s.u.runOperation(opGet, "v2c")
	s.settle("the second GET", func() bool { return !o.busy })
	if o.set.value.Text() != "kept" {
		t.Errorf("a read-only object filled the SET with %q", o.set.value.Text())
	}
}

// The value is drawn as the webview draws it: a two-valued enumeration as a
// switch, any other as a list, a number or a text.
func TestTheSetValueFollowsTheSyntax(t *testing.T) {
	off, on, ok := flagOf(exampleOn)
	if !ok || off.name != "false" || on.name != "true" {
		t.Errorf("TruthValue: %v %v %v", off, on, ok)
	}
	if _, _, ok := flagOf(ifAdminStatus); ok {
		t.Error("three values drawn as a switch")
	}
	if _, _, ok := flagOf(&mib.Node{EnumValues: map[string]int64{"red": 1, "blue": 2}}); ok {
		t.Error("two colours drawn as a switch")
	}
	if !numeric("Integer32") || !numeric("Gauge32") || numeric("DisplayString") {
		t.Error("numeric")
	}
	var f setForm
	f.to(exampleOn, "1")
	if f.flag.Selected != 1 || f.value.Text() != "1" {
		t.Errorf("true: %d", f.flag.Selected)
	}
	f.to(exampleOn, "7")
	if f.flag.Selected != 0 {
		t.Errorf("a value neither names: %d", f.flag.Selected)
	}

	s := newShell(t, 1400)
	s.u.ops.tab.Selected = opSet
	for _, n := range []*mib.Node{exampleOn, ifAdminStatus, sysContact, sysDescr} {
		s.u.mib.sel = n
		s.frame()
		s.frame()
	}
	if s.u.ops.set.value.Filter != "" {
		t.Errorf("a text filtered as %q", s.u.ops.set.value.Filter)
	}
}

func (f *fakeOps) namedVendor() bool {
	f.opsMu.Lock()
	defer f.opsMu.Unlock()
	return f.vendorNamed
}
