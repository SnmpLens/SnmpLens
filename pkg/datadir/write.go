package datadir

import (
	"errors"
	"os"
	"path/filepath"
	"time"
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
	return Replace(tmp.Name(), path)
}

// Replace gives a file the name of another one, whose place it takes. The window and an
// agent's process each read what the other writes, and on Windows a file cannot be replaced
// while somebody has it open, were it an antivirus: it is tried again for two seconds.
func Replace(from, to string) error {
	return unheld(2*time.Second, func() error { return os.Rename(from, to) })
}

// Read reads a file that another process may be replacing: on Windows it may be refused at
// that very instant, and only then.
func Read(path string) (body []byte, err error) {
	err = unheld(200*time.Millisecond, func() error {
		body, err = os.ReadFile(path)
		return err
	})
	return body, err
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
