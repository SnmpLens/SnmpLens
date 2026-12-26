package accounts

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/database"
)

// Computer is one somebody comes from: what it calls itself, where it is, and the key it
// proved that it has (team.ComputerOf), which is the one thing of the three it cannot make
// up.
type Computer struct {
	Name  string `json:"name,omitempty"`
	Place string `json:"place,omitempty"`
	Key   string `json:"key"`
	// Made is when this person came from it first, and Seen last.
	Made time.Time `json:"made,omitzero"`
	Seen time.Time `json:"seen,omitzero"`
}

// maxComputers is how many are remembered of one person: the one that was seen last the
// longest ago goes for one more.
const maxComputers = 50

// Knows says that this person came from the computer of this key before.
func (a Account) Knows(key string) bool {
	return key != "" && slices.ContainsFunc(a.Computers, func(c Computer) bool { return c.Key == key })
}

func (c Computer) cut() Computer {
	c.Name, c.Place, c.Key = cut(c.Name, 64), cut(c.Place, 64), cut(c.Key, 64)
	return c
}

// remember writes down that somebody comes from a computer now.
func remember(tx *database.Tx, name string, c Computer, now time.Time) error {
	if c.Key == "" {
		return nil
	}
	at := database.Stamp(now)
	if _, err := tx.Exec(`INSERT INTO account_computers (account, computer_key, computer, place, made_at, seen_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (account, computer_key) DO UPDATE SET computer = excluded.computer, place = excluded.place, seen_at = excluded.seen_at`,
		name, c.Key, c.Name, c.Place, at, at); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM account_computers WHERE account = ? AND computer_key IN
		(SELECT computer_key FROM account_computers WHERE account = ? ORDER BY seen_at DESC, computer_key LIMIT 1000 OFFSET ?)`, name, name, maxComputers)
	return err
}

// ForgetComputer has a computer of somebody be one they never came from: it is signed out,
// with the AI agent on it.
func (b *Book) ForgetComputer(name, key string) error {
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		for _, of := range []string{"account_tokens", "account_computers", "account_locks"} {
			if _, err := tx.Exec(`DELETE FROM `+of+` WHERE account = ? AND computer_key = ?`, a.Name, key); err != nil {
				return err
			}
		}
		return nil
	})
}

// ShortKey is a computer's key as a person compares it with another: sixteen of its letters.
func ShortKey(key string) string {
	key = strings.ToUpper(key[:min(len(key), 16)])
	var parts []string
	for part := range slices.Chunk([]byte(key), 4) {
		parts = append(parts, string(part))
	}
	return cmp.Or(strings.Join(parts, "-"), "-")
}
