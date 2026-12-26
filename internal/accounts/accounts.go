// Package accounts is who may use a SnmpLens server (design/server.md): a name,
// what they may do, a password kept as Argon2id leaves it, and the computers that stay
// signed in. A directory may say who they are in place of the password (directory.go); an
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
	"SnmpLens/pkg/secrets"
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
	// ErrCopied is a token shown by another computer than the one it was given to. It is told
	// to nobody but whoever reads the record.
	ErrCopied = errors.New("what a computer stays signed in by was shown by another one")
	ErrNobody = errors.New("nobody has an account of this name")
	ErrTaken  = errors.New("an account has this name already")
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
	// Computers are those they came from, the last seen first.
	Computers []Computer `json:"computers,omitempty"`
	// Locks are what was got wrong in a row, and by whom (Book.Try).
	Locks []Lock `json:"locks,omitempty"`
	// Given says that somebody else chose their password, which is good for coming in once and
	// choosing another, and PasswordAt when it was chosen.
	Given      bool      `json:"given,omitempty"`
	PasswordAt time.Time `json:"passwordAt,omitzero"`
	password   string
	// Factors are what they have beside the password, and Recovery how many codes they wrote
	// down are left.
	Factors  []Factor `json:"factors,omitempty"`
	Recovery int      `json:"recovery,omitempty"`
	// Source is who says that they are who they say, "" for the password kept here, Called what
	// people call them there, and Confirmed when it last answered for them.
	Source    string    `json:"source,omitempty"`
	Called    string    `json:"called,omitempty"`
	Confirmed time.Time `json:"confirmed,omitzero"`
	// outside is what never changes of them there, and stamp what changes with their password.
	outside, stamp string
}

// Token is a computer that stays signed in: what it shows is never kept, only
// what it hashes to.
type Token struct {
	ID string `json:"id"`
	// From is what the computer calls itself, Place where it was last seen, and Key what it
	// is known by: shown by any other computer, this is worth nothing.
	From  string `json:"from,omitempty"`
	Place string `json:"place,omitempty"`
	Key   string `json:"key,omitempty"`
	Kept  bool   `json:"kept,omitempty"`
	// Agent says that it is what their AI agent comes in with: it reads, and that is all.
	Agent bool      `json:"agent,omitempty"`
	Made  time.Time `json:"made"`
	Seen  time.Time `json:"seen"`
	Until time.Time `json:"until"`
	hash  []byte
}

const (
	// windowFor is how long a token is good for since it was last used, when it is to last no
	// longer than its window.
	windowFor = 12 * time.Hour
	maxTokens = 32
)

// last is when a token ends whatever is done with it: so long after its owner proved who they
// are.
func (t Token) last(r Rules) time.Time { return t.Made.Add(time.Duration(r.StayDays) * 24 * time.Hour) }

func (t Token) until(r Rules) time.Time {
	last := t.last(r)
	if window := t.Seen.Add(windowFor); !t.Kept && window.Before(last) {
		return window
	}
	return last
}

// Scoped says the account sees some groups of targets and not the others.
func (a Account) Scoped() bool { return a.Role != Admin && len(a.Groups) > 0 }

// SameRights says that a connection made as a may go on as b: nothing it was let
// in for has changed.
func (a Account) SameRights(b Account) bool {
	return a.Name == b.Name && a.Role == b.Role && a.Writes == b.Writes && a.Mibs == b.Mibs && a.Agent == b.Agent && a.Disabled == b.Disabled &&
		slices.Equal(a.Groups, b.Groups) && a.password == b.password && a.Source == b.Source && a.outside == b.outside
}

// Like is a, by the password and with the tokens of b: what it may do now, while its
// password is being changed.
func (a Account) Like(b Account) Account {
	a.password, a.Tokens = b.password, b.Tokens
	return a
}

// SignedIn says that a computer of theirs may come back without a password.
func (a Account) SignedIn(now time.Time) bool {
	return !a.Disabled && slices.ContainsFunc(a.Tokens, func(t Token) bool { return now.Before(t.Until) })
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
	// sealed keeps what the codes are worked out by (KeepsIn).
	sealed secrets.Store

	mu    sync.Mutex
	list  []Account
	rules Rules
	// company is the directory people may be of, and provider what may say who they are.
	company  Directory
	provider Provider
	read     time.Time
	// nobodies are the wrong tries of names nobody has.
	nobodies map[string]Lock
}

// fresh is how long what was read is good for: every call of every window asks who is
// calling, and the command line may have changed it.
const fresh = time.Second

// Open is the accounts a database keeps.
func Open(db *database.DB) (*Book, error) {
	if err := errors.Join(Part.Migrate(db), database.ValuesPart.Migrate(db)); err != nil {
		return nil, err
	}
	return &Book{db: db, now: time.Now, expected: newLane(32), strangers: newLane(8), nobodies: map[string]Lock{}}, nil
}

var goodName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// GoodName says whether an account may be called this, in small letters.
func GoodName(name string) bool { return goodName.MatchString(strings.ToLower(name)) }

// all gives the accounts, in the order of their names. What it gives is not to be written
// to.
func (b *Book) all() ([]Account, error) {
	list, _, err := b.asOfNow()
	return list, err
}

// asOfNow is what is kept, read again when it has been long.
func (b *Book) asOfNow() ([]Account, Rules, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.list != nil && time.Since(b.read) < fresh {
		return b.list, b.rules, nil
	}
	if err := b.reread(); err != nil && (b.list == nil || !database.Away(err)) {
		return nil, Rules{}, err // while it is away, nobody can change what there was
	}
	return b.list, b.rules, nil
}

// reread reads it. The caller holds b.mu.
func (b *Book) reread() error {
	list, err := load(b.db)
	if err != nil {
		return err
	}
	rules, err := rulesIn(b.db.ItsValues())
	if err != nil {
		return err
	}
	company, err := directoryIn(b.db.ItsValues())
	if err != nil {
		return err
	}
	provider, err := providerIn(b.db.ItsValues())
	if err != nil {
		return err
	}
	b.list, b.rules, b.company, b.provider, b.read = list, rules, company, provider, time.Now()
	return nil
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
	if b.reread() != nil {
		b.read = time.Time{}
	}
	return err
}

// changeOne is change of one account, which do is given as it is.
func (b *Book) changeOne(name string, do func(*database.Tx, Account) error) error {
	return b.change(func(tx *database.Tx) error {
		a := Account{Name: strings.ToLower(name)}
		err := tx.QueryRow(`SELECT role, disabled, COALESCE(password, ''), source, COALESCE(outside_id, '') FROM accounts WHERE name = ?`, a.Name).Scan(&a.Role, &a.Disabled, &a.password, &a.Source, &a.outside)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNobody
		}
		if err != nil {
			return err
		}
		return do(tx, a)
	})
}

// keepsAdmin is do, unless it leaves nobody who can let the others in: nobody of this server,
// since a directory may be away.
func keepsAdmin(tx *database.Tx, do func() error) error {
	count := func() (n int, err error) {
		err = tx.QueryRow(`SELECT COUNT(*) FROM accounts WHERE role = ? AND NOT disabled AND source = ''`, Admin).Scan(&n)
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

// Add makes the account of a person who chose this password, and Give one for somebody else,
// who chooses another when they come in.
func (b *Book) Add(name, password string, r Rights) error  { return b.add(name, password, r, false) }
func (b *Book) Give(name, password string, r Rights) error { return b.add(name, password, r, true) }

func (b *Book) add(name, password string, r Rights, given bool) error {
	name = strings.ToLower(name)
	if !goodName.MatchString(name) {
		return fmt.Errorf("%q is no account name: letters, digits, and . _ - after the first", name)
	}
	if err := errors.Join(checkRole(r.Role), b.checkPassword(password, name)); err != nil {
		return err
	}
	kept := keep(password)
	return b.change(func(tx *database.Tx) error {
		now := database.Stamp(b.now())
		done, err := tx.Exec(`INSERT INTO accounts (name, role, writes, mibs, agent, disabled, password, password_at, given, made_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (name) DO NOTHING`,
			name, r.Role, r.Writes, r.Mibs, r.Agent, r.Disabled, kept, now, given, now)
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
		was := list[at(list, a.Name)]
		if a.Source != "" && !r.sameBut(was.Rights()) {
			return ErrElsewhere
		}
		return keepsAdmin(tx, func() error { return setRights(tx, was, r) })
	})
}

// setRights writes what a person may do from now on.
func setRights(tx *database.Tx, a Account, r Rights) error {
	if _, err := tx.Exec(`UPDATE accounts SET role = ?, writes = ?, mibs = ?, agent = ?, disabled = ? WHERE name = ?`, r.Role, r.Writes, r.Mibs, r.Agent, r.Disabled, a.Name); err != nil {
		return err
	}
	rules, err := rulesIn(tx.Values())
	if err != nil {
		return err
	}
	// One who is an administrator from now on may be asked for a second factor by it.
	is := a
	if is.Role = r.Role; r.Disabled || is.Lacks(rules) && !a.Lacks(rules) {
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
}

func signOut(tx *database.Tx, name string) error {
	_, err := tx.Exec(`DELETE FROM account_tokens WHERE account = ?`, name)
	return err
}

// passwordsKept is how many of the last ones are not taken again, the one there is included.
const passwordsKept = 5

func (b *Book) setPassword(tx *database.Tx, a Account, kept string, given bool) error {
	now := database.Stamp(b.now())
	if a.password != "" {
		if _, err := tx.Exec(`INSERT INTO account_passwords (account, password, until_at) VALUES (?, ?, ?)`, a.Name, a.password, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM account_passwords WHERE account = ? AND password IN
			(SELECT password FROM account_passwords WHERE account = ? ORDER BY until_at DESC, password LIMIT 1000 OFFSET ?)`, a.Name, a.Name, passwordsKept-1); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE accounts SET password = ?, password_at = ?, given = ? WHERE name = ?`, kept, now, given, a.Name); err != nil {
		return err
	}
	return signOut(tx, a.Name)
}

func (b *Book) checkPassword(password, name string) error {
	r, err := b.Rules()
	if err != nil {
		return err
	}
	return r.CheckPassword(password, name)
}

// SetPassword changes a password, and signs the person out everywhere: whoever had the old
// one may be who it is changed for. GivePassword is of one that somebody else chose for them.
func (b *Book) SetPassword(name, password string) error  { return b.newPassword(name, password, false) }
func (b *Book) GivePassword(name, password string) error { return b.newPassword(name, password, true) }

func (b *Book) newPassword(name, password string, given bool) error {
	if err := b.checkPassword(password, name); err != nil {
		return err
	}
	kept := keep(password)
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		if a.Source != "" {
			return ErrElsewhere
		}
		return b.setPassword(tx, a, kept, given)
	})
}

// ChangePassword is SetPassword by whoever has just entered as a: refused when the
// password has been changed since, which is somebody else's doing, and when it is one of
// their last ones. It gives the account with the one it has now.
func (b *Book) ChangePassword(a Account, password string) (Account, error) {
	if a.Source != "" {
		return Account{}, ErrElsewhere
	}
	if err := b.checkPassword(password, a.Name); err != nil {
		return Account{}, err
	}
	was, err := b.passwordsOf(a)
	if err != nil {
		return Account{}, err
	}
	for _, kept := range was {
		if same, err := b.expected.is(password, kept); err != nil {
			return Account{}, err
		} else if same {
			return Account{}, &WeakError{Code: WasUsed}
		}
	}
	kept := keep(password)
	if err := b.changeOne(a.Name, func(tx *database.Tx, now Account) error {
		if now.password != a.password {
			return ErrRefused
		}
		return b.setPassword(tx, now, kept, false)
	}); err != nil {
		return Account{}, err
	}
	a.password, a.Tokens, a.Given, a.PasswordAt = kept, nil, false, b.now().UTC()
	return a, nil
}

// passwordsOf are the last ones of an account, as they are kept.
func (b *Book) passwordsOf(a Account) ([]string, error) {
	list := []string{a.password}
	rows, err := b.db.Query(`SELECT password FROM account_passwords WHERE account = ? ORDER BY until_at DESC, password`, a.Name)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kept string
		err = errors.Join(err, rows.Scan(&kept))
		list = append(list, kept)
	}
	return list, errors.Join(err, rows.Err())
}

// Due is why somebody who gave this password has to choose another before they come in, ""
// when they have not.
func (a Account) Due(password string, r Rules, now time.Time) string {
	switch {
	case a.Source != "":
		return "" // it is held to what is asked of it where it is kept
	case a.Given:
		return DueGiven
	case r.Of.Has(a) && !now.Before(a.PasswordAt.Add(time.Duration(r.Expires)*24*time.Hour)):
		return DueOld
	case r.CheckPassword(password, a.Name) != nil:
		return DueWeak
	}
	return ""
}

// Why a password has to be changed.
const (
	DueGiven = "given" // somebody else chose it
	DueOld   = "old"   // it has been too long
	DueWeak  = "weak"  // the rules have changed, and would not take it now
)

// Remove takes an account away.
func (b *Book) Remove(name string) error {
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		return keepsAdmin(tx, func() error {
			return remove(tx, a.Name)
		})
	})
}

func remove(tx *database.Tx, name string) error {
	if err := errors.Join(removeFactors(tx, `account = ?`, name), forgetRenewals(tx, `name = ?`, name)); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM accounts WHERE name = ?`, name)
	return err
}

// lane is where passwords wait to be worked out, two at a time. No more than most are in it:
// one more is refused at once, or whoever guesses would have everybody wait for them.
type lane struct {
	in, turns chan struct{}
}

func newLane(most int) *lane { return &lane{make(chan struct{}, most), make(chan struct{}, 2)} }

func (l *lane) is(password, kept string) (right bool, err error) {
	return right, l.do(func() { right = is(password, kept) })
}

// like is a password as it would be kept beside kept.
func (l *lane) like(password, kept string) (as string, err error) {
	return as, l.do(func() { as = like(password, kept) })
}

func (l *lane) do(work func()) error {
	select {
	case l.in <- struct{}{}:
	default:
		return ErrCrowded
	}
	defer func() { <-l.in }()
	l.turns <- struct{}{}
	defer func() { <-l.turns }()
	work()
	return nil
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
	if i >= 0 && list[i].Source == "" {
		a = list[i]
	} else {
		i = -1 // or a directory has them, which is asked elsewhere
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

// SignIn gives a computer a token its owner may come back with, from there alone, and says
// until when: to a as Enter let them in, which takes a moment. A password that was changed
// meanwhile lets nobody in.
func (b *Book) SignIn(a Account, c Computer, keep bool) (token string, t Token, err error) {
	return b.signIn(a, c, Token{Kept: keep, Made: b.now()}, "")
}

// SignInBy is SignIn by the code that lets one more computer in (Invite), when the rules ask
// for one.
func (b *Book) SignInBy(invite string, a Account, c Computer, keep bool) (token string, t Token, err error) {
	return b.signIn(a, c, Token{Kept: keep, Made: b.now()}, invite)
}

// SignInAgent gives a computer what the AI agent of a comes in with, who is there by a token
// of their own and is asked for more when that one ends.
func (b *Book) SignInAgent(a Account, c Computer, by Token) (token string, t Token, err error) {
	return b.signIn(a, c, Token{Kept: by.Kept, Made: by.Made, Agent: true}, "")
}

func (b *Book) signIn(a Account, c Computer, as Token, invite string) (token string, t Token, err error) {
	c = c.cut()
	secret := make([]byte, 32)
	rand.Read(secret)
	id := make([]byte, 6)
	rand.Read(id)
	now := b.now().UTC().Truncate(time.Millisecond)
	sum := sha256.Sum256(secret)
	rules, err := b.Rules()
	if err != nil {
		return "", t, err
	}
	t = Token{ID: hex.EncodeToString(id), hash: sum[:], From: c.Name, Place: c.Place, Key: c.Key, Kept: as.Kept, Agent: as.Agent,
		Made: as.Made.UTC().Truncate(time.Millisecond), Seen: now}
	t.Until = t.until(rules)
	err = b.changeOne(a.Name, func(tx *database.Tx, is Account) error {
		if is.Disabled {
			return ErrDisabled
		}
		if is.password != a.password || is.outside != a.outside {
			return ErrRefused
		}
		if is.Source != "" {
			// It may have been switched off while they answered what else is asked.
			if on, err := isOn(tx, is.Source); err != nil || !on {
				return cmp.Or(err, ErrRefused)
			}
		}
		if err := letIn(tx, a.Name, c.Key, invite, now); err != nil {
			return err
		}
		// Those that are over, then the ones that were used least lately.
		if _, err := tx.Exec(`DELETE FROM account_tokens WHERE account = ? AND until_at <= ?`, a.Name, database.Stamp(now)); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM account_tokens WHERE id IN (SELECT id FROM account_tokens WHERE account = ? ORDER BY seen_at DESC, id LIMIT 1000 OFFSET ?)`,
			a.Name, maxTokens-1); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO account_tokens (id, account, hash, computer, place, computer_key, kept, agent, made_at, seen_at, until_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, a.Name, t.hash, t.From, t.Place, t.Key, t.Kept, t.Agent, database.Stamp(t.Made), database.Stamp(t.Seen), database.Stamp(t.Until)); err != nil {
			return err
		}
		return remember(tx, a.Name, c, now)
	})
	return strings.Join([]string{tokenMark, t.ID, base64.RawURLEncoding.EncodeToString(secret)}, "_"), t, err
}

// Resume is the account a token was given to, shown by the computer of this key. It costs no
// password's work: what is compared was drawn at random, and cannot be guessed. One that
// another computer shows was copied, and is worth nothing to either from then on.
func (b *Book) Resume(token, key string) (Account, Token, error) {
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
			if t.Key != key {
				return a, t, cmp.Or(b.SignOut(t.ID), ErrCopied)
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

// Used writes down that a token is, from place: one that lasts as long as its window goes on.
func (b *Book) Used(t Token, place string) (Token, error) {
	rules, err := b.Rules()
	if err != nil {
		return t, err
	}
	t.Seen, t.Place = b.now().UTC().Truncate(time.Millisecond), cut(place, 64)
	t.Until = t.until(rules)
	return t, b.change(func(tx *database.Tx) error {
		done, err := tx.Exec(`UPDATE account_tokens SET seen_at = ?, until_at = ?, place = ? WHERE id = ?`, database.Stamp(t.Seen), database.Stamp(t.Until), t.Place, t.ID)
		if err != nil {
			return err
		}
		if n, err := done.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, ErrSignedOut)
		}
		_, err = tx.Exec(`UPDATE account_computers SET place = ?, seen_at = ? WHERE computer_key = ? AND account = (SELECT account FROM account_tokens WHERE id = ?)`,
			t.Place, database.Stamp(t.Seen), t.Key, t.ID)
		return err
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
	for {
		// One in thousands of them looks like something somebody would think of.
		if p := randomPassword(); told(p, "") >= 2*leastTold {
			return p
		}
	}
}

func randomPassword() string { return randomWord(4, 5) }

// randomWord is so many groups of so many letters.
func randomWord(groups, of int) string {
	const from = "abcdefghjkmnpqrstuvwxyz23456789"
	var s strings.Builder
	b := make([]byte, 1)
	for n := 0; n < groups*of; {
		// Those past the last whole round would make the first letters likelier.
		if rand.Read(b); int(b[0]) >= 256-256%len(from) {
			continue
		}
		if n > 0 && n%of == 0 {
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
