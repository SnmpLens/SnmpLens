package server

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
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

// keyIn reads a key as "openssl rand -base64 32" writes one, or "-hex 32".
func keyIn(raw []byte, in string) (keyAt, error) {
	s := strings.TrimSpace(string(raw))
	for _, read := range []func(string) ([]byte, error){hex.DecodeString, base64.StdEncoding.DecodeString, base64.RawStdEncoding.DecodeString} {
		if key, err := read(s); err == nil && len(key) == keySize {
			return keyAt{key, in}, nil
		}
	}
	return keyAt{in: in}, fmt.Errorf(`%s is no key, which is %d octets as "openssl rand -base64 %[2]d" writes them`, in, keySize)
}

// NewKeyFile is a key nobody chose, as its file holds it.
func NewKeyFile() []byte { return asFile(secrets.NewKey()) }

// asFile is a key as its file holds it.
func asFile(key []byte) []byte { return []byte(base64.StdEncoding.EncodeToString(key) + "\n") }

func writeKey(path string, key []byte) error { return datadir.Write(path, asFile(key)) }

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

// keysBefore are those the identifiers may be sealed with still.
func (p Place) keysBefore() (keys []keyAt) {
	own := filepath.Join(p.Dir, SecretsKeyFile)
	files := []string{own, own + oldKey}
	if p.Key != "" {
		files = append([]string{p.Key + oldKey}, files...)
	} else if raw, in, err := p.given(KeyBeforeCredential); raw != nil && err == nil {
		if key, err := keyIn(raw, in); err == nil {
			keys = append(keys, key)
		}
	}
	for _, path := range files {
		if key, err := readKey(path); err == nil {
			keys = append(keys, key)
		}
	}
	return keys
}

// opens says whether key is the one a database's identifiers were sealed with. One that
// keeps none was sealed with none.
func opens(db *database.DB, key []byte) bool {
	n, err := secrets.Sealed(db)
	if err != nil || n == 0 {
		return false
	}
	_, err = secrets.OpenIn(db, key, "")
	return err == nil
}

// Secrets are the identifiers the database keeps, opened with the key it was given apart.
func (p Place) Secrets(db *database.DB) (secrets.Store, error) {
	key, ours, err := p.key()
	if errors.Is(err, fs.ErrNotExist) && ours {
		// Another in the place of one that was lost would open nothing, and say it later.
		if n, err := secrets.Sealed(db); err != nil {
			return nil, err
		} else if n > 0 {
			return nil, fmt.Errorf("the key of the %d identifiers in the database is not there: put %s back", n, key.in)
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
	store, err := open()
	if !errors.Is(err, secrets.ErrOtherKey) {
		return store, err
	}
	for _, was := range p.keysBefore() {
		if !opens(db, was.is) {
			continue
		}
		n, err := secrets.Reseal(db, was.is, key.is)
		if err != nil {
			return nil, err
		}
		log.Printf("server: the %d identifiers are sealed with the key in %s from now on, and no more with the one that was in %s", n, key.in, was.in)
		if own := filepath.Join(p.Dir, SecretsKeyFile); !ours && was.in == own {
			// Left there, it would be taken for the key by a server that is not given the
			// other one.
			if err := os.Rename(own, own+oldKey); err != nil {
				return nil, err
			}
		}
		if err := p.Wrote(db, didKey, key.in); err != nil {
			return nil, err
		}
		return open()
	}
	return nil, fmt.Errorf("the key in %s does not open the database: %w", key.in, err)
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

// Forget deletes the identifiers a database keeps when the key they were sealed with is
// lost, and says how many: they are all to be typed again.
func (p Place) Forget(ctx context.Context) (n int, err error) {
	db, done, err := p.alone(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	if n, err = secrets.Sealed(db); err != nil || n == 0 {
		return n, err
	}
	keys := p.keysBefore()
	if key, _, err := p.key(); err == nil {
		keys = append(keys, key)
	}
	for _, key := range keys {
		if opens(db, key.is) {
			return 0, fmt.Errorf("the key is not lost: the one in %s opens the database", key.in)
		}
	}
	// In this order, it is begun again when something stops it.
	if err := app.ForgetCredentials(db); err != nil {
		return 0, err
	}
	if _, err = db.Exec(`DELETE FROM secrets`); err != nil {
		return 0, err
	}
	return n, p.Wrote(db, didForget, strconv.Itoa(n))
}
