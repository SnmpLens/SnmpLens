package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"SnmpLens/pkg/mibindex"
)

// The full index (design/mib-library.md, step 5): each source's symbols —
// every object, node, notification and type its modules define, with its OID
// — downloaded when asked, per source, from the release whose index answers,
// since a file of symbols belongs to the build it was made with. Kept beside
// a downloaded index and checked against the index's key every time they are
// read, as the index is: whatever can write the configuration directory can
// write them.

// symbolsDirName holds the symbols downloaded, inside mibIndexDirName.
const symbolsDirName = "symbols"

// mibSymbolsTimeout bounds downloading one source's symbols: pysnmp's are
// 8 MB.
const mibSymbolsTimeout = 5 * time.Minute

// What a source's symbols are here.
const (
	// symbolsAbsent: never downloaded, or removed.
	symbolsAbsent = "absent"
	// symbolsKept: downloaded, and their signature checked when read.
	symbolsKept = "kept"
	// symbolsSetAside: on disk and not used; Problem says why.
	symbolsSetAside = "setAside"
	// symbolsUnpublished: the release of the index answering has none for
	// this source; a newer index may.
	symbolsUnpublished = "unpublished"
)

// symbolsState is what the window holds of the symbols.
type symbolsState struct {
	// fetching serialises downloads and removals: two of one source at once
	// would write one file twice.
	fetching sync.Mutex

	// mu guards what follows: the search over the symbols kept, read on the
	// first search that needs it, in the background, and kept until a
	// download or a removal changes what is kept (gen).
	mu      sync.Mutex
	search  *mibindex.SymbolSearch
	gen     int
	reading int // the gen being read, plus one; 0 when none is
	// offers are the sizes the release of the index answering gives each
	// source's symbols, read once per release (offersTag).
	offers    map[string]int64
	offersTag string
}

// symbolsChanged is the event telling the renderer the symbols kept were
// read, so that a search that answered while they were can be asked again.
const symbolsChanged = "mib:symbols"

// symbolSearch is the search over the symbols kept: nil while it is being
// read, which this starts when start says to and nothing reads it already.
// The renderer is told by symbolsChanged when it is ready.
func (a *App) symbolSearch(start bool) *mibindex.SymbolSearch {
	st := &a.symbols
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.search != nil || !start || st.reading == st.gen+1 {
		return st.search
	}
	st.reading = st.gen + 1 // +1, so that the zero state reads nothing
	go a.readSymbolSearch(st.gen)
	return nil
}

// readSymbolSearch reads the symbols kept, checked as every read checks
// them, into a search, and keeps it unless a download or a removal came
// between. Measured over the four sources: 6.6 s and 300 MB at peak, 79 MB
// held.
func (a *App) readSymbolSearch(gen int) {
	start := time.Now()
	b := mibindex.NewSymbolSearchBuilder()
	if h, err := a.heldMibIndex(); err == nil {
		for _, src := range h.header.Sources {
			state, data := a.readSymbols(src.ID, src.ID, h.header.Built)
			if state.State != symbolsKept {
				continue
			}
			if err := b.Source(src.ID); err != nil {
				log.Printf("MIB index: the symbols of %s: %v", src.ID, err)
				continue
			}
			// Signed, so read without an error when they were published: a
			// failure here leaves what was read before it.
			if _, err := mibindex.ReadSymbols(bytes.NewReader(data), b.Add); err != nil {
				log.Printf("MIB index: the symbols of %s: %v", src.ID, err)
			}
		}
	}
	search := b.Build()
	st := &a.symbols
	st.mu.Lock()
	kept := st.gen == gen
	if kept {
		st.search = search
	}
	if st.reading == gen+1 {
		st.reading = 0
	}
	st.mu.Unlock()
	if kept {
		log.Printf("MIB index: read %d symbols of %v in %v", search.Len(), search.Sources(), time.Since(start).Round(time.Millisecond))
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, symbolsChanged)
		}
	}
}

// dropSymbolSearch forgets the search: what is kept changed.
func (a *App) dropSymbolSearch() {
	st := &a.symbols
	st.mu.Lock()
	st.gen++
	st.search = nil
	st.mu.Unlock()
}

// symbolsOnDisk are the sources of the index answering with a file of
// symbols here, checked or not: what decides whether a search has anything
// to read, without reading it.
func (a *App) symbolsOnDisk() []string {
	h, err := a.heldMibIndex()
	if err != nil {
		return nil
	}
	var out []string
	for _, src := range h.header.Sources {
		if data, _ := a.symbolsPaths(src.ID); fileExists(data) {
			out = append(out, src.ID)
		}
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// MibSymbolsOffers is the size of each source's symbols in the release of
// the index answering, by source: what a download costs, said before it is
// asked for. One request to the release's description, kept for that
// release; nothing is downloaded.
func (a *App) MibSymbolsOffers() (map[string]int64, error) {
	h, err := a.heldMibIndex()
	if err != nil {
		return nil, err
	}
	tag := mibindex.ReleaseTag(h.header.Built)
	st := &a.symbols
	st.mu.Lock()
	if st.offersTag == tag {
		defer st.mu.Unlock()
		return maps.Clone(st.offers), nil
	}
	st.mu.Unlock()
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rel, err := mibindex.DescribeRelease(ctx, a.workshop.client, cmp.Or(a.workshop.releaseByTag, mibindex.ReleaseByTag)+tag)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, src := range h.header.Sources {
		for _, asset := range rel.Assets {
			if asset.Name == mibindex.SymbolsAsset(src.ID) {
				out[src.ID] = asset.Size
			}
		}
	}
	st.mu.Lock()
	st.offers, st.offersTag = out, tag
	st.mu.Unlock()
	return maps.Clone(out), nil
}

// MibSymbolsState is one source's symbols, for the settings and the Library.
type MibSymbolsState struct {
	Source string `json:"source"`
	Name   string `json:"name"`
	// State is absent, kept, setAside or unpublished.
	State string `json:"state"`
	// Built is when the index they were built with was, RFC 3339; Older
	// says that is not the index answering, whose symbols may differ.
	Built string `json:"built,omitempty"`
	Older bool   `json:"older,omitempty"`
	// Size is the file's, compressed, as it is kept.
	Size int64 `json:"size,omitempty"`
	// Modules and Symbols are how many the file holds, when it was read
	// whole: as it arrives.
	Modules int `json:"modules,omitempty"`
	Symbols int `json:"symbols,omitempty"`
	// Problem says why symbols on disk are set aside.
	Problem string `json:"problem,omitempty"`
}

func (a *App) mibSymbolsDir() string {
	return filepath.Join(a.mibIndexDir(), symbolsDirName)
}

// symbolsPaths are where a source's symbols and their signature are kept. The
// source is one the index answering names, which a source ID's syntax keeps a
// plain file name.
func (a *App) symbolsPaths(source string) (data, sig string) {
	data = filepath.Join(a.mibSymbolsDir(), mibindex.SymbolsAsset(source))
	return data, data + ".sig"
}

// indexSource is the source of the index answering named id, with the name
// SnmpLens gives it.
func (a *App) indexSource(id string) (*heldIndex, string, error) {
	h, err := a.heldMibIndex()
	if err != nil {
		return nil, "", err
	}
	for _, s := range h.header.Sources {
		if s.ID == id {
			return h, cmp.Or(sourceNames()[id], id), nil
		}
	}
	return nil, "", fmt.Errorf("the MIB index has no source %q", id)
}

// readSymbols is a source's symbols as they are on disk, checked against
// their signature and read up to their header: what the settings need, at
// the cost of a signature check (about 20 ms for pysnmp's 8 MB).
func (a *App) readSymbols(source, name string, indexBuilt time.Time) (MibSymbolsState, []byte) {
	out := MibSymbolsState{Source: source, Name: name, State: symbolsAbsent}
	dataPath, sigPath := a.symbolsPaths(source)
	data, err := os.ReadFile(dataPath)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	setAside := func(err error) (MibSymbolsState, []byte) {
		out.State, out.Problem = symbolsSetAside, err.Error()
		return out, nil
	}
	if err != nil {
		return setAside(err)
	}
	out.Size = int64(len(data))
	sig, err := os.ReadFile(sigPath)
	if err != nil {
		return setAside(err)
	}
	if err := mibindex.Verify(data, sig, a.workshop.keys...); err != nil {
		return setAside(err)
	}
	head, err := mibindex.SymbolsHeader(data)
	if err != nil {
		return setAside(err)
	}
	if head.Source.ID != source {
		return setAside(fmt.Errorf("the symbols of %s, kept as %s's", head.Source.ID, source))
	}
	out.State = symbolsKept
	out.Built = head.Built.Format(time.RFC3339)
	out.Older = !head.Built.Equal(indexBuilt)
	return out, data
}

// MibSymbolsSources says, for each source of the index answering in the
// index's order, whether its symbols are here. It reads nothing from the
// network.
func (a *App) MibSymbolsSources() ([]MibSymbolsState, error) {
	h, err := a.heldMibIndex()
	if err != nil {
		return nil, err
	}
	names := sourceNames()
	out := make([]MibSymbolsState, 0, len(h.header.Sources))
	for _, s := range h.header.Sources {
		state, _ := a.readSymbols(s.ID, cmp.Or(names[s.ID], s.ID), h.header.Built)
		out = append(out, state)
	}
	return out, nil
}

// MibSymbolsFetch downloads a source's symbols from the release of the index
// answering, checks their signature against the index's key, reads them
// whole, and keeps them. A release published before the symbols has none,
// which is said (unpublished) rather than failed: a newer index has them.
func (a *App) MibSymbolsFetch(source string) (MibSymbolsState, error) {
	a.symbols.fetching.Lock()
	defer a.symbols.fetching.Unlock()
	h, name, err := a.indexSource(source)
	if err != nil {
		return MibSymbolsState{}, err
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, mibSymbolsTimeout)
	defer cancel()
	api := cmp.Or(a.workshop.releaseByTag, mibindex.ReleaseByTag) + mibindex.ReleaseTag(h.header.Built)
	rel, err := mibindex.FetchSymbols(ctx, a.workshop.client, api, source, h.header.Built, a.workshop.keys...)
	if errors.Is(err, mibindex.ErrNoSymbols) {
		state, _ := a.readSymbols(source, name, h.header.Built)
		if state.State == symbolsAbsent {
			state.State = symbolsUnpublished
		}
		return state, nil
	}
	if err != nil {
		return MibSymbolsState{}, err
	}
	if err := os.MkdirAll(a.mibSymbolsDir(), 0o755); err != nil {
		return MibSymbolsState{}, err
	}
	// The signature last, as the index's: a crash between the two leaves
	// symbols their signature does not match, set aside when next read.
	dataPath, sigPath := a.symbolsPaths(source)
	if err := writeFileAtomic(dataPath, rel.Data); err != nil {
		return MibSymbolsState{}, err
	}
	if err := writeFileAtomic(sigPath, rel.Signature); err != nil {
		return MibSymbolsState{}, err
	}
	a.dropSymbolSearch()
	log.Printf("MIB index: took the symbols of %s from %s, %d in %d modules", source, rel.Tag, rel.Count, rel.Modules)
	return MibSymbolsState{
		Source: source, Name: name, State: symbolsKept, Built: rel.Header.Built.Format(time.RFC3339),
		Size: int64(len(rel.Data)), Modules: rel.Modules, Symbols: rel.Count,
	}, nil
}

// MibSymbolsRemove deletes a source's symbols, set aside or not.
func (a *App) MibSymbolsRemove(source string) (MibSymbolsState, error) {
	a.symbols.fetching.Lock()
	defer a.symbols.fetching.Unlock()
	h, name, err := a.indexSource(source)
	if err != nil {
		return MibSymbolsState{}, err
	}
	dataPath, sigPath := a.symbolsPaths(source)
	defer a.dropSymbolSearch()
	for _, p := range []string{dataPath, sigPath} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return MibSymbolsState{}, err
		}
	}
	state, _ := a.readSymbols(source, name, h.header.Built)
	return state, nil
}
