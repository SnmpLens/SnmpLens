package server

import (
	"fmt"
	"os"
	"slices"

	"SnmpLens/internal/app"
	"SnmpLens/internal/library"
	"SnmpLens/pkg/database"
)

// The MIBs a team shares, from the server's own computer: a window does the same with whoever
// may change them, and the windows that are open follow either.

// AddMibs puts MIBs that were read in the library, and says what became of each file.
func (p Place) AddMibs(db *database.DB, o app.Options, found app.ReadMibs) ([]app.MibImportResult, error) {
	l, err := OpenLibrary(db, o)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(p.Dir, beside)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	list, err := found.Into(l, p.By, dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, r := range list {
		if r.Outcome == app.ImportOutcomeImported || r.Outcome == app.ImportOutcomeReplaced {
			names = append(names, r.StoredAs)
		}
	}
	if len(names) == 0 {
		return list, nil
	}
	return list, p.Wrote(db, "mib.change", some(names))
}

// Mibs are those of the library.
func (p Place) Mibs(db *database.DB, o app.Options) ([]library.File, error) {
	l, err := OpenLibrary(db, o)
	if err != nil {
		return nil, err
	}
	list, err := l.List()
	return slices.DeleteFunc(list.Files, func(f library.File) bool { return f.Kind != library.MIBs }), err
}

// RemoveMib takes one away, named by its file or by the module it declares, and says which
// file that was.
func (p Place) RemoveMib(db *database.DB, o app.Options, name string) (string, error) {
	l, err := OpenLibrary(db, o)
	if err != nil {
		return "", err
	}
	list, err := l.List()
	if err != nil {
		return "", err
	}
	var is *library.File
	for i, f := range list.Files {
		if f.Kind == library.MIBs && (f.Name == name || is == nil && f.Module == name) {
			is = &list.Files[i]
		}
	}
	if is == nil {
		return "", fmt.Errorf("there is no MIB %s", name)
	}
	done, err := l.Change(library.MIBs, p.By, []library.Change{{Name: is.Name, Was: is.Sum}})
	if err != nil {
		return "", err
	}
	if err := done[0].Err(); err != nil {
		return "", err
	}
	return is.Name, p.Wrote(db, "mib.change", "− "+is.Name)
}
