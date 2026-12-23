package mib

import (
	"io"
	"io/fs"
	"os"
	"strings"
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
// in the settings: a few thousand small entries, maxFolderEntries of them per
// folder at most.

// fileHead is what the head of a file says.
type fileHead struct {
	// mib is whether the import gate lets the file in.
	mib bool
	// module is the module it declares, "" for one that declares none.
	module string
	// imports are the modules it imports from. The slice is shared by every
	// caller: read it, never write it.
	imports []string
}

const (
	// headBytes is how much of a file is read for its head. The header and the
	// IMPORTS clause are the first things in a module by grammar, and the
	// largest bundled clause is under 2 KB.
	headBytes = 64 << 10
	// longHeadBytes is how much is read of a text that named no module in
	// that: a licence and a history may stand above the header.
	longHeadBytes = 256 << 10
)

// readHead reads the head of a file.
//
// The module was looked for in the first 8 KB alone, and three modules of
// 3Com's in netdisco-mibs, whose headers are 13, 17 and 47 KB down, declared
// nothing: the library indexes files by the module they declare, so such a
// file was not a module at all.
func readHead(path string) (fileHead, error) {
	f, err := os.Open(path)
	if err != nil {
		return fileHead{}, err
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, headBytes))
	if err != nil {
		return fileHead{}, err
	}
	kind, _, _, reject := ClassifyImport(head)
	module, imports := importsIn(head)
	if len(head) == headBytes && module == "" && (!reject || kind == NonMibNoDefinitions) {
		rest, err := io.ReadAll(io.LimitReader(f, longHeadBytes-headBytes))
		if err != nil {
			return fileHead{}, err
		}
		head = append(head, rest...)
		_, _, _, reject = ClassifyImport(head)
		module, imports = importsIn(head)
	}
	// Copies: a name cut from the text keeps the whole of it in memory.
	h := fileHead{mib: !reject, module: strings.Clone(module)}
	for _, name := range imports {
		h.imports = append(h.imports, strings.Clone(name))
	}
	return h, nil
}

var heads fileCache[fileHead]

// headOf is readHead, remembered.
func headOf(path string) fileHead { return heads.read(path, readHead) }

// fileCache remembers what was read of files, each while it has the size and
// the modification time it had when it was read.
type fileCache[T any] struct {
	mu sync.Mutex
	m  map[string]cachedFile[T]
}

type cachedFile[T any] struct {
	size int64
	mod  time.Time
	v    T
}

// read answers what read says of the file at path. One that cannot be read —
// gone, no file at all, held by another program — is the zero value, and not
// remembered.
func (c *fileCache[T]) read(path string, read func(string) (T, error)) (v T) {
	info, err := os.Stat(path)
	if err != nil || !readable(info.Mode()) {
		return v
	}
	return c.of(path, info, read)
}

// of is read for a file already stated.
func (c *fileCache[T]) of(path string, info fs.FileInfo, read func(string) (T, error)) (v T) {
	c.mu.Lock()
	e, ok := c.m[path]
	c.mu.Unlock()
	if ok && e.size == info.Size() && e.mod.Equal(info.ModTime()) {
		return e.v
	}
	// Stated before it is read: a file written in between is remembered
	// under the stamp it had before, which the next question no longer
	// matches.
	v, err := read(path)
	if err != nil {
		var none T
		return none
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]cachedFile[T]{}
	}
	c.m[path] = cachedFile[T]{size: info.Size(), mod: info.ModTime(), v: v}
	c.mu.Unlock()
	return v
}
