package native

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"SnmpLens/pkg/mib"
)

// What the MIB editor's file list offers on a right-click, for what is
// selected: mibeditor/fileMenu.js, ported and held to its cases. The work is
// internal/app/mibfiles.go's; the actions are mibfileactions.go.

// fileEntry is one entry of the menu, or a line between two groups. key is
// the whole i18n key, args its values; reason says why an entry that is off
// is off, an i18n key too.
type fileEntry struct {
	action string
	key    string
	args   []any
	icon   string
	hint   string // "F2" or "Del"
	off    bool
	reason string
	line   bool
}

// fileMenu is fileMenu: the entries for the files named, nothing when none of
// them is listed.
func fileMenu(names []string, files []mib.FileInfo, isEnabled func(string) bool, verdicts map[string]fileVerdict) []fileEntry {
	byName := map[string]mib.FileInfo{}
	for _, f := range files {
		byName[f.Name] = f
	}
	var chosen []mib.FileInfo
	for _, n := range names {
		if f, ok := byName[n]; ok {
			chosen = append(chosen, f)
		}
	}
	switch len(chosen) {
	case 0:
		return nil
	case 1:
		return groupEntries(singleFileMenu(chosen[0], files, isEnabled, verdicts))
	}
	return groupEntries(severalFilesMenu(chosen, isEnabled))
}

// changesFiles are the entries that change the MIBs, which on a server is a right apart.
var changesFiles = map[string]bool{
	"rename": true, "renameToModule": true, "duplicate": true, "delete": true, "restoreBundled": true,
	"enable": true, "disable": true, "useThisVersion": true, "restoreDeleted": true,
}

// withoutChanges is a menu for whoever may read the MIBs alone.
func withoutChanges(items []fileEntry) []fileEntry {
	var groups [][]*fileEntry
	group := []*fileEntry{}
	for _, e := range items {
		if e.line {
			groups, group = append(groups, group), nil
		} else if !changesFiles[e.action] {
			group = append(group, &e)
		}
	}
	return groupEntries(append(groups, group))
}

// listMenu is what a right-click on the list's empty space offers.
func listMenu() []fileEntry {
	return []fileEntry{
		{action: "restoreDeleted", key: "mibEditor.fileMenu.restoreDeleted", icon: "history"},
		{action: "openFolder", key: "mibEditor.fileMenu.openFolder", icon: "folder-open"},
		{action: "refresh", key: "mibEditor.fileMenu.refresh", icon: "refresh-cw"},
	}
}

func singleFileMenu(f mib.FileInfo, files []mib.FileInfo, isEnabled func(string) bool, verdicts map[string]fileVerdict) [][]*fileEntry {
	enabled := isEnabled(f.Name)
	verdict, judged := verdicts[f.Name]
	// Other files declaring the same module: versions of it, one of which
	// loads.
	versions := 0
	if f.Module != "" {
		for _, o := range files {
			if o.Name != f.Name && o.Module != "" && strings.EqualFold(o.Module, f.Module) {
				versions++
			}
		}
	}
	inTree := f.Module != "" && enabled && judged && verdict.loaded && verdict.level != "failed"
	renamedOff, deletedOff := "", ""
	if f.Bundled {
		renamedOff, deletedOff = "mibEditor.fileMenu.bundledKeepsName", "mibEditor.fileMenu.bundledStays"
	}
	named := f.Module != "" && f.Module != f.Name
	when := func(ok bool, e fileEntry) *fileEntry {
		if !ok {
			return nil
		}
		return &e
	}
	switchEntry := fileEntry{action: "enable", key: "mibEditor.fileMenu.enable", icon: "eye"}
	if enabled {
		switchEntry = fileEntry{action: "disable", key: "mibEditor.fileMenu.disable", icon: "eye-off"}
	}
	treeOff := ""
	if !inTree {
		treeOff = "mibEditor.fileMenu.notInTree"
	}
	return [][]*fileEntry{
		{
			{action: "copyName", key: "mibEditor.fileMenu.copyName", icon: "copy"},
			{action: "copyPath", key: "mibEditor.fileMenu.copyPath", icon: "route"},
			when(named, fileEntry{action: "copyModule", key: "mibEditor.fileMenu.copyModule", args: []any{"module", f.Module}, icon: "tag"}),
			{action: "reveal", key: "mibEditor.fileMenu.reveal", icon: "folder-open"},
		},
		{
			{action: "rename", key: "mibEditor.fileMenu.rename", icon: "pencil", hint: "F2", off: f.Bundled, reason: renamedOff},
			when(named && !f.Bundled, fileEntry{action: "renameToModule", key: "mibEditor.fileMenu.renameToModule", args: []any{"module", f.Module}, icon: "tag"}),
			{action: "duplicate", key: "mibEditor.fileMenu.duplicate", icon: "copy"},
			{action: "delete", key: "mibEditor.fileMenu.delete", icon: "x", hint: "Del", off: f.Bundled, reason: deletedOff},
		},
		{
			when(f.Bundled && f.Modified, fileEntry{action: "compareBundled", key: "mibEditor.fileMenu.compareBundled", icon: "layers"}),
			when(f.Bundled && f.Modified, fileEntry{action: "restoreBundled", key: "mibEditor.fileMenu.restoreBundled", icon: "history"}),
			{action: "backups", key: "mibEditor.fileMenu.backups", icon: "history"},
		},
		{
			&switchEntry,
			when(versions > 0, fileEntry{action: "useThisVersion", key: "mibEditor.fileMenu.useThisVersion", args: []any{"count", versions}, icon: "check"}),
			{action: "diagnose", key: "mibEditor.fileMenu.diagnose", icon: "bug"},
			when(f.Module != "", fileEntry{action: "showInTree", key: "mibEditor.fileMenu.showInTree", icon: "search", off: !inTree, reason: treeOff}),
		},
		{
			{action: "imports", key: "mibEditor.fileMenu.imports", icon: "route"},
			{action: "importers", key: "mibEditor.fileMenu.importers", icon: "layers"},
			{action: "export", key: "mibEditor.fileMenu.export", icon: "download"},
		},
		{
			{action: "copyProblems", key: "mibEditor.fileMenu.copyProblems", icon: "clipboard-list"},
			{action: "openAndFix", key: "mibEditor.fileMenu.openAndFix", icon: "zap"},
		},
	}
}

func severalFilesMenu(chosen []mib.FileInfo, isEnabled func(string) bool) [][]*fileEntry {
	count, deletable := len(chosen), 0
	anyOff, anyOn := false, false
	for _, f := range chosen {
		if !f.Bundled {
			deletable++
		}
		if isEnabled(f.Name) {
			anyOn = true
		} else {
			anyOff = true
		}
	}
	var enable, disable *fileEntry
	if anyOff {
		enable = &fileEntry{action: "enable", key: "mibEditor.fileMenu.enableAll", args: []any{"count", count}, icon: "eye"}
	}
	if anyOn {
		disable = &fileEntry{action: "disable", key: "mibEditor.fileMenu.disableAll", args: []any{"count", count}, icon: "eye-off"}
	}
	reason := ""
	if deletable == 0 {
		reason = "mibEditor.fileMenu.bundledStays"
	}
	return [][]*fileEntry{
		{{action: "copyName", key: "mibEditor.fileMenu.copyNames", args: []any{"count", count}, icon: "copy"}},
		{enable, disable},
		{
			{action: "export", key: "mibEditor.fileMenu.exportAll", args: []any{"count", count}, icon: "download"},
			{action: "delete", key: "mibEditor.fileMenu.deleteAll", args: []any{"count", deletable}, icon: "x", hint: "Del",
				off: deletable == 0, reason: reason},
		},
	}
}

// groupEntries is group: the groups' entries with a line between two, none
// at either end or twice in a row.
func groupEntries(groups [][]*fileEntry) []fileEntry {
	var out []fileEntry
	for _, g := range groups {
		var items []fileEntry
		for _, e := range g {
			if e != nil {
				items = append(items, *e)
			}
		}
		if len(items) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, fileEntry{line: true})
		}
		out = append(out, items...)
	}
	return out
}

// selectFiles is select: a plain click selects the file alone, Ctrl (Cmd)
// adds or removes it, Shift the range from the anchor through it, in the
// order shown.
func selectFiles(selected []string, anchor, name string, shown []string, toggle, rng bool) ([]string, string) {
	if rng && anchor != "" && slices.Contains(shown, anchor) && slices.Contains(shown, name) {
		i, j := slices.Index(shown, anchor), slices.Index(shown, name)
		if i > j {
			i, j = j, i
		}
		return slices.Clone(shown[i : j+1]), anchor
	}
	if toggle {
		next := slices.Clone(selected)
		if slices.Contains(next, name) {
			next = slices.DeleteFunc(next, func(n string) bool { return n == name })
		} else {
			next = append(next, name)
		}
		var out []string
		for _, n := range shown {
			if slices.Contains(next, n) {
				out = append(out, n)
			}
		}
		return out, name
	}
	return []string{name}, name
}

var moduleNameExtension = regexp.MustCompile(`(?i)\.(mib|my|mi2|txt)$`)

// nameForModule is nameForModule: the module's name, with the extension MIB
// files are commonly given kept.
func nameForModule(module, current string) string {
	return module + moduleNameExtension.FindString(current)
}

// copyNameFor is copyName: "IF-MIB copy", "vendor copy.txt", then numbered
// once that is taken. An extension is a dot within the last five characters,
// counted in UTF-16 units as the webview counts them.
func copyNameFor(name string, taken []string) string {
	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	dot := strings.LastIndex(name, ".")
	hasExt := dot > 0 && units(name)-units(name[:dot]) <= 5
	stem, ext := name, ""
	if hasExt {
		stem, ext = name[:dot], name[dot:]
	}
	for i := 1; ; i++ {
		n := ""
		if i > 1 {
			n = fmt.Sprintf(" %d", i)
		}
		candidate := stem + " copy" + n + ext
		if !slices.Contains(taken, candidate) {
			return candidate
		}
	}
}

// --- what a module imports, and what imports it (DepsDialog.svelte) ---------

// depItem is one row of treeFrom's tree, flattened.
type depItem struct {
	module, file, status string
	depth                int
	cycle, repeated      bool
}

// importTree is flattenTree(treeFrom(nodes, root)) less the root itself: what
// the module imports, then what those import, a cycle or a module already
// expanded marked and not descended into, twelve deep at most.
func importTree(nodes []mib.GraphNode, root string) []depItem {
	byModule := map[string]*mib.GraphNode{}
	for i := range nodes {
		byModule[nodes[i].Module] = &nodes[i]
	}
	if len(byModule) == 0 {
		return nil
	}
	const maxDepth = 12
	expanded := map[string]bool{}
	var out []depItem
	var build func(module string, path map[string]bool, depth int)
	build = func(module string, path map[string]bool, depth int) {
		n := byModule[module]
		item := depItem{module: module, depth: depth, cycle: path[module]}
		item.repeated = !item.cycle && expanded[module]
		item.status = diagStatus(n)
		if n != nil {
			item.file = n.File
		}
		out = append(out, item)
		if item.cycle || item.repeated || depth >= maxDepth {
			return
		}
		// A module nobody declares is expanded too, into nothing: met
		// again, it is a repeat.
		expanded[module] = true
		if n == nil {
			return
		}
		next := map[string]bool{module: true}
		for m := range path {
			next[m] = true
		}
		for _, dep := range n.Imports {
			build(dep, next, depth+1)
		}
	}
	build(root, map[string]bool{}, 0)
	return out[1:]
}

// importersOf is DepsDialog's importersOf: what imports the module directly,
// then what imports those, each sorted.
func importersOf(nodes []mib.GraphNode, root string) (direct, indirect []string) {
	byModule := map[string]*mib.GraphNode{}
	for i := range nodes {
		byModule[nodes[i].Module] = &nodes[i]
	}
	if n := byModule[root]; n != nil {
		direct = slices.Clone(n.ImportedBy)
	}
	slices.Sort(direct)
	seen := map[string]bool{root: true}
	for _, m := range direct {
		seen[m] = true
	}
	queue := slices.Clone(direct)
	for len(queue) > 0 {
		m := queue[0]
		queue = queue[1:]
		n := byModule[m]
		if n == nil {
			continue
		}
		for _, by := range n.ImportedBy {
			if seen[by] {
				continue
			}
			seen[by] = true
			indirect = append(indirect, by)
			queue = append(queue, by)
		}
	}
	slices.Sort(indirect)
	return direct, indirect
}

// depFile is DepsDialog's fileOf: the file a module is read from, when the
// folder holds one.
func depFile(nodes []mib.GraphNode, module string) string {
	for _, n := range nodes {
		if n.Module == module && n.Present {
			return n.File
		}
	}
	return ""
}
