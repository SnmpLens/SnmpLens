package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibfetch"
	"SnmpLens/pkg/mibindex"
)

// The MIB Workshop (design/mib-workshop.md): which module defines an OID, from
// the index this build carries, and fetching that module with what it
// imports.
//
// Finding is local: the index answers on this machine, and no OID of the
// person's network leaves it. Fetching asks a source's host for public files
// by their path at the commit the index was built from, checks each against
// the index's size and SHA-256, and hands them to the import as a dropped
// file is handed: the gate, a module stored once under its own name, the
// report.

// maxCandidates bounds the modules a finding offers. The deepest come first,
// and past a few the rest start at the top of the tree: modules of old
// collections that define enterprises or mib-2 over again.
const maxCandidates = 20

// fetchTimeout bounds one fetch: a module and its imports, a few files at once.
const fetchTimeout = 3 * time.Minute

// workshopState is the index and the fetcher. Every hook left nil means the
// real thing — the index this build carries or a newer one downloaded,
// SnmpLens/mib-index's releases, raw.githubusercontent.com — and the tests
// set them.
type workshopState struct {
	// fetching serialises fetches: two at once would import into one folder.
	fetching sync.Mutex
	// lookup replaces the index held, whole.
	lookup  func() (*mibindex.Lookup, error)
	fetcher *mibfetch.Fetcher

	// indexMu guards index, the index answering (mibsources.go); updating
	// serialises updates.
	indexMu  sync.Mutex
	index    *heldIndex
	updating sync.Mutex
	// embedded, keys, release, releaseByTag and client replace the index
	// this build carries, the keys it trusts, the latest release it reads,
	// where a release is described by its tag, and the client reading them.
	embedded     func() (data, signature []byte)
	keys         []string
	release      string
	releaseByTag string
	client       *http.Client
}

func (a *App) mibIndex() (*mibindex.Lookup, error) {
	if a.workshop.lookup != nil {
		return a.workshop.lookup()
	}
	h, err := a.heldMibIndex()
	if err != nil {
		return nil, err
	}
	return h.lookup()
}

// MibFinding answers "which module defines this OID".
type MibFinding struct {
	OID string `json:"oid"`
	// Named is what the loaded MIBs name the OID after, and At that node's
	// OID: a module worth fetching starts deeper than At.
	Named string `json:"named"`
	At    string `json:"at"`
	// IndexBuilt is when the index answering was built, RFC 3339.
	IndexBuilt string `json:"indexBuilt"`
	// Candidates are the modules that start on the OID's path below At, the
	// deepest start first; empty, no source asked defines anything deeper
	// than what is loaded.
	Candidates []MibCandidate `json:"candidates"`
	// Asked is how many sources were asked: none, when every one is switched
	// off.
	Asked int `json:"asked"`
}

// MibCandidate is a module that may define an OID.
type MibCandidate struct {
	Module string `json:"module"`
	// Source is the source whose copy is offered, and SourceName its name.
	Source     string `json:"source"`
	SourceName string `json:"sourceName"`
	// Subtree is where the module's definitions on the OID's path start.
	Subtree string `json:"subtree"`
	// Deepest marks the candidates whose start is the deepest: the likeliest
	// to define the OID itself. Only a load says how deep a module goes.
	Deepest bool `json:"deepest"`
	// Errors is how many errors the engine found in the copy offered.
	Errors int `json:"errors"`
	// Also names the other sources holding a module of that name.
	Also []string `json:"also,omitempty"`
	// InLibrary: a file of the library declares the module, and the loaded
	// MIBs do not name the OID by it. It is switched on, not fetched.
	InLibrary bool `json:"inLibrary,omitempty"`
}

// MibIndexFind says which modules may define an OID, from the index alone,
// asking the sources the person switched on, in their order.
func (a *App) MibIndexFind(oid string, prefs MibSourcePrefs) (MibFinding, error) {
	arcs, err := mibindex.ParseOID(oid)
	if err != nil {
		return MibFinding{}, fmt.Errorf("%q is not an OID: %w", oid, err)
	}
	l, err := a.mibIndex()
	if err != nil {
		return MibFinding{}, err
	}
	out := MibFinding{OID: mibindex.FormatOID(arcs), IndexBuilt: l.Index.Built.Format(time.RFC3339), Candidates: []MibCandidate{}}
	depth := 0
	if a.mibService != nil {
		out.Named, out.At = a.mibService.NamedAt(out.OID)
		if at, err := mibindex.ParseOID(out.At); err == nil {
			depth = len(at)
		}
	}
	var library map[string]bool
	if a.mibService != nil {
		library = a.mibService.LibraryModules()
	}
	names := sourceNames()
	asked := prefs.asked(l.Index)
	out.Asked = len(asked)
	deepest := 0
	for _, m := range l.Under(arcs, asked) {
		if m.Depth <= depth || mib.EngineCarries(m.Name) {
			continue
		}
		if deepest == 0 {
			deepest = m.Depth
		}
		var also []string
		for _, id := range m.Also {
			also = append(also, cmp.Or(names[id], id))
		}
		out.Candidates = append(out.Candidates, MibCandidate{
			Module: m.Name, Source: m.Source, SourceName: cmp.Or(names[m.Source], m.Source), Subtree: m.Subtree,
			Deepest: m.Depth == deepest, Errors: m.Errors, Also: also, InLibrary: library[m.Name],
		})
		if len(out.Candidates) == maxCandidates {
			break
		}
	}
	return out, nil
}

func sourceNames() map[string]string {
	out := map[string]string{}
	for _, s := range mibindex.Sources() {
		out[s.ID] = s.Name
	}
	return out
}

// MibFetched is one file a fetch brought.
type MibFetched struct {
	Module string `json:"module"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
}

// MibFetchResult is what fetching a module did.
type MibFetchResult struct {
	Module string `json:"module"`
	Source string `json:"source"`
	// Fetched are the files fetched and checked: the module, then what it
	// imports that the library lacks.
	Fetched []MibFetched `json:"fetched"`
	// Missing are imports no source holds; the load will say what they cost.
	Missing []string `json:"missing,omitempty"`
	// Problem is a file that could not be fetched, or was not the file the
	// index names. Then nothing was imported.
	Problem *mibfetch.Problem `json:"problem,omitempty"`
	// Imported is the import of what was fetched, one result per file, as
	// ImportMibFiles reports a drop.
	Imported []MibImportResult `json:"imported"`
}

// MibIndexFetch fetches a source's copy of a module, with every module it
// imports that the library lacks, and imports them. Nothing comes from a
// source switched off.
func (a *App) MibIndexFetch(source, module string, prefs MibSourcePrefs) (MibFetchResult, error) {
	a.workshop.fetching.Lock()
	defer a.workshop.fetching.Unlock()

	out := MibFetchResult{Module: module, Source: source, Fetched: []MibFetched{}, Imported: []MibImportResult{}}
	l, err := a.mibIndex()
	if err != nil {
		return out, err
	}
	root, ok := l.Module(source, module)
	if !ok {
		return out, fmt.Errorf("the index has no %s in %s", module, source)
	}
	if mib.EngineCarries(module) {
		return out, fmt.Errorf("%s comes with the MIB engine, and is never fetched", module)
	}
	asked := prefs.asked(l.Index)
	if !slices.Contains(asked, source) {
		return out, fmt.Errorf("%s is switched off in the MIB settings", cmp.Or(sourceNames()[source], source))
	}
	library := a.mibService.LibraryModules()
	if library[module] {
		return out, fmt.Errorf("%s is in the library already: switch it on in the MIB settings", module)
	}
	held := func(m string) bool { return library[m] || mib.EngineCarries(m) }
	modules, missing, err := l.Closure(root, held, asked)
	if err != nil {
		return out, err
	}
	out.Missing = missing

	fetcher := a.workshop.fetcher
	if fetcher == nil {
		fetcher = mibfetch.New()
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	files, err := fetcher.Fetch(ctx, l, modules)
	var problem *mibfetch.Problem
	if errors.As(err, &problem) {
		log.Printf("MibIndexFetch %s from %s: %v", module, source, problem)
		out.Problem = problem
		return out, nil
	}
	if err != nil {
		return out, err
	}

	// Staged beside the MIB folder, never in it, and handed to the import
	// by path, as a drop is.
	tmpRoot := filepath.Join(filepath.Dir(a.persistentMibDir), mibTempDirName)
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		return out, err
	}
	stage, err := os.MkdirTemp(tmpRoot, "fetch-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(stage)
	paths := make([]string, 0, len(files))
	for _, f := range files {
		// A module name is [A-Za-z][A-Za-z0-9_-]*, which the index checked:
		// a file name on every system.
		p := filepath.Join(stage, f.Module.Name)
		if err := os.WriteFile(p, f.Data, 0o644); err != nil {
			return out, err
		}
		paths = append(paths, p)
		out.Fetched = append(out.Fetched, MibFetched{Module: f.Module.Name, Source: f.Module.Source, Path: f.Module.Path, Size: f.Module.Size})
	}
	imported := a.ImportMibFiles(paths)
	for i := range imported {
		// The file as its source holds it; the staged copy is gone.
		imported[i].FileName = files[i].Module.Source + ": " + files[i].Module.Path
		imported[i].Source = ""
	}
	out.Imported = imported
	log.Printf("MibIndexFetch %s from %s: %d files", module, source, len(files))
	return out, nil
}
