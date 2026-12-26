package datadir

import (
	"errors"
	"os"
	"path/filepath"
)

// Write writes a file whole, through another one that takes its place: whatever stops
// it leaves the one there was, and nobody reads half of it. What is written is its
// owner's alone to read.
func Write(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(body)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// SyncDir has the files of a directory be under the names they have now, whatever happens
// to this computer next. For some seconds after Write a power cut may still leave the one
// there was, which is enough unless something elsewhere depends on the new one.
func SyncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync() // not every disk does it for a directory
		d.Close()
	}
}
