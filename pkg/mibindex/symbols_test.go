package mibindex

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sampleSymbols() *Symbols {
	return &Symbols{
		Built:  time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC),
		Engine: "github.com/gosnmp/gomib v0.13.3-0.20261119144159-7184e8af4c20",
		Source: BuiltSource{ID: "cisco", Repo: "cisco/cisco-mibs", Commit: commitA},
		Modules: []SymbolModule{
			{Name: "CISCO-PROCESS-MIB", SHA256: strings.Repeat("a", 64), Symbols: []Symbol{
				{Name: "ProcessName", Kind: SymbolTextualConvention},
				{Name: "Unresolved", Kind: SymbolObject},
				{Name: "ciscoProcessMIB", Kind: SymbolNode, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109}},
				{Name: "ciscoProcessMIBObjects", Kind: SymbolNode, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 1}},
				{Name: "cpmCPUTotalTable", Kind: SymbolTable, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 1, 1, 1}},
				{Name: "cpmCPUTotalEntry", Kind: SymbolRow, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 1, 1, 1, 1}},
				{Name: "cpmCPUTotalIndex", Kind: SymbolColumn, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 1, 1, 1, 1, 1}},
				{Name: "cpmCPUTotal5minRev", Kind: SymbolColumn, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 1, 1, 1, 1, 10}},
				// Two definitions at one OID, an alias as old MIBs write them.
				{Name: "cpmCPUAlias", Kind: SymbolScalar, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 2}},
				{Name: "cpmCPUAlias2", Kind: SymbolScalar, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 2}},
				{Name: "cpmCPURisingThreshold", Kind: SymbolNotification, OID: []uint32{1, 3, 6, 1, 4, 1, 9, 9, 109, 2, 0, 1}},
			}},
			{Name: "CISCO-SMI", SHA256: strings.Repeat("c", 64), Symbols: []Symbol{
				{Name: "CiscoNetworkAddress", Kind: SymbolType},
				{Name: "cisco", Kind: SymbolNode, OID: []uint32{1, 3, 6, 1, 4, 1, 9}},
			}},
			{Name: "EMPTY-MIB", SHA256: strings.Repeat("d", 64)},
		},
	}
}

func encodeSymbols(t testing.TB, s *Symbols) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := s.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSymbolsReadBackAsWritten(t *testing.T) {
	in := sampleSymbols()
	data := encodeSymbols(t, in)
	out, err := DecodeSymbols(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("read back as\n%+v\nwrote\n%+v", out, in)
	}
	if out.Count() != 13 {
		t.Errorf("counted %d symbols", out.Count())
	}
	head, err := SymbolsHeader(data)
	if err != nil || head.Source != in.Source || !head.Built.Equal(in.Built) || head.Modules != nil {
		t.Errorf("header %+v, %v", head, err)
	}
}

// What a person reading a diff between two builds sees: one line per module,
// one per symbol, each OID against the one above it.
func TestSymbolsAreWrittenAsDocumented(t *testing.T) {
	data := encodeSymbols(t, sampleSymbols())
	text := string(inflate(t, data))
	for _, want := range []string{
		"snmplens-mib-symbols 1\nbuilt 2026-12-08T06:00:00Z\n",
		"\nsource cisco cisco/cisco-mibs " + commitA + "\n\nCISCO-PROCESS-MIB\t" + strings.Repeat("a", 64) + "\n\tProcessName\tC\n\tUnresolved\to\n",
		"\tciscoProcessMIB\tn\t0\t1.3.6.1.4.1.9.9.109\n\tciscoProcessMIBObjects\tn\t9\t1\n\tcpmCPUTotalTable\tt\t10\t1.1\n",
		"\tcpmCPUTotal5minRev\tc\t13\t10\n",
		"\tcpmCPUAlias\ts\t9\t2\n\tcpmCPUAlias2\ts\t10\t\n\tcpmCPURisingThreshold\te\t10\t0.1\n",
		"CISCO-SMI\t" + strings.Repeat("c", 64) + "\n\tCiscoNetworkAddress\tT\n\tcisco\tn\t0\t1.3.6.1.4.1.9\nEMPTY-MIB\t",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}

func TestEncodeRefusesSymbolsDecodeWould(t *testing.T) {
	for name, spoil := range map[string]func(*Symbols){
		"no time":                    func(s *Symbols) { s.Built = time.Time{} },
		"a short commit":             func(s *Symbols) { s.Source.Commit = "abc" },
		"modules out of order":       func(s *Symbols) { s.Modules[0], s.Modules[1] = s.Modules[1], s.Modules[0] },
		"a module given twice":       func(s *Symbols) { s.Modules[1].Name = s.Modules[0].Name },
		"a checksum in capitals":     func(s *Symbols) { s.Modules[0].SHA256 = strings.Repeat("A", 64) },
		"a symbol with a tab":        func(s *Symbols) { s.Modules[0].Symbols[2].Name = "a\tb" },
		"an unknown kind":            func(s *Symbols) { s.Modules[0].Symbols[2].Kind = 'g' },
		"a type with an OID":         func(s *Symbols) { s.Modules[1].Symbols[0].OID = []uint32{1, 3} },
		"an empty OID":               func(s *Symbols) { s.Modules[1].Symbols[1].OID = []uint32{} },
		"symbols out of order":       func(s *Symbols) { m := s.Modules[0].Symbols; m[4], m[5] = m[5], m[4] },
		"a type after an OID":        func(s *Symbols) { m := s.Modules[1].Symbols; m[0], m[1] = m[1], m[0] },
		"a symbol given twice":       func(s *Symbols) { m := s.Modules[0].Symbols; m[9] = m[8] },
		"an OID of 129 arcs":         func(s *Symbols) { s.Modules[1].Symbols[1].OID = make([]uint32, 129) },
		"too many in a module":       func(s *Symbols) { s.Modules[2].Symbols = make([]Symbol, MaxModuleSymbols+1) },
		"an engine with a line feed": func(s *Symbols) { s.Engine = "a\nb" },
	} {
		s := sampleSymbols()
		spoil(s)
		if err := s.Encode(&bytes.Buffer{}); err == nil {
			t.Errorf("%s: encoded", name)
		}
	}
}

func TestDecodeRefusesWhatAreNotSymbols(t *testing.T) {
	good := "snmplens-mib-symbols 1\nbuilt 2026-12-08T06:00:00Z\nengine e\nsource cisco cisco/cisco-mibs " + commitA + "\n\n"
	module := "X-MIB\t" + strings.Repeat("a", 64) + "\n"
	lines := "\tTc\tC\n\tx\tn\t0\t1.3.6.1.4.1.9\n\ty\ts\t7\t1\n"
	if _, err := DecodeSymbols(bytes.NewReader(gz(good + module + lines))); err != nil {
		t.Fatalf("the reference text is refused: %v", err)
	}
	for name, text := range map[string]string{
		"an index":                   strings.Replace(good, "symbols", "index", 1) + module + lines,
		"another version":            strings.Replace(good, "symbols 1", "symbols 2", 1) + module + lines,
		"two sources":                strings.Replace(good, "\n\n", "\nsource pysnmp a/b "+commitA+"\n\n", 1) + module + lines,
		"no end of header":           strings.TrimSuffix(good, "\n"),
		"a symbol before a module":   good + lines,
		"a module with no sum":       good + "X-MIB\n" + lines,
		"a kind of two letters":      good + module + strings.Replace(lines, "\tn\t", "\tno\t", 1),
		"an OID and no arcs":         good + module + strings.Replace(lines, "\t7\t1\n", "\t7\n", 1),
		"more arcs than shared":      good + module + strings.Replace(lines, "\t7\t1\n", "\t8\t1\n", 1),
		"fewer arcs shared than are": good + module + strings.Replace(lines, "\t7\t1\n", "\t6\t9.1\n", 1),
		"an OID below the above":     good + module + strings.Replace(lines, "\t7\t1\n", "\t6\t1.1\n", 1),
		"the header out of order":    strings.Replace(good, "built 2026-12-08T06:00:00Z\nengine e\n", "engine e\nbuilt 2026-12-08T06:00:00Z\n", 1) + module + lines,
		"a time in another zone":     strings.Replace(good, "06:00:00Z", "07:00:00+01:00", 1) + module + lines,
		"a carriage return":          good + module + strings.Replace(lines, "\t1\n", "\t1\r\n", 1),
		"a last line not ended":      good + module + strings.TrimSuffix(lines, "\n"),
		"a count spelt twice":        good + module + strings.Replace(lines, "\t7\t", "\t07\t", 1),
		"an arc spelt twice":         good + module + strings.Replace(lines, "\t7\t1\n", "\t7\t01\n", 1),
		"a prefix of the above":      good + module + strings.Replace(lines, "\t7\t1\n", "\t6\t\n", 1),
		"an OID of no arcs":          good + module + "\tz\tn\t0\t\n",
		"a type with an OID":         good + module + strings.Replace(lines, "\tC\n", "\tC\t0\t1.3\n", 1),
	} {
		if _, err := DecodeSymbols(bytes.NewReader(gz(text))); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
}

// inflate is what a file of symbols holds once decompressed.
func inflate(t testing.TB, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// decodeBounded is DecodeSymbols with a bound a test can afford to reach.
func decodeBounded(data []byte, bound int64) (*Symbols, error) {
	var modules []SymbolModule
	s, err := decodeSymbols(bytes.NewReader(data), bound, false, func(m SymbolModule) error {
		modules = append(modules, m)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Modules = modules
	return s, nil
}

// Each module is handed over once it is read and checked; an error from the
// one reading stops the reading, and a module that fails its checks is never
// handed over.
func TestSymbolsAreReadModuleByModule(t *testing.T) {
	data := encodeSymbols(t, sampleSymbols())
	var seen []string
	head, err := ReadSymbols(bytes.NewReader(data), func(m SymbolModule) error {
		seen = append(seen, fmt.Sprintf("%s:%d", m.Name, len(m.Symbols)))
		return nil
	})
	if err != nil || head.Modules != nil || strings.Join(seen, " ") != "CISCO-PROCESS-MIB:11 CISCO-SMI:2 EMPTY-MIB:0" {
		t.Fatalf("read %v, header %+v, %v", seen, head, err)
	}
	stop := errors.New("enough")
	calls := 0
	if _, err := ReadSymbols(bytes.NewReader(data), func(SymbolModule) error { calls++; return stop }); !errors.Is(err, stop) || calls != 1 {
		t.Errorf("stopped after %d modules: %v", calls, err)
	}
	text := string(inflate(t, data))
	spoilt := strings.Replace(text, "\tcpmCPUTotalEntry\tr\t12\t1\n", "\tcpmCPUTotalEntry\tr\t12\t1\n\tcpmCPUTotalEntry\tr\t13\t\n", 1)
	calls = 0
	if _, err := ReadSymbols(bytes.NewReader(gz(spoilt)), func(SymbolModule) error { calls++; return nil }); err == nil || calls != 0 {
		t.Errorf("a module with a symbol given twice: %d handed over, %v", calls, err)
	}
}

func TestDecodeSymbolsStopsAtItsBound(t *testing.T) {
	const bound = 1 << 20
	header := "snmplens-mib-symbols 1\nbuilt 2026-12-08T06:00:00Z\nengine e\nsource cisco cisco/cisco-mibs " + commitA + "\n\n"
	// Modules in order, each one read and checked as it comes, so it is the
	// bound that stops the reading.
	var rows strings.Builder
	for i := 0; rows.Len() <= bound; i++ {
		fmt.Fprintf(&rows, "M%07d-MIB\t%s\n", i, strings.Repeat("a", 64))
	}
	if _, err := decodeBounded(gz(header+rows.String()), bound); err == nil || !strings.Contains(err.Error(), "once decompressed") {
		t.Fatalf("decoded past its bound: %v", err)
	}
	row := "X-MIB\t" + strings.Repeat("a", 64) + "\n"
	// Under the bound, the very same rows are only a module given twice.
	if _, err := decodeBounded(gz(header+row+row), bound); err == nil ||
		strings.Contains(err.Error(), "once decompressed") {
		t.Fatalf("a small file hit the bound: %v", err)
	}
}

// Whatever DecodeSymbols accepts, Encode writes back to the same text: a file
// has one spelling, so a signature over it says one thing.
func FuzzDecodeSymbols(f *testing.F) {
	f.Add(inflate(f, encodeSymbols(f, sampleSymbols())))
	f.Add([]byte("snmplens-mib-symbols 1\nbuilt 2026-12-08T06:00:00Z\nengine e\nsource cisco cisco/cisco-mibs " + commitA +
		"\n\nX-MIB\t" + strings.Repeat("a", 64) + "\n\tx\tn\t0\t1.3\n\ty\ts\t2\t1\n"))
	f.Fuzz(func(t *testing.T, text []byte) {
		s, err := decodeBounded(gz(string(text)), 1<<20)
		if err != nil {
			return
		}
		var buf bytes.Buffer
		if err := s.Encode(&buf); err != nil {
			t.Fatalf("decoded and then refused: %v", err)
		}
		if again := inflate(t, buf.Bytes()); !bytes.Equal(again, text) {
			t.Fatalf("read\n%q\nwrites back as\n%q", text, again)
		}
	})
}
