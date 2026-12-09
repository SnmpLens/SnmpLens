package mibindex

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sort"
)

// SymbolSearch finds symbols by part of their name, over the files of symbols
// of several sources (design/mib-library.md, "The full index").
//
// It holds one copy of every distinct name, in lower case and sorted, with a
// bit per character saying which were capitals; per name, the symbols bearing
// it; per symbol, its kind alone. A symbol's module is found by its number,
// and its OID by reading the module's arcs from its first symbol, which only a
// row shown needs. Measured over the four sources (2 995 895 symbols, 1.54
// million distinct names): 81 MB held, read in 3.9 s, a query in 5 to 39 ms —
// where the files decoded as they are held 460 MB, and distinct names with
// each symbol's module and OID position 143 MB, a query up to 116 ms.
type SymbolSearch struct {
	lower    []byte   // the distinct names in lower case, sorted, each ended by '\n'
	upper    []byte   // bit i set when byte i of lower was a capital
	starts   []uint32 // name n is lower[starts[n]:starts[n+1]-1]
	occStart []uint32 // name n's symbols are occ[occStart[n]:occStart[n+1]]
	occ      []uint32
	kind     []SymbolKind
	modFirst []uint32 // each module's first symbol, ascending
	modOIDs  []uint32 // where each module's arcs start in oids
	// oids holds, per symbol, 0 when it has no OID, else the arcs it shares
	// with the symbol with one above it in its module plus one, the count of
	// the arcs that follow and those arcs, as uvarints: the file's own
	// encoding, in binary.
	oids    []byte
	modName []string
	modSrc  []uint16
	sources []string
}

// How a symbol's name matched a search, best first.
const (
	// MatchExact: the whole name, whatever its case.
	MatchExact = iota
	// MatchPrefix: its beginning.
	MatchPrefix
	// MatchPart: part of it.
	MatchPart
)

// SymbolHit is a module some of whose symbols match a search, with the first
// of them in the search's order.
type SymbolHit struct {
	Source, Module string
	// Symbol is the first match's number, for OID; Name and Kind are its.
	Symbol uint32
	Name   string
	Kind   SymbolKind
	// Match is how its name matched: MatchExact, MatchPrefix or MatchPart.
	Match int
	// Count is how many of the module's symbols match.
	Count int
}

// SymbolSearchBuilder reads files of symbols into a SymbolSearch, a source
// at a time and a module at a time, as ReadSymbols hands them over: nothing
// holds a file decoded.
type SymbolSearchBuilder struct {
	s      SymbolSearch
	ids    map[string]uint32
	names  []string
	nameOf []uint32 // per symbol
}

// NewSymbolSearchBuilder starts an empty search.
func NewSymbolSearchBuilder() *SymbolSearchBuilder {
	return &SymbolSearchBuilder{ids: map[string]uint32{}}
}

// maxSearchSymbols keeps every symbol's number in a uint32, with room to
// spare: the four sources hold three million.
const maxSearchSymbols = 1 << 30

// Source starts the modules of a source; Add adds them.
func (b *SymbolSearchBuilder) Source(id string) error {
	if slices.Contains(b.s.sources, id) {
		return fmt.Errorf("the symbols of %s twice", id)
	}
	if len(b.s.sources) == 1<<16-1 {
		return errors.New("too many sources")
	}
	b.s.sources = append(b.s.sources, id)
	return nil
}

// Add adds a module of the source started last, its symbols in the order its
// file gives them: what makes each OID a delta of the one before is the order.
func (b *SymbolSearchBuilder) Add(m SymbolModule) error {
	if len(b.s.sources) == 0 {
		return errors.New("a module before its source")
	}
	if len(b.s.kind)+len(m.Symbols) > maxSearchSymbols {
		return fmt.Errorf("more than %d symbols", maxSearchSymbols)
	}
	b.s.modFirst = append(b.s.modFirst, uint32(len(b.s.kind)))
	b.s.modOIDs = append(b.s.modOIDs, uint32(len(b.s.oids)))
	b.s.modName = append(b.s.modName, m.Name)
	b.s.modSrc = append(b.s.modSrc, uint16(len(b.s.sources)-1))
	var prev []uint32
	for _, sym := range m.Symbols {
		id, ok := b.ids[sym.Name]
		if !ok {
			id = uint32(len(b.names))
			b.names = append(b.names, sym.Name)
			b.ids[sym.Name] = id
		}
		b.nameOf = append(b.nameOf, id)
		b.s.kind = append(b.s.kind, sym.Kind)
		if sym.OID == nil {
			b.s.oids = append(b.s.oids, 0)
			continue
		}
		shared := sharedArcs(prev, sym.OID)
		b.s.oids = binary.AppendUvarint(b.s.oids, uint64(shared)+1)
		b.s.oids = binary.AppendUvarint(b.s.oids, uint64(len(sym.OID)-shared))
		for _, a := range sym.OID[shared:] {
			b.s.oids = binary.AppendUvarint(b.s.oids, uint64(a))
		}
		prev = sym.OID
	}
	return nil
}

// asciiLower lowers A to Z and nothing else: a symbol's name is ASCII, and a
// lowering that changed a length would move every capital's bit.
func asciiLower(s string) []byte {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return b
}

// Build sorts the names and hands the search over; the builder is spent.
func (b *SymbolSearchBuilder) Build() *SymbolSearch {
	s := b.s
	lowers := make([][]byte, len(b.names))
	order := make([]uint32, len(b.names))
	for i, name := range b.names {
		lowers[i] = asciiLower(name)
		order[i] = uint32(i)
	}
	// By the name in lower case, so that a prefix is a range and a search
	// meets names in the order a person reads them; two names differing in
	// case alone by the name itself.
	slices.SortFunc(order, func(x, y uint32) int {
		return cmp.Or(bytes.Compare(lowers[x], lowers[y]), cmp.Compare(b.names[x], b.names[y]))
	})
	rank := make([]uint32, len(b.names))
	total := 0
	for _, l := range lowers {
		total += len(l) + 1
	}
	s.lower = make([]byte, 0, total)
	s.upper = make([]byte, (total+7)/8)
	s.starts = make([]uint32, 0, len(order)+1)
	for r, id := range order {
		rank[id] = uint32(r)
		start := len(s.lower)
		s.starts = append(s.starts, uint32(start))
		s.lower = append(append(s.lower, lowers[id]...), '\n')
		name := b.names[id]
		for i := 0; i < len(name); i++ {
			if c := name[i]; c >= 'A' && c <= 'Z' {
				s.upper[(start+i)/8] |= 1 << ((start + i) % 8)
			}
		}
	}
	s.starts = append(s.starts, uint32(len(s.lower)))
	// The symbols bearing each name, by a counting sort on the name's rank:
	// in the order they were added, so a name's symbols follow the sources'
	// order and each file's.
	s.occStart = make([]uint32, len(order)+1)
	for _, id := range b.nameOf {
		s.occStart[rank[id]+1]++
	}
	for i := 1; i < len(s.occStart); i++ {
		s.occStart[i] += s.occStart[i-1]
	}
	s.occ = make([]uint32, len(b.nameOf))
	fill := slices.Clone(s.occStart[:len(order)])
	for g, id := range b.nameOf {
		r := rank[id]
		s.occ[fill[r]] = uint32(g)
		fill[r]++
	}
	s.kind = slices.Clip(s.kind)
	s.oids = slices.Clip(s.oids)
	*b = SymbolSearchBuilder{}
	return &s
}

// Sources are the sources the search holds, in the order they were added.
func (s *SymbolSearch) Sources() []string { return slices.Clone(s.sources) }

// Len is how many symbols it holds, and Names how many distinct names.
func (s *SymbolSearch) Len() int   { return len(s.kind) }
func (s *SymbolSearch) Names() int { return max(len(s.starts)-1, 0) }

// name is the n-th name, its capitals given back.
func (s *SymbolSearch) name(n int) string {
	start, end := int(s.starts[n]), int(s.starts[n+1])-1
	b := slices.Clone(s.lower[start:end])
	for i := range b {
		if p := start + i; s.upper[p/8]&(1<<(p%8)) != 0 {
			b[i] -= 'a' - 'A'
		}
	}
	return string(b)
}

// module is the module a symbol belongs to.
func (s *SymbolSearch) module(g uint32) int {
	return sort.Search(len(s.modFirst), func(k int) bool { return s.modFirst[k] > g }) - 1
}

// Find lists the modules whose symbols' names contain q, whatever its case —
// of the sources keep accepts, every one when keep is nil — each once, in the
// order of its first match: the names q is whole first, then those it begins,
// then the rest, each part in the order of the names in lower case.
func (s *SymbolSearch) Find(q string, keep func(source string) bool) []SymbolHit {
	want := asciiLower(q)
	if len(want) == 0 || bytes.IndexByte(want, '\n') >= 0 || len(s.starts) < 2 {
		return nil
	}
	kept := make([]bool, len(s.sources))
	for i, id := range s.sources {
		kept[i] = keep == nil || keep(id)
	}
	// A match cannot run across two names: q holds no line feed.
	var parts [3][]int
	for at := 0; ; {
		i := bytes.Index(s.lower[at:], want)
		if i < 0 {
			break
		}
		pos := uint32(at + i)
		n := sort.Search(len(s.starts)-1, func(k int) bool { return s.starts[k+1] > pos })
		start, end := s.starts[n], s.starts[n+1]-1
		switch {
		case pos == start && end-start == uint32(len(want)):
			parts[MatchExact] = append(parts[MatchExact], n)
		case pos == start:
			parts[MatchPrefix] = append(parts[MatchPrefix], n)
		default:
			parts[MatchPart] = append(parts[MatchPart], n)
		}
		at = int(end) + 1
	}
	var hits []SymbolHit
	byModule := map[int]int{}
	for match, names := range parts {
		for _, n := range names {
			var name string
			for _, g := range s.occ[s.occStart[n]:s.occStart[n+1]] {
				m := s.module(g)
				if !kept[s.modSrc[m]] {
					continue
				}
				if h, ok := byModule[m]; ok {
					hits[h].Count++
					continue
				}
				if name == "" {
					name = s.name(n)
				}
				byModule[m] = len(hits)
				hits = append(hits, SymbolHit{Source: s.sources[s.modSrc[m]], Module: s.modName[m], Symbol: g,
					Name: name, Kind: s.kind[g], Match: match, Count: 1})
			}
		}
	}
	return hits
}

// OID is a symbol's OID, read from its module's first symbol; nil for a type.
func (s *SymbolSearch) OID(g uint32) []uint32 {
	if int(g) >= len(s.kind) {
		return nil
	}
	m := s.module(g)
	p := s.oids[s.modOIDs[m]:]
	var cur []uint32
	for at := s.modFirst[m]; ; at++ {
		shared, n := binary.Uvarint(p)
		p = p[n:]
		if shared != 0 {
			count, n := binary.Uvarint(p)
			p = p[n:]
			next := make([]uint32, int(shared-1), int(shared-1)+int(count))
			copy(next, cur)
			for range count {
				a, n := binary.Uvarint(p)
				p = p[n:]
				next = append(next, uint32(a))
			}
			cur = next
		}
		if at == g {
			if shared == 0 {
				return nil
			}
			return cur
		}
	}
}
