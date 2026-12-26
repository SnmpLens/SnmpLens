// Package accounts is who may use a SnmpLens server (design/server.md): a name,
// what they may do, a password kept as Argon2id leaves it, and the computers that stay
// signed in. A directory (LDAP, OpenID Connect) will answer the same question; an
// account kept here is what works when it does not.
package accounts

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/database"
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
	// ErrCrowded is told to whoever comes when too many passwords wait to be looked at.
	ErrCrowded = errors.New("too many people are signing in at once: try again in a moment")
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
	// Mibs lets them change the MIBs everybody has, as an administrator may.
	Mibs bool `json:"mibs,omitempty"`
	// Agent lets an AI agent on their computer read what they see: no role has it, since
	// what a device answers then goes to whoever runs the model behind the agent.
	Agent bool `json:"agent,omitempty"`
	// Groups are the groups of targets they are held to, by ID, every one when
	// there is none. An administrator is held to none.
	Groups   []string  `json:"groups,omitempty"`
	Disabled bool      `json:"disabled,omitempty"`
	Made     time.Time `json:"made"`
	Tokens   []Token   `json:"tokens,omitempty"`
	password string
}

// Token is a computer that stays signed in: what it shows is never kept, only
// what it hashes to.
type Token struct {
	ID string `json:"id"`
	// From is what the computer calls itself, and Place where it was last seen.
	From  string `json:"from,omitempty"`
	Place string `json:"place,omitempty"`
	Kept  bool   `json:"kept,omitempty"`
	// Agent says that it is what their AI agent comes in with: it reads, and that is all.
	Agent bool      `json:"agent,omitempty"`
	Made  time.Time `json:"made"`
	Seen  time.Time `json:"seen"`
	Until time.Time `json:"until"`
	hash  []byte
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
	return a.Name == b.Name && a.Role == b.Role && a.Writes == b.Writes && a.Mibs == b.Mibs && a.Agent == b.Agent && a.Disabled == b.Disabled &&
		slices.Equal(a.Groups, b.Groups) && a.password == b.password
}

// Like is a, by the password and with the tokens of b: what it may do now, while its
// password is being changed.
func (a Account) Like(b Account) Account {
	a.password, a.Tokens = b.password, b.Tokens
	return a
}

// Holds says the token of this ID still lets the account in.
func (a Account) Holds(token string, now time.Time) bool {
	return !a.Disabled && slices.ContainsFunc(a.Tokens, func(t Token) bool { return t.ID == token && now.Before(t.Until) })
}

// Book is the accounts of one server. The command line writes in the same database as
// the server that runs.
type Book struct {
	db  *database.DB
	now func() time.Time
	// expected and strangers bound how many passwords are worked out at a time: each takes
	// 64 MB, and whoever guesses asks for as many as they like. Those who have come in from
	// where they are do not wait behind those who have not.
	expected, strangers *lane

	mu   sync.Mutex
	list []Account
	read time.Time
}

// fresh is how long what was read is good for: every call of every window asks who is
// calling, and the command line may have changed it.
const fresh = time.Second

// Open is the accounts a database keeps.
func Open(db *database.DB) (*Book, error) {
	if err := Part.Migrate(db); err != nil {
		return nil, err
	}
	return &Book{db: db, now: time.Now, expected: newLane(32), strangers: newLane(8)}, nil
}

var goodName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// GoodName says whether an account may be called this, in small letters.
func GoodName(name string) bool { return goodName.MatchString(strings.ToLower(name)) }

// What a password is held to. The longest is there for what works it out.
const (
	MinPassword = 12
	maxPassword = 256
)

// all gives the accounts, in the order of their names. What it gives is not to be written
// to.
func (b *Book) all() ([]Account, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.list != nil && time.Since(b.read) < fresh {
		return b.list, nil
	}
	list, err := load(b.db)
	if err != nil {
		if database.Away(err) && b.list != nil {
			return b.list, nil // which nobody can change meanwhile
		}
		return nil, err
	}
	b.list, b.read = list, time.Now()
	return list, nil
}

// change writes to the accounts, alone among the programs that may, and has them read
// again.
func (b *Book) change(do func(*database.Tx) error) error {
	err := b.db.In(func(tx *database.Tx) error {
		if err := tx.Alone("accounts"); err != nil {
			return err
		}
		return do(tx)
	})
	b.mu.Lock()
	defer b.mu.Unlock()
	if list, err := load(b.db); err == nil {
		b.list, b.read = list, time.Now()
	} else {
		b.read = time.Time{}
	}
	return err
}

// changeOne is change of one account, which do is given as it is.
func (b *Book) changeOne(name string, do func(*database.Tx, Account) error) error {
	return b.change(func(tx *database.Tx) error {
		a := Account{Name: strings.ToLower(name)}
		err := tx.QueryRow(`SELECT disabled, COALESCE(password, '') FROM accounts WHERE name = ?`, a.Name).Scan(&a.Disabled, &a.password)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNobody
		}
		if err != nil {
			return err
		}
		return do(tx, a)
	})
}

// keepsAdmin is do, unless it leaves nobody who can let the others in.
func keepsAdmin(tx *database.Tx, do func() error) error {
	count := func() (n int, err error) {
		err = tx.QueryRow(`SELECT COUNT(*) FROM accounts WHERE role = ? AND NOT disabled`, Admin).Scan(&n)
		return n, err
	}
	was, err := count()
	if err = errors.Join(err, do()); err != nil {
		return err
	}
	if is, err := count(); err != nil || was == 0 || is > 0 {
		return err
	}
	return ErrLastAdmin
}

func at(list []Account, name string) int {
	return slices.IndexFunc(list, func(a Account) bool { return a.Name == name })
}

// Empty says nobody has an account, so that nobody can come in.
func (b *Book) Empty() (bool, error) {
	list, err := b.all()
	return len(list) == 0, err
}

// List is everybody.
func (b *Book) List() ([]Account, error) {
	list, err := b.all()
	return slices.Clone(list), err
}

// Get is one account as it is now.
func (b *Book) Get(name string) (Account, error) {
	list, err := b.all()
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

// Add gives a person an account.
func (b *Book) Add(name, password string, r Rights) error {
	name = strings.ToLower(name)
	if !goodName.MatchString(name) {
		return fmt.Errorf("%q is no account name: letters, digits, and . _ - after the first", name)
	}
	if err := errors.Join(checkRole(r.Role), CheckPassword(password)); err != nil {
		return err
	}
	kept := keep(password)
	return b.change(func(tx *database.Tx) error {
		done, err := tx.Exec(`INSERT INTO accounts (name, role, writes, mibs, agent, disabled, password, made_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (name) DO NOTHING`,
			name, r.Role, r.Writes, r.Mibs, r.Agent, r.Disabled, kept, database.Stamp(b.now()))
		if err != nil {
			return err
		}
		if n, err := done.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, ErrTaken)
		}
		return hold(tx, name, r.Groups)
	})
}

// hold gives an account the groups it is held to.
func hold(tx *database.Tx, name string, groups []string) error {
	if _, err := tx.Exec(`DELETE FROM account_groups WHERE account = ?`, name); err != nil {
		return err
	}
	for _, g := range groups {
		if _, err := tx.Exec(`INSERT INTO account_groups (account, group_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, name, g); err != nil {
			return err
		}
	}
	return nil
}

// Rights are what an administrator decides of an account.
type Rights struct {
	Role     Role     `json:"role"`
	Writes   bool     `json:"writes,omitempty"`
	Mibs     bool     `json:"mibs,omitempty"`
	Agent    bool     `json:"agent,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

// Rights are what a person may do.
func (a *Account) Rights() Rights {
	return Rights{Role: a.Role, Writes: a.Writes, Mibs: a.Mibs, Agent: a.Agent, Groups: slices.Clone(a.Groups), Disabled: a.Disabled}
}

// SetRights changes what a person may do. One switched off is signed out
// everywhere.
func (b *Book) SetRights(name string, r Rights) error {
	return b.ChangeRights(name, func(Rights) (Rights, error) { return r, nil })
}

// ChangeRights is SetRights, to what change makes of those there are.
func (b *Book) ChangeRights(name string, change func(Rights) (Rights, error)) error {
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		list, err := load(tx)
		if err != nil {
			return err
		}
		r, err := change(list[at(list, a.Name)].Rights())
		if err != nil {
			return err
		}
		if err := checkRole(r.Role); err != nil {
			return err
		}
		return keepsAdmin(tx, func() error {
			if _, err := tx.Exec(`UPDATE accounts SET role = ?, writes = ?, mibs = ?, agent = ?, disabled = ? WHERE name = ?`, r.Role, r.Writes, r.Mibs, r.Agent, r.Disabled, a.Name); err != nil {
				return err
			}
			if r.Disabled {
				if err := signOut(tx, a.Name); err != nil {
					return err
				}
			}
			if !r.Agent {
				// Given back one day, it is for the person to switch on again.
				if _, err := tx.Exec(`DELETE FROM account_tokens WHERE account = ? AND agent`, a.Name); err != nil {
					return err
				}
			}
			return hold(tx, a.Name, r.Groups)
		})
	})
}

func signOut(tx *database.Tx, name string) error {
	_, err := tx.Exec(`DELETE FROM account_tokens WHERE account = ?`, name)
	return err
}

func setPassword(tx *database.Tx, name, kept string) error {
	if _, err := tx.Exec(`UPDATE accounts SET password = ? WHERE name = ?`, kept, name); err != nil {
		return err
	}
	return signOut(tx, name)
}

// SetPassword changes a password, and signs the person out everywhere: whoever
// had the old one may be who it is changed for.
func (b *Book) SetPassword(name, password string) error {
	if err := CheckPassword(password); err != nil {
		return err
	}
	kept := keep(password)
	return b.changeOne(name, func(tx *database.Tx, a Account) error { return setPassword(tx, a.Name, kept) })
}

// ChangePassword is SetPassword by whoever has just entered as a: refused when the
// password has been changed since, which is somebody else's doing. It gives the account
// with the one it has now.
func (b *Book) ChangePassword(a Account, password string) (Account, error) {
	if err := CheckPassword(password); err != nil {
		return Account{}, err
	}
	kept := keep(password)
	if err := b.changeOne(a.Name, func(tx *database.Tx, now Account) error {
		if now.password != a.password {
			return ErrRefused
		}
		return setPassword(tx, a.Name, kept)
	}); err != nil {
		return Account{}, err
	}
	a.password, a.Tokens = kept, nil
	return a, nil
}

// Remove takes an account away.
func (b *Book) Remove(name string) error {
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		return keepsAdmin(tx, func() error {
			_, err := tx.Exec(`DELETE FROM accounts WHERE name = ?`, a.Name)
			return err
		})
	})
}

// lane is where passwords wait to be worked out, two at a time. No more than most are in it:
// one more is refused at once, or whoever guesses would have everybody wait for them.
type lane struct {
	in, turns chan struct{}
}

func newLane(most int) *lane { return &lane{make(chan struct{}, most), make(chan struct{}, 2)} }

func (l *lane) is(password, kept string) (bool, error) {
	select {
	case l.in <- struct{}{}:
	default:
		return false, ErrCrowded
	}
	defer func() { <-l.in }()
	l.turns <- struct{}{}
	defer func() { <-l.turns }()
	return is(password, kept), nil
}

// Enter is the account of name, when the password is theirs. A name nobody has
// takes as long as one somebody has.
func (b *Book) Enter(name, password string) (Account, error) {
	return b.enter(b.expected, name, password)
}

// EnterStranger is Enter of somebody who comes from where that name has never come in from.
func (b *Book) EnterStranger(name, password string) (Account, error) {
	return b.enter(b.strangers, name, password)
}

func (b *Book) enter(waits *lane, name, password string) (Account, error) {
	// Not as they were a moment ago: whoever is told their new password tries it.
	list, err := load(b.db)
	if err != nil {
		return Account{}, err
	}
	a, i := Account{password: nobodys}, at(list, strings.ToLower(name))
	if i >= 0 {
		a = list[i]
	}
	if len(password) > maxPassword {
		return Account{}, ErrRefused
	}
	right, err := waits.is(password, a.password)
	switch {
	case err != nil:
		return Account{}, err
	case !right || i < 0:
		return Account{}, ErrRefused
	case a.Disabled:
		return Account{}, ErrDisabled
	}
	return a, nil
}

// tokenMark is how a token begins, so that one found in a file or a log is known
// for what it is.
const tokenMark = "snmplens"

// SignIn gives a computer a token its owner may come back with, and says until when:
// to a as Enter let them in, which takes a moment. A password that was changed
// meanwhile lets nobody in. from is what the computer calls itself, and place where it is.
func (b *Book) SignIn(a Account, from, place string, keep bool) (token string, t Token, err error) {
	return b.signIn(a, Token{From: from, Place: place, Kept: keep})
}

// SignInAgent gives a computer what the AI agent of a, who is there, comes in with. keep is
// whether that computer is one they stay signed in on.
func (b *Book) SignInAgent(a Account, from, place string, keep bool) (token string, t Token, err error) {
	return b.signIn(a, Token{From: from, Place: place, Kept: keep, Agent: true})
}

func (b *Book) signIn(a Account, as Token) (token string, t Token, err error) {
	secret := make([]byte, 32)
	rand.Read(secret)
	id := make([]byte, 6)
	rand.Read(id)
	now := b.now().UTC().Truncate(time.Millisecond)
	sum := sha256.Sum256(secret)
	t = Token{ID: hex.EncodeToString(id), hash: sum[:], From: cut(as.From, 64), Place: cut(as.Place, 64), Kept: as.Kept, Agent: as.Agent, Made: now, Seen: now}
	t.Until = now.Add(t.lasts())
	err = b.changeOne(a.Name, func(tx *database.Tx, is Account) error {
		if is.Disabled {
			return ErrDisabled
		}
		if is.password != a.password {
			return ErrRefused
		}
		// Those that are over, then the ones that were used least lately.
		if _, err := tx.Exec(`DELETE FROM account_tokens WHERE account = ? AND until_at <= ?`, a.Name, database.Stamp(now)); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM account_tokens WHERE id IN (SELECT id FROM account_tokens WHERE account = ? ORDER BY seen_at DESC, id LIMIT 1000 OFFSET ?)`,
			a.Name, maxTokens-1); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO account_tokens (id, account, hash, computer, place, kept, agent, made_at, seen_at, until_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, a.Name, t.hash, t.From, t.Place, t.Kept, t.Agent, database.Stamp(t.Made), database.Stamp(t.Seen), database.Stamp(t.Until))
		return err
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
	list, err := b.all()
	if err != nil {
		return Account{}, Token{}, err
	}
	sum, now := sha256.Sum256(secret), b.now()
	for _, a := range list {
		for _, t := range a.Tokens {
			if t.ID != parts[1] || subtle.ConstantTimeCompare(t.hash, sum[:]) != 1 || !now.Before(t.Until) {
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

// SignOutAgent takes back what an AI agent of this person comes in with.
func (b *Book) SignOutAgent(name, token string) error {
	parts := strings.SplitN(token, "_", 3)
	if len(parts) != 3 || parts[0] != tokenMark {
		return nil
	}
	return b.change(func(tx *database.Tx) error {
		_, err := tx.Exec(`DELETE FROM account_tokens WHERE id = ? AND account = ? AND agent`, parts[1], name)
		return err
	})
}

// Used has a token last as long again, from place.
func (b *Book) Used(t Token, place string) (Token, error) {
	t.Seen, t.Place = b.now().UTC().Truncate(time.Millisecond), cut(place, 64)
	t.Until = t.Seen.Add(t.lasts())
	return t, b.change(func(tx *database.Tx) error {
		done, err := tx.Exec(`UPDATE account_tokens SET seen_at = ?, until_at = ?, place = ? WHERE id = ?`, database.Stamp(t.Seen), database.Stamp(t.Until), t.Place, t.ID)
		if err != nil {
			return err
		}
		if n, err := done.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, ErrSignedOut)
		}
		return nil
	})
}

// SignOut takes a token back.
func (b *Book) SignOut(id string) error {
	return b.change(func(tx *database.Tx) error {
		_, err := tx.Exec(`DELETE FROM account_tokens WHERE id = ?`, id)
		return err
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
