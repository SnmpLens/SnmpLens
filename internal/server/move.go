package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/library"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/storage"
)

// parts are what the database of a server is made of, each kept by whoever reads it.
var parts = []database.Part{accounts.Part, recordPart, secrets.Part, storage.Part, app.TeamPart, library.Part, database.ValuesPart}

// upToDate gives a database every table a server has, whatever version left it.
func upToDate(db *database.DB) error {
	for _, p := range parts {
		if err := p.Migrate(db); err != nil {
			return err
		}
	}
	return nil
}

// asIn gives a database the tables of another, of the version that one is of, which had is
// the steps of (applied): steps never change once they are released, so any before this
// program's can be made.
func asIn(had map[string]int, db *database.DB) error {
	for _, p := range parts {
		p.Steps = p.Steps[:had[p.Name]]
		if err := p.Migrate(db); err != nil {
			return err
		}
	}
	return nil
}

// applied is how many steps each part of a database had, which are of this program or of an
// earlier one.
func applied(db *database.DB) (map[string]int, error) {
	steps, err := db.Applied()
	if err != nil {
		return nil, err
	}
	had := map[string]int{}
	for _, a := range steps {
		had[a.Part] = max(had[a.Part], a.Version)
	}
	for name, steps := range had {
		if i := slices.IndexFunc(parts, func(p database.Part) bool { return p.Name == name }); i < 0 || steps > len(parts[i].Steps) {
			return nil, fmt.Errorf("%s was brought up to date by a later version of SnmpLens than this one", db)
		}
	}
	return had, nil
}

// beingFilled is a value a database has while another is copied into it: half of a server
// is not one to work from, and may be written over.
const beingFilled = "being filled"

// errHalf is one that was left so.
var errHalf = errors.New("another database was being copied into it, and that did not end: begin again, or empty it")

// Moved is what was copied from a database into another.
type Moved struct {
	Rows, Readings int64
}

// fill has a database that holds no server hold the one of another, whichever kind each is.
func fill(ctx context.Context, to, from *database.DB, told func(readings int64)) (m Moved, err error) {
	// What a later version keeps there and this one knows nothing of would be left behind.
	if _, err := applied(from); err != nil {
		return m, err
	}
	if err := errors.Join(upToDate(from), upToDate(to)); err != nil {
		return m, err
	}
	kept, err := storage.Open(to)
	if err != nil {
		return m, err
	}
	defer kept.Close()
	if err := from.Snapshot(ctx, func(r *database.Tx) error {
		if err := to.In(func(tx *database.Tx) error {
			if m.Rows, err = tx.Fill(r, storage.Readings...); err != nil {
				return err
			}
			return tx.Values().Set(beingFilled, "yes")
		}); err != nil {
			return err
		}
		// Apart, a batch at a time: there may be hundreds of millions.
		m.Readings, err = kept.CopyReadings(r, told)
		return err
	}); err != nil {
		return m, err
	}
	values, err := to.Values()
	if err != nil {
		return m, err
	}
	return m, values.Set(beingFilled, "")
}

// serves says whether a database holds a server somebody may come to, or only half of one.
func serves(db *database.DB) (yes bool, err error) {
	if err := upToDate(db); err != nil {
		return false, err
	}
	values, err := db.Values()
	if err != nil {
		return false, err
	}
	if half, err := values.Get(beingFilled); half != "" || err != nil {
		return false, err
	}
	book, err := accounts.Open(db)
	if err != nil {
		return false, err
	}
	none, err := book.Empty()
	return !none, err
}

// at is the place with its database at address: where its directory says when that is "",
// whatever the environment does.
func (p Place) at(address string) Place {
	p.Database, p.elsewhere = address, address != ""
	return p
}

// InFile is the address of a database kept in a file of the directory.
const InFile = "file"

// Use has the server of a directory, which does not run, work from another database, and says
// which: address is a PostgreSQL server's, or InFile. What the one it worked from holds is
// copied into it, unless apart says to leave each as it is.
func (p Place) Use(ctx context.Context, address string, apart bool, told func(readings int64)) (at string, m Moved, err error) {
	file := filepath.Join(p.Dir, DatabaseFile)
	next := address
	if address == InFile {
		next = file
	} else if !database.IsServer(address) {
		return "", m, fmt.Errorf(`%q is no address of a database: it is postgres://USER@HOST:PORT/NAME, or "%s" for one in the directory`, address, InFile)
	}
	was := ""
	if !apart {
		// What it is given now, unless that is where it goes.
		from := p
		if address == p.Database {
			from = p.at("")
		}
		var lost *notGiven
		if was, err = from.address(); errors.As(err, &lost) {
			if at, err := database.Where(next); err == nil && at == lost.was {
				was = next // it is given again
			}
		}
		if err != nil && was == "" {
			return "", m, err
		}
	}
	to, done, err := p.at(next).alone(ctx)
	if err != nil {
		return "", m, err
	}
	defer done()
	at = to.String()
	taken, err := serves(to)
	if err != nil {
		return at, m, err
	}
	copied := false
	if !apart {
		wasAt, err := database.Where(was)
		if err != nil {
			return at, m, err
		}
		if wasAt != at {
			if m, copied, err = p.bring(ctx, was, to, taken, told); err != nil {
				return at, m, err
			}
		}
	}
	// What it holds is of no use without the key it was sealed with.
	if _, err := p.Secrets(to); err != nil {
		return at, m, err
	}
	if err := p.Wrote(to, didDatabase, at); err != nil {
		return at, m, err
	}
	kept, aside := filepath.Join(p.Dir, AddressFile), ".before-"+time.Now().Format("20060102-150405")
	switch address {
	case InFile:
		err = os.Remove(kept)
	case p.Database:
		// It is given at each start, and may hold a password that is not to be here.
		err = os.Rename(kept, kept+aside)
	default:
		err = datadir.Write(kept, []byte(address+"\n"))
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return at, m, err
	}
	if !copied || was != file {
		return at, m, nil
	}
	// Left under its name, it would be taken for the server's one day.
	return at, m, renameFile(file, file+aside)
}

// Behind is the database a directory has a server in when this place is given another one,
// "" when it has none.
func (p Place) Behind(ctx context.Context) (string, error) {
	if p.Database == "" {
		return "", nil
	}
	was, err := p.at("").address()
	if err != nil {
		return "", err
	}
	if !database.IsServer(was) {
		if _, err := os.Stat(was); errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
	}
	db, err := p.at(was).Open(ctx)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if yes, err := serves(db); err != nil || !yes {
		return "", err
	}
	return db.String(), nil
}

// Described is what a server works from.
type Described struct {
	// Database is where it is, without the password to it.
	Database string
	database.About
	Accounts int
	// Applied are the changes its tables went through.
	Applied []database.Applied
}

// Describe says what a server works from, and changes nothing there.
func (p Place) Describe(ctx context.Context) (d Described, err error) {
	db, err := p.Open(ctx)
	if err != nil {
		return d, err
	}
	defer db.Close()
	d.Database = db.String()
	if d.About, err = db.About(); err != nil {
		return d, err
	}
	if d.Applied, err = db.Applied(); err != nil {
		return d, err
	}
	for _, a := range d.Applied {
		if a.Part == accounts.Part.Name {
			err = db.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&d.Accounts)
			break
		}
	}
	return d, err
}

// renameFile renames a database kept in a file, with what SQLite may have left beside it.
func renameFile(from, to string) error {
	for _, beside := range []string{"-wal", "-shm", ""} {
		if err := os.Rename(from+beside, to+beside); err != nil && (beside == "" || !errors.Is(err, fs.ErrNotExist)) {
			return err
		}
	}
	return nil
}

// bring copies the database a server worked from until now into the next one, when it holds
// something and the next one, which taken says, does not.
func (p Place) bring(ctx context.Context, was string, to *database.DB, taken bool, told func(int64)) (m Moved, copied bool, err error) {
	if !database.IsServer(was) {
		if _, err := os.Stat(was); errors.Is(err, fs.ErrNotExist) {
			return m, false, nil
		}
	}
	from, err := p.at(was).Open(ctx)
	if err != nil {
		return m, false, fmt.Errorf("what it worked from cannot be copied: %w", err)
	}
	defer from.Close()
	letGo, err := from.Hold(func() {})
	if err != nil {
		return m, false, fmt.Errorf("%s: %w", from, err)
	}
	defer letGo()
	switch full, err := serves(from); {
	case err != nil || !full:
		return m, false, err
	case taken:
		return m, false, fmt.Errorf("%w: %s, which the server works from, and %s", ErrBoth, from, to)
	}
	// The next one is of no use without them either, and a copy may take hours.
	if _, err := p.Secrets(from); err != nil {
		return m, false, err
	}
	m, err = fill(ctx, to, from, told)
	return m, true, err
}

// ErrBoth is a server in each of two databases, of which one would be left behind.
var ErrBoth = errors.New("both hold a server, and one is not copied over the other")
