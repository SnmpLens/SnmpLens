// Package mibindex is the format of the MIB Workshop's index: for each source
// of MIBs, which modules it holds, in which file, with which checksum, what
// each imports and which OID subtrees each defines. Facts, never a MIB's text:
// a file is fetched from its source, at the commit the index names, when the
// person asks for it (design/mib-workshop.md).
//
// The index is built in CI by tools/mibindex, which reads each source the way
// SnmpLens reads its own library (pkg/mib, IndexTree), and signed with a key
// of its own (keys.go). It is published in the SnmpLens/mib-index repository.
//
// On the wire it is gzip over lines of text: a header, then one line per
// module. Text, because a diff between two indexes is then something a person
// can read; gzip, because a quarter of it is SHA-256 in hex and the rest
// repeats itself.
//
//	snmplens-mib-index 1
//	built 2026-12-08T06:00:00Z
//	engine github.com/gosnmp/gomib v0.13.3-…
//	source pysnmp lextudio/mibs.pysnmp.com 0f3c…
//	…
//	<blank line>
//	pysnmp	CISCO-PROCESS-MIB	asn1/CISCO-PROCESS-MIB	<sha256>	<size>	<errors>	<imports,…>	<subtrees,…>
//
// Nothing in a line can contain a tab or a newline: Encode refuses a value
// that would, and Decode refuses a line that does not read back as written.
package mibindex

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Magic and Version open every index. A version this package does not know
// is refused rather than guessed at.
const (
	Magic   = "snmplens-mib-index"
	Version = 1
)

// Bounds on what Decode accepts: an index is downloaded, and gzip turns a
// few kilobytes into gigabytes for whoever decompresses without counting.
const (
	MaxDecoded    = 64 << 20
	MaxModules    = 200_000
	MaxSubtrees   = 20_000 // one module: CISCO-PRODUCTS-MIB alone names thousands
	MaxImports    = 500
	maxLine       = 4 << 20
	maxOIDArcs    = 128
	maxFileSize   = 64 << 20
	maxNameLength = 256
	maxPathLength = 1024
)

// Index is one build of the index.
type Index struct {
	// Built is when the index was made, in UTC to the second. An index older
	// than the one a copy of SnmpLens already holds is not taken: a signature
	// says who made a file, not that it is the latest.
	Built time.Time
	// Engine is the MIB engine that read the sources, as Go names the module.
	Engine string
	// Sources are the sources read, in the order they were declared.
	Sources []BuiltSource
	// Modules are the modules each source holds, grouped by source in the
	// order of Sources, then by name.
	Modules []Module
}

// BuiltSource is a source as this build read it.
type BuiltSource struct {
	ID     string
	Repo   string
	Commit string
}

// Module is one module of one source.
type Module struct {
	Source string
	Name   string
	// Path is the file that is the module, relative to the root of the
	// source's repository, with forward slashes.
	Path string
	// SHA256 is the checksum of that file as the repository holds it, in hex.
	SHA256 string
	Size   int64
	// Errors is how many diagnostics of severity error or worse the engine
	// reported for the module: a source whose copy loads cleanly is worth
	// preferring.
	Errors int
	// Imports are the modules it imports from, sorted.
	Imports []string
	// Subtrees are the OIDs of the definitions whose parent the module does
	// not define itself, sorted by arc: an OID under one of them is the
	// module's, or one module deeper.
	Subtrees []string
}

var (
	moduleName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
	sourceID   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	repoName   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	commitHash = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Hex  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Encode writes the index, gzip-compressed. It refuses an index Decode would
// refuse, so that nothing is published that no copy of SnmpLens can read.
func (ix *Index) Encode(w io.Writer) error {
	if err := ix.Validate(); err != nil {
		return err
	}
	zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(zw)
	fmt.Fprintf(bw, "%s %d\n", Magic, Version)
	fmt.Fprintf(bw, "built %s\n", ix.Built.UTC().Format(time.RFC3339))
	fmt.Fprintf(bw, "engine %s\n", ix.Engine)
	for _, s := range ix.Sources {
		fmt.Fprintf(bw, "source %s %s %s\n", s.ID, s.Repo, s.Commit)
	}
	bw.WriteString("\n")
	for _, m := range ix.Modules {
		fmt.Fprintf(bw, "%s\t%s\t%s\t%s\t%d\t%d\t%s\t%s\n", m.Source, m.Name, m.Path, m.SHA256, m.Size, m.Errors,
			strings.Join(m.Imports, ","), strings.Join(m.Subtrees, ","))
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	return zw.Close()
}

// Validate checks every field against what Decode accepts.
func (ix *Index) Validate() error {
	if ix.Built.IsZero() {
		return errors.New("an index needs the time it was built")
	}
	if ix.Engine == "" || strings.ContainsAny(ix.Engine, "\t\n\r") {
		return fmt.Errorf("engine %q", ix.Engine)
	}
	if len(ix.Sources) == 0 {
		return errors.New("an index needs at least one source")
	}
	if len(ix.Modules) > MaxModules {
		return fmt.Errorf("%d modules, more than %d", len(ix.Modules), MaxModules)
	}
	order := map[string]int{}
	for i, s := range ix.Sources {
		switch {
		case !sourceID.MatchString(s.ID):
			return fmt.Errorf("source ID %q", s.ID)
		case !repoName.MatchString(s.Repo):
			return fmt.Errorf("source %s: repository %q", s.ID, s.Repo)
		case !commitHash.MatchString(s.Commit):
			return fmt.Errorf("source %s: commit %q", s.ID, s.Commit)
		}
		if _, dup := order[s.ID]; dup {
			return fmt.Errorf("source %s is given twice", s.ID)
		}
		order[s.ID] = i
	}
	for i, m := range ix.Modules {
		if err := m.validate(order); err != nil {
			return fmt.Errorf("module %d: %w", i+1, err)
		}
		if i > 0 && !less(order, ix.Modules[i-1], m) {
			return fmt.Errorf("module %d (%s %s) is out of order or given twice", i+1, m.Source, m.Name)
		}
	}
	return nil
}

// less is the order modules are kept in: by source, then by name.
func less(order map[string]int, a, b Module) bool {
	if order[a.Source] != order[b.Source] {
		return order[a.Source] < order[b.Source]
	}
	return a.Name < b.Name
}

func (m Module) validate(order map[string]int) error {
	if _, ok := order[m.Source]; !ok {
		return fmt.Errorf("source %q is not one the index declares", m.Source)
	}
	if !moduleName.MatchString(m.Name) || len(m.Name) > maxNameLength {
		return fmt.Errorf("module name %q", m.Name)
	}
	if err := checkPath(m.Path); err != nil {
		return fmt.Errorf("%s: %w", m.Name, err)
	}
	if !sha256Hex.MatchString(m.SHA256) {
		return fmt.Errorf("%s: checksum %q", m.Name, m.SHA256)
	}
	if m.Size <= 0 || m.Size > maxFileSize {
		return fmt.Errorf("%s: size %d", m.Name, m.Size)
	}
	if m.Errors < 0 {
		return fmt.Errorf("%s: %d errors", m.Name, m.Errors)
	}
	if len(m.Imports) > MaxImports {
		return fmt.Errorf("%s: %d imports", m.Name, len(m.Imports))
	}
	for i, imp := range m.Imports {
		if !moduleName.MatchString(imp) || len(imp) > maxNameLength {
			return fmt.Errorf("%s: import %q", m.Name, imp)
		}
		if i > 0 && m.Imports[i-1] >= imp {
			return fmt.Errorf("%s: imports out of order or given twice at %q", m.Name, imp)
		}
	}
	if len(m.Subtrees) > MaxSubtrees {
		return fmt.Errorf("%s: %d subtrees", m.Name, len(m.Subtrees))
	}
	var prev []uint32
	for i, s := range m.Subtrees {
		arcs, err := ParseOID(s)
		if err != nil {
			return fmt.Errorf("%s: subtree %q: %w", m.Name, s, err)
		}
		if i > 0 && CompareOID(prev, arcs) >= 0 {
			return fmt.Errorf("%s: subtrees out of order or given twice at %s", m.Name, s)
		}
		prev = arcs
	}
	return nil
}

// checkPath accepts a relative path inside a repository and nothing that
// could name a file outside it, or that a line could not carry.
func checkPath(p string) error {
	switch {
	case p == "" || len(p) > maxPathLength:
		return fmt.Errorf("path of %d bytes", len(p))
	case strings.ContainsAny(p, "\t\n\r\\\x00"):
		return fmt.Errorf("path %q holds a character a path here may not", p)
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q is absolute", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("path %q is not a plain relative path", p)
		}
	}
	return nil
}

// ParseOID reads a dotted OID, a leading dot allowed, every arc a uint32.
func ParseOID(s string) ([]uint32, error) {
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return nil, errors.New("empty OID")
	}
	parts := strings.Split(s, ".")
	if len(parts) > maxOIDArcs {
		return nil, fmt.Errorf("%d arcs", len(parts))
	}
	out := make([]uint32, len(parts))
	for i, p := range parts {
		// "01" reads as 1 and would come back as "1": the index holds one
		// spelling of an OID, so a line reads back as it was written.
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return nil, fmt.Errorf("arc %q", p)
		}
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("arc %q", p)
		}
		out[i] = uint32(n)
	}
	return out, nil
}

// FormatOID writes arcs dotted, with no leading dot.
func FormatOID(arcs []uint32) string {
	var b strings.Builder
	for i, a := range arcs {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(strconv.FormatUint(uint64(a), 10))
	}
	return b.String()
}

// CompareOID orders OIDs arc by arc, a prefix before what it prefixes.
func CompareOID(a, b []uint32) int {
	return slices.Compare(a, b)
}

// Decode reads an index Encode wrote, and refuses anything else: a version it
// does not know, a field out of bounds, a line that would not read back as it
// was written, more than MaxDecoded bytes once decompressed.
func Decode(r io.Reader) (*Index, error) { return decode(r, MaxDecoded, readOptions{}) }

// Header reads an index's header alone: when it was built, by which engine,
// from which sources and commits. It reads a few lines, where Decode reads
// and holds tens of thousands, and checks nothing past them.
func Header(data []byte) (*Index, error) {
	return decode(bytes.NewReader(data), MaxDecoded, readOptions{headerOnly: true})
}

// Count reads an index's header and counts its modules by source, holding
// none of them: a fifth of the time Decode takes, and none of its memory.
func Count(data []byte) (*Index, map[string]int, error) {
	counts := map[string]int{}
	ix, err := decode(bytes.NewReader(data), MaxDecoded, readOptions{counts: counts})
	if err != nil {
		return nil, nil, err
	}
	return ix, counts, nil
}

// WithChecksums reads an index's header and the modules whose file has one of
// the SHA-256s given, holding no other: where files that are copies of a
// source's came from.
func WithChecksums(data []byte, sums map[string]bool) (*Index, error) {
	return decode(bytes.NewReader(data), MaxDecoded, readOptions{sha256s: sums})
}

// readOptions say how much of an index decode reads. Reading part of one
// checks each line it parses, and not the whole, which it has not read.
type readOptions struct {
	headerOnly bool
	// counts, when set, counts the modules by source instead of keeping them.
	counts map[string]int
	// sha256s, when set, keeps only the modules whose file has one of these.
	sha256s map[string]bool
}

// decode is Decode with its bound given, so a test can reach it with a
// kilobytes-sized bomb rather than compressing and inflating 64 MiB.
func decode(r io.Reader, maxDecoded int64, opt readOptions) (_ *Index, err error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("not a gzip stream: %w", err)
	}
	defer zr.Close()
	limited := &io.LimitedReader{R: zr, N: maxDecoded + 1}
	// The bound cuts a line in two, and whatever that line is then refused
	// for, it is the bound that refused it.
	defer func() {
		if limited.N <= 0 {
			err = fmt.Errorf("more than %d bytes once decompressed", maxDecoded)
		}
	}()
	sc := bufio.NewScanner(limited)
	sc.Buffer(make([]byte, 64<<10), maxLine)

	ix := &Index{}
	line := 0
	next := func() (string, bool) {
		if !sc.Scan() {
			return "", false
		}
		line++
		return sc.Text(), true
	}
	head, ok := next()
	if !ok || head != fmt.Sprintf("%s %d", Magic, Version) {
		return nil, fmt.Errorf("not a version %d %s: %.40q", Version, Magic, head)
	}
	for {
		text, ok := next()
		if !ok {
			return nil, fmt.Errorf("line %d: the header does not end", line+1)
		}
		if text == "" {
			break
		}
		key, rest, _ := strings.Cut(text, " ")
		switch key {
		case "built":
			t, err := time.Parse(time.RFC3339, rest)
			if err != nil || !ix.Built.IsZero() {
				return nil, fmt.Errorf("line %d: built %q", line, rest)
			}
			ix.Built = t.UTC()
		case "engine":
			if ix.Engine != "" {
				return nil, fmt.Errorf("line %d: engine given twice", line)
			}
			ix.Engine = rest
		case "source":
			f := strings.Split(rest, " ")
			if len(f) != 3 {
				return nil, fmt.Errorf("line %d: source %q", line, rest)
			}
			ix.Sources = append(ix.Sources, BuiltSource{ID: f[0], Repo: f[1], Commit: f[2]})
		default:
			return nil, fmt.Errorf("line %d: %q is not a header this version knows", line, key)
		}
	}
	if opt.headerOnly {
		return ix, nil
	}
	total := 0
	for {
		text, ok := next()
		if !ok {
			break
		}
		if total++; total > MaxModules {
			return nil, fmt.Errorf("more than %d modules", MaxModules)
		}
		if opt.counts != nil {
			source, _, _ := strings.Cut(text, "\t")
			opt.counts[source]++
			continue
		}
		if opt.sha256s != nil {
			if f := strings.SplitN(text, "\t", 5); len(f) < 5 || !opt.sha256s[f[3]] {
				continue
			}
		}
		m, err := parseModule(text)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		ix.Modules = append(ix.Modules, m)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("line %d: %w", line+1, err)
	}
	if limited.N <= 0 {
		return nil, fmt.Errorf("more than %d bytes once decompressed", maxDecoded)
	}
	if opt.counts != nil || opt.sha256s != nil {
		return ix, nil
	}
	if err := ix.Validate(); err != nil {
		return nil, err
	}
	return ix, nil
}

func parseModule(text string) (Module, error) {
	f := strings.Split(text, "\t")
	if len(f) != 8 {
		return Module{}, fmt.Errorf("%d fields, not 8", len(f))
	}
	size, err := strconv.ParseInt(f[4], 10, 64)
	if err != nil || strconv.FormatInt(size, 10) != f[4] {
		return Module{}, fmt.Errorf("size %q", f[4])
	}
	errs, err := strconv.Atoi(f[5])
	if err != nil || strconv.Itoa(errs) != f[5] {
		return Module{}, fmt.Errorf("errors %q", f[5])
	}
	m := Module{Source: f[0], Name: f[1], Path: f[2], SHA256: f[3], Size: size, Errors: errs}
	if f[6] != "" {
		m.Imports = strings.Split(f[6], ",")
	}
	if f[7] != "" {
		m.Subtrees = strings.Split(f[7], ",")
		for _, s := range m.Subtrees {
			if arcs, err := ParseOID(s); err != nil || FormatOID(arcs) != s {
				return Module{}, fmt.Errorf("%s: subtree %q", m.Name, s)
			}
		}
	}
	return m, nil
}
