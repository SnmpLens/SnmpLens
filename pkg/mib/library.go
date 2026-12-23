package mib

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The MIB folder and the folders a person added in the settings, as one set of
// files.
//
// The added folders were listed in the settings, with a switch per file, and
// loaded nothing: the renderer sent their files' NAMES, and every name was
// looked up in the MIB folder — where the file was not, or where a different
// file of that name was. The MIB engine is now given every folder at once,
// through the library's Source (loader.go): the MIB folder first, then each
// added folder in order, with the folders under it (folder.go). A name already
// taken by an earlier folder is shadowed: the first folder's file is the one
// loaded under it (Shadowed lists them).
//
// An added folder is the person's, and so is whatever else it holds. What
// the engine is shown from it passes the import gate first (ClassifyImport): a
// file that is not a MIB — a PDF, a zip, a key — is never parsed, and so never
// quoted back in a load error.

// LibraryFile is a file of the library.
type LibraryFile struct {
	// Name is what a load asks for and a switch is kept under: the file's path
	// below its folder, with "/" on every system.
	Name string
	Path string
	// Folder is the one it was found in, as the settings know it: the MIB
	// folder, or an added one.
	Folder string
	// Module is the module it declares, "" for one that declares none, and
	// Imports the modules it imports from: read, never written.
	Module  string
	Imports []string

	place int // the folder's, the MIB folder first
}

// compare orders two files declaring module, for the choice nothing in them
// makes: the one of the earlier folder, then the one named after the module,
// then the one nearer the top, then the later name ("example 1.10" before
// "example 1.9").
func (f LibraryFile) compare(g LibraryFile, module string) int {
	named := func(f LibraryFile) int {
		if namedAfter(path.Base(f.Name), module) {
			return 0
		}
		return 1
	}
	later := func() int {
		switch {
		case NaturalLess(g.Name, f.Name):
			return -1
		case NaturalLess(f.Name, g.Name):
			return 1
		}
		return 0
	}
	return cmp.Or(
		cmp.Compare(f.place, g.place),
		cmp.Compare(named(f), named(g)),
		cmp.Compare(strings.Count(f.Name, "/"), strings.Count(g.Name, "/")),
		later())
}

type library struct {
	// primary is the MIB folder: the editor's, the import's, the one looked in
	// first.
	primary string
	// files maps a name to the file it is, the first folder holding it winning.
	files map[string]LibraryFile
	// order lists the names, the MIB folder's first.
	order []string
	// names is files read the other way: the name of the file at a path.
	names map[string]string
	// shadowed maps a file of an added folder to the file loaded under its
	// name instead.
	shadowed map[string]string
}

func newLibrary(primary string, added []string) *library {
	l := &library{
		primary: filepath.Clean(primary),
		files:   map[string]LibraryFile{}, names: map[string]string{}, shadowed: map[string]string{},
	}
	names, err := ListMibFiles(l.primary)
	if err != nil {
		names = nil
	}
	for _, name := range names {
		if at, err := SafeMibPath(l.primary, name); err == nil {
			l.add(LibraryFile{Name: name, Path: at, Folder: l.primary}, headOf(at))
		}
	}
	for i, dir := range added {
		files, _, err := ReadFolder(dir, l.primary, added)
		if err != nil {
			continue // gone since it was added
		}
		for _, f := range files {
			l.add(LibraryFile{Name: f.Name, Path: f.Path, Folder: dir, place: i + 1}, f.head)
		}
	}
	return l
}

func (l *library) add(f LibraryFile, h fileHead) {
	if first, taken := l.files[f.Name]; taken {
		l.shadowed[f.Path] = first.Path
		return
	}
	f.Module, f.Imports = h.module, h.imports
	l.files[f.Name] = f
	l.names[f.Path] = f.Name
	l.order = append(l.order, f.Name)
}

// path is the file a name stands for. Only what listing the folders found has
// one, so a name cannot lead anywhere else.
func (l *library) path(name string) (string, bool) {
	f, ok := l.files[name]
	return f.Path, ok
}

// SetDirectories sets the folders the person added, beside the MIB folder,
// and answers with the ones taken: existing absolute directories, each once,
// never the MIB folder itself.
func (s *Service) SetDirectories(dirs []string) []string {
	taken := []string{}
	seen := map[string]bool{filepath.Clean(s.path): true}
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		clean := filepath.Clean(d)
		if !filepath.IsAbs(clean) || seen[clean] {
			continue
		}
		if info, err := os.Stat(clean); err != nil || !info.IsDir() {
			continue
		}
		seen[clean] = true
		taken = append(taken, clean)
	}
	s.mu.Lock()
	s.extra = taken
	s.mu.Unlock()
	return append([]string(nil), taken...)
}

// library is the set of files this service loads from, as the folders stand now.
func (s *Service) library() *library {
	s.mu.Lock()
	extra := slices.Clone(s.extra)
	s.mu.Unlock()
	return newLibrary(s.path, extra)
}

// FilePath is the file a name of the library stands for: the MIB folder's, or
// an added folder's.
func (s *Service) FilePath(name string) (string, bool) {
	return s.library().path(name)
}

// Files lists the library, read once, in the order it is read: the MIB
// folder's files, then each added folder's. Of several files declaring one
// module the first is not always the one loaded (Preferred).
//
// A question about more than one file asks this rather than FilePath, which
// reads the library again — every added folder listed — each time: over a
// folder of 1 459 MIBs, minutes.
func (s *Service) Files() []LibraryFile {
	lib := s.library()
	out := make([]LibraryFile, len(lib.order))
	for i, name := range lib.order {
		out[i] = lib.files[name]
	}
	return out
}

// Shadowed lists the files of added folders that are not loaded because an
// earlier folder holds a file of the same name, each with that file.
func (s *Service) Shadowed() map[string]string { return s.library().shadowed }
