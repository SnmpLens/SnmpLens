package vitals

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// A directory is weighed within these, or a page would wait for one that somebody filled.
const (
	MostFiles  = 100_000
	LongestFor = 3 * time.Second
)

// Part is some of a directory.
type Part struct {
	Bytes uint64 `json:"bytes"`
	Files int    `json:"files"`
	// Unread is true when some of it could not be read: it weighs more than that.
	Unread bool `json:"unread,omitempty"`
}

// Weight is what a directory holds.
type Weight struct {
	Parts map[string]Part `json:"parts"`
	Bytes uint64          `json:"bytes"`
	// Files is how many were weighed, and Partial that there are others.
	Files   int  `json:"files"`
	Partial bool `json:"partial,omitempty"`
}

// Weigh adds up the files of a directory, by what each is part of: of says which, from its
// path below the directory. A link is not followed, and weighs nothing.
func Weigh(dir string, of func(path string) string) (Weight, error) {
	return weigh(dir, of, MostFiles, time.Now().Add(LongestFor))
}

func weigh(dir string, of func(string) string, most int, until time.Time) (Weight, error) {
	w := Weight{Parts: map[string]Part{}}
	// The directory itself may be a link: somebody keeps it on another disk.
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return w, err
	}
	if _, err := os.ReadDir(root); err != nil {
		return w, err
	}
	seen := 0
	err = filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		below, _ := filepath.Rel(root, path)
		name := of(filepath.ToSlash(below))
		if err != nil {
			p := w.Parts[name]
			p.Unread = true
			w.Parts[name] = p
			if e != nil && e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if seen++; seen > most || seen%256 == 0 && time.Now().After(until) {
			w.Partial = true
			return fs.SkipAll
		}
		if !e.Type().IsRegular() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return nil // it has just gone
		}
		p := w.Parts[name]
		p.Bytes, p.Files = p.Bytes+uint64(info.Size()), p.Files+1
		w.Parts[name] = p
		w.Bytes, w.Files = w.Bytes+uint64(info.Size()), w.Files+1
		return nil
	})
	return w, err
}
