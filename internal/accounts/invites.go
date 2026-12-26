package accounts

import (
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"SnmpLens/pkg/database"
)

// On a server that lets in only the computers it knows (Rules.Known), one more comes in with
// a code an administrator gives to whoever will use it: good once, for a week, and for that
// person.

var (
	// ErrNotKnown is a computer that was never let in, told before anything is looked at, so
	// that a password is worth nothing to whoever took it. It is the same for a name nobody has.
	ErrNotKnown = errors.New("this server lets in only the computers it was told of")
	// ErrBadInvite is a code that lets nobody in, or not this person.
	ErrBadInvite = errors.New("this code lets no computer in: it was used, it is over, or it was made for somebody else")
)

const (
	inviteLasts = 7 * 24 * time.Hour
	// maxInvites is how many a person may have at once: the oldest goes for one more.
	maxInvites = 10
)

func inviteHash(code string) []byte {
	sum := sha256.Sum256([]byte("snmplens computer " + bare(code)))
	return sum[:]
}

// Invite makes a code that lets one more computer of this person in, until when it says.
func (b *Book) Invite(name string) (code string, until time.Time, err error) {
	code, now := randomWord(4, 4), b.now().UTC().Truncate(time.Millisecond)
	until = now.Add(inviteLasts)
	return code, until, b.changeOne(name, func(tx *database.Tx, a Account) error {
		if _, err := tx.Exec(`DELETE FROM account_invites WHERE until_at <= ?`, database.Stamp(now)); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM account_invites WHERE account = ? AND hash IN
			(SELECT hash FROM account_invites WHERE account = ? ORDER BY made_at DESC, until_at LIMIT 1000 OFFSET ?)`, a.Name, a.Name, maxInvites-1); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO account_invites (account, hash, made_at, until_at) VALUES (?, ?, ?, ?)`, a.Name, inviteHash(code), database.Stamp(now), database.Stamp(until))
		return err
	})
}

// LetsIn says why the computer of this key may not be one name comes from, by a code when it
// brings one: nil for one that may.
func (b *Book) LetsIn(name, key, code string) error {
	list, rules, err := b.asOfNow()
	if err != nil {
		return err
	}
	if !rules.Known {
		return nil
	}
	if i := at(list, name); i >= 0 && list[i].Knows(key) {
		return nil
	}
	if code == "" {
		return ErrNotKnown
	}
	var n int
	if err := b.db.QueryRow(`SELECT COUNT(*) FROM account_invites WHERE account = ? AND hash = ? AND until_at > ?`, name, inviteHash(code), database.Stamp(b.now())).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrBadInvite
	}
	return nil
}

// LetsAny says why the computer of this key may be nobody's, before anybody is asked who has
// the name they give: LetsIn is asked once that is known.
func (b *Book) LetsAny(key, code string) error {
	list, rules, err := b.asOfNow()
	if err != nil || !rules.Known || code != "" || slices.ContainsFunc(list, func(a Account) bool { return a.Knows(key) }) {
		return err
	}
	return ErrNotKnown
}

// letIn uses a code, of a computer that is not known yet, in what signs it in.
func letIn(tx *database.Tx, name, key, code string, now time.Time) error {
	r, err := rulesIn(tx.Values())
	if err != nil || !r.Known {
		return err
	}
	var known int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM account_computers WHERE account = ? AND computer_key = ?`, name, key).Scan(&known); err != nil || known > 0 && key != "" {
		return err
	}
	if code == "" {
		return ErrNotKnown
	}
	done, err := tx.Exec(`DELETE FROM account_invites WHERE account = ? AND hash = ? AND until_at > ?`, name, inviteHash(code), database.Stamp(now))
	if err != nil {
		return err
	}
	if n, err := done.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrBadInvite)
	}
	return nil
}
