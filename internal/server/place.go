package server

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/secrets"
)

// Place is where a server keeps everything: a directory of its own and, when they are said
// apart, its database, the key its identifiers are sealed with and its certificate.
type Place struct {
	// Dir is never the directory of an account's own SnmpLens.
	Dir string
	// Database is the address of its database, "" for what the directory says: the one kept
	// in AddressFile, else a file there.
	Database string
	// Key is the file that holds the key, "" for systemd's credential when it gives one,
	// else the directory's.
	Key string
	// Certificate and CertificateKey are the files of the certificate it shows, "" for
	// those of the directory.
	Certificate, CertificateKey string
}

// The files of a server's directory. What a person is asked to keep, to replace or to move
// is named in the documentation, and so in capitals here.
const (
	// DatabaseFile is the database of a server that was given no other.
	DatabaseFile = "snmplens.db"
	// AddressFile holds the address of the one it was given, with the password to it.
	AddressFile = "database.address"
	// SecretsKeyFile is the key its identifiers are sealed with.
	SecretsKeyFile = "secrets.key"
)

// What systemd hands the service when it has it (LoadCredentialEncrypted=), sealed by the
// computer's TPM when it has one.
const (
	KeyCredential     = "snmplens-key"
	AddressCredential = "snmplens-database"
)

// credential is the file systemd gives a credential in, "" when it gives none.
func credential(name string) string {
	dir := os.Getenv("CREDENTIALS_DIRECTORY")
	if dir == "" {
		return ""
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// address is that of the database.
func (p Place) address() (string, error) {
	if p.Database != "" {
		return p.Database, nil
	}
	path := credential(AddressCredential)
	if path == "" {
		path = filepath.Join(p.Dir, AddressFile)
	}
	raw, err := os.ReadFile(path)
	switch at := strings.TrimSpace(string(raw)); {
	case errors.Is(err, fs.ErrNotExist):
		return filepath.Join(p.Dir, DatabaseFile), nil
	case err != nil:
		return "", err
	case !database.IsServer(at):
		return "", fmt.Errorf("%s holds no address of a database: it is postgres://USER:PASSWORD@HOST:PORT/NAME, on one line", path)
	default:
		return at, nil
	}
}

// Open opens the database, for a server or for a command that changes what it keeps. One
// that does not answer yet is waited for until ctx ends. version is this program's.
func (p Place) Open(ctx context.Context, version string) (*database.DB, error) {
	at, err := p.address()
	if err != nil {
		return nil, err
	}
	if !database.IsServer(at) {
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			return nil, err
		}
		// SQLite gives the files it makes beside it the rights of this one.
		f, err := os.OpenFile(at, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		f.Close()
	}
	db, err := database.Open(ctx, at)
	if err != nil {
		return nil, err
	}
	db.App = version
	return db, nil
}

const keySize = 32

// readKey reads a key as "openssl rand -base64 32" writes one, or "-hex 32".
func readKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := strings.TrimSpace(string(raw))
	for _, read := range []func(string) ([]byte, error){hex.DecodeString, base64.StdEncoding.DecodeString, base64.RawStdEncoding.DecodeString} {
		if key, err := read(s); err == nil && len(key) == keySize {
			return key, nil
		}
	}
	return nil, fmt.Errorf(`%s holds no key: it is %d octets, as "openssl rand -base64 %[2]d" writes them`, path, keySize)
}

// keyFile is where the key is, and whether this program may make it there.
func (p Place) keyFile() (path string, ours bool) {
	if p.Key != "" {
		return p.Key, false
	}
	if given := credential(KeyCredential); given != "" {
		return given, false
	}
	return filepath.Join(p.Dir, SecretsKeyFile), true
}

// Secrets are the identifiers the database keeps, opened with the key it was given apart.
func (p Place) Secrets(db *database.DB) (secrets.Store, error) {
	path, ours := p.keyFile()
	key, err := readKey(path)
	if errors.Is(err, fs.ErrNotExist) && ours {
		// Another in the place of one that was lost would open nothing, and say it later.
		if n, err := secrets.Sealed(db); err != nil {
			return nil, err
		} else if n > 0 {
			return nil, fmt.Errorf("the key of the %d identifiers in the database is not there: put %s back", n, path)
		}
		key = secrets.NewKey()
		err = datadir.Write(path, []byte(base64.StdEncoding.EncodeToString(key)+"\n"))
	}
	if err != nil {
		return nil, err
	}
	store, err := secrets.OpenIn(db, key, "AES-256-GCM, with the key in "+path)
	if err != nil {
		return nil, fmt.Errorf("the key in %s does not open the database: %w", path, err)
	}
	return store, nil
}
