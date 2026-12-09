package mib

// A source of MIBs read for the MIB Workshop's index (pkg/mibindex), the way
// SnmpLens reads its own library: the same gate decides what is a MIB, the
// same decoding and lenient reading give gomib its text, and the same rule
// (Preferred) decides which of several files declaring one module IS the
// module. The index then says what SnmpLens's engine will make of a file
// before anybody fetches it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/gosnmp/gomib"
	gm "github.com/gosnmp/gomib/mib"

	"SnmpLens/pkg/mibindex"
)

// maxIndexedFile is the largest file read as a MIB: the largest vendor MIBs
// are a few megabytes, and a source can hold anything.
const maxIndexedFile = 16 << 20

// IndexedTree is what IndexTree made of one source.
type IndexedTree struct {
	// Modules are the modules the engine read from a file of the source,
	// sorted by name, Source set.
	Modules []mibindex.Module
	// Files is how many files were looked at, and NotMibs how many of them
	// declare no module or were turned away by the gate.
	Files, NotMibs int
	// Duplicates are the files that declare a module another file of the
	// source was kept for.
	Duplicates []IndexDuplicate
	// Failed are the modules a file declares and the engine read nothing of.
	Failed []IndexFailure
	// BuiltIn are modules a file declares that the engine carries itself
	// (SNMPv2-SMI and the like): never fetched, so not indexed.
	BuiltIn []string
	// Skipped are files that could not be read, or were too large.
	Skipped []string
	// Symbols are what each module of Modules defines, in the same order:
	// the full index (mibindex.Symbols).
	Symbols []mibindex.SymbolModule
}

// IndexDuplicate is a file that lost to another declaring the same module.
type IndexDuplicate struct {
	Module, Kept, Lost, Why string
}

// IndexFailure is a module the engine read nothing of.
type IndexFailure struct {
	Module, Path, Why string
}

// indexFile is a file of the source that declares a module.
type indexFile struct {
	rel, abs string
	// order is the place of the declared folder it was found under, depth
	// how many folders below the repository's root it is.
	order, depth int
}

// IndexTree reads the source checked out at root.
func IndexTree(ctx context.Context, root string, src mibindex.Source) (IndexedTree, error) {
	var out IndexedTree
	byModule := map[string][]indexFile{}
	if err := walkSource(root, src, &out, byModule); err != nil {
		return out, err
	}

	chosen := map[string]indexFile{}
	names := make([]string, 0, len(byModule))
	for module, files := range byModule {
		names = append(names, module)
		chosen[module] = chooseIndexed(module, files, &out)
	}
	sort.Strings(names)
	sort.Slice(out.Duplicates, func(i, j int) bool {
		if out.Duplicates[i].Module != out.Duplicates[j].Module {
			return out.Duplicates[i].Module < out.Duplicates[j].Module
		}
		return out.Duplicates[i].Lost < out.Duplicates[j].Lost
	})

	m, err := gomibLoad(ctx, &indexSource{chosen: chosen}, names)
	if err != nil {
		return out, fmt.Errorf("%s: %w", src.ID, err)
	}
	errorsOf := map[string]int{}
	firstError := map[string]string{}
	for _, d := range m.Diagnostics() {
		if d.Severity <= gm.SeverityError {
			errorsOf[d.Module]++
			if firstError[d.Module] == "" {
				firstError[d.Module] = d.Message
			}
		}
	}

	for _, name := range names {
		file := chosen[name]
		mod := m.Module(name)
		switch {
		case mod != nil && mod.IsBase():
			out.BuiltIn = append(out.BuiltIn, name)
			continue
		case mod == nil || mod.SourcePath() != file.abs:
			why := firstError[name]
			if why == "" {
				why = "the engine read no module from it"
			}
			out.Failed = append(out.Failed, IndexFailure{Module: name, Path: file.rel, Why: why})
			continue
		}
		raw, err := os.ReadFile(file.abs)
		if err != nil {
			out.Skipped = append(out.Skipped, file.rel)
			continue
		}
		sum := sha256.Sum256(raw)
		subtrees, capped := subtreesOf(mod)
		if capped {
			out.Failed = append(out.Failed, IndexFailure{Module: name, Path: file.rel,
				Why: fmt.Sprintf("more than %d subtrees; only the first are indexed", mibindex.MaxSubtrees)})
		}
		out.Modules = append(out.Modules, mibindex.Module{
			Source:   src.ID,
			Name:     name,
			Path:     file.rel,
			SHA256:   hex.EncodeToString(sum[:]),
			Size:     int64(len(raw)),
			Errors:   errorsOf[name],
			Imports:  importsOf(mod),
			Subtrees: subtrees,
		})
		symbols, refused := symbolsOf(mod)
		if len(symbols) > mibindex.MaxModuleSymbols {
			out.Failed = append(out.Failed, IndexFailure{Module: name, Path: file.rel,
				Why: fmt.Sprintf("more than %d symbols; only the first are indexed", mibindex.MaxModuleSymbols)})
			symbols = symbols[:mibindex.MaxModuleSymbols]
		}
		if len(refused) > 0 {
			out.Failed = append(out.Failed, IndexFailure{Module: name, Path: file.rel,
				Why: fmt.Sprintf("%d definitions a file of symbols cannot carry, such as %s", len(refused), refused[0])})
		}
		out.Symbols = append(out.Symbols, mibindex.SymbolModule{Name: name, SHA256: hex.EncodeToString(sum[:]), Symbols: symbols})
	}
	return out, nil
}

// symbolsOf is what a module defines that a person might search for, sorted
// as a file of symbols keeps them (mibindex.CompareSymbols), and the names of
// the definitions such a file cannot carry. Names and OIDs are copies: the
// world they come from is dropped once the source is read, and a symbol must
// not keep it alive.
func symbolsOf(mod *gm.Module) (out []mibindex.Symbol, refused []string) {
	for def := range mod.Definitions() {
		kind, ok := symbolKind(def)
		if !ok {
			continue
		}
		sym := mibindex.Symbol{Name: strings.Clone(def.Name()), Kind: kind}
		if oid := def.OID(); len(oid) > 0 && !kind.IsType() {
			sym.OID = []uint32(oid)
		}
		if sym.Validate() != nil {
			refused = append(refused, sym.Name)
			continue
		}
		out = append(out, sym)
	}
	slices.SortFunc(out, mibindex.CompareSymbols)
	out = slices.CompactFunc(out, func(a, b mibindex.Symbol) bool { return mibindex.CompareSymbols(a, b) == 0 })
	return out, refused
}

// symbolKind is how a file of symbols names what a definition is, and false
// for the definitions it leaves out.
func symbolKind(def gm.Symbol) (mibindex.SymbolKind, bool) {
	switch def.Kind() {
	case gm.SymbolKindNode:
		return mibindex.SymbolNode, true
	case gm.SymbolKindNotification:
		return mibindex.SymbolNotification, true
	case gm.SymbolKindTextualConvention:
		return mibindex.SymbolTextualConvention, true
	case gm.SymbolKindType:
		return mibindex.SymbolType, true
	case gm.SymbolKindObject:
		switch def.Object().Kind() {
		case gm.KindScalar:
			return mibindex.SymbolScalar, true
		case gm.KindTable:
			return mibindex.SymbolTable, true
		case gm.KindRow:
			return mibindex.SymbolRow, true
		case gm.KindColumn:
			return mibindex.SymbolColumn, true
		}
		return mibindex.SymbolObject, true
	}
	return 0, false
}

// walkSource finds every file of the declared folders that declares a module.
func walkSource(root string, src mibindex.Source, out *IndexedTree, byModule map[string][]indexFile) error {
	excluded := func(rel string) bool {
		for _, x := range src.Exclude {
			if rel == x || strings.HasPrefix(rel, x+"/") {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	for order, p := range src.Paths {
		base := root
		if p != "." {
			base = filepath.Join(root, filepath.FromSlash(p))
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if path == base {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(d.Name(), ".") || excluded(rel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			// A link could name a file outside the checkout.
			if d.IsDir() || !d.Type().IsRegular() || seen[rel] {
				return nil
			}
			seen[rel] = true
			out.Files++
			info, err := d.Info()
			if err != nil || info.Size() > maxIndexedFile || info.Size() == 0 {
				out.Skipped = append(out.Skipped, rel)
				return nil
			}
			if !looksLikeMib(path) {
				out.NotMibs++
				return nil
			}
			module := declaredModuleName(path)
			if module == "" || !validModuleName(module) {
				out.NotMibs++
				return nil
			}
			byModule[module] = append(byModule[module], indexFile{
				rel: rel, abs: path, order: order, depth: strings.Count(rel, "/"),
			})
			return nil
		})
		if err != nil {
			return fmt.Errorf("%s: %s: %w", src.ID, p, err)
		}
	}
	return nil
}

func validModuleName(name string) bool {
	if name == "" || len(name) > 256 || !isLetter(name[0]) {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !isLetter(c) && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// chooseIndexed settles which of the files declaring module is the module, as
// the import does: Preferred decides, and the order it is handed the files in
// is the last tie-break — the folder declared first, then the shallower file,
// then the later name ("1.10" before "1.9").
func chooseIndexed(module string, files []indexFile, out *IndexedTree) indexFile {
	if len(files) == 1 {
		return files[0]
	}
	sort.SliceStable(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if a.order != b.order {
			return a.order < b.order
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		return NaturalLess(b.rel, a.rel)
	})
	cands := make([]Candidate, len(files))
	for i, f := range files {
		cands[i].Name = f.rel
		if raw, err := os.ReadFile(f.abs); err == nil {
			cands[i].Content, _, _ = DecodeSource(raw)
		}
	}
	best, reasons := Preferred(cands)
	for i, f := range files {
		if i != best {
			out.Duplicates = append(out.Duplicates, IndexDuplicate{
				Module: module, Kept: files[best].rel, Lost: f.rel, Why: reasons[i].Why,
			})
		}
	}
	return files[best]
}

// gomibBaseModules are the modules gomib carries and loads with every load,
// from no file. gomib keeps its list internal; gomibcontract_test.go holds this
// one to it.
var gomibBaseModules = map[string]bool{
	"SNMPv2-SMI": true, "SNMPv2-TC": true, "SNMPv2-CONF": true,
	"RFC1155-SMI": true, "RFC1065-SMI": true, "RFC-1212": true, "RFC-1215": true,
}

// indexSource serves the chosen files to gomib as librarySource serves the
// library: decoded, read leniently, and the forwarding RFC1213-MIB when no
// file declares it.
type indexSource struct {
	chosen map[string]indexFile
}

func (s *indexSource) Find(name string) (gomib.FindResult, error) {
	// A source's own copy of a module gomib carries is never served: an old or
	// damaged SNMPv2-SMI would take the OID of every module of the source with
	// it, and SnmpLens never fetches one.
	if gomibBaseModules[name] {
		return gomib.FindResult{}, fs.ErrNotExist
	}
	f, ok := s.chosen[name]
	if !ok {
		if text := successorModule(name); text != "" {
			return gomib.FindResult{Content: []byte(text), Path: successorPath + name}, nil
		}
		return gomib.FindResult{}, fs.ErrNotExist
	}
	raw, err := os.ReadFile(f.abs)
	if err != nil {
		return gomib.FindResult{}, fs.ErrNotExist
	}
	content, _, _ := DecodeSource(raw)
	return gomib.FindResult{Content: []byte(repairSource(content).Text), Path: f.abs}, nil
}

func (s *indexSource) ListModules() ([]string, error) {
	out := make([]string, 0, len(s.chosen))
	for name := range s.chosen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// importsOf is the modules mod imports from, sorted, each once.
func importsOf(mod *gm.Module) []string {
	seen := map[string]bool{}
	var out []string
	for _, imp := range mod.Imports() {
		if imp.Module == mod.Name() || seen[imp.Module] || !validModuleName(imp.Module) {
			continue
		}
		seen[imp.Module] = true
		out = append(out, imp.Module)
	}
	sort.Strings(out)
	if len(out) > mibindex.MaxImports {
		out = out[:mibindex.MaxImports]
	}
	return out
}

// subtreesOf is the OIDs of mod's definitions whose parent mod does not
// define: an OID under one of them is mod's, or a module's that extends it.
func subtreesOf(mod *gm.Module) (out []string, capped bool) {
	defined := map[string]bool{}
	var oids []gm.OID
	for _, n := range mod.Nodes() {
		oid := n.OID()
		if len(oid) == 0 {
			continue
		}
		key := oid.String()
		if !defined[key] {
			defined[key] = true
			oids = append(oids, oid)
		}
	}
	var roots []gm.OID
	for _, oid := range oids {
		if len(oid) == 1 || !defined[oid[:len(oid)-1].String()] {
			roots = append(roots, oid)
		}
	}
	sort.Slice(roots, func(i, j int) bool {
		return mibindex.CompareOID(roots[i], roots[j]) < 0
	})
	if len(roots) > mibindex.MaxSubtrees {
		roots, capped = roots[:mibindex.MaxSubtrees], true
	}
	out = make([]string, len(roots))
	for i, r := range roots {
		out[i] = mibindex.FormatOID(r)
	}
	return out, capped
}
