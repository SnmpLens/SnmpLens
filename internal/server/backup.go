package server

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/pkg/backup"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/updater"
)

// A server's backup is what its directory would hold were everything kept there: its
// database, as a file whatever it is, the key that opens the identifiers in it, and its
// certificate, so that the windows know the server that comes back. It is one file, sealed
// whole under a passphrase (pkg/backup, Seal), and one that an older version wrote is brought
// up to date as its database would have been.

// backedUp are the files in one, in this order.
var backedUp = []string{SecretsKeyFile, CertificateFile, KeyFile, DatabaseFile}

// beside is how the directories these commands make for a while begin.
const beside = ".snmplens-"

// Backup writes on to all that the server keeps, sealed under a passphrase; in is where that
// goes, for the record. The server may run meanwhile. Without readings the monitoring
// sessions are there, and what they read is not.
func (p Place) Backup(ctx context.Context, to io.Writer, in, passphrase string, readings bool) (m Moved, err error) {
	db, err := p.Open(ctx)
	if err != nil {
		return m, err
	}
	defer db.Close()
	had, err := whole(db)
	if err != nil {
		return m, err
	}
	key, err := p.keyOf(db)
	if err != nil {
		return m, err
	}
	dir, err := os.MkdirTemp(p.Dir, beside)
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(dir)
	copied := filepath.Join(dir, DatabaseFile)
	if m, err = p.copyOut(ctx, db, had, copied, readings); err != nil {
		return m, err
	}

	sealed, err := backup.Seal(to, passphrase, p.Version)
	if err != nil {
		return m, err
	}
	// The server goes on beside it.
	zipped, err := gzip.NewWriterLevel(sealed, gzip.BestSpeed)
	if err != nil {
		return m, err
	}
	all := tar.NewWriter(zipped)
	// The key first, and never in a file: it may be kept from this disk.
	if key != nil {
		if err := addTo(all, SecretsKeyFile, int64(len(key)), bytes.NewReader(key)); err != nil {
			return m, err
		}
	}
	shown := p.certificate()
	files := map[string]string{DatabaseFile: copied}
	if _, err := os.Stat(shown.cert); err == nil {
		files[CertificateFile], files[KeyFile] = shown.cert, shown.key
	}
	for _, name := range backedUp {
		if files[name] != "" {
			if err := addFile(ctx, all, name, files[name]); err != nil {
				return m, err
			}
		}
	}
	if err := errors.Join(all.Close(), zipped.Close(), sealed.Close()); err != nil {
		return m, err
	}
	if had[recordPart.Name] < len(recordPart.Steps) {
		return m, nil // the record is that of the version that runs
	}
	return m, p.Wrote(db, didBackup, in)
}

func addFile(ctx context.Context, to *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	at, err := f.Stat()
	if err != nil {
		return err
	}
	return addTo(to, name, at.Size(), until{ctx, f})
}

// until is what is read for as long as nobody stops it.
type until struct {
	ctx context.Context
	io.Reader
}

func (u until) Read(b []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.Reader.Read(b)
}

func addTo(to *tar.Writer, name string, size int64, from io.Reader) error {
	if err := to.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, ModTime: time.Now()}); err != nil {
		return err
	}
	_, err := io.Copy(to, from)
	return err
}

// whole says of which version each part of the database of a server is (applied), once it is
// known to hold one, and all of it.
func whole(db *database.DB) (map[string]int, error) {
	had, err := applied(db)
	if err != nil {
		return nil, err
	}
	if had[accounts.Part.Name] == 0 {
		return nil, fmt.Errorf("%s holds no server", db)
	}
	if had[database.ValuesPart.Name] == 0 {
		return had, nil // one that was never started
	}
	values, err := db.Values()
	if err != nil {
		return nil, err
	}
	if half, err := values.Get(beingFilled); err != nil {
		return nil, err
	} else if half != "" {
		return nil, fmt.Errorf("%s: %w", db, errHalf)
	}
	return had, nil
}

// keyOf is the key of the identifiers a database keeps, as its file writes it, nil when it
// keeps none.
func (p Place) keyOf(db *database.DB) ([]byte, error) {
	n, err := secrets.Sealed(db)
	if err != nil || n == 0 {
		return nil, err
	}
	// One that was given since the server started takes the place of the one it has when it
	// starts again.
	keys, unread := p.keys()
	key, err := sealedWith(db, keys...)
	if err != nil {
		return nil, err
	}
	if key != nil {
		return asFile(key.is), nil
	}
	is, ours, err := p.key()
	if ours && errors.Is(err, fs.ErrNotExist) {
		err = p.withoutKey(n, is.in)
	}
	if err != nil {
		return nil, err
	}
	return nil, errors.Join(fmt.Errorf("the key in %s does not open the database: %w", is.in, secrets.ErrOtherKey), unread)
}

// copyOut writes a database into a file as it is at one instant, of the version it is of: a
// server of an earlier one may be running on it.
func (p Place) copyOut(ctx context.Context, db *database.DB, had map[string]int, path string, readings bool) (m Moved, err error) {
	if db.Kind() == database.SQLite && readings {
		return m, db.CopyTo(ctx, path)
	}
	to, err := p.at(path).Open(ctx)
	if err != nil {
		return m, err
	}
	defer to.Close()
	steps, err := db.Applied()
	if err != nil {
		return m, err
	}
	if err := errors.Join(asIn(had, to), to.AppliedAs(steps)); err != nil {
		return m, err
	}
	return m, db.Snapshot(ctx, func(r *database.Tx) error {
		if err := to.In(func(tx *database.Tx) (err error) {
			m.Rows, err = tx.Fill(r, storage.Readings...)
			return err
		}); err != nil || !readings {
			return err
		}
		kept, err := storage.Open(to)
		if err != nil {
			return err
		}
		defer kept.Close()
		m.Readings, err = kept.CopyReadings(r, func(int64) {})
		return err
	})
}

// Restored says what came back.
type Restored struct {
	Moved
	backup.StreamHead
	// Certificate says that the server shows the one it showed.
	Certificate bool
}

// ErrTaken is a place that holds a server already.
var ErrTaken = errors.New("it holds a server already, which a backup does not take the place of")

// Restore gives a place that holds no server what a backup of one holds.
func (p Place) Restore(ctx context.Context, from io.Reader, passphrase string, told func(readings int64)) (r Restored, err error) {
	content, head, err := backup.Unseal(from, passphrase)
	if err != nil {
		return r, err
	}
	r.StreamHead = head
	var small map[string][]byte
	r.Moved, err = p.takes(ctx, func(copied string) (err error) {
		if small, err = unpack(until{ctx, content}, copied); err != nil {
			return err
		}
		return p.bringUp(ctx, copied, small[SecretsKeyFile], head.CreatedAt)
	}, told)
	if err != nil {
		return r, err
	}
	r.Certificate, err = p.takeCertificate(small)
	return r, err
}

// IsCopy says that a file begins as the copy a server keeps before its tables change
// (BeforeFile), and not as a backup.
func IsCopy(head []byte) bool { return bytes.HasPrefix(head, []byte("SQLite format 3\x00")) }

// RestoreCopy is Restore for that copy, which is sealed with the key the place still has.
func (p Place) RestoreCopy(ctx context.Context, from io.Reader, told func(readings int64)) (Moved, error) {
	return p.takes(ctx, func(copied string) error {
		if err := errors.Join(updater.WriteWhole(copied, until{ctx, from}), os.Chmod(copied, 0o600)); err != nil {
			return err
		}
		return p.bringUp(ctx, copied, nil, BeforeFile)
	}, told)
}

// takes gives a place that holds no server the database that write writes in a file.
func (p Place) takes(ctx context.Context, write func(copied string) error, told func(readings int64)) (m Moved, err error) {
	to, done, err := p.alone(ctx)
	if err != nil {
		return m, err
	}
	defer done()
	if taken, err := serves(to); err != nil {
		return m, err
	} else if taken {
		return m, fmt.Errorf("%w: %s", ErrTaken, to)
	}

	// Beside the file it is to be, which it then takes the place of at once.
	in := p.Dir
	if to.Kind() == database.SQLite {
		in = filepath.Dir(to.String())
	}
	dir, err := os.MkdirTemp(in, beside)
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(dir)
	copied := filepath.Join(dir, DatabaseFile)
	if err := write(copied); err != nil {
		return m, err
	}
	if to.Kind() == database.SQLite {
		to.Close()
		return m, errors.Join(removeFile(to.String()), renameFile(copied, to.String()))
	}
	was, err := p.at(copied).Open(ctx)
	if err != nil {
		return m, err
	}
	defer was.Close()
	return fill(ctx, to, was, told)
}

// unpack writes the database of a backup in a file, and gives what else is in it: a key is
// never written on a disk it may be kept from.
func unpack(content io.Reader, database string) (small map[string][]byte, err error) {
	zipped, err := gzip.NewReader(content)
	if err != nil {
		return nil, err
	}
	small = map[string][]byte{}
	for all := tar.NewReader(zipped); ; {
		h, err := all.Next()
		if errors.Is(err, io.EOF) {
			// To the end of what was sealed, or it is not known to be whole.
			_, err = io.Copy(io.Discard, zipped)
			if err == nil {
				_, err = io.Copy(io.Discard, content)
			}
			return small, err
		}
		if err != nil {
			return nil, err
		}
		if !slices.Contains(backedUp, h.Name) {
			return nil, fmt.Errorf("it holds %q, which this version knows nothing of", h.Name)
		}
		if h.Name != DatabaseFile {
			if small[h.Name], err = io.ReadAll(io.LimitReader(all, 1<<20)); err != nil {
				return nil, err
			}
			continue
		}
		f, err := os.OpenFile(database, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		w := bufio.NewWriterSize(f, 1<<20)
		_, err = io.Copy(w, all)
		if err := errors.Join(err, w.Flush(), f.Close()); err != nil {
			return nil, err
		}
	}
}

// bringUp has the database of a backup, made when made says, be of this version, and its
// identifiers sealed with the key of the place, which is the backup's where there is none.
func (p Place) bringUp(ctx context.Context, path string, key []byte, made string) error {
	if _, err := os.Stat(path); err != nil {
		return errors.New("it holds no database")
	}
	db, err := p.at(path).Open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := applied(db); err != nil {
		return err
	}
	if yes, err := serves(db); err != nil {
		return err
	} else if !yes {
		return errors.New("it holds no server: nobody has an account in it")
	}
	// In what comes back, and not after: it is there or nothing is.
	if err := p.Wrote(db, didRestore, made); err != nil {
		return err
	}
	if key == nil {
		return nil // it had no identifiers
	}
	theirs, err := keyIn(key, "what it holds as "+SecretsKeyFile)
	if err != nil {
		return err
	}
	_, err = p.goOnFrom(db, theirs)
	return err
}

// KeyOf is the key in a backup, for Place.TakeKey. It comes first there, so one that is
// damaged further on has it still.
func KeyOf(from io.Reader, passphrase string) (key []byte, head backup.StreamHead, err error) {
	content, head, err := backup.Unseal(from, passphrase)
	if err != nil {
		return nil, head, err
	}
	zipped, err := gzip.NewReader(content)
	if err != nil {
		return nil, head, err
	}
	all := tar.NewReader(zipped)
	if h, err := all.Next(); err != nil {
		return nil, head, err
	} else if h.Name != SecretsKeyFile {
		return nil, head, errors.New("it holds no key: its server kept no identifiers")
	}
	key, err = io.ReadAll(io.LimitReader(all, 1<<10))
	return key, head, err
}

// takeCertificate has the server show the certificate of a backup, unless it was given one
// or has made its own.
func (p Place) takeCertificate(files map[string][]byte) (bool, error) {
	own := p.certificate()
	if _, err := os.Stat(own.cert); p.Certificate != "" || p.CertificateKey != "" || err == nil || files[CertificateFile] == nil {
		return false, nil
	}
	return true, errors.Join(datadir.Write(own.key, files[KeyFile]), datadir.Write(own.cert, files[CertificateFile]))
}

// removeFile takes away a database kept in a file, with what SQLite may have left beside it.
func removeFile(path string) error {
	for _, beside := range []string{"-wal", "-shm", ""} {
		if err := os.Remove(path + beside); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// forgetHalves takes away what a command that was killed left in a directory. One that was
// begun today may be at work.
func forgetHalves(dir string) {
	left, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range left {
		if at, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), beside) && time.Since(at.ModTime()) > 24*time.Hour {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				logs.Warnf("server: %v", err)
			}
		}
	}
}
