package mibindex

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// The full index is the light index's companion: for one source, every
// symbol each module defines that a person might search for, with its OID.
// It is published per source beside the light index, built from the very same
// load, and downloaded when asked (design/mib-library.md, The full index).
//
// On the wire it is gzip over lines of text, as the light index is: a header,
// then each module on a line of its own followed by its symbols, one per line,
// each starting with a tab.
//
//	snmplens-mib-symbols 1
//	built 2026-12-08T06:00:00Z
//	engine github.com/gosnmp/gomib v0.13.3-…
//	source cisco cisco/cisco-mibs 0f3c…
//	<blank line>
//	CISCO-PROCESS-MIB	<sha256>
//		ciscoProcessMIB	n	0	1.3.6.1.4.1.9.9.109
//		ciscoProcessMIBObjects	n	9	1
//		cpmCPU	n	10	1
//		cpmCPUTotalTable	t	11	1
//		cpmCPUTotalEntry	r	12	1
//		cpmCPUTotalIndex	c	13	1
//
// A symbol's OID is written as the number of arcs it shares with the OID of
// the symbol above it in the module, and the arcs that follow: a module's
// symbols are sorted by OID, so most of each OID is the one above it, and the
// file is almost a quarter smaller compressed than with every OID in full. A
// type has no OID and nothing after its kind; the types come first, by name.

// SymbolsMagic and SymbolsVersion open every file of symbols.
const (
	SymbolsMagic   = "snmplens-mib-symbols"
	SymbolsVersion = 1
)

// Bounds on what DecodeSymbols accepts. pysnmp's corpus, the largest source,
// was 42 MB decompressed and 1.3 million symbols on 2026-12-09, and the largest
// module 26 013 (CONEL-MBUS-MIB, in LibreNMS's): the bounds leave room for
// growth and none for a bomb.
const (
	MaxSymbolsDecoded = 128 << 20
	MaxSymbols        = 4_000_000
	MaxModuleSymbols  = 100_000
	maxSymbolLine     = 4 << 10
)

// Symbols is what the modules of one source define, as one build read them.
type Symbols struct {
	// Built is the build of the light index these were made with, Engine the
	// engine that read them and Source the source at the commit read.
	Built  time.Time
	Engine string
	Source BuiltSource
	// Modules are the source's modules the light index holds, by name.
	Modules []SymbolModule
}

// SymbolModule is one module and what it defines.
type SymbolModule struct {
	Name string
	// SHA256 is the checksum of the file read, the one the light index names.
	SHA256 string
	// Symbols are sorted by OID, the types (which have none) first by name,
	// two symbols at one OID by name.
	Symbols []Symbol
}

// Symbol is one definition of a module.
type Symbol struct {
	Name string
	Kind SymbolKind
	// OID is nil for a type, and for a definition the engine could not place.
	OID []uint32
}

// SymbolKind is what a symbol defines, written as one letter. A capital is a
// type, which has no OID.
type SymbolKind byte

// The kinds a file of symbols holds. Groups, compliances and capabilities are
// left out: nobody types an OBJECT-GROUP's name to find a MIB, and every hit
// on one would hide a hit on an object.
const (
	SymbolNode              SymbolKind = 'n' // an OBJECT IDENTIFIER, a MODULE-IDENTITY, an OBJECT-IDENTITY
	SymbolScalar            SymbolKind = 's'
	SymbolTable             SymbolKind = 't'
	SymbolRow               SymbolKind = 'r'
	SymbolColumn            SymbolKind = 'c'
	SymbolObject            SymbolKind = 'o' // an OBJECT-TYPE the engine could not say more of
	SymbolNotification      SymbolKind = 'e' // a NOTIFICATION-TYPE or a TRAP-TYPE
	SymbolTextualConvention SymbolKind = 'C'
	SymbolType              SymbolKind = 'T'
)

var symbolKindNames = map[SymbolKind]string{
	SymbolNode: "node", SymbolScalar: "scalar", SymbolTable: "table", SymbolRow: "row", SymbolColumn: "column",
	SymbolObject: "object", SymbolNotification: "notification", SymbolTextualConvention: "textual-convention",
	SymbolType: "type",
}

// String names the kind in words.
func (k SymbolKind) String() string {
	if name, ok := symbolKindNames[k]; ok {
		return name
	}
	return fmt.Sprintf("SymbolKind(%q)", rune(k))
}

// Valid says whether a file of symbols may hold the kind.
func (k SymbolKind) Valid() bool {
	_, ok := symbolKindNames[k]
	return ok
}

// IsType says whether the kind is a type, which has no OID.
func (k SymbolKind) IsType() bool { return k == SymbolTextualConvention || k == SymbolType }

// CompareSymbols is the order symbols are kept in within a module: by OID,
// none before any, then by name.
func CompareSymbols(a, b Symbol) int {
	if c := CompareOID(a.OID, b.OID); c != 0 {
		return c
	}
	return strings.Compare(a.Name, b.Name)
}

// Count is how many symbols the file holds.
func (s *Symbols) Count() int {
	n := 0
	for _, m := range s.Modules {
		n += len(m.Symbols)
	}
	return n
}

// Encode writes the symbols, gzip-compressed. It refuses what DecodeSymbols
// would refuse, so that nothing is published that no copy can read.
func (s *Symbols) Encode(w io.Writer) error {
	if err := s.Validate(); err != nil {
		return err
	}
	zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(zw)
	fmt.Fprintf(bw, "%s %d\n", SymbolsMagic, SymbolsVersion)
	fmt.Fprintf(bw, "built %s\n", s.Built.UTC().Format(time.RFC3339))
	fmt.Fprintf(bw, "engine %s\n", s.Engine)
	fmt.Fprintf(bw, "source %s %s %s\n\n", s.Source.ID, s.Source.Repo, s.Source.Commit)
	var line []byte
	for _, m := range s.Modules {
		fmt.Fprintf(bw, "%s\t%s\n", m.Name, m.SHA256)
		var prev []uint32
		for _, sym := range m.Symbols {
			line = append(line[:0], '\t')
			line = append(line, sym.Name...)
			line = append(line, '\t', byte(sym.Kind))
			if sym.OID != nil {
				shared := sharedArcs(prev, sym.OID)
				line = append(line, '\t')
				line = strconv.AppendInt(line, int64(shared), 10)
				line = append(line, '\t')
				line = appendArcs(line, sym.OID[shared:])
				prev = sym.OID
			}
			line = append(line, '\n')
			bw.Write(line)
		}
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	return zw.Close()
}

// sharedArcs is how many leading arcs a and b have in common.
func sharedArcs(a, b []uint32) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func appendArcs(b []byte, arcs []uint32) []byte {
	for i, a := range arcs {
		if i > 0 {
			b = append(b, '.')
		}
		b = strconv.AppendUint(b, uint64(a), 10)
	}
	return b
}

// Validate checks every field against what DecodeSymbols accepts.
func (s *Symbols) Validate() error {
	if err := s.validateHeader(); err != nil {
		return err
	}
	if len(s.Modules) > MaxModules {
		return fmt.Errorf("%d modules, more than %d", len(s.Modules), MaxModules)
	}
	total := 0
	for i, m := range s.Modules {
		previous := ""
		if i > 0 {
			previous = s.Modules[i-1].Name
		}
		if err := m.validate(previous); err != nil {
			return err
		}
		if total += len(m.Symbols); total > MaxSymbols {
			return fmt.Errorf("more than %d symbols", MaxSymbols)
		}
	}
	return nil
}

func (s *Symbols) validateHeader() error {
	if s.Built.IsZero() {
		return errors.New("symbols need the time their index was built")
	}
	if s.Engine == "" || strings.ContainsAny(s.Engine, "\t\n\r") {
		return fmt.Errorf("engine %q", s.Engine)
	}
	return s.Source.validate()
}

// validate checks a module against the one before it, previous being that
// module's name ("" for the first).
func (m SymbolModule) validate(previous string) error {
	if !moduleName.MatchString(m.Name) || len(m.Name) > maxNameLength {
		return fmt.Errorf("module name %q", m.Name)
	}
	if previous != "" && previous >= m.Name {
		return fmt.Errorf("module %s is out of order or given twice", m.Name)
	}
	if !sha256Hex.MatchString(m.SHA256) {
		return fmt.Errorf("%s: checksum %q", m.Name, m.SHA256)
	}
	if len(m.Symbols) > MaxModuleSymbols {
		return fmt.Errorf("%s: %d symbols, more than %d", m.Name, len(m.Symbols), MaxModuleSymbols)
	}
	for j, sym := range m.Symbols {
		if err := sym.Validate(); err != nil {
			return fmt.Errorf("%s: %w", m.Name, err)
		}
		if j > 0 && CompareSymbols(m.Symbols[j-1], sym) >= 0 {
			return fmt.Errorf("%s: %s is out of order or given twice", m.Name, sym.Name)
		}
	}
	return nil
}

func (b BuiltSource) validate() error {
	switch {
	case !sourceID.MatchString(b.ID):
		return fmt.Errorf("source ID %q", b.ID)
	case !repoName.MatchString(b.Repo):
		return fmt.Errorf("source %s: repository %q", b.ID, b.Repo)
	case !commitHash.MatchString(b.Commit):
		return fmt.Errorf("source %s: commit %q", b.ID, b.Commit)
	}
	return nil
}

// Validate says whether a file of symbols can carry the symbol.
func (s Symbol) Validate() error {
	switch {
	case !moduleName.MatchString(s.Name) || len(s.Name) > maxNameLength:
		return fmt.Errorf("symbol name %q", s.Name)
	case !s.Kind.Valid():
		return fmt.Errorf("%s: kind %q", s.Name, rune(s.Kind))
	case s.Kind.IsType() && s.OID != nil:
		return fmt.Errorf("%s: a %s with an OID", s.Name, s.Kind)
	case s.OID != nil && (len(s.OID) == 0 || len(s.OID) > maxOIDArcs):
		return fmt.Errorf("%s: an OID of %d arcs", s.Name, len(s.OID))
	}
	return nil
}

// DecodeSymbols reads what Encode wrote, and refuses anything else: a version
// it does not know, a field out of bounds, a line that would not read back as
// it was written, more than MaxSymbolsDecoded bytes once decompressed.
func DecodeSymbols(r io.Reader) (*Symbols, error) {
	var modules []SymbolModule
	s, err := ReadSymbols(r, func(m SymbolModule) error {
		modules = append(modules, m)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Modules = modules
	return s, nil
}

// ReadSymbols reads what Encode wrote as DecodeSymbols does, handing each
// module to each once it is read and checked, and keeping none: decoded and
// kept, pysnmp's 1.3 million symbols are 190 MB. It returns the header, with
// no modules. A file that fails is refused whole, wherever it fails: what each
// was given before the failure is to be dropped.
func ReadSymbols(r io.Reader, each func(SymbolModule) error) (*Symbols, error) {
	return decodeSymbols(r, MaxSymbolsDecoded, false, each)
}

// SymbolsHeader reads the header of a file of symbols alone: which build,
// engine and source it comes from. It checks nothing past the header.
func SymbolsHeader(data []byte) (*Symbols, error) {
	return decodeSymbols(bytes.NewReader(data), MaxSymbolsDecoded, true, nil)
}

// decodeSymbols is ReadSymbols with its bound given, so a test can reach it
// at a size it can afford.
func decodeSymbols(r io.Reader, maxDecoded int64, headerOnly bool, each func(SymbolModule) error) (_ *Symbols, err error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("not a gzip stream: %w", err)
	}
	defer zr.Close()
	limited := &io.LimitedReader{R: zr, N: maxDecoded + 1}
	defer func() {
		if limited.N <= 0 {
			err = fmt.Errorf("more than %d bytes once decompressed", maxDecoded)
		}
	}()
	sc := bufio.NewScanner(limited)
	sc.Buffer(make([]byte, 64<<10), maxSymbolLine)
	sc.Split(scanLines)

	s := &Symbols{}
	line := 0
	next := func() (string, bool) {
		if !sc.Scan() {
			return "", false
		}
		line++
		return sc.Text(), true
	}
	// The header is read in the one order Encode writes it, every value as
	// Encode would spell it: a file has one spelling, so that a signature
	// over it says one thing.
	field := func(key string) (string, error) {
		text, ok := next()
		rest, found := strings.CutPrefix(text, key+" ")
		if !ok || !found {
			return "", fmt.Errorf("line %d: %q where %s was expected", line, text, key)
		}
		return rest, nil
	}
	head, ok := next()
	if !ok || head != fmt.Sprintf("%s %d", SymbolsMagic, SymbolsVersion) {
		return nil, fmt.Errorf("not a version %d %s: %.40q", SymbolsVersion, SymbolsMagic, head)
	}
	built, err := field("built")
	if err != nil {
		return nil, err
	}
	t, err := time.Parse(time.RFC3339, built)
	if err != nil || t.UTC().Format(time.RFC3339) != built {
		return nil, fmt.Errorf("line %d: built %q", line, built)
	}
	s.Built = t.UTC()
	if s.Engine, err = field("engine"); err != nil {
		return nil, err
	}
	source, err := field("source")
	if err != nil {
		return nil, err
	}
	f := strings.Split(source, " ")
	if len(f) != 3 {
		return nil, fmt.Errorf("line %d: source %q", line, source)
	}
	s.Source = BuiltSource{ID: f[0], Repo: f[1], Commit: f[2]}
	if text, ok := next(); !ok || text != "" {
		return nil, fmt.Errorf("line %d: the header does not end", line)
	}
	if err := s.validateHeader(); err != nil {
		return nil, err
	}
	if headerOnly {
		return s, nil
	}

	// A module is checked and handed over once the next one starts, or the
	// file ends.
	var module *SymbolModule
	var prev []uint32
	previous := ""
	modules, total := 0, 0
	finish := func() error {
		if module == nil {
			return nil
		}
		if err := module.validate(previous); err != nil {
			return err
		}
		previous = module.Name
		err := each(*module)
		module = nil
		return err
	}
	for {
		text, ok := next()
		if !ok {
			break
		}
		if !strings.HasPrefix(text, "\t") {
			name, sum, ok := strings.Cut(text, "\t")
			if !ok || strings.Contains(sum, "\t") {
				return nil, fmt.Errorf("line %d: a module line of %q", line, text)
			}
			if err := finish(); err != nil {
				return nil, err
			}
			if modules++; modules > MaxModules {
				return nil, fmt.Errorf("more than %d modules", MaxModules)
			}
			module = &SymbolModule{Name: name, SHA256: sum}
			prev = nil
			continue
		}
		if module == nil {
			return nil, fmt.Errorf("line %d: a symbol before any module", line)
		}
		if total++; total > MaxSymbols {
			return nil, fmt.Errorf("more than %d symbols", MaxSymbols)
		}
		if len(module.Symbols) == MaxModuleSymbols {
			return nil, fmt.Errorf("%s: more than %d symbols", module.Name, MaxModuleSymbols)
		}
		sym, err := parseSymbol(text[1:], prev)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		if sym.OID != nil {
			prev = sym.OID
		}
		module.Symbols = append(module.Symbols, sym)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("line %d: %w", line+1, err)
	}
	if limited.N <= 0 {
		return nil, fmt.Errorf("more than %d bytes once decompressed", maxDecoded)
	}
	if err := finish(); err != nil {
		return nil, err
	}
	return s, nil
}

// scanLines splits at line feeds and nothing else. A carriage return stays in
// its line, where no field accepts it, and a last line with no line feed is
// an error: bufio.ScanLines takes both, and the file would then have a second
// spelling.
func scanLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return 0, nil, errors.New("the last line does not end")
	}
	return 0, nil, nil
}

// parseSymbol reads a symbol's line, its leading tab taken off, against the
// OID of the symbol with one above it in the module.
func parseSymbol(text string, prev []uint32) (Symbol, error) {
	f := strings.Split(text, "\t")
	if len(f) != 2 && len(f) != 4 {
		return Symbol{}, fmt.Errorf("%d fields, not 2 or 4", len(f))
	}
	if len(f[1]) != 1 {
		return Symbol{}, fmt.Errorf("%s: kind %q", f[0], f[1])
	}
	sym := Symbol{Name: f[0], Kind: SymbolKind(f[1][0])}
	if len(f) == 2 {
		return sym, nil
	}
	shared, err := strconv.Atoi(f[2])
	if err != nil || strconv.Itoa(shared) != f[2] || shared < 0 || shared > len(prev) {
		return Symbol{}, fmt.Errorf("%s: %q arcs shared with %d", sym.Name, f[2], len(prev))
	}
	var rest []uint32
	if f[3] != "" {
		if rest, err = ParseOID(f[3]); err != nil || FormatOID(rest) != f[3] {
			return Symbol{}, fmt.Errorf("%s: arcs %q", sym.Name, f[3])
		}
	}
	if shared+len(rest) == 0 || shared+len(rest) > maxOIDArcs {
		return Symbol{}, fmt.Errorf("%s: an OID of %d arcs", sym.Name, shared+len(rest))
	}
	sym.OID = make([]uint32, 0, shared+len(rest))
	sym.OID = append(append(sym.OID, prev[:shared]...), rest...)
	// What Encode writes is the longest prefix shared, so that one OID has
	// one spelling: a line sharing fewer arcs than it could is refused.
	if sharedArcs(prev, sym.OID) != shared {
		return Symbol{}, fmt.Errorf("%s: shares more than %d arcs", sym.Name, shared)
	}
	return sym, nil
}
