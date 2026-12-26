// Package accounts is who may use a SnmpLens server (design/server.md): a name,
// what they may do, and a password kept as Argon2id leaves it, in a file of its
// own beside the database. A directory (LDAP, OpenID Connect) will answer the
// same question; an account kept here is what works when it does not.
package accounts

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"SnmpLens/pkg/dirlock"
)

// Role is what a person may do, each with what the one before may.
type Role string

const (
	Reader   Role = "reader"
	Operator Role = "operator"
	Admin    Role = "admin"
)

// Roles are all of them, the least first.
var Roles = []Role{Reader, Operator, Admin}

// Covers says r may do what least may. A role nobody knows covers nothing.
func (r Role) Covers(least Role) bool {
	return slices.Contains(Roles, r) && slices.Index(Roles, r) >= slices.Index(Roles, least)
}

var (
	// ErrRefused is the one answer to a wrong name and to a wrong password.
	ErrRefused = errors.New("this name and this password do not go together")
	// ErrDisabled is told to whoever gave the right password.
	ErrDisabled = errors.New("this account is switched off")
	// ErrSignedOut is a token that is no longer worth anything.
	ErrSignedOut = errors.New("this computer is no longer signed in")
	ErrNobody    = errors.New("nobody has an account of this name")
	ErrTaken     = errors.New("an account has this name already")
	// ErrLastAdmin keeps somebody able to undo what is being done.
	ErrLastAdmin = errors.New("this is the last administrator who can sign in")
)

// Account is a person who may come in.
type Account struct {
	Name string `json:"name"`
	Role Role   `json:"role"`
	// Writes lets them change values on the devices (SET): no role has it.
	Writes bool `json:"writes,omitempty"`
	// Groups are the groups of targets they are held to, by ID, every one when
	// there is none. An administrator is held to none.
	Groups   []string  `json:"groups,omitempty"`
	Disabled bool      `json:"disabled,omitempty"`
	Made     time.Time `json:"made"`
	Salt     []byte    `json:"salt"`
	Hash     []byte    `json:"hash"`
	Tokens   []Token   `json:"tokens,omitempty"`
}

// Token is a computer that stays signed in: what it shows is never kept, only
// what it hashes to.
type Token struct {
	ID    string    `json:"id"`
	Hash  []byte    `json:"hash"`
	From  string    `json:"from,omitempty"` // what the computer calls itself
	Kept  bool      `json:"kept,omitempty"`
	Made  time.Time `json:"made"`
	Seen  time.Time `json:"seen"`
	Until time.Time `json:"until"`
}

// How long a token is worth something since it was last used: one kept on a
// computer, and one that lasts as long as its window.
const (
	keptFor   = 30 * 24 * time.Hour
	windowFor = 12 * time.Hour
	maxTokens = 32
)

func (t Token) lasts() time.Duration {
	if t.Kept {
		return keptFor
	}
	return windowFor
}

// Scoped says the account sees some groups of targets and not the others.
func (a Account) Scoped() bool { return a.Role != Admin && len(a.Groups) > 0 }

// SameRights says that a connection made as a may go on as b: nothing it was let
// in for has changed.
func (a Account) SameRights(b Account) bool {
	return a.Name == b.Name && a.Role == b.Role && a.Writes == b.Writes && a.Disabled == b.Disabled &&
		slices.Equal(a.Groups, b.Groups) && slices.Equal(a.Hash, b.Hash)
}

// Holds says the token of this ID still lets the account in.
func (a Account) Holds(token string, now time.Time) bool {
	return !a.Disabled && slices.ContainsFunc(a.Tokens, func(t Token) bool { return t.ID == token && now.Before(t.Until) })
}

// Book is the accounts of one server. The command line writes the same file as
// the server that runs: each reads it again when it has changed.
type Book struct {
	path string
	now  func() time.Time
	// checking bounds how many passwords are worked out at a time: each takes
	// 64 MB, and whoever guesses asks for as many as they like.
	checking chan struct{}

	mu   sync.Mutex
	list []Account
	file os.FileInfo
}

// Open is the accounts kept in dir, none when there is no file yet.
func Open(dir string) *Book {
	return &Book{path: filepath.Join(dir, "accounts.json"), now: time.Now, checking: make(chan struct{}, 2)}
}

var goodName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// GoodName says whether an account may be called this, in small letters.
func GoodName(name string) bool { return goodName.MatchString(strings.ToLower(name)) }

// What a password is held to. The longest is there for what works it out.
const (
	MinPassword = 12
	maxPassword = 256
)

type file struct {
	Version  int       `json:"version"`
	Accounts []Account `json:"accounts"`
}

// read gives the accounts as the file has them now. What it gives is not to be
// written to.
func (b *Book) read() ([]Account, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info, err := os.Stat(b.path)
	if errors.Is(err, os.ErrNotExist) {
		b.list, b.file = nil, nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if b.file != nil && b.file.Size() == info.Size() && b.file.ModTime().Equal(info.ModTime()) && os.SameFile(b.file, info) {
		return b.list, nil
	}
	raw, err := os.ReadFile(b.path)
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", b.path, err)
	}
	if f.Version != 1 {
		return nil, fmt.Errorf("%s is of another version of SnmpLens", b.path)
	}
	b.list, b.file = f.Accounts, info
	return b.list, nil
}

// change writes what do makes of the accounts, alone among the processes that
// may.
func (b *Book) change(do func(list []Account) ([]Account, error)) error {
	var release func()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var err error
		if release, err = dirlock.LockFile(b.path + ".lock"); err == nil {
			break
		}
		if !errors.Is(err, dirlock.ErrInUse) || time.Now().After(end) {
			return err
		}
	}
	defer release()
	was, err := b.read()
	if err != nil {
		return err
	}
	list := slices.Clone(was)
	for i := range list {
		list[i].Tokens = slices.Clone(list[i].Tokens)
	}
	if list, err = do(list); err != nil {
		return err
	}
	if admins(was) > 0 && admins(list) == 0 {
		return ErrLastAdmin
	}
	raw, err := json.MarshalIndent(file{1, list}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.path), ".accounts-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), b.path)
}

func admins(list []Account) (n int) {
	for _, a := range list {
		if a.Role == Admin && !a.Disabled {
			n++
		}
	}
	return n
}

func at(list []Account, name string) int {
	return slices.IndexFunc(list, func(a Account) bool { return a.Name == name })
}

// changeOne writes what do makes of one account.
func (b *Book) changeOne(name string, do func(*Account) error) error {
	return b.change(func(list []Account) ([]Account, error) {
		i := at(list, strings.ToLower(name))
		if i < 0 {
			return nil, ErrNobody
		}
		return list, do(&list[i])
	})
}

// Empty says nobody has an account, so that nobody can come in.
func (b *Book) Empty() (bool, error) {
	list, err := b.read()
	return len(list) == 0, err
}

// List is everybody, without what proves who they are.
func (b *Book) List() ([]Account, error) {
	list, err := b.read()
	out := make([]Account, len(list))
	for i, a := range list {
		a.Salt, a.Hash = nil, nil
		a.Tokens = slices.Clone(a.Tokens)
		for j := range a.Tokens {
			a.Tokens[j].Hash = nil
		}
		out[i] = a
	}
	slices.SortFunc(out, func(a, b Account) int { return strings.Compare(a.Name, b.Name) })
	return out, err
}

// Get is one account as it is now.
func (b *Book) Get(name string) (Account, error) {
	list, err := b.read()
	if err != nil {
		return Account{}, err
	}
	if i := at(list, strings.ToLower(name)); i >= 0 {
		return list[i], nil
	}
	return Account{}, ErrNobody
}

func checkRole(r Role) error {
	if !slices.Contains(Roles, r) {
		return fmt.Errorf("%q is no role: %s, %s or %s", r, Reader, Operator, Admin)
	}
	return nil
}

// CheckPassword says why a password is not one.
func CheckPassword(password string) error {
	if len([]rune(password)) < MinPassword {
		return fmt.Errorf("a password has at least %d characters", MinPassword)
	}
	if len(password) > maxPassword {
		return fmt.Errorf("a password has at most %d characters", maxPassword)
	}
	return nil
}

func (a *Account) setPassword(password string) {
	a.Salt = make([]byte, 16)
	rand.Read(a.Salt)
	a.Hash = hash(password, a.Salt)
	a.Tokens = nil
}

// Add gives a person an account.
func (b *Book) Add(name, password string, r Rights) error {
	name = strings.ToLower(name)
	if !goodName.MatchString(name) {
		return fmt.Errorf("%q is no account name: letters, digits, and . _ - after the first", name)
	}
	if err := errors.Join(checkRole(r.Role), CheckPassword(password)); err != nil {
		return err
	}
	a := Account{Name: name, Made: b.now().UTC()}
	a.give(r)
	a.setPassword(password)
	return b.change(func(list []Account) ([]Account, error) {
		if at(list, name) >= 0 {
			return nil, ErrTaken
		}
		return append(list, a), nil
	})
}

// Rights are what an administrator decides of an account.
type Rights struct {
	Role     Role     `json:"role"`
	Writes   bool     `json:"writes,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

func (a *Account) give(r Rights) {
	a.Role, a.Writes, a.Groups, a.Disabled = r.Role, r.Writes, r.Groups, r.Disabled
}

// Rights are what a person may do.
func (a *Account) Rights() Rights {
	return Rights{Role: a.Role, Writes: a.Writes, Groups: slices.Clone(a.Groups), Disabled: a.Disabled}
}

// SetRights changes what a person may do. One switched off is signed out
// everywhere.
func (b *Book) SetRights(name string, r Rights) error {
	return b.ChangeRights(name, func(Rights) (Rights, error) { return r, nil })
}

// ChangeRights is SetRights, to what change makes of those there are.
func (b *Book) ChangeRights(name string, change func(Rights) (Rights, error)) error {
	return b.changeOne(name, func(a *Account) error {
		r, err := change(a.Rights())
		if err != nil {
			return err
		}
		if err := checkRole(r.Role); err != nil {
			return err
		}
		if a.give(r); a.Disabled {
			a.Tokens = nil
		}
		return nil
	})
}

// SetPassword changes a password, and signs the person out everywhere: whoever
// had the old one may be who it is changed for.
func (b *Book) SetPassword(name, password string) error {
	if err := CheckPassword(password); err != nil {
		return err
	}
	return b.changeOne(name, func(a *Account) error {
		a.setPassword(password)
		return nil
	})
}

// ChangePassword is SetPassword by whoever has just entered as a: refused when the
// password has been changed since, which is somebody else's doing. It gives the account
// with the one it has now.
func (b *Book) ChangePassword(a Account, password string) (is Account, err error) {
	if err := CheckPassword(password); err != nil {
		return Account{}, err
	}
	err = b.changeOne(a.Name, func(now *Account) error {
		if !slices.Equal(now.Hash, a.Hash) {
			return ErrRefused
		}
		now.setPassword(password)
		is = *now
		return nil
	})
	return is, err
}

// Remove takes an account away.
func (b *Book) Remove(name string) error {
	return b.change(func(list []Account) ([]Account, error) {
		i := at(list, strings.ToLower(name))
		if i < 0 {
			return nil, ErrNobody
		}
		return slices.Delete(list, i, i+1), nil
	})
}

// Enter is the account of name, when the password is theirs. A name nobody has
// takes as long as one somebody has.
func (b *Book) Enter(name, password string) (Account, error) {
	list, err := b.read()
	if err != nil {
		return Account{}, err
	}
	a := Account{Salt: make([]byte, 16), Hash: make([]byte, 32)}
	i := at(list, strings.ToLower(name))
	if i >= 0 {
		a = list[i]
	}
	if len(password) > maxPassword {
		return Account{}, ErrRefused
	}
	b.checking <- struct{}{}
	right := subtle.ConstantTimeCompare(hash(password, a.Salt), a.Hash) == 1
	<-b.checking
	switch {
	case !right || i < 0:
		return Account{}, ErrRefused
	case a.Disabled:
		return Account{}, ErrDisabled
	}
	return a, nil
}

// hash is RFC 9106's second parameter set, as pkg/backup's.
func hash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
}

// tokenMark is how a token begins, so that one found in a file or a log is known
// for what it is.
const tokenMark = "snmplens"

// SignIn gives a computer a token its owner may come back with, and says until when:
// to a as Enter let them in, which takes a moment. A password that was changed
// meanwhile lets nobody in.
func (b *Book) SignIn(a Account, from string, keep bool) (token string, t Token, err error) {
	secret := make([]byte, 32)
	rand.Read(secret)
	id := make([]byte, 6)
	rand.Read(id)
	now := b.now().UTC()
	sum := sha256.Sum256(secret)
	t = Token{ID: hex.EncodeToString(id), Hash: sum[:], From: cut(from, 64), Kept: keep, Made: now, Seen: now}
	t.Until = now.Add(t.lasts())
	err = b.changeOne(a.Name, func(is *Account) error {
		if is.Disabled {
			return ErrDisabled
		}
		if !slices.Equal(is.Hash, a.Hash) {
			return ErrRefused
		}
		is.Tokens = slices.DeleteFunc(is.Tokens, func(x Token) bool { return !now.Before(x.Until) })
		for len(is.Tokens) >= maxTokens {
			oldest := 0
			for i, x := range is.Tokens {
				if x.Seen.Before(is.Tokens[oldest].Seen) {
					oldest = i
				}
			}
			is.Tokens = slices.Delete(is.Tokens, oldest, oldest+1)
		}
		is.Tokens = append(is.Tokens, t)
		return nil
	})
	return strings.Join([]string{tokenMark, t.ID, base64.RawURLEncoding.EncodeToString(secret)}, "_"), t, err
}

// Resume is the account a token was given to. It costs no password's work: what
// is compared was drawn at random, and cannot be guessed.
func (b *Book) Resume(token string) (Account, Token, error) {
	parts := strings.SplitN(token, "_", 3)
	if len(parts) != 3 || parts[0] != tokenMark {
		return Account{}, Token{}, ErrSignedOut
	}
	secret, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Account{}, Token{}, ErrSignedOut
	}
	list, err := b.read()
	if err != nil {
		return Account{}, Token{}, err
	}
	sum, now := sha256.Sum256(secret), b.now()
	for _, a := range list {
		for _, t := range a.Tokens {
			if t.ID != parts[1] || subtle.ConstantTimeCompare(t.Hash, sum[:]) != 1 || !now.Before(t.Until) {
				continue
			}
			if a.Disabled {
				return Account{}, Token{}, ErrDisabled
			}
			return a, t, nil
		}
	}
	return Account{}, Token{}, ErrSignedOut
}

// Renew has a token that is used last as long again, written when a tenth of its
// time has gone and not at every use.
func (b *Book) Renew(name, id string) error {
	now := b.now().UTC()
	a, err := b.Get(name)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(a.Tokens, func(t Token) bool { return t.ID == id })
	if i < 0 {
		return ErrSignedOut
	}
	if now.Sub(a.Tokens[i].Seen) < a.Tokens[i].lasts()/10 {
		return nil
	}
	return b.changeOne(name, func(a *Account) error {
		for i := range a.Tokens {
			if t := &a.Tokens[i]; t.ID == id {
				t.Seen, t.Until = now, now.Add(t.lasts())
			}
		}
		return nil
	})
}

// SignOut takes a token back: every one of the account's when id is empty.
func (b *Book) SignOut(name, id string) error {
	return b.changeOne(name, func(a *Account) error {
		a.Tokens = slices.DeleteFunc(a.Tokens, func(t Token) bool { return id == "" || t.ID == id })
		return nil
	})
}

// RandomPassword is one nobody chose, easy to copy by hand: twenty letters and
// digits none of which is taken for another, about a hundred bits.
func RandomPassword() string {
	const from = "abcdefghjkmnpqrstuvwxyz23456789"
	var s strings.Builder
	b := make([]byte, 1)
	for n := 0; n < 20; {
		// Those past the last whole round would make the first letters likelier.
		if rand.Read(b); int(b[0]) >= 256-256%len(from) {
			continue
		}
		if n > 0 && n%5 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(from[int(b[0])%len(from)])
		n++
	}
	return s.String()
}

func cut(s string, n int) string {
	r := []rune(strings.ToValidUTF8(s, "?"))
	return string(r[:min(len(r), n)])
}
