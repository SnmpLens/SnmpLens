package mib

import (
	"cmp"
	"os"
	"sort"
	"strings"
)

// What imports what: the dependency graph of a directory of MIB files.
//
// The per-file load list answers "did this load", and the roll in the settings
// panel answers "what is missing and who wants it". Neither answers the third
// question, which is the one somebody has in front of a folder from a vendor:
// what does THIS file need, and what does that need in turn.
//
// It is cheap, and that is why it can be offered at all. importsIn reads the
// head of each file as TEXT and stops at the semicolon ending the IMPORTS
// clause: no parse, and no load.

// GraphNode is one module and what it imports.
type GraphNode struct {
	Module string `json:"module"`
	// File is where it was found, which is not always the module's name: when
	// several declare it, the one it was loaded from, or would be.
	File    string   `json:"file"`
	Imports []string `json:"imports"`
	// Present is whether a file for this module exists in the directory at all.
	// A module that is only ever imported and never found is the interesting
	// row: it is what somebody has to go and download.
	Present bool `json:"present"`
	// Loaded is whether the loaded MIBs hold it right now — from its file, or
	// built in (RFC1155-SMI, RFC-1212, RFC-1215). Present and not loaded usually
	// means the operator switched it off, which needs a checkbox rather than a
	// download — the same distinction the missing-import roll makes.
	Loaded bool `json:"loaded"`
	// BuiltIn is a module the MIB engine carries itself and loads with every
	// load, from no file: RFC1155-SMI, RFC-1212, RFC-1215 and the other SMIv1
	// modules. Absent from the directory is then not missing, and nothing has
	// to be downloaded.
	BuiltIn bool `json:"builtIn"`
	// ImportedBy is the edge read the other way, so the interface can answer
	// both questions from one structure.
	ImportedBy []string `json:"importedBy"`
}

// ModuleGraph scans every MIB file in the service's directory and reports what
// each one imports.
//
// A module named in an IMPORTS clause with no file behind it is included as a
// node with Present false: leaving it out would draw a tree whose branches stop
// without saying why, which is the opposite of what this is for.
//
// Which modules are loaded is read from the world current when it is asked:
// the scan reads files and holds nothing while it does.
func (s *Service) ModuleGraph() ([]GraphNode, error) {
	if _, err := os.Stat(s.path); err != nil {
		return nil, err
	}
	w := loaded()
	lib := s.library()
	src := newLibrarySource(lib)

	nodes := map[string]*GraphNode{}
	get := func(module string) *GraphNode {
		if n, ok := nodes[module]; ok {
			return n
		}
		n := &GraphNode{Module: module, Imports: []string{}, ImportedBy: []string{}}
		nodes[module] = n
		return n
	}

	for _, file := range lib.order {
		// No module definition: named after its file rather than dropped, so
		// that it is in the list at all.
		module := cmp.Or(lib.files[file].Module, moduleBase(file))
		if module == "" {
			continue
		}

		// The folders can hold several files declaring the same module. The one
		// it was loaded from is the node — with the preferred one switched off,
		// that is another — or, not loaded, the one it would be.
		n := get(module)
		chosen, ok := src.chosen[module]
		if from, loaded := lib.names[w.pathOf(module)]; loaded {
			chosen = from
		}
		if n.Present || ok && chosen != file {
			continue
		}
		n.File = file
		n.Present = true
		n.Imports = dedupeSorted(lib.files[file].Imports)

		for _, dep := range n.Imports {
			d := get(dep)
			d.ImportedBy = append(d.ImportedBy, module)
		}
	}

	out := make([]GraphNode, 0, len(nodes))
	for _, n := range nodes {
		mod := w.mib.Module(n.Module)
		n.Loaded = mod != nil && !isSuccessorModule(mod.SourcePath())
		n.BuiltIn = n.Loaded && !n.Present
		n.ImportedBy = dedupeSorted(n.ImportedBy)
		out = append(out, *n)
	}
	// Stable, so the tree does not reshuffle between two identical scans.
	sort.Slice(out, func(i, j int) bool { return out[i].Module < out[j].Module })
	return out, nil
}

func dedupeSorted(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// importsIn returns the module a file declares and the modules it imports from,
// read from its head as text.
func importsIn(head []byte) (module string, imports []string) {
	content, _ := NormaliseSource(head)
	module = moduleNameOf(content)

	// The clause ends at the first semicolon after IMPORTS.
	upper := strings.ToUpper(content)
	start := strings.Index(upper, "IMPORTS")
	if start < 0 {
		return module, nil
	}
	clause := content[start+len("IMPORTS"):]
	if end := strings.IndexByte(clause, ';'); end >= 0 {
		clause = clause[:end]
	}

	// Every "FROM <module>" in it. Comments are stripped first: a module named
	// in a comment is not an import.
	var lines []string
	for _, line := range strings.Split(clause, "\n") {
		lines = append(lines, stripComment(line))
	}
	fields := strings.Fields(strings.Join(lines, " "))
	seen := map[string]bool{}
	for i := 0; i < len(fields)-1; i++ {
		if !strings.EqualFold(fields[i], "FROM") {
			continue
		}
		name := strings.Trim(fields[i+1], ",")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		imports = append(imports, name)
	}
	return module, imports
}
