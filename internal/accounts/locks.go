package accounts

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/database"
)

// Wrong tries in a row lock an account, for whoever makes them: the computers it was never
// let in from count together, and each of the others by itself. Anybody could otherwise keep
// a colleague out by typing their name ten times. What a name nobody has is tried with counts
// the same way, in memory, or being locked out would say that somebody has it.
//
// A try is counted before it is looked at, and given back when it was good: a hundred sent
// at once are a hundred.

// ErrLocked is what a LockedError is.
var ErrLocked = errors.New("too many wrong tries: this account is locked")

// LockedError is an account that is locked for whoever tries it, until when, which is never
// for one that somebody has to open.
type LockedError struct{ Until time.Time }

func (e *LockedError) Error() string        { return ErrLocked.Error() }
func (e *LockedError) Is(target error) bool { return target == ErrLocked }

// Lock is what was got wrong in a row, by a computer of this key, or by all of those the
// account never let in when it is "".
type Lock struct {
	Key    string    `json:"key,omitempty"`
	Failed int       `json:"failed"`
	Last   time.Time `json:"last"`
}

const (
	// longestLock bounds what doubles.
	longestLock = 24 * time.Hour
	// mostFailed is after how many in a row, whatever the rules say, somebody has to open it
	// (NIST SP 800-63B-4, 3.2.2).
	mostFailed = 100
	// maxNobodys is how many names nobody has are remembered.
	maxNobodys = 10_000
)

// until is when what is locked by l ends, by these rules: the zero time when it is not
// locked, and forever when it does not end by itself.
func (l Lock) until(r Rules) time.Time {
	if l.Failed >= mostFailed {
		return forever
	}
	times := l.Failed / r.Tries
	if times == 0 || l.Failed%r.Tries != 0 {
		return time.Time{}
	}
	if r.LockMinutes == 0 {
		return forever
	}
	wait := longestLock
	if times <= 10 {
		wait = min(time.Duration(r.LockMinutes)*time.Minute<<(times-1), longestLock)
	}
	return l.Last.Add(wait)
}

var forever = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// locked says why nothing is looked at now, nil when it is.
func (l Lock) locked(r Rules, now time.Time) error {
	until := l.until(r)
	if !now.Before(until) {
		return nil
	}
	if until.Equal(forever) {
		until = time.Time{}
	}
	return &LockedError{Until: until}
}

// Locked are those of an account that keep somebody out now, with until when.
func (a Account) Locked(r Rules, now time.Time) []Lock {
	var out []Lock
	for _, l := range a.Locks {
		if l.locked(r, now) != nil {
			out = append(out, l)
		}
	}
	return out
}

// Until is when a lock that is on ends by itself, the zero time when it never does.
func (l Lock) Until(r Rules) time.Time {
	if t := l.until(r); !t.Equal(forever) {
		return t
	}
	return time.Time{}
}

// Try is one being looked at.
type Try struct {
	b         *Book
	name, key string
	nobody    bool
	// Locks says that it is the one that locks, when it is wrong.
	Locks bool
}

// Try begins one, of whatever proves who somebody is, by the computer of this key: an error
// when nothing is looked at from there now.
func (b *Book) Try(name, key string) (*Try, error) {
	rules, err := b.Rules()
	if err != nil {
		return nil, err
	}
	name = strings.ToLower(name)
	a, err := b.Get(name)
	if errors.Is(err, ErrNobody) {
		return b.tryNobody(name, rules)
	}
	if err != nil {
		return nil, err
	}
	t := &Try{b: b, name: name}
	if a.Knows(key) {
		t.key = key
	}
	return t, b.change(func(tx *database.Tx) error {
		now := b.now()
		l := Lock{Key: t.key}
		err := tx.QueryRow(`SELECT failed, last_at FROM account_locks WHERE account = ? AND computer_key = ?`, name, t.key).Scan(&l.Failed, database.Time(&l.Last))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := l.locked(rules, now); err != nil {
			return err
		}
		l.Failed, l.Last = l.Failed+1, now
		t.Locks = l.locked(rules, now) != nil
		_, err = tx.Exec(`INSERT INTO account_locks (account, computer_key, failed, last_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (account, computer_key) DO UPDATE SET failed = excluded.failed, last_at = excluded.last_at`, name, t.key, l.Failed, database.Stamp(now))
		return err
	})
}

func (b *Book) tryNobody(name string, rules Rules) (*Try, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	l, there := b.nobodies[name]
	if err := l.locked(rules, now); err != nil {
		return nil, err
	}
	if !there && len(b.nobodies) >= maxNobodys {
		oldest := ""
		for n, x := range b.nobodies {
			if oldest == "" || x.Last.Before(b.nobodies[oldest].Last) {
				oldest = n
			}
		}
		delete(b.nobodies, oldest)
	}
	l.Failed, l.Last = l.Failed+1, now
	b.nobodies[name] = l
	return &Try{b: b, name: name, nobody: true, Locks: l.locked(rules, now) != nil}, nil
}

// Undone gives a try back: it was right, and there is more to be asked, or nobody could look
// at it.
func (t *Try) Undone() error {
	if t.nobody {
		t.b.mu.Lock()
		defer t.b.mu.Unlock()
		l := t.b.nobodies[t.name]
		if l.Failed--; l.Failed <= 0 {
			delete(t.b.nobodies, t.name)
		} else {
			t.b.nobodies[t.name] = l
		}
		return nil
	}
	return t.b.change(func(tx *database.Tx) error {
		_, err := tx.Exec(`UPDATE account_locks SET failed = failed - 1 WHERE account = ? AND computer_key = ? AND failed > 0`, t.name, t.key)
		return err
	})
}

// Proved has what was got wrong be forgotten, once somebody is known to be who they say: by
// the computer of this key, and by those that never came in when it is one of them. What
// others get wrong meanwhile still counts against them.
func (b *Book) Proved(a Account, key string) error {
	mine := []string{key}
	if !a.Knows(key) {
		mine = append(mine, "")
	}
	if !slices.ContainsFunc(a.Locks, func(l Lock) bool { return slices.Contains(mine, l.Key) }) {
		return nil
	}
	return b.changeOne(a.Name, func(tx *database.Tx, a Account) error {
		for _, of := range mine {
			if _, err := tx.Exec(`DELETE FROM account_locks WHERE account = ? AND computer_key = ?`, a.Name, of); err != nil {
				return err
			}
		}
		return nil
	})
}

// Unlock opens an account to whoever was locked out of it.
func (b *Book) Unlock(name string) error {
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		_, err := tx.Exec(`DELETE FROM account_locks WHERE account = ?`, a.Name)
		return err
	})
}
