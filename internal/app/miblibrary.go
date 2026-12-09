package app

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibindex"
)

// The MIB Library (design/mib-library.md): one list of MODULES — those the
// library holds and those the index offers — each with its state. The tree
// beside every tab shows objects; nothing else describes a module as a whole.
//
// A module's state is read from what Go already decides about it: the
// verdict on its file (MibFileStatuses), the dependency graph (Present,
// Loaded, BuiltIn) and the index. Nothing here judges a file again: the
// screens that list files and this one must never disagree about one.

// The states a module of the Library is in.
const (
	// libraryLoaded: its file is in the last load, and the module with it.
	libraryLoaded = "loaded"
	// libraryError: loaded, past errors — something of it is missing.
	libraryError = "error"
	// libraryFailed: its file is in the last load, and nothing of it loaded.
	libraryFailed = "failed"
	// libraryOff: a file of the library declares it, switched off.
	libraryOff = "off"
	// libraryBuiltIn: the MIB engine carries it, from no file.
	libraryBuiltIn = "builtin"
	// libraryIndex: no file of the library declares it, and a source the
	// person asks holds it.
	libraryIndex = "index"
	// libraryMissing: a module of the library imports it, no file declares
	// it, and no source asked holds it.
	libraryMissing = "missing"
)

// Bounds of one page of the Library.
const (
	libraryPageDefault = 100
	libraryPageMax     = 500
)

// MibLibraryQuery is a search of the Library.
type MibLibraryQuery struct {
	// Text is part of a module's name, matched whatever its case; or an OID,
	// for the modules that define something on its path.
	Text string `json:"text"`
	// State keeps one state; "" keeps every one.
	State string `json:"state"`
	// Source keeps the modules a source holds, by its ID; "" keeps all.
	Source string `json:"source"`
	// Vendor keeps the modules whose vendor's name contains it, whatever its
	// case; "" keeps all.
	Vendor string `json:"vendor"`
	// Index adds the modules the library lacks and the index offers.
	Index  bool `json:"index"`
	Offset int  `json:"offset"`
	// Limit is the page's size: libraryPageDefault when 0, at most
	// libraryPageMax.
	Limit int `json:"limit"`
}

// MibLibraryPage is one page of a search.
type MibLibraryPage struct {
	Rows []MibLibraryRow `json:"rows"`
	// Total is how many modules the search found, every filter applied.
	Total int `json:"total"`
	// Counts are how many it found in each state, before the state filter:
	// what each choice of that filter would give.
	Counts map[string]int `json:"counts"`
	// OID is the query read as an OID; "" when it was read as a name.
	OID string `json:"oid,omitempty"`
	// IndexBuilt is when the index answering was built, RFC 3339; "" when it
	// could not be read.
	IndexBuilt string `json:"indexBuilt,omitempty"`
	// Asked is how many of the index's sources the search asked.
	Asked int `json:"asked"`
}

// MibLibraryRow is one module.
type MibLibraryRow struct {
	Module string `json:"module"`
	State  string `json:"state"`
	// File is the file of the library that is the module, and Folder where
	// it is: what switching it on or off names. Others are the other files
	// declaring the module, which the load leaves out.
	File   string   `json:"file,omitempty"`
	Folder string   `json:"folder,omitempty"`
	Others []string `json:"others,omitempty"`
	// Verdict is the one every screen shows for File.
	Verdict *mib.Verdict `json:"verdict,omitempty"`
	// Root is where the module sits in the tree: the loaded module's root,
	// else where the index's preferred copy starts.
	Root string `json:"root,omitempty"`
	// Vendor is who Root belongs to under enterprises; "" for the IETF's,
	// the IEEE's and the rest.
	Vendor string `json:"vendor,omitempty"`
	// ImportedBy is how many modules of the library import it.
	ImportedBy int `json:"importedBy"`
	// Copies are the copies the sources asked hold, the preferred first:
	// none for a module the engine carries, which is never fetched.
	Copies []MibIndexCopy `json:"copies"`
}

// MibIndexCopy is one source's copy of a module.
type MibIndexCopy struct {
	Source     string `json:"source"`
	SourceName string `json:"sourceName"`
	Path       string `json:"path"`
	// Errors is how many errors the engine found in that copy.
	Errors int `json:"errors"`
}

// MibModuleInfo is what the Library shows of one module.
type MibModuleInfo struct {
	Row MibLibraryRow `json:"row"`
	// Identity is what a loaded module says of itself.
	Identity *mib.ModuleIdentity `json:"identity,omitempty"`
	// Imports are what it imports: its file's, else the preferred copy's.
	Imports []string `json:"imports"`
	// ImportedBy are the modules of the library importing it.
	ImportedBy []string `json:"importedBy"`
	// Subtrees are where the preferred copy's definitions start.
	Subtrees []string `json:"subtrees"`
}

// libraryOIDQuery is a query read as an OID: dotted numbers, two arcs at
// least, as a walk writes them.
var libraryOIDQuery = regexp.MustCompile(`^\.?[0-9]+(\.[0-9]+)+$`)

// librarySnapshot is what one search reads, read once.
type librarySnapshot struct {
	graph    map[string]mib.GraphNode
	statuses map[string]MibFileStatus
	files    map[string][]string
	// paths are where the library's files are, read once (FilePaths).
	paths map[string]string
	// lookup is nil when the index cannot be read: the library is still
	// listed.
	lookup  *mibindex.Lookup
	asked   []string
	sources map[string]string
}

func (a *App) librarySnapshot(prefs MibSourcePrefs, needIndex bool) (*librarySnapshot, error) {
	if a.mibService == nil {
		return nil, errors.New("the MIBs are not loaded yet")
	}
	nodes, err := a.mibService.ModuleGraph()
	if err != nil {
		return nil, err
	}
	s := &librarySnapshot{
		graph:    make(map[string]mib.GraphNode, len(nodes)),
		statuses: map[string]MibFileStatus{},
		files:    a.mibService.ModuleFiles(),
		paths:    a.mibService.FilePaths(),
		sources:  sourceNames(),
	}
	for _, n := range nodes {
		s.graph[n.Module] = n
	}
	for _, st := range a.MibFileStatuses() {
		s.statuses[st.Name] = st
	}
	l, err := a.mibIndex()
	if err != nil && needIndex {
		return nil, err
	}
	if err == nil {
		s.lookup = l
		s.asked = prefs.asked(l.Index)
	}
	return s, nil
}

// row describes a module, and says false for one neither the library nor
// the sources asked know.
func (s *librarySnapshot) row(svc *mib.Service, module string) (MibLibraryRow, bool) {
	r := MibLibraryRow{Module: module, Copies: []MibIndexCopy{}}
	carried := mib.EngineCarries(module)
	var preferred *mibindex.Module
	if s.lookup != nil && !carried {
		for i, c := range s.lookup.Copies(module, s.asked) {
			if i == 0 {
				preferred = &c
			}
			r.Copies = append(r.Copies, MibIndexCopy{Source: c.Source, SourceName: cmp.Or(s.sources[c.Source], c.Source), Path: c.Path, Errors: c.Errors})
		}
	}

	n, inGraph := s.graph[module]
	switch {
	case inGraph && n.Present:
		r.File = n.File
		if path, ok := s.paths[n.File]; ok {
			r.Folder = filepath.Dir(path)
		}
		for _, f := range s.files[module] {
			if f != n.File {
				r.Others = append(r.Others, f)
			}
		}
		st, ok := s.statuses[n.File]
		if ok {
			v := st.Verdict
			r.Verdict = &v
		}
		switch {
		case !ok || !st.Loaded:
			r.State = libraryOff
		case st.Verdict.Level == mib.VerdictFailed:
			r.State = libraryFailed
		case st.Verdict.Level == mib.VerdictError:
			r.State = libraryError
		default:
			r.State = libraryLoaded
		}
	case carried || (inGraph && n.BuiltIn):
		r.State = libraryBuiltIn
	case preferred != nil:
		r.State = libraryIndex
	case inGraph:
		r.State = libraryMissing
	default:
		return r, false
	}
	if inGraph {
		r.ImportedBy = len(n.ImportedBy)
	}

	switch r.State {
	case libraryLoaded, libraryError, libraryBuiltIn:
		r.Root = svc.ModuleRoot(module)
	}
	if r.Root == "" && preferred != nil && len(preferred.Subtrees) > 0 {
		r.Root = preferred.Subtrees[0]
	}
	r.Vendor = enterprise.Vendor(r.Root)
	return r, true
}

// MibLibrarySearch answers one page of the Library: the modules the query
// names, the library's and, when asked, the index's, each with its state.
// The sources asked are the person's (Settings → MIB → Sources), as for the
// finder: a source switched off is not searched.
func (a *App) MibLibrarySearch(q MibLibraryQuery, prefs MibSourcePrefs) (MibLibraryPage, error) {
	out := MibLibraryPage{Rows: []MibLibraryRow{}, Counts: map[string]int{}}
	s, err := a.librarySnapshot(prefs, q.Index)
	if err != nil {
		return out, err
	}
	if s.lookup != nil {
		out.IndexBuilt = s.lookup.Index.Built.Format(time.RFC3339)
		out.Asked = len(s.asked)
	}

	text := strings.TrimSpace(q.Text)
	var names []string
	if libraryOIDQuery.MatchString(text) {
		out.OID = strings.TrimPrefix(text, ".")
		names = a.libraryOnPath(s, out.OID)
	} else {
		names = s.libraryNamed(text, q.Index)
	}

	vendor := strings.ToLower(strings.TrimSpace(q.Vendor))
	var found []MibLibraryRow
	for _, name := range names {
		r, ok := s.row(a.mibService, name)
		if !ok {
			continue
		}
		// Without the index, a module only the index has is left out — not
		// one a module of the library imports, which is what has to be
		// fetched.
		if _, wanted := s.graph[name]; !q.Index && r.State == libraryIndex && !wanted {
			continue
		}
		if q.Source != "" && !slices.ContainsFunc(r.Copies, func(c MibIndexCopy) bool { return c.Source == q.Source }) {
			continue
		}
		if vendor != "" && !strings.Contains(strings.ToLower(r.Vendor), vendor) {
			continue
		}
		out.Counts[r.State]++
		if q.State == "" || r.State == q.State {
			found = append(found, r)
		}
	}

	out.Total = len(found)
	limit := q.Limit
	if limit <= 0 {
		limit = libraryPageDefault
	}
	limit = min(limit, libraryPageMax)
	from := min(max(q.Offset, 0), len(found))
	out.Rows = append(out.Rows, found[from:min(from+limit, len(found))]...)
	return out, nil
}

// libraryNamed lists the modules whose name contains text, whatever its case:
// the one named exactly first, then those it begins, then the rest, each part
// by name. The library's always; the index's when asked.
func (s *librarySnapshot) libraryNamed(text string, index bool) []string {
	seen := map[string]bool{}
	var all []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			all = append(all, name)
		}
	}
	for name := range s.graph {
		add(name)
	}
	if index && s.lookup != nil {
		for _, name := range s.lookup.Names(s.asked) {
			add(name)
		}
	}
	// Each name lowered once: sorting by a rank computed in the comparison
	// lowered fourteen thousand names some twenty times each.
	want := strings.ToLower(text)
	type ranked struct {
		name string
		rank int
	}
	matched := make([]ranked, 0, len(all))
	for _, name := range all {
		n := strings.ToLower(name)
		switch {
		case n == want:
			matched = append(matched, ranked{name, 0})
		case strings.HasPrefix(n, want):
			matched = append(matched, ranked{name, 1})
		case strings.Contains(n, want):
			matched = append(matched, ranked{name, 2})
		}
	}
	slices.SortFunc(matched, func(a, b ranked) int { return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(a.name, b.name)) })
	out := make([]string, len(matched))
	for i, m := range matched {
		out[i] = m.name
	}
	return out
}

// libraryOnPath lists the modules that define something on an OID's path:
// the loaded ones, deepest first, then the index's that start below where the
// loaded MIBs name the OID — the finder's answer, and for the same reason:
// past those, the modules on any path start at the top of the tree, old
// collections defining enterprises or mib-2 over again.
func (a *App) libraryOnPath(s *librarySnapshot, oid string) []string {
	out := a.mibService.ModulesOnPath(oid)
	if s.lookup == nil {
		return out
	}
	arcs, err := mibindex.ParseOID(oid)
	if err != nil {
		return out
	}
	depth := 0
	if _, at := a.mibService.NamedAt(oid); at != "" {
		if named, err := mibindex.ParseOID(at); err == nil {
			depth = len(named)
		}
	}
	for _, m := range s.lookup.Under(arcs, s.asked) {
		if m.Depth > depth && !slices.Contains(out, m.Name) {
			out = append(out, m.Name)
		}
	}
	return out
}

// MibModuleInfo describes one module for the Library's detail: its row, what
// it says of itself when it is loaded, what it imports and what imports it.
func (a *App) MibModuleInfo(module string, prefs MibSourcePrefs) (MibModuleInfo, error) {
	out := MibModuleInfo{Imports: []string{}, ImportedBy: []string{}, Subtrees: []string{}}
	s, err := a.librarySnapshot(prefs, false)
	if err != nil {
		return out, err
	}
	r, ok := s.row(a.mibService, module)
	if !ok {
		return out, fmt.Errorf("neither the library nor the sources asked hold %s", module)
	}
	out.Row = r
	if id, ok := a.mibService.ModuleIdentity(module); ok && r.State != libraryOff && r.State != libraryFailed {
		out.Identity = &id
	}
	n, inGraph := s.graph[module]
	if inGraph {
		out.ImportedBy = append(out.ImportedBy, n.ImportedBy...)
		slices.Sort(out.ImportedBy)
	}
	var preferred *mibindex.Module
	if s.lookup != nil && len(r.Copies) > 0 {
		if m, ok := s.lookup.Module(r.Copies[0].Source, module); ok {
			preferred = &m
		}
	}
	switch {
	case inGraph && n.Present:
		out.Imports = append(out.Imports, n.Imports...)
	case preferred != nil:
		out.Imports = append(out.Imports, preferred.Imports...)
	}
	if preferred != nil {
		out.Subtrees = append(out.Subtrees, preferred.Subtrees...)
	}
	return out, nil
}
