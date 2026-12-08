package mib

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/gosnmp/gomib"
	gm "github.com/gosnmp/gomib/mib"
)

// The library as gomib reads it.
//
// gomib finds a module by NAME, which is the name it declares: unlike gosmi it
// never needed a file to be called after its module, so the aliases mibFS made
// for gosmi are gone. What stays SnmpLens's is everything about the files:
//
//   - which file IS a module several files declare (Preferred): gomib keeps
//     the first it meets, without a word, and the order it meets them in is
//     not one anybody chose;
//   - what is read: the text decoded as DecodeSource decodes it, then read
//     leniently (repairSource), so the loader, the diagnosis and the editor
//     see the same file and the repairs are reported where they were made;
//   - what is shown at all: the MIB folder first, then each added folder, a
//     name already taken shadowed, an added folder's files gated (library.go).

// librarySource serves a library to gomib.
type librarySource struct {
	lib *library
	// declared is the module each file declares, for every file that declares
	// one.
	declared map[string]string
	// chosen is the file that IS the module, for every module some file
	// declares.
	chosen map[string]string
	// reasons say why a file declaring a module several files declare is not
	// the one kept.
	reasons map[string]string

	mu sync.Mutex
	// repairs are what the lenient reading changed, by file, as gomib read it.
	repairs map[string][]Diagnostic
}

func newLibrarySource(lib *library) *librarySource {
	s := &librarySource{
		lib:      lib,
		declared: map[string]string{},
		chosen:   map[string]string{},
		reasons:  map[string]string{},
		repairs:  map[string][]Diagnostic{},
	}
	byModule := map[string][]string{}
	for _, f := range lib.order {
		if module := declaredModuleName(lib.files[f]); module != "" {
			s.declared[f] = module
			byModule[module] = append(byModule[module], f)
		}
	}
	for module, files := range byModule {
		s.choose(module, files)
	}
	return s
}

// choose settles which of the files declaring module is the module.
func (s *librarySource) choose(module string, files []string) string {
	if len(files) == 1 {
		s.chosen[module] = files[0]
		return files[0]
	}
	// The caller's order is the last tie-break: the file named after the
	// module first, then the later name ("example 1.10" before "example 1.9").
	files = append([]string(nil), files...)
	sort.SliceStable(files, func(i, j int) bool {
		fi, fj := namedAfter(files[i], module), namedAfter(files[j], module)
		if fi != fj {
			return fi
		}
		return NaturalLess(files[j], files[i])
	})
	cands := make([]Candidate, 0, len(files))
	for _, f := range files {
		content := ""
		if path, ok := s.lib.path(f); ok {
			if raw, err := os.ReadFile(path); err == nil {
				content, _, _ = DecodeSource(raw)
			}
		}
		cands = append(cands, Candidate{Name: f, Content: content})
	}
	best, reasons := Preferred(cands)
	s.chosen[module] = files[best]
	for i, f := range files {
		s.reasons[f] = reasons[i].Why
	}
	return files[best]
}

// Find serves the file that is the module name, as the lenient reading of its
// text, or the successor module SnmpLens provides when no file declares it.
//
// Anything that cannot be read is fs.ErrNotExist: gomib ends the whole load on
// any other error from a source, and one unreadable file must not cost the
// others.
func (s *librarySource) Find(name string) (gomib.FindResult, error) {
	file, ok := s.chosen[name]
	if !ok {
		if text := successorModule(name); text != "" {
			return gomib.FindResult{Content: []byte(text), Path: successorPath + name}, nil
		}
		return gomib.FindResult{}, fs.ErrNotExist
	}
	path, ok := s.lib.path(file)
	if !ok {
		return gomib.FindResult{}, fs.ErrNotExist
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return gomib.FindResult{}, fs.ErrNotExist
	}
	content, _, _ := DecodeSource(raw)
	r := repairSource(content)
	s.mu.Lock()
	if len(r.Fixes) > 0 {
		s.repairs[file] = r.Fixes
	} else {
		delete(s.repairs, file)
	}
	s.mu.Unlock()
	return gomib.FindResult{Content: []byte(r.Text), Path: path}, nil
}

// ListModules is every module some file declares. gomib asks only when it is
// given no module names, which gomibLoad never does.
func (s *librarySource) ListModules() ([]string, error) {
	out := make([]string, 0, len(s.chosen))
	for module := range s.chosen {
		out = append(out, module)
	}
	sort.Strings(out)
	return out, nil
}

// repairsOf is what the lenient reading changed in file, one per line and
// kind: two escaped quotes on one line are one thing to fix.
func (s *librarySource) repairsOf(file string) []Diagnostic {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Diagnostic
	seen := map[string]bool{}
	for _, fix := range s.repairs[file] {
		key := fmt.Sprintf("%d %s", fix.Line, fix.Code)
		if !seen[key] {
			seen[key] = true
			out = append(out, fix)
		}
	}
	return out
}

// emptySource holds no module: a load from it is gomib's base modules alone.
type emptySource struct{}

func (emptySource) Find(string) (gomib.FindResult, error) { return gomib.FindResult{}, fs.ErrNotExist }
func (emptySource) ListModules() ([]string, error)        { return nil, nil }

// loadFiles loads the files named from the service's library into a new world,
// and says what became of each, in the order asked.
//
// It reads, and stores nothing: the caller swaps the world in.
func (s *Service) loadFiles(fileNames []string) (*world, []MibLoadResult) {
	lib := s.library()
	src := newLibrarySource(lib)

	// One file per module among the files asked for. Two files declaring one
	// module used to both load, the second replacing the first in silence.
	superseded := settleDuplicates(src, fileNames)

	results := make([]MibLoadResult, len(fileNames))
	var modules []string
	for i, f := range fileNames {
		if dup, ok := superseded[f]; ok {
			results[i] = dup
			continue
		}
		results[i] = MibLoadResult{FileName: f, ModuleName: src.declared[f]}
		if module := src.declared[f]; module != "" {
			modules = append(modules, module)
		}
	}

	m, err := gomibLoad(context.Background(), src, modules)
	if err != nil {
		log.Printf("mib: the load of %d modules failed: %v", len(modules), err)
	}
	w := newWorld(m, modules)
	if m == nil {
		// A load gomib did not survive: nothing of these files is in the world,
		// and each says why.
		w.modules = nil
	}

	for i, f := range fileNames {
		r := &results[i]
		if r.IsDuplicate() {
			continue
		}
		path, _ := lib.path(f)
		if r.ModuleName == "" || m == nil || !w.holds(r.ModuleName, path) {
			diag := s.diagnoseIn(f, w, src)
			if m == nil && err != nil && diag.Stage != StageRead && diag.Stage != StageContent {
				diag.Stage, diag.Summary, diag.Detail = StageBuild, "the MIB engine failed on this set of files", err.Error()
			}
			r.Success, r.Error, r.Diagnosis = false, diag.Summary, &diag
			if r.ModuleName == "" {
				r.ModuleName = diag.ModuleName
			}
			log.Printf("Diagnostic: failed to load '%s' at stage %s: %s", f, diag.Stage, diag.Summary)
			continue
		}
		r.Success = true
		r.Warnings = append(r.Warnings, src.repairsOf(f)...)
		r.Warnings = append(r.Warnings, syntaxWarnings(w.mib, r.ModuleName)...)
		r.Warnings = append(r.Warnings, gomibModuleQuality(w.mib, r.ModuleName)...)
		if len(r.Warnings) > len(src.repairsOf(f)) {
			// The diagnosis is what says WHY: the import that is missing, the
			// type nothing defines, the line that does not parse.
			diag := s.diagnoseIn(f, w, src)
			r.Diagnosis = &diag
		}
	}
	return w, results
}

// settleDuplicates keeps one file per module among the ones being loaded, and
// reports each of the others as not loaded, saying which file was and why.
//
// Among the files ASKED FOR: one the operator switched off is not a candidate,
// so enabling the older of two copies and disabling the newer is how a choice
// is overridden.
func settleDuplicates(src *librarySource, fileNames []string) map[string]MibLoadResult {
	byModule := map[string][]string{}
	for _, f := range fileNames {
		if module := src.declared[f]; module != "" {
			byModule[module] = append(byModule[module], f)
		}
	}
	out := map[string]MibLoadResult{}
	for module, files := range byModule {
		kept := src.choose(module, files)
		for _, f := range files {
			if f == kept {
				continue
			}
			summary := fmt.Sprintf("%s is also declared by %s, which was loaded instead because %s; disable or remove one of the two",
				module, kept, src.reasons[f])
			out[f] = MibLoadResult{
				FileName: f, ModuleName: module, Error: summary,
				Diagnosis: &LoadDiagnosis{FileName: f, ModuleName: module, Stage: StageDuplicate, Summary: summary},
			}
		}
	}
	return out
}

// holds reports whether w holds module as read from the file at path: gomib
// read the module from that file and, if the file did not parse, read
// something of it. A file that does not parse at all still comes out of gomib
// as a module defining nothing, which is not a MIB that loaded.
func (w *world) holds(module, path string) bool {
	mod := w.mib.Module(module)
	if mod == nil || mod.SourcePath() != path {
		return false
	}
	if len(mod.Nodes()) > 0 || len(mod.Types()) > 0 {
		return true
	}
	for _, d := range w.mib.Diagnostics() {
		if d.Module == module && isSyntaxCode(d.Code) && d.Severity.AtLeast(gm.SeverityError) {
			return false
		}
	}
	return true
}

// syntaxWarnings are the places gomib could not parse in a module it loaded
// anyway. gosmi refused such a file whole; gomib skips to the next definition
// and loads the rest, so the file is in the tree less what the error took with
// it — which is what this says, once per line.
func syntaxWarnings(m *gm.Mib, module string) []Diagnostic {
	var out []Diagnostic
	seen := map[int]bool{}
	for _, d := range m.Diagnostics() {
		if d.Module != module || !isSyntaxCode(d.Code) || !d.Severity.AtLeast(gm.SeverityError) || seen[d.Line] {
			continue
		}
		seen[d.Line] = true
		out = append(out, Diagnostic{
			Line: d.Line, Column: d.Column, Severity: SevWarning, Code: CodeSyntax,
			Message: fmt.Sprintf("syntax error at line %d, column %d: %s; the definition it is in is not loaded", d.Line, d.Column, d.Message),
		})
	}
	return out
}

// gomibSyntaxCodes are the codes of gomib's lexer and parser that say the text
// is not SMI, as opposed to SMI that says something wrong.
var gomibSyntaxCodes = map[string]bool{
	"unexpected-character": true, "unterminated-string": true, "unterminated-hex-bin-string": true,
	"missing-hex-bin-suffix": true, "parse-error": true,
}

func isSyntaxCode(code string) bool { return gomibSyntaxCodes[code] }

// fileOfPath is the library's name for a file gomib names by its path.
func fileOfPath(lib *library, path string) string {
	for name, p := range lib.files {
		if p == path {
			return name
		}
	}
	if strings.HasPrefix(path, successorPath) || strings.HasPrefix(path, "embedded:") {
		return ""
	}
	return path
}
