package mibindex

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// The index this build carries: SnmpLens/mib-index's release as it was when
// it was taken into the tree (go run ./tools/mibindex take), signed, and held
// to its signature by a test. It answers "which module defines this OID"
// with no network at all; a newer one downloaded between two releases takes
// its place.

//go:embed index/mib-index.gz
var embeddedIndex []byte

//go:embed index/mib-index.gz.sig
var embeddedSignature []byte

// Embedded is the index this build carries, decoded once, on first use: it is
// seven megabytes of text, and most sessions never look an OID up in it.
var Embedded = sync.OnceValues(func() (*Lookup, error) {
	ix, err := Decode(bytes.NewReader(embeddedIndex))
	if err != nil {
		return nil, fmt.Errorf("the embedded MIB index: %w", err)
	}
	return NewLookup(ix), nil
})

// MaxClosure bounds how many modules one fetch may bring: a module and what
// it imports, recursively. The deepest real chain is a few dozen.
const MaxClosure = 200

// Lookup answers questions of an index.
type Lookup struct {
	Index *Index
	// rank is each source's place among the index's sources: the order a
	// module several sources hold is taken from.
	rank map[string]int
	// bySubtree lists, for each subtree, the modules that start there.
	bySubtree map[string][]int
	// byName lists every copy of a module, the preferred first.
	byName map[string][]int
}

// NewLookup indexes ix for the questions below.
func NewLookup(ix *Index) *Lookup {
	l := &Lookup{Index: ix, rank: map[string]int{}, bySubtree: map[string][]int{}, byName: map[string][]int{}}
	for i, s := range ix.Sources {
		l.rank[s.ID] = i
	}
	for i, m := range ix.Modules {
		for _, s := range m.Subtrees {
			l.bySubtree[s] = append(l.bySubtree[s], i)
		}
		l.byName[m.Name] = append(l.byName[m.Name], i)
	}
	for _, copies := range l.byName {
		slices.SortStableFunc(copies, func(a, b int) int { return l.compare(ix.Modules[a], ix.Modules[b]) })
	}
	return l
}

// compare orders two copies of one module, the preferred first: a copy the
// engine read without an error before one it did not, then the sources'
// order.
func (l *Lookup) compare(a, b Module) int {
	if (a.Errors > 0) != (b.Errors > 0) {
		if a.Errors > 0 {
			return 1
		}
		return -1
	}
	return l.rank[a.Source] - l.rank[b.Source]
}

// Match is a module one of whose subtrees is on an OID's path.
type Match struct {
	Module
	// Subtree is the subtree of the module the OID is under: the deepest of
	// them, when several are.
	Subtree string
	// Depth is its number of arcs.
	Depth int
	// Also are the other sources holding a module of that name, preferred
	// first.
	Also []string
}

// Under lists the modules whose definitions start at the OID or above it,
// one per module name, the deepest start first.
//
// A module defining anything on the OID's path has a subtree on it: follow a
// definition up through the parents the module defines itself and the last
// one is where the module starts. So a module defining the OID, or anything
// above it, is in this list; and it is no more than that. The deepest start
// is the likeliest to define the OID itself, but the OID nobody defines is
// under its nearest ancestor's start too: CISCO-SMI's 1.3.6.1.4.1.9 for an
// unknown 1.3.6.1.4.1.9.9.999. Only loading a module says how deep it goes.
func (l *Lookup) Under(oid []uint32) []Match {
	var out []Match
	seen := map[string]bool{}
	for depth := len(oid); depth > 0; depth-- {
		key := FormatOID(oid[:depth])
		for _, i := range l.bySubtree[key] {
			name := l.Index.Modules[i].Name
			if seen[name] {
				continue
			}
			seen[name] = true
			best := l.byName[name]
			// The preferred copy among those that start here: another
			// source's copy may start elsewhere, if it is another version.
			var starts []int
			for _, j := range best {
				if slices.Contains(l.Index.Modules[j].Subtrees, key) {
					starts = append(starts, j)
				}
			}
			chosen := l.Index.Modules[starts[0]]
			var also []string
			for _, j := range best {
				if l.Index.Modules[j].Source != chosen.Source {
					also = append(also, l.Index.Modules[j].Source)
				}
			}
			out = append(out, Match{Module: chosen, Subtree: key, Depth: depth, Also: also})
		}
	}
	return out
}

// Module is the copy of a module a source holds.
func (l *Lookup) Module(source, name string) (Module, bool) {
	for _, i := range l.byName[name] {
		if m := l.Index.Modules[i]; m.Source == source {
			return m, true
		}
	}
	return Module{}, false
}

// copyFor is the copy of a module an importer is given: its own source's,
// whose files were written to go together, else the preferred.
func (l *Lookup) copyFor(name, source string) (Module, bool) {
	if m, ok := l.Module(source, name); ok {
		return m, true
	}
	copies := l.byName[name]
	if len(copies) == 0 {
		return Module{}, false
	}
	return l.Index.Modules[copies[0]], true
}

// ErrTooMany is a closure past MaxClosure.
var ErrTooMany = errors.New("more modules than one fetch brings")

// Closure is what fetching a module brings: the module, then what it
// imports, recursively, leaving out every module held says is there already.
// Missing are the imports no source holds, which the load will report.
func (l *Lookup) Closure(root Module, held func(module string) bool) (fetch []Module, missing []string, err error) {
	seen := map[string]bool{root.Name: true}
	queue := []Module{root}
	for len(queue) > 0 {
		m := queue[0]
		queue = queue[1:]
		fetch = append(fetch, m)
		if len(fetch) > MaxClosure {
			return nil, nil, fmt.Errorf("%s: %w (%d)", root.Name, ErrTooMany, MaxClosure)
		}
		for _, imp := range m.Imports {
			if seen[imp] {
				continue
			}
			seen[imp] = true
			if held(imp) {
				continue
			}
			c, ok := l.copyFor(imp, m.Source)
			if !ok {
				missing = append(missing, imp)
				continue
			}
			queue = append(queue, c)
		}
	}
	slices.Sort(missing)
	return fetch, missing, nil
}

// SourceOf is the source as the index read it: its repository and commit.
func (l *Lookup) SourceOf(id string) (BuiltSource, bool) {
	for _, s := range l.Index.Sources {
		if s.ID == id {
			return s, true
		}
	}
	return BuiltSource{}, false
}
