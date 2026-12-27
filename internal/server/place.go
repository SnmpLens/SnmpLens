package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/dirlock"
)

// Place is where a server keeps everything: a directory of its own and, when they are said
// apart, its database, the key its identifiers are sealed with and its certificate.
type Place struct {
	// Dir is never the directory of an account's own SnmpLens.
	Dir string
	// Database is the address of its database, "" for what the directory says: the one kept
	// in AddressFile, else a file there.
	Database string
	// Password is that of the database, whose address then does not hold it.
	Password string
	// Key is the file that holds the key, "" for systemd's credential when it gives one,
	// else the directory's.
	Key string
	// Given are the credentials of the service, by name, for a command that is run beside
	// it: the service itself reads them where systemd puts them. Shut says of the others why
	// this computer does not open them.
	Given map[string][]byte
	Shut  map[string]error
	// Certificate and CertificateKey are the files of the certificate it shows, "" for
	// those of the directory.
	Certificate, CertificateKey string

	// Version is this program's, which is written beside each change of the tables.
	Version string
	// By is who runs a command on it, for the record, "" for the server itself.
	By string

	// elsewhere says that its database is another than the one it works from (at).
	elsewhere bool
}

// The files of a server's directory. What a person is asked to keep, to replace or to move
// is named in the documentation, and so in capitals here.
const (
	// DatabaseFile is the database of a server that was given no other.
	DatabaseFile = "snmplens.db"
	// AddressFile holds the address of the one it was given, with the password to it.
	AddressFile = "database.address"
	// ListenFile says where the server listens, for what asks whether it is well.
	ListenFile = "server.address"
	// SecretsKeyFile is the key its identifiers are sealed with.
	SecretsKeyFile = "secrets.key"
	// GivenFile says what the server was given apart when it last started.
	GivenFile = "server.given"
)

// What systemd hands the service when it has it (LoadCredentialEncrypted=), sealed by the
// computer's TPM when it has one: a key is given with the one before it until it has taken
// its place.
const (
	KeyCredential       = "snmplens-key"
	KeyBeforeCredential = KeyCredential + oldKey
	AddressCredential   = "snmplens-database"
)

// Credentials are their names.
var Credentials = []string{KeyCredential, KeyBeforeCredential, AddressCredential}

// given is a credential, and where it is: nil when there is none of that name.
func (p Place) given(name string) (value []byte, in string, err error) {
	if value, ok := p.Given[name]; ok || p.Shut[name] != nil {
		return value, "the credential " + name, p.Shut[name]
	}
	dir := os.Getenv("CREDENTIALS_DIRECTORY")
	if dir == "" {
		return nil, "", nil
	}
	in = filepath.Join(dir, name)
	if value, err = os.ReadFile(in); errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	return value, in, err
}

// address is that of the database.
func (p Place) address() (string, error) {
	at, err := p.addressAsIs()
	if err != nil || p.Password == "" || !database.IsServer(at) || database.HasPassword(at) {
		return at, err
	}
	return database.WithPassword(at, p.Password)
}

func (p Place) addressAsIs() (string, error) {
	if p.Database != "" {
		return p.Database, nil
	}
	raw, in, err := p.given(AddressCredential)
	if raw == nil && err == nil {
		in = filepath.Join(p.Dir, AddressFile)
		if raw, err = os.ReadFile(in); errors.Is(err, fs.ErrNotExist) {
			return p.ownDatabase()
		}
	}
	if err != nil {
		return "", err
	}
	at := strings.TrimSpace(string(raw))
	if !database.IsServer(at) {
		return "", fmt.Errorf("%s holds no address of a database: it is postgres://USER:PASSWORD@HOST:PORT/NAME, on one line", in)
	}
	return at, nil
}

// ownDatabase is the one of the directory, for a server that is told of no other. When it was
// told of one the last time, it would begin again beside all it keeps.
func (p Place) ownDatabase() (string, error) {
	at := filepath.Join(p.Dir, DatabaseFile)
	was := p.givenLast().Database
	if was == "" {
		return at, nil
	}
	if _, err := os.Stat(at); err == nil {
		return at, nil // it came back to it (Use)
	}
	return "", &notGiven{p.Dir, was}
}

// notGiven is a server that is not told any more where the database it works from is.
type notGiven struct{ dir, was string }

func (e *notGiven) Error() string {
	return fmt.Sprintf("the server of %s works from %s, whose address it was given when it last started and is not any more: give it again, or delete %s for one that begins with nothing", e.dir, e.was, filepath.Join(e.dir, GivenFile))
}

// givenApart is what a server was given that its directory does not hold.
type givenApart struct {
	// Database is the one it works from, without the password to it.
	Database string `json:"database,omitempty"`
	// Key is where the key of its identifiers is.
	Key string `json:"key,omitempty"`
}

// givenLast is what the server was given when it last started.
func (p Place) givenLast() (was givenApart) {
	if raw, err := os.ReadFile(filepath.Join(p.Dir, GivenFile)); err == nil {
		_ = json.Unmarshal(raw, &was)
	}
	return was
}

// remember writes down what this server was given, for the next start and for the commands
// that are run beside it.
func (p Place) remember(db *database.DB) error {
	var is givenApart
	if p.AddressGiven() != "" {
		is.Database = db.String()
	}
	if key, ours, err := p.key(); err != nil {
		return err
	} else if !ours {
		if is.Key, err = filepath.Abs(key.in); err != nil {
			return err
		}
	}
	path := filepath.Join(p.Dir, GivenFile)
	if is == (givenApart{}) {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.MarshalIndent(is, "", "  ")
	if err != nil {
		return err
	}
	return datadir.Write(path, append(raw, '\n'))
}

// AddressGiven says where the address of the database is given, which then comes before the
// one a directory says: "" when nothing gives it.
func (p Place) AddressGiven() string {
	if p.Database != "" {
		return "its environment"
	}
	_, in, _ := p.given(AddressCredential)
	return in
}

// Open opens the database, for a server or for a command that changes what it keeps. One
// that does not answer yet is waited for until ctx ends.
func (p Place) Open(ctx context.Context) (*database.DB, error) {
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
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	db, err := database.Open(ctx, at)
	if err != nil {
		return nil, err
	}
	db.App = p.Version
	if !p.elsewhere {
		db.Before = func() error { return p.keepBefore(context.Background(), db) }
	}
	return db, nil
}

// alone opens the database of a server that does not run, and has nobody else open it until
// done.
func (p Place) alone(ctx context.Context) (db *database.DB, done func(), err error) {
	release, err := dirlock.Lock(p.Dir)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w: stop the server first", p.Dir, err)
	}
	if db, err = p.Open(ctx); err != nil {
		release()
		return nil, nil, err
	}
	letGo, err := db.Hold(func() {})
	if err != nil {
		db.Close()
		release()
		return nil, nil, fmt.Errorf("%s: %w", db, err)
	}
	return db, func() { letGo(); db.Close(); release() }, nil
}

// Wrote puts in the record what a command did, or the server itself, as what the windows do
// is.
func (p Place) Wrote(db *database.DB, what, about string) error {
	r, err := OpenRecord(db)
	if err != nil {
		return err
	}
	d := Done{Who: p.By, What: what, About: about}
	if p.By != "" {
		d.From = team.CommandLine
	}
	return r.write(d, itsDoings)
}
