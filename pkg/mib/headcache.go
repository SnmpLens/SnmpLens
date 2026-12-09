package mib

import (
	"os"
	"sync"
	"time"
)

// What the head of a library file says — whether the import gate lets it in,
// the module it declares, what it imports — remembered while the file is the
// one that was read: by its size and its modification time, as the verdicts'
// analyses are.
//
// Every question about the library reads it again (Service.library lists each
// added folder and gates every file in it), and the MIB Library asks several
// per search. Measured over an added folder of 1 459 MIBs: a search took about
// 2 s, more than half of it reading the same heads again.
//
// One entry per file ever read, which is the MIB folder and the folders added
// in the settings: a few thousand small entries at most.

var (
	gateHeads     headCache[bool]
	declaredHeads headCache[string]
	importHeads   headCache[moduleImports]
)

// moduleImports is readImports' answer. Its slice is shared by every caller:
// read it, never write it.
type moduleImports struct {
	module  string
	imports []string
}

type headCache[T any] struct {
	mu sync.Mutex
	m  map[string]headEntry[T]
}

type headEntry[T any] struct {
	size int64
	mod  time.Time
	v    T
}

// read answers what read says of the file at path, from the cache while the
// file has the size and modification time it had when it was read. A file
// that cannot be stated is read every time, and not remembered.
func (c *headCache[T]) read(path string, read func(string) T) T {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return read(path)
	}
	c.mu.Lock()
	e, ok := c.m[path]
	c.mu.Unlock()
	if ok && e.size == info.Size() && e.mod.Equal(info.ModTime()) {
		return e.v
	}
	// Stated before it is read: a file written in between is remembered
	// under the stamp it had before, which the next question no longer
	// matches.
	v := read(path)
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]headEntry[T]{}
	}
	c.m[path] = headEntry[T]{size: info.Size(), mod: info.ModTime(), v: v}
	c.mu.Unlock()
	return v
}

// gatedMib is looksLikeMib, remembered.
func gatedMib(path string) bool { return gateHeads.read(path, looksLikeMib) }

// declaredModule is declaredModuleName, remembered.
func declaredModule(path string) string { return declaredHeads.read(path, declaredModuleName) }

// headImports is readImports, remembered. The slice is shared: never write it.
func headImports(path string) (module string, imports []string) {
	m := importHeads.read(path, func(p string) moduleImports {
		module, imports := readImports(p)
		return moduleImports{module, imports}
	})
	return m.module, m.imports
}
