package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/secrets"
)

// The key a server's identifiers are sealed with (pkg/secrets) is no part of its database:
// a copy of that, or somebody who may read it, has none of them. It is a file of the
// directory, or is given apart: a container's secret, or a credential systemd opens with
// what only that computer has, its TPM when there is one.
//
// Another key in the place of one is all that a change is, and so is one that is given apart
// from now on: a server that finds its identifiers sealed with the key before seals them
// again. It knows that one from the same name with oldKey after it, or from the directory. So
// a change that is stopped anywhere is ended by the next start.

const (
	keySize = 32
	// oldKey is after the name of a key for the one before it.
	oldKey = ".old"
)

// keyAt is a key and where it was found.
type keyAt struct {
	is []byte
	in string
}

// readKey is the key in a file.
func readKey(path string) (keyAt, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return keyAt{in: path}, err
	}
	return keyIn(raw, path)
}

// errNoKey is something else in the place of a key.
var errNoKey = fmt.Errorf(`is no key, which is %d octets as "openssl rand -base64 %[1]d" writes them`, keySize)

// keyIn reads a key as "openssl rand -base64 32" writes one, or "-hex 32".
func keyIn(raw []byte, in string) (keyAt, error) {
	s := strings.TrimSpace(string(raw))
	for _, read := range []func(string) ([]byte, error){hex.DecodeString, base64.StdEncoding.DecodeString, base64.RawStdEncoding.DecodeString} {
		if key, err := read(s); err == nil && len(key) == keySize {
			return keyAt{key, in}, nil
		}
	}
	return keyAt{in: in}, fmt.Errorf("%s %w", in, errNoKey)
}

// NewKeyFile is a key nobody chose, as its file holds it.
func NewKeyFile() []byte { return asFile(secrets.NewKey()) }

// asFile is a key as its file holds it.
func asFile(key []byte) []byte { return []byte(base64.StdEncoding.EncodeToString(key) + "\n") }

// writeKey keeps a key, on the disk for good: what is sealed with it next may be on another
// computer, which goes on when the power of this one is cut.
func writeKey(path string, key []byte) error {
	err := datadir.Write(path, asFile(key))
	if err == nil {
		datadir.SyncDir(filepath.Dir(path))
	}
	return err
}

// key is the one the identifiers are to be sealed with. ours says that it is the
// directory's, which this program makes when there is none.
func (p Place) key() (key keyAt, ours bool, err error) {
	if p.Key != "" {
		key, err = readKey(p.Key)
		return key, false, err
	}
	if raw, in, err := p.given(KeyCredential); err != nil || raw != nil {
		if err == nil {
			key, err = keyIn(raw, in)
		}
		return key, false, err
	}
	key, err = readKey(filepath.Join(p.Dir, SecretsKeyFile))
	return key, true, err
}

// keys are all that the identifiers may be sealed with: the key there is, those before it,
// and the one the server was given when it last started, which a command may not be. The
// error is that of one that is there and cannot be read.
func (p Place) keys() (keys []keyAt, err error) {
	add := func(key keyAt, why error) {
		if why == nil {
			keys = append(keys, key)
		} else if !errors.Is(why, fs.ErrNotExist) && !errors.Is(why, errNoKey) {
			err = errors.Join(err, why)
		}
	}
	key, _, why := p.key()
	add(key, why)
	own := filepath.Join(p.Dir, SecretsKeyFile)
	files := []string{own, own + oldKey}
	if p.Key != "" {
		files = append([]string{p.Key + oldKey}, files...)
	} else if raw, in, why := p.given(KeyBeforeCredential); why != nil {
		add(keyAt{}, why)
	} else if raw != nil {
		add(keyIn(raw, in))
	}
	if in := p.givenLast().Key; in != "" {
		files = append(files, in)
	}
	for _, path := range files {
		add(readKey(path))
	}
	return keys, err
}

// sealedWith is the one of keys that a database's identifiers were sealed with, nil for none
// of them. One that keeps no identifiers was sealed with none.
func sealedWith(db *database.DB, keys ...keyAt) (*keyAt, error) {
	if n, err := secrets.Sealed(db); err != nil || n == 0 {
		return nil, err
	}
	for _, key := range keys {
		if _, err := secrets.OpenIn(db, key.is, ""); err == nil {
			return &key, nil
		} else if !errors.Is(err, secrets.ErrOtherKey) {
			return nil, err
		}
	}
	return nil, nil
}

// Secrets are the identifiers the database keeps, opened with the key it was given apart.
func (p Place) Secrets(db *database.DB) (secrets.Store, error) {
	key, ours, err := p.key()
	if errors.Is(err, fs.ErrNotExist) && ours {
		// Another in the place of one that was lost would open nothing, and say it later.
		if n, err := secrets.Sealed(db); err != nil {
			return nil, err
		} else if n > 0 {
			return nil, p.withoutKey(n, key.in)
		}
		key.is = secrets.NewKey()
		err = writeKey(key.in, key.is)
	}
	if err != nil {
		return nil, err
	}
	open := func() (secrets.Store, error) {
		return secrets.OpenIn(db, key.is, "AES-256-GCM, with the key in "+key.in)
	}
	store, other := open()
	if !errors.Is(other, secrets.ErrOtherKey) {
		return store, other
	}
	keys, unread := p.keys()
	was, err := sealedWith(db, keys...)
	if err != nil {
		return nil, err
	}
	if was == nil {
		return nil, errors.Join(fmt.Errorf("the key in %s does not open the database: %w", key.in, other), unread)
	}
	n, err := secrets.Reseal(db, was.is, key.is)
	if err != nil {
		return nil, err
	}
	logs.Infof("server: the %d identifiers are sealed with the key in %s from now on, and no more with the one that was in %s", n, key.in, was.in)
	if own := filepath.Join(p.Dir, SecretsKeyFile); !ours && was.in == own {
		// Left there, it would be taken for the key by a server that is not given the other
		// one.
		if err := os.Rename(own, own+oldKey); err != nil {
			return nil, err
		}
	}
	if err := p.Wrote(db, didKey, key.in); err != nil {
		return nil, err
	}
	return open()
}

// withoutKey is a database that keeps n identifiers, and no key where there should be one.
func (p Place) withoutKey(n int, in string) error {
	if was := p.givenLast().Key; was != "" {
		return fmt.Errorf("the key of the %d identifiers in the database is not given any more: it was in %s when the server last started", n, was)
	}
	return fmt.Errorf("the key of the %d identifiers in the database is not there: put %s back", n, in)
}

// GivenKey is a key that is not the directory's to change.
type GivenKey struct {
	// In is where it is, and Credential says that it is one of systemd's.
	In         string
	Credential bool
}

func (e *GivenKey) Error() string {
	return fmt.Sprintf("the server is given its key, in %s", e.In)
}

// ChangeKey seals the identifiers of a server that does not run with a new key in the place
// of the directory's, which is kept beside it: it opens copies made of the database before,
// and nothing else any more. It says where they are.
func (p Place) ChangeKey(ctx context.Context) (is, was string, err error) {
	db, done, err := p.alone(ctx)
	if err != nil {
		return "", "", err
	}
	defer done()
	if _, err := p.Secrets(db); err != nil {
		return "", "", err
	}
	key, ours, err := p.key()
	if err != nil {
		return "", "", err
	}
	if !ours {
		return "", "", &GivenKey{key.in, p.Key == ""}
	}
	is, was = key.in, key.in+oldKey
	// The one before first: whatever stops this, both are there.
	if err := writeKey(was, key.is); err != nil {
		return "", "", err
	}
	if err := writeKey(is, secrets.NewKey()); err != nil {
		return "", "", err
	}
	_, err = p.Secrets(db)
	return is, was, err
}

// lost counts the identifiers of a database that no key there is opens: it is an error when
// one does, or cannot be read, since what comes next is not undone.
func (p Place) lost(db *database.DB) (n int, err error) {
	if n, err = secrets.Sealed(db); err != nil || n == 0 {
		return 0, err
	}
	// One that is given and is not there may only be mounted nowhere, and the server wants
	// one there, whichever it is, to start.
	if _, ours, err := p.key(); err != nil && !ours {
		return 0, fmt.Errorf("the key this server is given: %w", err)
	}
	keys, err := p.keys()
	if err != nil {
		return 0, err
	}
	key, err := sealedWith(db, keys...)
	if err != nil {
		return 0, err
	}
	if key != nil {
		return 0, &NotLost{key.in}
	}
	return n, nil
}

// NotLost is a key that was thought to be.
type NotLost struct{ In string }

func (e *NotLost) Error() string {
	return fmt.Sprintf("the key is not lost: the one in %s opens the database", e.In)
}

// Forget deletes the identifiers a database keeps when the key they were sealed with is
// lost, and says how many: they are all to be typed again. With try, it only says whether
// it would.
func (p Place) Forget(ctx context.Context, try bool) (n int, err error) {
	db, done, err := p.alone(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	if n, err = p.lost(db); err != nil || n == 0 || try {
		return n, err
	}
	// In this order, it is begun again when something stops it.
	if err := errors.Join(app.ForgetCredentials(db), accounts.ForgetSealed(db)); err != nil {
		return 0, err
	}
	if _, err = db.Exec(`DELETE FROM secrets`); err != nil {
		return 0, err
	}
	return n, p.Wrote(db, didForget, strconv.Itoa(n))
}

// TakeKey opens the identifiers a database keeps with the key of a backup (KeyOf) when the
// one they were sealed with is lost, and says how many there are. With try, it only says
// whether it would.
func (p Place) TakeKey(ctx context.Context, key []byte, try bool) (n int, err error) {
	db, done, err := p.alone(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	if n, err = p.lost(db); err != nil || n == 0 {
		return n, err
	}
	theirs, err := keyIn(key, "what the backup keeps as "+SecretsKeyFile)
	if err != nil {
		return 0, err
	}
	if with, err := sealedWith(db, theirs); err != nil {
		return 0, err
	} else if with == nil {
		return 0, errOtherBackup
	} else if try {
		return n, nil
	}
	in, err := p.goOnFrom(db, theirs)
	if err != nil {
		return 0, err
	}
	return n, p.Wrote(db, didKey, in)
}

var errOtherBackup = errors.New("its key is not the one the identifiers are sealed with: that was changed since this backup was made, or it is another server's")

// goOnFrom has a database whose identifiers are sealed with the key of a backup go on with
// that of this place, which is the backup's when there is none, and says where that is.
func (p Place) goOnFrom(db *database.DB, theirs keyAt) (in string, err error) {
	own, ours, err := p.key()
	if ours && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNoKey)) {
		return own.in, writeKey(own.in, theirs.is)
	}
	if err != nil || bytes.Equal(own.is, theirs.is) {
		return own.in, err
	}
	_, err = secrets.Reseal(db, theirs.is, own.is)
	return own.in, err
}
