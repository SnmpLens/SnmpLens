package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/pkg/datadir"
)

// The files SnmpLens reads from a folder and writes in it: the MIBs, the pictures under the
// maps and the dashboard presets. A window that works alone writes them itself (ownShelf).
// Those of a team are its server's, and the folder holds a copy of them (teamfiles.go): what
// changes one asks the server, and what reads one reads the folder, either way.

// shelf is where the files of a kind are.
type shelf interface {
	// change makes each file what it is to be, and writes in it what came of that.
	change(list []*filed)
	// copies are what a file held before, the newest first, or, for "", the files that were
	// taken away; copied is what one of them holds.
	copies(name string) ([]MibBackup, error)
	copied(id string) (name string, raw []byte, err error)
}

// filed is a file that is to be something else.
type filed struct {
	name string
	// was is the sum of what was read of it, "" for a file there was not: what somebody else
	// has written there since is not written over.
	was string
	// body is what it is to hold. With none it is renamed to, or taken away.
	body []byte
	to   string
	// instead are other files that go as it comes.
	instead []string

	// err is why it is not, and kept where what it held is, once change has seen it.
	err  error
	kept string
}

// filesDir is where the folders are, and what is kept beside them: the drafts of the MIB
// editor, the copies of what was changed.
func (a *App) filesDir() string {
	if a.teamFiles != nil {
		return a.teamFiles.dir
	}
	return a.dataDir
}

func (a *App) folderOf(kind library.Kind) folder { return folder{a.filesDir(), kind} }

func (a *App) shelf(kind library.Kind) shelf {
	own := ownShelf{a, a.folderOf(kind)}
	if a.teamFiles != nil {
		return teamShelf{a.teamFiles, own}
	}
	return own
}

// file makes one file what it is to be.
func (a *App) file(kind library.Kind, f *filed) error {
	a.shelf(kind).change([]*filed{f})
	return f.err
}

// putFile has a file hold something, whatever it held: false when that is what it held.
func (a *App) putFile(kind library.Kind, name string, body []byte) (written bool, err error) {
	held, there, err := a.folderOf(kind).read(name)
	if err != nil || there && bytes.Equal(held, body) {
		return false, err
	}
	f := &filed{name: name, body: body}
	if there {
		f.was = library.Sum(held)
	}
	return true, a.file(kind, f)
}

// takeFile takes a file away.
func (a *App) takeFile(kind library.Kind, name string) error {
	held, there, err := a.folderOf(kind).read(name)
	if err != nil {
		return err
	}
	if !there {
		return &fs.PathError{Op: "remove", Path: name, Err: fs.ErrNotExist}
	}
	return a.file(kind, &filed{name: name, was: library.Sum(held)})
}

// folder is where the files of a kind are on this computer.
type folder struct {
	in   string
	kind library.Kind
}

var folderOf = map[library.Kind]string{library.MIBs: "mibs", library.Pictures: assetSubdir, library.Presets: presetSubdir}

func (d folder) dir() string { return filepath.Join(d.in, folderOf[d.kind]) }

func (d folder) path(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("%q is not a file name", name)
	}
	return filepath.Join(d.dir(), name), nil
}

// read is what a file holds, and whether it is there.
func (d folder) read(name string) (held []byte, there bool, err error) {
	path, err := d.path(name)
	if err != nil {
		return nil, false, err
	}
	held, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return held, err == nil, err
}

// may says why a file cannot be what it is to be, and gives what it holds.
func (d folder) may(f *filed) (held []byte, there bool, err error) {
	held, there, err = d.read(f.name)
	switch {
	case err != nil:
	case there && f.was == "":
		err = library.ErrThere
	case !there && (f.was != "" || f.body == nil):
		err = engine.ErrGone
	case there && library.Sum(held) != f.was:
		err = engine.ErrOvertaken
	case f.body == nil && f.to != "":
		var to string
		if to, err = d.path(f.to); err != nil {
			break
		}
		// One whose letters alone change is the same file on Windows and macOS.
		if _, taken := os.Lstat(to); taken == nil && !strings.EqualFold(f.name, f.to) {
			err = library.ErrThere
		}
	}
	return held, there, err
}

// make makes it so.
func (d folder) make(f *filed) error {
	path, err := d.path(f.name)
	if err != nil {
		return err
	}
	if f.body == nil {
		if f.to == "" {
			return os.Remove(path)
		}
		to, err := d.path(f.to)
		if err != nil {
			return err
		}
		return datadir.Replace(path, to)
	}
	for _, name := range f.instead {
		other, err := d.path(name)
		if err != nil || name == f.name {
			continue
		}
		if err := os.Remove(other); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return d.write(f.name, f.body)
}

// write writes a file whole or not at all. What is being written is beside the folders and
// never in one: whatever is in the folder of the MIBs is loaded, and half a file that declares
// a module too.
func (d folder) write(name string, body []byte) error {
	path, err := d.path(name)
	if err != nil {
		return err
	}
	aside := filepath.Join(d.in, mibTempDirName)
	if err := errors.Join(os.MkdirAll(aside, 0o755), os.MkdirAll(d.dir(), 0o755)); err != nil {
		return err
	}
	f, err := os.CreateTemp(aside, "*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(body)
	if d.kind == library.MIBs {
		// Other tools of this computer read them.
		err = errors.Join(err, f.Chmod(0o644))
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = datadir.Replace(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// ownShelf is a folder of this computer's, written by whoever is at it.
type ownShelf struct {
	a *App
	folder
}

func (s ownShelf) change(list []*filed) {
	for _, f := range list {
		f.err = s.one(f)
	}
}

func (s ownShelf) one(f *filed) error {
	held, there, err := s.may(f)
	if err != nil {
		return err
	}
	switch {
	case !there:
	case f.body != nil:
		f.kept, err = s.keep(f.name, held, "bak")
	case f.to == "":
		f.kept, err = s.keep(f.name, held, "deleted")
	}
	if err != nil {
		return err
	}
	for _, name := range f.instead {
		if held, there, err := s.read(name); err != nil {
			return err
		} else if there && name != f.name {
			if _, err := s.keep(name, held, "bak"); err != nil {
				return err
			}
		}
	}
	return s.make(f)
}

// keep keeps what a MIB held. The pictures and the presets are a person's own files, copied
// here from where they are.
func (s ownShelf) keep(name string, held []byte, why string) (string, error) {
	if s.kind != library.MIBs {
		return "", nil
	}
	path, err := s.a.keepCopy(name, held, why)
	if err != nil {
		return "", fmt.Errorf("what %s held could not be kept, and it was not changed: %w", name, err)
	}
	return path, nil
}
