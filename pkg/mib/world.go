package mib

import (
	"context"
	"sync"
	"sync/atomic"

	gm "github.com/gosnmp/gomib/mib"
)

// The loaded MIBs, as every reader in this package sees them.
//
// gosmi kept its world in package-level state that every call mutated — even
// its getters memoised — so the package held one exclusive mutex around it, a
// load stopped every OID translation in every tab, and Rebuild had to hold the
// lock from its teardown to its health probe or readers met a half-built
// world. A gomib load is an immutable *gm.Mib instead: a load builds a new one
// beside the old, and the swap is one atomic store. A reader takes the world
// once and reads it without a lock; it sees the old world or the new one, never
// one being built, and a load no longer waits for readers or makes them wait.
//
// The world is package-level, as gosmi's was, because Symbols() and the
// startup path (InitPath, LoadCore) are package functions and the application
// runs one Service.

// world is one load: what gomib made of the files, and which modules were
// asked for.
type world struct {
	mib *gm.Mib
	// modules are the modules the load asked for, from the files enabled. The
	// tree is theirs: a module loaded only because one of them imports it is
	// resolved by name like any other, and stays out of the tree, as a MIB
	// switched off always has.
	modules []string

	catOnce sync.Once
	cat     Catalogue

	saidOnce sync.Once
	said     map[string]moduleReport
}

// moduleReport is what gomib said of one module: its diagnostics, and the
// names it imports that resolved to nothing.
type moduleReport struct {
	diagnostics []gm.Diagnostic
	unresolved  map[string]bool
}

// report is gomib's reports sorted by module, once per world. gomib keeps one
// list for the whole load and hands out a copy of it, which was read whole for
// every module: the square of what is loaded.
func (w *world) report(module string) moduleReport {
	w.saidOnce.Do(func() {
		w.said = map[string]moduleReport{}
		for _, d := range w.mib.Diagnostics() {
			r := w.said[d.Module]
			r.diagnostics = append(r.diagnostics, d)
			w.said[d.Module] = r
		}
		for _, u := range w.mib.Unresolved() {
			r := w.said[u.Module]
			if r.unresolved == nil {
				r.unresolved = map[string]bool{}
			}
			r.unresolved[u.Symbol] = true
			w.said[u.Module] = r
		}
	})
	return w.said[module]
}

// diagnosticsOf is what gomib said about a module, in the order it said it.
func (w *world) diagnosticsOf(module string) []gm.Diagnostic { return w.report(module).diagnostics }

var (
	// current is the world every reader reads.
	current atomic.Pointer[world]
	// loadMu serialises the loads, so the world stored last is the one asked
	// for last. Readers never take it.
	loadMu sync.Mutex

	emptyOnce  sync.Once
	emptyWorld *world
)

// loaded is the current world: the last load's, or before any load, gomib's
// built-in base modules alone.
func loaded() *world {
	if w := current.Load(); w != nil {
		return w
	}
	emptyOnce.Do(func() { emptyWorld = newWorld(nil, nil) })
	return emptyWorld
}

// newWorld wraps a load. A load gomib did not survive is a world holding
// nothing, never a nil one: every reader can take what loaded() gives.
func newWorld(m *gm.Mib, modules []string) *world {
	if m == nil {
		m, _ = gomibLoad(context.Background(), emptySource{}, nil)
	}
	if m == nil {
		// gomib could not load its own embedded base modules, which no file of
		// anyone's can cause: TestTheEmptyWorldHoldsTheBaseModules pins that it
		// does. A zero *gm.Mib is no way out, since its lookups panic.
		panic("mib: gomib cannot load its built-in base modules")
	}
	return &world{mib: m, modules: modules}
}

// catalogue is the world's symbol catalogue, built the first time it is asked
// for. A world does not change once loaded, so its catalogue never goes stale:
// a load is a new world and a new catalogue, and there is nothing to
// invalidate.
//
// The slices are shared, deliberately: copying twenty-four thousand symbols on
// every call would give back most of what the cache saves. What is returned
// is capped with a full-slice expression, so a caller that appends allocates
// its own array instead of writing into the cache.
func (w *world) catalogue() Catalogue {
	w.catOnce.Do(func() {
		w.cat = gomibSymbols(w.mib)
		w.cat.names = w.cat.lookup()
	})
	c := w.cat
	c.Modules = c.Modules[:len(c.Modules):len(c.Modules)]
	c.Symbols = c.Symbols[:len(c.Symbols):len(c.Symbols)]
	return c
}

// tree is the world's MIB tree: the nodes of the modules asked for.
func (w *world) tree() []*Node {
	if len(w.modules) == 0 {
		return []*Node{}
	}
	return treeFromGomib(w.mib, w.modules)
}
