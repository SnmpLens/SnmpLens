package accounts

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/fido"
	"SnmpLens/pkg/secrets"
)

// The second factor is something somebody has, beside the password they know: an application
// that says a code of six digits which changes twice a minute (TOTP, RFC 6238), or a security
// key (FIDO2). With the first one come ten codes to write down, each good once, for the day
// it is lost.

// Factor is one of them.
type Factor struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Name is what its owner calls it.
	Name string    `json:"name,omitempty"`
	Made time.Time `json:"made"`
	Seen time.Time `json:"seen,omitzero"`
	// used is the last step a code was taken of, which no code of before is taken after, or how
	// many times a key has signed.
	used int64
	// handle is what a key is asked by, and public what its signatures are looked at with.
	handle, public []byte
}

// Kinds of factor.
const (
	ByCode = "code"
	ByKey  = "key"
)

var (
	// ErrWrongCode is a code that is not the one of now, or that was used already.
	ErrWrongCode = errors.New("this is not the code of now")
	// ErrWrongKey is a security key that proves nothing: another one, or something that
	// stands between.
	ErrWrongKey = errors.New("the security key does not prove who this is")
	// ErrSameKey is one that is somebody's already.
	ErrSameKey = errors.New("this security key is on an account already")
	// ErrNoFactor is one that is no more.
	ErrNoFactor = errors.New("this second factor is no more")
	// ErrNeeded is the last factor of somebody whom the rules ask for one.
	ErrNeeded = errors.New("this account cannot do without a second factor: add another one first")
)

// maxFactors is how many a person may have.
const maxFactors = 10

// Has says that a has a factor of this kind.
func (a Account) Has(kind string) bool {
	for _, f := range a.Factors {
		if f.Kind == kind {
			return true
		}
	}
	return false
}

// Lacks says that the rules ask a second factor of a, who has none.
func (a Account) Lacks(r Rules) bool { return len(a.Factors) == 0 && r.needsSecond(a) }

func (r Rules) needsSecond(a Account) bool {
	return r.Second.Has(a) && (a.Source != FromProvider || r.SecondToo)
}

// KeepsIn says where the secrets behind the codes are kept, sealed. Without it nobody has one
// looked at.
func (b *Book) KeepsIn(s secrets.Store) { b.sealed = s }

// --- The codes of an application ---

const (
	codeStep   = 30 * time.Second
	codeDigits = 6
)

var base32Plain = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewCodeSecret is what an application is given to say codes by.
func NewCodeSecret() string {
	raw := make([]byte, 20)
	rand.Read(raw)
	return base32Plain.EncodeToString(raw)
}

// CodeAddress is that secret as an application reads it, of somebody at a server.
func CodeAddress(secret, server, name string) string {
	issuer := strings.TrimSpace("SnmpLens " + server)
	return "otpauth://totp/" + url.PathEscape(issuer) + ":" + url.PathEscape(name) + "?" +
		strings.ReplaceAll(url.Values{"secret": {secret}, "issuer": {issuer}}.Encode(), "+", "%20")
}

func codeAt(secret []byte, step int64) string {
	// HMAC-SHA-1 is what every application computes; nothing is known against it as a MAC.
	mac := hmac.New(sha1.New, secret)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0xf
	n := binary.BigEndian.Uint32(sum[at:]) & 0x7fffffff
	return fmt.Sprintf("%0*d", codeDigits, n%1_000_000)
}

// stepOf is the step a code is of, now or half a minute away, since no two clocks say the
// same: false when it is of none after used.
func stepOf(secret, code string, now time.Time, used int64) (int64, bool) {
	raw, err := base32Plain.DecodeString(secret)
	if err != nil {
		return 0, false
	}
	is, found := now.Unix()/int64(codeStep/time.Second), int64(0)
	for step := is - 1; step <= is+1; step++ {
		if subtle.ConstantTimeCompare([]byte(codeAt(raw, step)), []byte(code)) == 1 && step > used {
			found = step
		}
	}
	return found, found != 0
}

// bare is a code as it is compared, however it was typed.
func bare(code string) string {
	return strings.ToLower(strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\u00a0' || r == '\u202f' {
			return -1
		}
		return r
	}, code))
}

// AddCode gives a person the application that says this code by this secret. With their first
// factor come the codes to write down, which are not said again.
func (b *Book) AddCode(name, secret, code, called string) (recovery []string, err error) {
	step, ok := stepOf(secret, bare(code), b.now(), 0)
	if !ok {
		return nil, ErrWrongCode
	}
	f := Factor{ID: newFactorID(), Kind: ByCode, Name: cut(called, 64), used: step}
	if err := b.sealed.Set(secrets.FactorRef(f.ID), secret); err != nil {
		return nil, err
	}
	recovery, err = b.addFactor(name, f)
	if err != nil {
		_ = b.sealed.Delete(secrets.FactorRef(f.ID))
	}
	return recovery, err
}

// AddKey gives a person a security key that was just made for them.
func (b *Book) AddKey(name string, k fido.Key, called string) (recovery []string, err error) {
	return b.addFactor(name, Factor{ID: newFactorID(), Kind: ByKey, Name: cut(called, 64), used: int64(k.Count), handle: k.ID, public: k.Public})
}

// Keys are what the security keys of a are asked by.
func (a Account) Keys() (list [][]byte) {
	for _, f := range a.Factors {
		if f.Kind == ByKey {
			list = append(list, f.handle)
		}
	}
	return list
}

func newFactorID() string { return strings.ToLower(rand.Text()[:12]) }

func (b *Book) addFactor(name string, f Factor) (recovery []string, err error) {
	is, err := b.Get(name)
	if err != nil {
		return nil, err
	}
	var codes, kept []string
	if len(is.Factors) == 0 {
		// Before the accounts are held: each takes as long as a password.
		if codes, kept, err = b.newRecovery(); err != nil {
			return nil, err
		}
	}
	return recovery, b.changeOne(name, func(tx *database.Tx, a Account) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM account_factors WHERE account = ?`, a.Name).Scan(&n); err != nil {
			return err
		}
		if n >= maxFactors {
			return fmt.Errorf("nobody has more than %d second factors", maxFactors)
		}
		if f.Kind == ByKey {
			var same int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM account_factors WHERE handle = ?`, f.handle).Scan(&same); err != nil {
				return err
			}
			if same > 0 {
				return ErrSameKey
			}
		}
		now := database.Stamp(b.now())
		if _, err := tx.Exec(`INSERT INTO account_factors (id, account, kind, name, used, handle, public_key, made_at, seen_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			f.ID, a.Name, f.Kind, f.Name, f.used, f.handle, f.public, now, now); err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		if codes == nil {
			return ErrNoFactor // the others went at this very moment
		}
		recovery = codes
		return setRecovery(tx, a.Name, kept)
	})
}

// RemoveFactor takes one away from whoever has it, and the codes to write down with the last
// one, which must not be the last of somebody the rules ask for one.
func (b *Book) RemoveFactor(name, id string) error {
	rules, err := b.Rules()
	if err != nil {
		return err
	}
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		done, err := tx.Exec(`DELETE FROM account_factors WHERE account = ? AND id = ?`, a.Name, id)
		if err != nil {
			return err
		}
		if n, err := done.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrNoFactor)
		}
		if _, err := tx.Exec(`DELETE FROM secrets WHERE ref = ?`, secrets.FactorRef(id)); err != nil {
			return err
		}
		var left int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM account_factors WHERE account = ?`, a.Name).Scan(&left); err != nil || left > 0 {
			return err
		}
		if rules.needsSecond(a) {
			return ErrNeeded
		}
		return setRecovery(tx, a.Name, nil)
	})
}

// RemoveFactors takes all of them away from somebody who lost them, who is signed out: they
// add another when they come in, if the rules ask for one.
func (b *Book) RemoveFactors(name string) error {
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		if err := removeFactors(tx, `account = ?`, a.Name); err != nil {
			return err
		}
		return signOut(tx, a.Name)
	})
}

// ForgetSealed takes away what nothing opens any more once the key of the secrets is lost:
// the codes of the applications.
func ForgetSealed(db *database.DB) error {
	return db.In(func(tx *database.Tx) error { return removeFactors(tx, `kind = ?`, ByCode) })
}

func removeFactors(tx *database.Tx, which string, args ...any) error {
	rows, err := tx.Query(`SELECT id FROM account_factors WHERE `+which, args...)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		err = errors.Join(err, rows.Scan(&id))
		ids = append(ids, id)
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM secrets WHERE ref = ?`, secrets.FactorRef(id)); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM account_factors WHERE id = ?`, id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`DELETE FROM account_recovery WHERE account NOT IN (SELECT account FROM account_factors)`)
	return err
}

// --- The codes to write down ---

// recoveryCodes is how many there are.
const recoveryCodes = 10

// newRecovery are such codes, about eighty bits each, and how they are kept: as passwords
// are, with one salt for all of them, so that one that is typed is worked out once.
func (b *Book) newRecovery() (codes, kept []string, err error) {
	salt := newSalt()
	return codes, kept, b.expected.do(func() {
		for range recoveryCodes {
			code := randomWord(4, 4)
			codes, kept = append(codes, code), append(kept, keepWith(bare(code), salt))
		}
	})
}

func setRecovery(tx *database.Tx, name string, kept []string) error {
	if _, err := tx.Exec(`DELETE FROM account_recovery WHERE account = ?`, name); err != nil {
		return err
	}
	for _, k := range kept {
		if _, err := tx.Exec(`INSERT INTO account_recovery (account, code) VALUES (?, ?)`, name, k); err != nil {
			return err
		}
	}
	return nil
}

// NewRecovery gives a person other codes to write down, those of before being worth nothing.
func (b *Book) NewRecovery(name string) ([]string, error) {
	codes, kept, err := b.newRecovery()
	if err != nil {
		return nil, err
	}
	return codes, b.changeOne(name, func(tx *database.Tx, a Account) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM account_factors WHERE account = ?`, a.Name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNoFactor
		}
		return setRecovery(tx, a.Name, kept)
	})
}

// --- Looking at one ---

// ProveCode looks at a code somebody typed: of one of their applications, or written down,
// which spent then says. Each is good once.
func (b *Book) ProveCode(name, code string) (spent bool, err error) {
	code = bare(code)
	if len(code) == codeDigits && strings.Trim(code, "0123456789") == "" {
		return false, b.proveCode(name, code)
	}
	return true, b.proveRecovery(name, code)
}

func (b *Book) proveCode(name, code string) error {
	a, err := b.Get(name)
	if err != nil {
		return err
	}
	for _, f := range a.Factors {
		if f.Kind != ByCode {
			continue
		}
		secret, err := b.sealed.Get(secrets.FactorRef(f.ID))
		if err != nil {
			return fmt.Errorf("the second factor of %s cannot be opened: %w", a.Name, err)
		}
		step, ok := stepOf(secret, code, b.now(), f.used)
		if !ok {
			continue
		}
		return b.changeOne(name, func(tx *database.Tx, a Account) error {
			// Somebody else may be using the same one at this moment.
			done, err := tx.Exec(`UPDATE account_factors SET used = ?, seen_at = ? WHERE id = ? AND used < ?`, step, database.Stamp(b.now()), f.ID, step)
			return onlyOne(done, err, ErrWrongCode)
		})
	}
	return ErrWrongCode
}

// ProveKey looks at what one of somebody's security keys signed: clientData, which names the
// question it was asked and the connection it was asked on (fido.ClientData).
func (b *Book) ProveKey(name string, clientData []byte, signed fido.Answer) error {
	a, err := b.Get(name)
	if err != nil {
		return err
	}
	for _, f := range a.Factors {
		if f.Kind != ByKey || !bytes.Equal(f.handle, signed.ID) {
			continue
		}
		count, err := fido.Key{ID: f.handle, Public: f.public, Count: uint32(f.used)}.Signed(clientData, signed)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrWrongKey, err)
		}
		return b.changeOne(name, func(tx *database.Tx, a Account) error {
			done, err := tx.Exec(`UPDATE account_factors SET used = ?, seen_at = ? WHERE id = ? AND used = ?`, int64(count), database.Stamp(b.now()), f.ID, f.used)
			return onlyOne(done, err, ErrWrongKey)
		})
	}
	return ErrWrongKey
}

func (b *Book) proveRecovery(name, code string) error {
	if len(code) != 16 {
		return ErrWrongCode // which costs nothing to say
	}
	var one string
	err := b.db.QueryRow(`SELECT code FROM account_recovery WHERE account = ? LIMIT 1`, name).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrWrongCode
	}
	if err != nil {
		return err
	}
	kept, err := b.expected.like(code, one)
	if err != nil {
		return err
	}
	return b.changeOne(name, func(tx *database.Tx, a Account) error {
		done, err := tx.Exec(`DELETE FROM account_recovery WHERE account = ? AND code = ?`, a.Name, kept)
		return onlyOne(done, err, ErrWrongCode)
	})
}

// onlyOne is wrong when nothing was changed.
func onlyOne(done sql.Result, err, wrong error) error {
	if err != nil {
		return err
	}
	if n, err := done.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, wrong)
	}
	return nil
}
