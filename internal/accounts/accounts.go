// Package accounts is who may use a SnmpLens server (design/server.md): a name, a
// role and a password kept as Argon2id leaves it, in a file of its own beside
// the database. A directory (LDAP, OpenID Connect) will answer the same
// question; an account kept here is what works when it does not.
package accounts

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// Role is what a person may do, each with what the one before may.
type Role string

const (
	Reader   Role = "reader"
	Operator Role = "operator"
	Admin    Role = "admin"
)

var ranks = map[Role]int{Reader: 1, Operator: 2, Admin: 3}

// Covers says r may do what least may. A role nobody knows covers nothing.
func (r Role) Covers(least Role) bool { return ranks[r] > 0 && ranks[r] >= ranks[least] }

// ErrRefused is the one answer to a wrong name and to a wrong password.
var ErrRefused = errors.New("this name and this password do not go together")

type account struct {
	Name string `json:"name"`
	Role Role   `json:"role"`
	Salt []byte `json:"salt"`
	Hash []byte `json:"hash"`
}

// Book is the accounts of one server.
type Book struct {
	path string
	// checking has one password worked out at a time: each takes 64 MB, and
	// whoever guesses asks for as many as they like.
	checking sync.Mutex
}

// Open is the accounts kept in dir, none when there is no file yet.
func Open(dir string) *Book { return &Book{path: filepath.Join(dir, "accounts.json")} }

var name = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

const minPassword = 12

func (b *Book) read() ([]account, error) {
	raw, err := os.ReadFile(b.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []account
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", b.path, err)
	}
	return list, nil
}

// Empty says nobody has an account, so that nobody can come in.
func (b *Book) Empty() (bool, error) {
	list, err := b.read()
	return len(list) == 0, err
}

// Set gives a person an account, or a new role and a new password.
func (b *Book) Set(who string, role Role, password string) error {
	who = strings.ToLower(who)
	switch {
	case !name.MatchString(who):
		return fmt.Errorf("%q is no account name", who)
	case ranks[role] == 0:
		return fmt.Errorf("%q is no role", role)
	case len(password) < minPassword:
		return fmt.Errorf("a password has at least %d characters", minPassword)
	}
	list, err := b.read()
	if err != nil {
		return err
	}
	a := account{Name: who, Role: role, Salt: make([]byte, 16)}
	rand.Read(a.Salt)
	a.Hash = hash(password, a.Salt)
	kept := list[:0]
	for _, x := range list {
		if x.Name != who {
			kept = append(kept, x)
		}
	}
	raw, err := json.MarshalIndent(append(kept, a), "", "  ")
	if err != nil {
		return err
	}
	tmp := b.path + ".new"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, b.path)
}

// Enter is the role of who, when the password is theirs. A name nobody has
// takes as long as one somebody has.
func (b *Book) Enter(who, password string) (Role, error) {
	role, err := b.check(who, password)
	if errors.Is(err, ErrRefused) {
		// Not while the others wait to be checked: whoever guesses would keep
		// everybody out.
		time.Sleep(time.Second)
	}
	return role, err
}

func (b *Book) check(who, password string) (Role, error) {
	b.checking.Lock()
	defer b.checking.Unlock()
	list, err := b.read()
	if err != nil {
		return "", err
	}
	a := account{Salt: make([]byte, 16), Hash: make([]byte, 32)}
	for _, x := range list {
		if x.Name == strings.ToLower(who) {
			a = x
		}
	}
	if subtle.ConstantTimeCompare(hash(password, a.Salt), a.Hash) != 1 || a.Name == "" {
		return "", ErrRefused
	}
	return a.Role, nil
}

// hash is RFC 9106's second parameter set, as pkg/backup's.
func hash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
}
