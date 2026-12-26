package accounts

import (
	"encoding/json"
	"errors"
	"fmt"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
)

// Rules are what coming in to a server takes, as its administrators set it (design/server.md,
// "Who comes in, made sure of", which says where each of the first ones is from).
type Rules struct {
	// Length is how many characters a password has at least.
	Length int `json:"length"`
	// Expires is after how many days a password is changed, and Of whom that is asked: of
	// nobody at first.
	Expires int `json:"expires"`
	Of      Who `json:"expiresFor"`
	// Tries is how many in a row may be wrong before an account is locked, and LockMinutes
	// for how long it then is, twice as long each time: 0 until somebody opens it.
	Tries       int `json:"tries"`
	LockMinutes int `json:"lockMinutes"`
	// Second is who cannot come in without a second factor. The others may have one.
	Second Who `json:"second"`
	// SecondToo has that be of those who come in by a provider as well (FromProvider), which
	// asks for one of its own or not.
	SecondToo bool `json:"secondToo,omitempty"`
	// Known lets in only from the computers that were let in once, by a code an
	// administrator gives.
	Known bool `json:"known"`
	// StayDays is how long a computer stays signed in at most, from the password on, and
	// IdleMinutes how long nobody may touch a window before it asks who is there again, 0 for
	// as long as they like.
	StayDays    int `json:"stayDays"`
	IdleMinutes int `json:"idleMinutes"`
}

// Who is whom a rule is for.
type Who string

const (
	OfNobody Who = ""
	OfAdmins Who = "admins"
	OfAll    Who = "everybody"
)

// Has says that a rule for w is one for a.
func (w Who) Has(a Account) bool { return w == OfAll || w == OfAdmins && a.Role == Admin }

// FirstRules are those of a server nobody has set any of.
var FirstRules = Rules{Length: 15, Expires: 365, Tries: 10, LockMinutes: 15, StayDays: 30}

// Bounds of what may be set.
var (
	lengths  = bounds{MinPassword, 64, "a password's shortest length"}
	expiries = bounds{30, 3 * 365, "how many days a password is good for"}
	triesOf  = bounds{3, mostFailed, "how many wrong tries lock an account"}
	lockFor  = bounds{0, 24 * 60, "how many minutes an account is locked"}
	stays    = bounds{1, 90, "how many days a computer stays signed in"}
	idles    = bounds{0, 24 * 60, "how many minutes a window is left alone"}
)

type bounds struct {
	least, most int
	what        string
}

func (b bounds) check(n int) error {
	if n < b.least || n > b.most {
		return fmt.Errorf("%s is between %d and %d", b.what, b.least, b.most)
	}
	return nil
}

func (w Who) check() error {
	if w != OfNobody && w != OfAdmins && w != OfAll {
		return fmt.Errorf("%q is nobody a rule is for: %q or %q", w, OfAdmins, OfAll)
	}
	return nil
}

func (r Rules) check() error {
	return errors.Join(lengths.check(r.Length), expiries.check(r.Expires), r.Of.check(), triesOf.check(r.Tries), lockFor.check(r.LockMinutes),
		r.Second.check(), stays.check(r.StayDays), idles.check(r.IdleMinutes))
}

// rulesName is where they are kept.
const rulesName = "sign-in rules"

func rulesIn(v database.Values) (Rules, error) {
	r := FirstRules
	text, err := v.Get(rulesName)
	if err != nil || text == "" {
		return r, err
	}
	if err := errors.Join(json.Unmarshal([]byte(text), &r), r.check()); err != nil {
		// Whatever is written there, coming in takes no less than at first.
		logs.Warnf("accounts: what coming in takes cannot be read, and is as on a new server: %v", err)
		return FirstRules, nil
	}
	return r, nil
}

// Rules are those of now.
func (b *Book) Rules() (Rules, error) {
	_, r, err := b.asOfNow()
	return r, err
}

// SetRules changes them, to what change makes of those there are. A computer that stays
// signed in for longer than they now say does no longer, and nor do those of whoever has no
// second factor once the rules ask for it.
func (b *Book) SetRules(change func(Rules) (Rules, error)) error {
	return b.change(func(tx *database.Tx) error {
		was, err := rulesIn(tx.Values())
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
		text, err := json.Marshal(is)
		if err != nil {
			return err
		}
		if err := tx.Values().Set(rulesName, string(text)); err != nil {
			return err
		}
		list, err := load(tx)
		if err != nil {
			return err
		}
		for _, a := range list {
			if a.Lacks(is) && !a.Lacks(was) {
				if err := signOut(tx, a.Name); err != nil {
					return err
				}
				continue
			}
			for _, t := range a.Tokens {
				if most := t.last(is); most.Before(t.Until) {
					if _, err := tx.Exec(`UPDATE account_tokens SET until_at = ? WHERE id = ?`, database.Stamp(most), t.ID); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}
