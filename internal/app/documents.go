package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/datadir"
)

// documents are the interface's documents (state.go), wherever they are: files
// of this computer, or a server's that a team shares (teamwindow.go). What
// reads and changes them does not know which.
type documents interface {
	// get is a document as it is now, and whether there is one.
	get(key string) (text string, ok bool, err error)
	// save makes is of what was was: where others write too, what changed
	// between the two is what is written. It does not wait to be kept.
	save(key, was, is string) error
	remove(key string) error
	// settle waits until what was saved of key is kept, or says why it is not.
	settle(key string) error
}

// documents are the ones this window works on.
func (a *App) documents() documents {
	if a.shared != nil {
		return a.shared
	}
	return localDocuments{a}
}

// localDocuments are this computer's.
type localDocuments struct{ a *App }

func (l localDocuments) path(key string) string {
	return filepath.Join(l.a.stateDir(), key+stateFileSuffix)
}

func (l localDocuments) get(key string) (string, bool, error) {
	if l.a.dataDir == "" {
		return "", false, nil
	}
	return l.a.files.get(l.path(key))
}

func (l localDocuments) save(key, _, is string) error {
	if l.a.dataDir == "" {
		return errors.New("this account has no configuration directory to keep it in")
	}
	l.a.files.put(l.path(key), document{text: is, ok: true, kept: func(err error) { l.a.documentKept(key, err) }})
	return nil
}

func (l localDocuments) remove(key string) error {
	if l.a.dataDir == "" {
		return nil
	}
	l.a.files.put(l.path(key), document{kept: func(err error) { l.a.documentKept(key, err) }})
	return nil
}

func (l localDocuments) settle(key string) error { return l.a.files.settle(l.path(key)) }

// documentFailed says a document could not be written: its key, and why. It is
// kept in memory and tried again.
const documentFailed = "document:failed"

// documentKept is told of each document written, or not, before whoever waits
// for it is.
func (a *App) documentKept(key string, err error) {
	if err != nil {
		a.emit(documentFailed, key, err.Error())
		return
	}
	switch key {
	case "settings":
		a.dropGrants()
		a.next.wake()
		aside(func() { // it may be another process that is told
			a.followTime(false)
			_ = a.followVersions(false)
		})
	case repeatsKey:
		a.repeater.wake() // a backup may have brought it back
	}
}

// documentFiles hold documents in memory over their files. A read stats the file
// and reads it only when it changed: an AI agent's process reads the files the
// window writes. A write is in memory at once and in its file a moment later,
// aside: synced to the disk, it took up to 100 ms of the frame that renamed a
// target. One that fails is kept, and tried again.
type documentFiles struct {
	mu   sync.Mutex
	held map[string]*document
	// queue are the files to write, in the order they were first changed.
	queue   []string
	writing bool
	// changed wakes those that wait for a file, and waited is how many wait for
	// each: they are the ones told that it could not be written.
	changed chan struct{}
	waited  map[string]int
}

// document is one, with none of it written to once it is held: a change is
// another one.
type document struct {
	text string
	ok   bool // false for one that is not there
	kept func(error)

	// file is the file as it was when it held this, nil while it does not.
	file fs.FileInfo
	// ahead is set until the file holds it, and err is why the last try failed.
	ahead bool
	err   error
}

// writeAgain is how long after a write that failed it is tried again.
const writeAgain = 15 * time.Second

func (f *documentFiles) get(path string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.held[path]
	if d != nil && d.ahead {
		return d.text, d.ok, nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		delete(f.held, path)
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if d != nil && d.file != nil && d.file.Size() == info.Size() && d.file.ModTime().Equal(info.ModTime()) && os.SameFile(d.file, info) {
		return d.text, true, nil
	}
	body, err := readStateFile(path)
	if err != nil {
		return "", false, fmt.Errorf("reading %s: %w", filepath.Base(path), err)
	}
	f.hold(path, &document{text: string(body), ok: true, file: info})
	return string(body), true, nil
}

func (f *documentFiles) hold(path string, d *document) {
	if f.held == nil {
		f.held = map[string]*document{}
	}
	f.held[path] = d
}

func (f *documentFiles) put(path string, d document) {
	d.ahead = true
	f.mu.Lock()
	f.hold(path, &d)
	f.mu.Unlock()
	f.enqueue(path)
}

// aside runs the writing: on a goroutine of its own, but in the tests, whose
// directory is gone when they end.
var aside = func(write func()) { go write() }

// enqueue has path written.
func (f *documentFiles) enqueue(path string) {
	f.mu.Lock()
	if !slices.Contains(f.queue, path) {
		f.queue = append(f.queue, path)
	}
	start := !f.writing
	f.writing = true
	f.mu.Unlock()
	if start {
		aside(f.write)
	}
}

// write writes what is queued and ends.
func (f *documentFiles) write() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for len(f.queue) > 0 {
		path := f.queue[0]
		f.queue = f.queue[1:]
		d := f.held[path]
		if d == nil || !d.ahead {
			continue
		}
		f.mu.Unlock()
		info, err := d.write(path)
		f.mu.Lock()
		failedBefore := d.err != nil
		d.err = err
		if err == nil {
			d.file, d.ahead = info, false
		} else {
			time.AfterFunc(writeAgain, func() { f.again(path) })
		}
		if d.kept != nil && (err == nil || !failedBefore && f.waited[path] == 0) {
			f.mu.Unlock()
			d.kept(err)
			f.mu.Lock()
		}
		if f.changed != nil {
			close(f.changed)
			f.changed = nil
		}
	}
	f.writing = false
}

func (d *document) write(path string) (fs.FileInfo, error) {
	if !d.ok {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := datadir.Write(path, []byte(d.text)); err != nil {
		return nil, err
	}
	return os.Stat(path)
}

// again tries path once more if the file is still behind.
func (f *documentFiles) again(path string) {
	f.mu.Lock()
	d := f.held[path]
	behind := d != nil && d.ahead
	f.mu.Unlock()
	if behind {
		f.enqueue(path)
	}
}

// settle waits until the file at path holds what was put, or a try to write it
// failed; one that failed before is tried again.
func (f *documentFiles) settle(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.held[path]
	if d == nil || !d.ahead {
		return nil
	}
	if f.waited == nil {
		f.waited = map[string]int{}
	}
	f.waited[path]++
	defer func() { f.waited[path]-- }()
	if d.err != nil {
		held := *d
		held.err = nil
		f.hold(path, &held)
		f.mu.Unlock()
		f.enqueue(path)
		f.mu.Lock()
	}
	for {
		if d = f.held[path]; d == nil || !d.ahead {
			return nil
		}
		if d.err != nil {
			return d.err
		}
		if f.changed == nil {
			f.changed = make(chan struct{})
		}
		wait := f.changed
		f.mu.Unlock()
		<-wait
		f.mu.Lock()
	}
}

// settleAll is settle for every file, before the application ends.
func (f *documentFiles) settleAll() error {
	f.mu.Lock()
	var paths []string
	for path, d := range f.held {
		if d.ahead {
			paths = append(paths, path)
		}
	}
	f.mu.Unlock()
	var errs []error
	for _, path := range paths {
		if err := f.settle(path); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.Base(path), err))
		}
	}
	return errors.Join(errs...)
}
