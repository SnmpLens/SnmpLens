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
