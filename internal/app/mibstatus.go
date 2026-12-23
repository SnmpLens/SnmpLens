package app

import (
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/mib"
)

// Every MIB file's verdict (pkg/mib/verdict.go), for the editor's file list,
// the MIB settings and the import report alike.
//
// The verdict joins what the last load did with a file and what the editor's
// analysis finds in it. Both halves used to reach the renderer separately and
// be joined there, by each screen for itself: the editor's list marked a file
// in error while the MIB settings counted it loaded, and the file open in the
// editor was judged by a quick syntax check until its full analysis answered.
// They are joined here now, once, and every screen reads the same answer.
//
// The analyses are cached per file by size and modification time, and dropped
// whole when the loaded set of modules changes, since an import that was
// missing may now be satisfied. A directory of a hundred vendor MIBs costs a
// second or two the first time and nothing after.

// MibFileStatus is one file's verdict.
type MibFileStatus struct {
	Name string `json:"name"`
	// Loaded is whether the last load included the file. The MIB settings list
	// those; the editor's list shows every file in the directory.
	Loaded  bool        `json:"loaded"`
	Verdict mib.Verdict `json:"verdict"`
	// Duplicate is set when another file declaring the same module was loaded
	// instead. The settings do not count it as failed: nothing is missing, and
	// a collection with a folder per release has one for every release but the
	// last.
	Duplicate bool `json:"duplicate,omitempty"`
}

type mibAnalysisEntry struct {
	size    int64
	modTime time.Time
	diags   []mib.Diagnostic
}

type mibStatusCache struct {
	mu        sync.Mutex
	catalogue string
	entries   map[string]mibAnalysisEntry
	// loads is what the last load did with each file, by file name.
	loads map[string]mib.MibLoadResult
	// muted is the rules whose findings the verdicts leave out (pkg/mib/mute.go).
	muted map[string]bool
}

// rememberLoads keeps what a load did, for the verdicts that follow it.
func (c *mibStatusCache) rememberLoads(results []mib.MibLoadResult) {
	loads := make(map[string]mib.MibLoadResult, len(results))
	for _, r := range results {
		loads[r.FileName] = r
	}
	c.mu.Lock()
	c.loads = loads
	c.mu.Unlock()
}

func (c *mibStatusCache) load(name string) (mib.MibLoadResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.loads[name]
	return r, ok
}

func (c *mibStatusCache) mutedRules() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.muted
}

// MibEditorSetMutedRules sets the rules whose findings the verdicts leave out,
// and answers with the ones taken: only advice may be muted, never an error
// (pkg/mib/mute.go). The renderer keeps the choice, per viewer, and gives it
// again at every start.
func (a *App) MibEditorSetMutedRules(codes []string) []string {
	muted := map[string]bool{}
	taken := []string{}
	for _, c := range codes {
		if mib.Mutable(c) && !muted[c] {
			muted[c] = true
			taken = append(taken, c)
		}
	}
	sort.Strings(taken)
	a.mibStatuses.mu.Lock()
	a.mibStatuses.muted = muted
	a.mibStatuses.mu.Unlock()
	return taken
}

// MibFileStatuses gives the verdict on every file in the MIB directory, and on
// every file the last load read from anywhere else.
func (a *App) MibFileStatuses() []MibFileStatus { return a.mibFileStatuses(nil) }

// mibFileStatuses is MibFileStatuses for the files named alone, the same
// verdicts for the price of those files; nil is every file.
func (a *App) mibFileStatuses(only map[string]bool) []MibFileStatus {
	left := func(name string) bool { return only != nil && !only[name] }
	names, err := mib.ListMibFiles(a.persistentMibDir)
	if err != nil {
		names = nil
	}
	cat := mib.Symbols()
	key := strings.Join(cat.Modules, "\x00")

	// The analyses run outside the lock: the first pass over a large directory
	// takes seconds, and the editor judges the buffer being typed through the
	// same cache on every pause.
	c := &a.mibStatuses
	c.mu.Lock()
	if c.entries == nil || c.catalogue != key {
		c.entries = map[string]mibAnalysisEntry{}
		c.catalogue = key
	}
	known := make(map[string]mibAnalysisEntry, len(c.entries))
	for name, e := range c.entries {
		known[name] = e
	}
	loads, muted := c.loads, c.muted
	c.mu.Unlock()

	out := make([]MibFileStatus, 0, len(names)+len(loads))
	fresh := make(map[string]mibAnalysisEntry, len(names))
	// analysed is a file's analysis, from the cache while the file is the
	// one analysed. Names are unique across the library, the added folders'
	// files included: one an earlier folder holds is shadowed, not loaded.
	analysed := func(name, path string) (mibAnalysisEntry, bool) {
		info, err := os.Stat(path)
		if err != nil {
			return mibAnalysisEntry{}, false
		}
		e, ok := known[name]
		if !ok || e.size != info.Size() || !e.modTime.Equal(info.ModTime()) {
			raw, err := os.ReadFile(path)
			if err != nil {
				return mibAnalysisEntry{}, false
			}
			content, _, _ := mib.DecodeSource(raw)
			e = mibAnalysisEntry{size: info.Size(), modTime: info.ModTime(),
				diags: mib.AnalyseAll(content, cat).Diagnostics}
		}
		fresh[name] = e
		return e, true
	}
	for _, name := range names {
		if left(name) {
			continue
		}
		path, err := mib.SafeMibPath(a.persistentMibDir, name)
		if err != nil {
			continue
		}
		e, ok := analysed(name, path)
		if !ok {
			continue
		}
		status := MibFileStatus{Name: name, Verdict: mib.JudgeMuted(nil, e.diags, muted)}
		if load, ok := loads[name]; ok {
			status.Loaded, status.Duplicate = true, load.IsDuplicate()
			status.Verdict = mib.JudgeMuted(&load, e.diags, muted)
		}
		out = append(out, status)
	}
	// A file loaded from a folder added in the settings is judged like the
	// others, read from where it is (pkg/mib/library.go) and cached as they
	// are; by its load alone when it cannot be read. The library is read once
	// for all of them: FilePath per file read it again each time, and with the
	// analysis left uncached, a folder of 1 459 MIBs took minutes at every call.
	var elsewhere []string
	for name := range loads {
		if _, ok := fresh[name]; !ok && !left(name) {
			elsewhere = append(elsewhere, name)
		}
	}
	sort.Strings(elsewhere)
	paths := map[string]string{}
	if len(elsewhere) > 0 {
		for _, f := range a.mibService.Files() {
			paths[f.Name] = f.Path
		}
	}
	for _, name := range elsewhere {
		load := loads[name]
		var diags []mib.Diagnostic
		if path, ok := paths[name]; ok {
			if e, ok := analysed(name, path); ok {
				diags = e.diags
			}
		}
		out = append(out, MibFileStatus{Name: name, Loaded: true, Duplicate: load.IsDuplicate(), Verdict: mib.JudgeMuted(&load, diags, muted)})
	}

	c.mu.Lock()
	// Files that are gone take their entries with them; a catalogue that moved
	// on meanwhile makes these analyses stale, and they are not kept. The
	// files left out keep theirs.
	if c.catalogue == key {
		if only != nil {
			for name, e := range c.entries {
				if _, ok := fresh[name]; !ok {
					fresh[name] = e
				}
			}
		}
		c.entries = fresh
	}
	c.mu.Unlock()
	return out
}

// judgeBuffer is the verdict on text being edited as the directory's file
// name, from its analysis.
//
// The last load speaks for the file as it is ON DISK. While the buffer is that
// text, the load counts in full: a module the engine read nothing of is failed whatever the
// analysis thinks of it. Once the buffer differs, the load describes another
// text and only the analysis does — except a refusal because another file holds
// the module, which no edit of this text undoes.
func (a *App) judgeBuffer(name, content string, an mib.Analysis) mib.Verdict {
	muted := a.mibStatuses.mutedRules()
	if name == "" {
		return mib.JudgeMuted(nil, an.Diagnostics, muted)
	}
	load, ok := a.mibStatuses.load(name)
	if ok && (load.IsDuplicate() || a.isOnDisk(name, content)) {
		return mib.JudgeMuted(&load, an.Diagnostics, muted)
	}
	return mib.JudgeMuted(nil, an.Diagnostics, muted)
}

// isOnDisk is whether content is the directory's file name as it reads now.
func (a *App) isOnDisk(name, content string) bool {
	path, err := a.resolveMibPath(name)
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	disk, _, _ := mib.DecodeSource(raw)
	return disk == content
}

// analyseAs is the editor's analysis of content, judged as the directory's
// file name ("" for a file from elsewhere).
func (a *App) analyseAs(name, content string) mib.Analysis {
	an := mib.AnalyseAll(content, mib.Symbols())
	an.Verdict = a.judgeBuffer(name, content, an)
	return an
}
