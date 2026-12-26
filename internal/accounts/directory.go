package accounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/secrets"
)

// The people of a company are in its directory, which says that a password is theirs
// (design/server.md, "A directory"). Their account is made the first time they come, for all
// that is kept of somebody here: a second factor, their computers, what they got wrong. What
// they may do is what the groups they are in there give, and is not changed here.

// Directory is one that says who people are, and what its groups give them here.
type Directory struct {
	On bool `json:"on,omitempty"`
	directory.Config
	Gives []Gift `json:"gives,omitempty"`
}

// Gift is what being in a group of the directory gives.
type Gift struct {
	// Group is what the directory never changes of it, and Name and DN what it was called when
	// it was chosen.
	Group  string `json:"group"`
	Name   string `json:"name,omitempty"`
	DN     string `json:"dn,omitempty"`
	Rights Rights `json:"rights"`
}

// FromDirectory is the source of an account that a directory has.
const FromDirectory = "directory"

var (
	// ErrElsewhere is what is not changed here of somebody a directory has, or a provider.
	ErrElsewhere = errors.New("this account is not kept here: its password and what it may do are changed where it is")
	// ErrNoGroup is somebody the directory knows, and nobody here gives anything to.
	ErrNoGroup = errors.New("this account is in no group of the directory that may come in here")
	// ErrOurs is a name of the directory that an account of this server has.
	ErrOurs = errors.New("an account of this server has the name of this one of the directory, and comes first")
	// ErrPasswordAgain is a directory that is somewhere else than its password was given for.
	ErrPasswordAgain = errors.New("the password of the account that reads the directory is to be typed again, since where it goes has changed")
	// ErrMeanwhile is one, or a provider, that somebody else has just changed.
	ErrMeanwhile = errors.New("somebody else has just changed this: look at it again")
	// ErrNoGifts is a directory that would let nobody in.
	ErrNoGifts = errors.New("no group of the directory gives anything yet, so nobody of it could come in")
)

// maxGifts is how many groups may give something.
const maxGifts = 100

func (d Directory) check() error {
	if d.Config.Addresses == nil && !d.On {
		return nil // there is none
	}
	if err := d.Check(); err != nil {
		return err
	}
	if len(d.Gives) > maxGifts {
		return fmt.Errorf("at most %d groups of the directory give something", maxGifts)
	}
	seen := map[string]bool{}
	for _, g := range d.Gives {
		if g.Group == "" || seen[g.Group] {
			return fmt.Errorf("the group %q of the directory is there twice, or is not known", g.Name)
		}
		if seen[g.Group] = true; g.Rights.Disabled {
			return errors.New("a group gives something, and switches nobody off")
		}
		if err := checkRole(g.Rights.Role); err != nil {
			return err
		}
	}
	if !d.On {
		return nil
	}
	if d.Kind == "" || d.Base == "" {
		return errors.New("the directory was not asked yet what it is")
	}
	if len(d.Gives) == 0 {
		return ErrNoGifts
	}
	return nil
}

// Groups are those that give something.
func (d Directory) Groups() []string {
	ids := make([]string, len(d.Gives))
	for i, g := range d.Gives {
		ids[i] = g.Group
	}
	return ids
}

// RightsOf is what somebody in these groups may do: all that each of them gives. One that
// holds to no group of targets has them see them all. False is for somebody in none.
func (d Directory) RightsOf(in []string) (r Rights, ok bool) {
	var given []Rights
	for _, g := range d.Gives {
		if slices.Contains(in, g.Group) {
			given = append(given, g.Rights)
		}
	}
	return together(given), len(given) > 0
}

// together is all that each of these lets somebody do.
func together(given []Rights) (r Rights) {
	all := false
	for _, g := range given {
		if !r.Role.Covers(g.Role) {
			r.Role = g.Role
		}
		r.Writes, r.Mibs, r.Agent = r.Writes || g.Writes, r.Mibs || g.Mibs, r.Agent || g.Agent
		all = all || len(g.Groups) == 0
		r.Groups = append(r.Groups, g.Groups...)
	}
	if slices.Sort(r.Groups); all {
		r.Groups = nil
	}
	r.Groups = slices.Compact(r.Groups)
	return r
}

// sameBut says that two are the same but for being switched off.
func (r Rights) sameBut(o Rights) bool {
	return r.Role == o.Role && r.Writes == o.Writes && r.Mibs == o.Mibs && r.Agent == o.Agent && slices.Equal(r.Groups, o.Groups)
}

// directoryName is where it is kept.
const directoryName = "directory"

func directoryIn(v database.Values) (d Directory, err error) {
	text, err := v.Get(directoryName)
	if err != nil || text == "" {
		return d, err
	}
	if err := errors.Join(json.Unmarshal([]byte(text), &d), d.check()); err != nil {
		logs.Warnf("accounts: what is kept of the directory cannot be read, and nobody comes in by it: %v", err)
		return Directory{}, nil
	}
	return d, nil
}

// Directory is the one there is, which is not On for none.
func (b *Book) Directory() (Directory, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.list == nil || time.Since(b.read) >= fresh {
		if err := b.reread(); err != nil && (b.list == nil || !database.Away(err)) {
			return Directory{}, err
		}
	}
	return b.company, nil
}

// reading is the password of the account that reads a directory, with the way it was given
// for (directory.Config.Way).
type reading struct{ Password, Way string }

// PasswordFor is the password to ask d with: the one just given, or the one that is kept when
// it was given to go there.
func (b *Book) PasswordFor(d directory.Config, given string) (string, error) {
	if given != "" {
		return given, nil
	}
	if b.sealed == nil {
		return "", errors.New("the secrets of this server cannot be read")
	}
	text, err := b.sealed.Get(secrets.DirectoryRef())
	if errors.Is(err, secrets.ErrNotFound) {
		return "", ErrPasswordAgain
	}
	var r reading
	if err == nil {
		err = json.Unmarshal([]byte(text), &r)
	}
	if err != nil {
		return "", err
	}
	if r.Way != d.Way() {
		return "", ErrPasswordAgain
	}
	return r.Password, nil
}

// SetDirectory changes it, to what change makes of the one there is, and the password it is
// read by when one is given. With none, or one that is off, whoever came in by it is signed
// out.
func (b *Book) SetDirectory(change func(Directory) (Directory, error), password string) error {
	was, err := directoryIn(b.db.ItsValues()) // not as it was a moment ago
	if err != nil {
		return err
	}
	is, err := change(was)
	if err != nil {
		return err
	}
	if err := is.check(); err != nil {
		return err
	}
	if is.On || password != "" {
		if password, err = b.PasswordFor(is.Config, password); err != nil {
			return err
		}
		// First, and apart: whatever fails after it, it goes no other way.
		text, err := json.Marshal(reading{password, is.Way()})
		if err == nil {
			err = b.sealed.Set(secrets.DirectoryRef(), string(text))
		}
		if err != nil {
			return err
		}
	}
	return b.change(func(tx *database.Tx) error {
		if err := writes(tx, directoryName, directoryIn, was, is); err != nil || is.On {
			return err
		}
		return signOutAll(tx, FromDirectory)
	})
}

// writes keeps what says who people are, unless it is no more what was looked at.
func writes[T any](tx *database.Tx, name string, in func(database.Values) (T, error), was, is T) error {
	now, err := in(tx.Values())
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(now, was) {
		return ErrMeanwhile
	}
	text, err := json.Marshal(is)
	if err != nil {
		return err
	}
	return tx.Values().Set(name, string(text))
}

// signOutAll signs out all those of a source.
func signOutAll(tx *database.Tx, source string) error {
	_, err := tx.Exec(`DELETE FROM account_tokens WHERE account IN (SELECT name FROM accounts WHERE source = ?)`, source)
	return err
}

// isOn says that those of a source may come in by it.
func isOn(tx *database.Tx, source string) (bool, error) {
	if source == FromProvider {
		p, err := providerIn(tx.Values())
		return p.On, err
	}
	d, err := directoryIn(tx.Values())
	return d.On, err
}

// Some directories have names with an accent or a space in them, and for a provider they may
// be addresses.
var goodOutside = regexp.MustCompile(`^[\pL\pN][\pL\pM\pN ._@'+-]{0,127}$`)

// comer is somebody who is known elsewhere, as an account here has them.
type comer struct{ source, id, name, called, stamp string }

// Arrived is what the answer for somebody who is known elsewhere came to here.
type Arrived struct {
	// Made says that it is their first time, and Was what they were called here until now,
	// when they have another name.
	Made bool
	Was  string
	// Changed says that they may do something else than before, and Out that they were signed
	// out everywhere, since their password there is another.
	Changed, Out bool
}

// Arrives is the account of somebody the directory has just answered for, who may do this:
// made when it is their first time. Whoever had that name there before them is somebody else,
// of whom nothing is left.
func (b *Book) Arrives(p directory.Person, r Rights) (a Account, is Arrived, err error) {
	return b.arrives(comer{FromDirectory, p.ID, p.Name, p.Called, p.Stamp}, r, func(has Account, _ bool) (string, error) {
		if has.Source != FromDirectory {
			return "", ErrOurs
		}
		return p.Name, nil
	})
}

// arrives is Arrives, from wherever they are known. When somebody else has their name, named
// says what they are called all the same, which is theirs from then on, or why they do not come
// in; here says that they have an account already.
func (b *Book) arrives(p comer, r Rights, named func(has Account, here bool) (string, error)) (a Account, is Arrived, err error) {
	if !goodOutside.MatchString(p.name) || strings.HasSuffix(p.name, " ") || p.name != strings.ToLower(p.name) {
		return a, is, fmt.Errorf("%q is no name an account here may have", p.name)
	}
	if err := checkRole(r.Role); err != nil {
		return a, is, err
	}
	err = b.change(func(tx *database.Tx) error {
		list, err := load(tx)
		if err != nil {
			return err
		}
		is = Arrived{}
		same := slices.IndexFunc(list, func(a Account) bool { return a.outside == p.id })
		if has := at(list, p.name); has >= 0 && has != same {
			name, err := named(list[has], same >= 0)
			if err != nil {
				return err
			}
			if name == p.name {
				err = remove(tx, name)
			} else {
				p.name = list[same].Name
			}
			if err != nil {
				return err
			}
		}
		if same < 0 {
			is.Made = true
			now := database.Stamp(b.now())
			if _, err := tx.Exec(`INSERT INTO accounts (name, role, writes, mibs, agent, disabled, given, made_at, source, outside_id, called, stamp, confirmed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				p.name, r.Role, r.Writes, r.Mibs, r.Agent, false, false, now, p.source, p.id, cut(p.called, 100), p.stamp, now); err != nil {
				return err
			}
			return hold(tx, p.name, r.Groups)
		}
		was := list[same]
		if was.Name != p.name {
			is.Was = was.Name
			if err := rename(tx, was.Name, p.name); err != nil {
				return err
			}
			was.Name = p.name
		}
		return b.confirms(tx, was, p, r, &is)
	})
	if err != nil {
		return a, is, err
	}
	a, err = b.Get(p.name)
	if err == nil && a.Disabled {
		err = ErrDisabled
	}
	return a, is, err
}

// ofAccounts are the tables of what is kept of somebody.
var ofAccounts = []string{"account_groups", "account_tokens", "account_computers", "account_locks", "account_passwords", "account_factors", "account_recovery", "account_invites"}

// rename has somebody be called something else, with all that is theirs: whoever marries does
// not lose their second factor by it.
func rename(tx *database.Tx, was, is string) error {
	const kept = `role, writes, mibs, agent, disabled, password, password_at, given, made_at, source, called, stamp, confirmed_at`
	var outside string
	if err := tx.QueryRow(`SELECT outside_id FROM accounts WHERE name = ?`, was).Scan(&outside); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO accounts (name, `+kept+`) SELECT CAST(? AS TEXT), `+kept+` FROM accounts WHERE name = ?`, is, was); err != nil {
		return err
	}
	for _, table := range ofAccounts {
		if _, err := tx.Exec(`UPDATE `+table+` SET account = ? WHERE account = ?`, is, was); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM accounts WHERE name = ?`, was); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE accounts SET outside_id = ? WHERE name = ?`, outside, is)
	return err
}

// confirmEvery is how old what is written of the last answer may be.
const confirmEvery = time.Hour

// confirms writes down what is said of somebody now.
func (b *Book) confirms(tx *database.Tx, a Account, p comer, r Rights, is *Arrived) error {
	if p.stamp == "" {
		p.stamp = a.stamp // which the account that reads a directory may not see any more
	}
	called := cut(p.called, 100)
	is.Changed, is.Out = !a.Rights().sameBut(r), a.stamp != "" && a.stamp != p.stamp
	if !is.Changed && a.stamp == p.stamp && a.Called == called && b.now().Sub(a.Confirmed) < confirmEvery {
		return nil
	}
	if is.Out {
		// Whoever had the old password may be who it was changed for.
		if err := signOut(tx, a.Name); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE accounts SET called = ?, stamp = ?, confirmed_at = ? WHERE name = ?`, called, p.stamp, database.Stamp(b.now()), a.Name); err != nil {
		return err
	}
	if !is.Changed {
		return nil
	}
	r.Disabled = a.Disabled
	return setRights(tx, a, r)
}

// Outside is what an account is known by where it is kept, "" for one of this server.
func (a Account) Outside() string { return a.outside }

// Leaves signs out somebody the directory does not answer for any more. Their account stays:
// it may be the directory that is wrong today.
func (b *Book) Leaves(name string) error {
	return b.changeOne(name, func(tx *database.Tx, a Account) error { return signOut(tx, a.Name) })
}
