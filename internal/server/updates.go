package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/updater"
)

// What a server gives its windows: the packages of the version it runs, once somebody gave
// it those (design/updates.md). It checks that they are ours, and so does each window.

// UpdatesDir is where a server keeps them, a directory for each version.
const UpdatesDir = "updates"

func (p Place) packagesOf(version string) string {
	return filepath.Join(p.Dir, UpdatesDir, version)
}

// Packages are those a server has of a version, none when nobody gave it any.
func (p Place) Packages(ctx context.Context, version string) (team.Update, error) {
	var u team.Update
	if !semver.IsValid(version) {
		return u, nil // built by somebody, and never released
	}
	dir := p.packagesOf(version)
	r, err := updater.Folder(dir).Latest(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return u, nil
	}
	if err != nil {
		return u, err
	}
	u.Version = r.Version
	for _, name := range r.Files {
		if at, err := os.Stat(filepath.Join(dir, name)); err == nil {
			u.Files = append(u.Files, team.UpdateFile{Name: name, Size: at.Size()})
		}
	}
	return u, nil
}

// ForgetPackages drops those of a version the server does not run after all.
func (p Place) ForgetPackages(version string) error {
	if !semver.IsValid(version) {
		return nil
	}
	return datadir.AsOwner(p.Dir, func() error { return os.RemoveAll(p.packagesOf(version)) })
}

// Keeping is the packages of a release while they are being given to a server.
type Keeping struct {
	p    Place
	list *updater.List
	dir  string
}

// Keep begins to keep those of a release.
func (p Place) Keep(list *updater.List) (*Keeping, error) {
	k := &Keeping{p: p, list: list}
	return k, datadir.AsOwner(p.Dir, func() (err error) {
		if err = os.MkdirAll(filepath.Join(p.Dir, UpdatesDir), 0o700); err != nil {
			return err
		}
		k.dir, err = os.MkdirTemp(filepath.Join(p.Dir, UpdatesDir), beside)
		return err
	})
}

// Take keeps one, once it was read whole.
func (k *Keeping) Take(name string, from io.Reader) error {
	return datadir.AsOwner(k.p.Dir, func() error { return updater.WriteWhole(filepath.Join(k.dir, name), from) })
}

// Drop forgets what was not kept to the end.
func (k *Keeping) Drop() {
	_ = datadir.AsOwner(k.p.Dir, func() error { return os.RemoveAll(k.dir) })
}

// Done has the server give them once it runs that version. Of the others, those of the
// version there was stay, for whoever goes back to it.
func (k *Keeping) Done(was string) error {
	return datadir.AsOwner(k.p.Dir, func() error {
		to := k.p.packagesOf(k.list.Version)
		if err := errors.Join(k.list.WriteList(k.dir), os.Chmod(k.dir, 0o700), os.RemoveAll(to)); err != nil {
			return err
		}
		if err := os.Rename(k.dir, to); err != nil {
			return err
		}
		others, err := os.ReadDir(filepath.Dir(to))
		if err != nil {
			return err
		}
		for _, o := range others {
			if name := o.Name(); name != k.list.Version && name != was {
				err = errors.Join(err, os.RemoveAll(filepath.Join(filepath.Dir(to), name)))
			}
		}
		return err
	})
}

// giver gives the windows their update. It is all that one of another number may ask, and
// so never changes: what a window of the first version says is in testdata/frozen.txt.
type giver struct {
	s *Server
	v *visit
}

// UpdateOffer says which version this server runs, and which of its packages it has.
func (g *giver) UpdateOffer(ctx context.Context) (team.Update, error) {
	u, err := g.s.place.Packages(ctx, g.s.version)
	if err != nil {
		logs.Warnf("server: the packages of the windows cannot be read: %v", err)
	}
	u.Version = g.s.version
	return u, nil
}

// UpdatePart is a piece of one of them, which begins at an octet of it: nothing past its
// end.
func (g *giver) UpdatePart(ctx context.Context, name string, at int64) ([]byte, error) {
	if at < 0 {
		return nil, team.NoPackage
	}
	from, size, err := updater.Folder(g.s.place.packagesOf(g.s.version)).Open(ctx, name)
	if errors.Is(err, fs.ErrNotExist) {
		err = team.NoPackage
	}
	if err != nil {
		return nil, err
	}
	defer from.Close()
	part := make([]byte, max(0, min(size-at, team.UpdatePiece)))
	if len(part) == 0 {
		return part, nil
	}
	if _, err := from.(io.ReaderAt).ReadAt(part, at); err != nil {
		return nil, err
	}
	if at == 0 && !slices.Contains([]string{updater.ListFile, updater.SignatureFile, updater.NotesFile}, name) {
		g.s.record.Add(Done{Who: g.v.person().Name, From: g.v.from, What: didTakeUpdate, About: name})
	}
	return part, nil
}

// keepsOther is how long a window this server cannot talk to is kept since it last asked
// something: long enough for somebody to press a button.
var keepsOther = 15 * time.Minute

// other is what a window of another number is answered: which version this is and, so that
// it can be of that version, its packages.
func (s *Server) other(v *visit) remote.Guest {
	g := remote.Guest{Serves: struct{}{}, Greeting: team.Welcome{Team: team.Number},
		Hears: func(string, []any) ([]any, bool) { return nil, false },
		Came:  func(leave func()) { time.AfterFunc(sayVersion, leave) }}
	name := v.account.Name
	few := s.fewOf(name, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.agent || s.others[name] >= maxWindows {
		return g
	}
	s.others[name]++
	var mu sync.Mutex
	var over *time.Timer
	g.Serves, g.Few = &giver{s, v}, few
	g.Bounds = func(string) remote.Bounds { return remote.Bounds{Heavy: true} }
	g.Before = func(string, []json.RawMessage) (func(error), error) {
		if now, err := s.book.Get(name); errors.Is(err, accounts.ErrNobody) || err == nil && now.Disabled {
			return nil, team.SignedOut
		}
		mu.Lock()
		defer mu.Unlock()
		if over != nil {
			over.Reset(keepsOther)
		}
		return nil, nil
	}
	g.Came = func(leave func()) {
		mu.Lock()
		defer mu.Unlock()
		over = time.AfterFunc(keepsOther, leave)
	}
	g.Left = func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.others[name]--; s.others[name] == 0 {
			delete(s.others, name)
		}
	}
	return g
}

// --- The database before an update ---

// BeforeFile is what the database held before the tables were last changed by a new
// version, as a file whatever the database is.
const BeforeFile = "before-update.db"

// keepsBefore is how long that is of use. It is as sealed as the database, and tells as
// much to whoever takes it.
const keepsBefore = 30 * 24 * time.Hour

// keepBefore keeps a copy of a database whose tables this version is about to change. The
// readings are left out of it when nothing that is there changes: a step is made whole or
// not at all, and there may be hundreds of millions of them.
func (p Place) keepBefore(ctx context.Context, db *database.DB) error {
	steps, err := db.Applied()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(steps, func(a database.Applied) bool { return a.App == p.Version }) {
		return nil // it was made before the first of them, or this version made the database
	}
	path := filepath.Join(p.Dir, BeforeFile)
	had, err := applied(db)
	if err != nil || had[accounts.Part.Name] == 0 {
		return nil // of a later version, which is said by whoever reads it, or holds no server
	}
	breaks := false
	for _, part := range parts {
		breaks = breaks || slices.ContainsFunc(part.Steps[had[part.Name]:], func(s database.Step) bool { return s.Breaks })
	}
	at := time.Now()
	err = func() error {
		dir, err := os.MkdirTemp(p.Dir, beside)
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		copied := filepath.Join(dir, BeforeFile)
		if _, err := p.copyOut(ctx, db, had, copied, breaks); err != nil {
			return err
		}
		return os.Rename(copied, path)
	}()
	if err != nil {
		err = fmt.Errorf("what it holds cannot be copied to %s first: %w", path, err)
		if breaks {
			return err
		}
		logs.Warnf("server: the tables are about to change, and %v", err)
		return nil
	}
	logs.Infof("server: this version changes the tables: what they held is kept in %s (%v)", path, time.Since(at).Round(time.Millisecond))
	return nil
}

// forgetBefore takes that copy away once nobody goes back any more.
func (p Place) forgetBefore(now time.Time) {
	path := filepath.Join(p.Dir, BeforeFile)
	if at, err := os.Stat(path); err == nil && now.Sub(at.ModTime()) > keepsBefore {
		if err := os.Remove(path); err != nil {
			logs.Warnf("server: %v", err)
		}
	}
}

// Steps are those the database had, by part: what GoBack is told of the version there was.
func (p Place) Steps(ctx context.Context) (had map[string]int, err error) {
	err = datadir.AsOwner(p.Dir, func() error {
		db, err := p.Open(ctx)
		if err != nil {
			return err
		}
		defer db.Close()
		steps, err := db.Applied()
		had = map[string]int{}
		for _, a := range steps {
			had[a.Part] = max(had[a.Part], a.Version)
		}
		return err
	})
	return had, err
}

var (
	// ErrCannotGoBack is a database that the version before cannot use as it is.
	ErrCannotGoBack = errors.New("the version before cannot use the database as it is now")
	// ErrByHand is one that somebody is to empty first, which this program does to none
	// that may hold what is not its own.
	ErrByHand = errors.New("what the database held before the update is to be put back by hand")
)

// GoBack readies the database of a server that does not run for the version before, whose
// steps were had. It is left as it is when that one can use it. When it cannot, what it
// held before the update takes its place with copied, and ErrCannotGoBack says so without:
// what was done since is lost.
func (p Place) GoBack(ctx context.Context, had map[string]int, copied bool) (put bool, err error) {
	err = datadir.AsOwner(p.Dir, func() error {
		db, done, err := p.alone(ctx)
		if err != nil {
			return err
		}
		defer done()
		steps, err := db.Applied()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(steps, func(a database.Applied) bool { return a.Breaks && a.Version > had[a.Part] }) {
			return nil
		}
		before := filepath.Join(p.Dir, BeforeFile)
		if _, err := os.Stat(before); err != nil {
			return fmt.Errorf("%w, and there is no copy of what it held: %w", ErrCannotGoBack, err)
		}
		if !copied {
			return ErrCannotGoBack
		}
		if db.Kind() == database.Postgres {
			return fmt.Errorf("%w: empty %s, then run SnmpLens server restore %s and start the server", ErrByHand, db, before)
		}
		at := db.String()
		db.Close()
		put = true
		return errors.Join(removeFile(at), renameFile(before, at))
	})
	return put, err
}

// ran writes down that the server is of another version than the last time, however that
// came to be.
func (s *Server) ran(p Place) error {
	const key = "version"
	values, err := s.db.Values()
	if err != nil {
		return err
	}
	was, err := values.Get(key)
	if err != nil || was == p.Version {
		return err
	}
	if was != "" {
		s.record.Add(Done{What: didUpdate, About: was + " → " + p.Version})
	}
	return values.Set(key, p.Version)
}
