package accounts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/openid"
	"SnmpLens/pkg/secrets"
)

// A company may have people sign in in one place for all that it runs, which says who they are
// (design/server.md, "OpenID Connect"). As with a directory, their account is made the first
// time they come, and what they may do is what the provider's claims about them give.

// Provider is one that says who people are, and what its claims give them here.
type Provider struct {
	On bool `json:"on,omitempty"`
	openid.Config
	// Label is what it is called where people choose it, "" for the name of its computer.
	Label string `json:"label,omitempty"`
	// Gives are what somebody is given for each claim that they have.
	Gives []Claimed `json:"gives,omitempty"`
}

// Claimed is what having a claim of this value gives. Without a claim, it is given to whoever
// the provider lets in.
type Claimed struct {
	Claim string `json:"claim,omitempty"`
	Value string `json:"value,omitempty"`
	// Name is what whoever chose it calls it, since some providers have a group be a number.
	Name   string `json:"name,omitempty"`
	Rights Rights `json:"rights"`
}

// FromProvider is the source of an account that a provider answers for.
const FromProvider = "provider"

var (
	// ErrNoClaim is somebody the provider knows, and nobody here gives anything to.
	ErrNoClaim = errors.New("nothing that the provider says of this account lets it come in here")
	// ErrOverflow is somebody of whom the provider does not say all that they are in.
	ErrOverflow = errors.New("this account is in more groups than the provider writes down: it is to be given a role of the application there instead, or the groups that matter here alone be written")
	// ErrNameless is somebody of whom the provider says no name.
	ErrNameless = errors.New("the provider does not say what this account is called here")
	// ErrNameTaken is a name that somebody else has here.
	ErrNameTaken = errors.New("somebody else has this name here, and an administrator says which of the two it is")
	// ErrSecretAgain is a provider that is another than its secret was given for.
	ErrSecretAgain = errors.New("the secret of the application is to be typed again, since where it goes has changed")
	// ErrNoClaims is a provider that would let nobody in.
	ErrNoClaims = errors.New("nothing that the provider says gives anything yet, so nobody could come in by it")
	// ErrAnybody is one that would let anybody at all in.
	ErrAnybody = errors.New("anybody makes themselves an account of this provider, so it takes something it says of them to come in")
)

func (p Provider) check() error {
	if p.Issuer == "" && !p.On {
		return nil // there is none
	}
	if err := p.Check(); err != nil {
		return err
	}
	if len([]rune(p.Label)) > 60 {
		return errors.New("what the provider is called is too long")
	}
	if len(p.Gives) > maxGifts {
		return fmt.Errorf("at most %d claims of a provider give something", maxGifts)
	}
	type claim struct{ name, value string }
	seen := map[claim]bool{}
	for _, g := range p.Gives {
		if seen[claim{g.Claim, g.Value}] {
			return fmt.Errorf("%q of the provider is there twice for %q", g.Value, g.Claim)
		}
		seen[claim{g.Claim, g.Value}] = true
		switch {
		case g.Claim == "" && g.Value != "", g.Claim != "" && (g.Value == "" || len(g.Value) > 1000):
			return errors.New("a claim that gives something has a name and a value")
		case g.Claim == "" && p.Anybodys():
			return ErrAnybody
		case g.Claim != "" && !openid.Gives(g.Claim):
			return fmt.Errorf("%q does not say what somebody may do: they write it themselves, or it is of the answer and not of them", g.Claim)
		case g.Rights.Disabled:
			return errors.New("a claim gives something, and switches nobody off")
		}
		if err := checkRole(g.Rights.Role); err != nil {
			return err
		}
	}
	if p.On && len(p.Gives) == 0 {
		return ErrNoClaims
	}
	return nil
}

// Claims are those that give something.
func (p Provider) Claims() (names []string) {
	for _, g := range p.Gives {
		if g.Claim != "" && !slices.Contains(names, g.Claim) {
			names = append(names, g.Claim)
		}
	}
	return names
}

// RightsOf is what somebody may do: all that each of the claims they have gives, as
// Directory.RightsOf.
func (p Provider) RightsOf(who *openid.Person) (r Rights, by []Claimed, err error) {
	for _, g := range p.Gives {
		if g.Claim != "" && who.Overflows(g.Claim) {
			return r, nil, ErrOverflow
		}
	}
	return p.Given(who.Holds)
}

// Given is what is given to somebody who has these claims, and by which of them: ErrNoClaim for
// nothing at all.
func (p Provider) Given(holds func(claim, value string) bool) (r Rights, by []Claimed, err error) {
	var given []Rights
	for _, g := range p.Gives {
		if g.Claim == "" || holds(g.Claim, g.Value) {
			given, by = append(given, g.Rights), append(by, g)
		}
	}
	if len(given) == 0 {
		return r, nil, ErrNoClaim
	}
	return together(given), by, nil
}

// providerName is where it is kept.
const providerName = "provider"

func providerIn(v database.Values) (p Provider, err error) {
	text, err := v.Get(providerName)
	if err != nil || text == "" {
		return p, err
	}
	if err := errors.Join(json.Unmarshal([]byte(text), &p), p.check()); err != nil {
		logs.Warnf("accounts: what is kept of the provider cannot be read, and nobody comes in by it: %v", err)
		return Provider{}, nil
	}
	return p, nil
}

// Provider is the one there is, which is not On for none.
func (b *Book) Provider() (Provider, error) {
	_, _, err := b.asOfNow()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.provider, err
}

// SecretFor is what to ask a provider with: the secret just given, "" for none, or with nil
// the one that is kept, when it was given to go there.
func (b *Book) SecretFor(c openid.Config, given *string) (string, error) {
	if given != nil {
		return *given, nil
	}
	if b.sealed == nil {
		return "", errors.New("the secrets of this server cannot be read")
	}
	text, err := b.sealed.Get(secrets.ProviderRef())
	if errors.Is(err, secrets.ErrNotFound) {
		return "", nil
	}
	var r reading
	if err == nil {
		err = json.Unmarshal([]byte(text), &r)
	}
	if err == nil && r.Password != "" && r.Way != c.Way() {
		err = ErrSecretAgain
	}
	if err != nil {
		return "", err
	}
	return r.Password, nil
}

// SetProvider changes it, to what change makes of the one there is, and its secret when one is
// given. With none, one that is off, or another one, whoever came in by it is signed out.
func (b *Book) SetProvider(change func(Provider) (Provider, error), secret *string) error {
	was, err := providerIn(b.db.ItsValues()) // not as it was a moment ago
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
	if is.On || secret != nil {
		word, err := b.SecretFor(is.Config, secret)
		if err != nil {
			return err
		}
		// First, and apart: whatever fails after it, it goes no other way.
		text, err := json.Marshal(reading{word, is.Way()})
		if err == nil {
			err = b.sealed.Set(secrets.ProviderRef(), string(text))
		}
		if err != nil {
			return err
		}
	}
	return b.change(func(tx *database.Tx) error {
		if err := writes(tx, providerName, providerIn, was, is); err != nil {
			return err
		}
		if is.On && is.Issuer == was.Issuer && is.Client == was.Client {
			return nil
		}
		return errors.Join(signOutAll(tx, FromProvider), forgetRenewals(tx, `source = ?`, FromProvider))
	})
}

// outsideOf is what somebody is known by here: what never changes of them for that provider.
func (p Provider) outsideOf(id string) string { return "oidc:" + p.Issuer + "#" + id }

// IsOf says that an account is that of somebody the provider has just answered for.
func (p Provider) IsOf(a Account, who *openid.Person) bool {
	return a.Source == FromProvider && a.outside == p.outsideOf(who.ID)
}

// Known is what the provider knows an account by, "" for one that is not of this provider.
func (p Provider) Known(a Account) string {
	id, _ := strings.CutPrefix(a.outside, p.outsideOf(""))
	if id == a.outside || a.Source != FromProvider {
		return ""
	}
	return id
}

// ArrivesBy is the account of somebody the provider has just answered for, as Arrives is. A
// name that somebody has here already is never taken from them: a provider may let people
// choose their own.
func (b *Book) ArrivesBy(p Provider, who *openid.Person, r Rights) (a Account, is Arrived, err error) {
	if who.Name == "" {
		return a, is, ErrNameless
	}
	return b.arrives(comer{FromProvider, p.outsideOf(who.ID), who.Name, who.Called, p.Client}, r, func(has Account, here bool) (string, error) {
		switch {
		case has.Source == FromProvider && (has.stamp != p.Client || p.Known(has) == ""):
			// Of a provider there was before, or of the same one for another application, which
			// may know everybody by something else: nobody comes in by it any more.
			return who.Name, nil
		case here:
			return "", nil // and they keep the name they had
		}
		return "", ErrNameTaken
	})
}

// --- What a sign-in is renewed by ---

// renewal is where what renews the sign-in of an account is kept.
func renewal(outside string) string {
	sum := sha256.Sum256([]byte(outside))
	return secrets.RenewalRef(hex.EncodeToString(sum[:16]))
}

// Renews gives what the sign-in of an account is renewed by, "" for nothing.
func (b *Book) Renews(a Account) (string, error) {
	if b.sealed == nil {
		return "", errors.New("the secrets of this server cannot be read")
	}
	by, err := b.sealed.Get(renewal(a.outside))
	if errors.Is(err, secrets.ErrNotFound) {
		return "", nil
	}
	return by, err
}

// KeepRenewal has the sign-in of an account be renewed by this from now on.
func (b *Book) KeepRenewal(a Account, by string) error {
	if b.sealed == nil || a.outside == "" {
		return errors.New("what renews a sign-in cannot be kept")
	}
	return b.sealed.Set(renewal(a.outside), by)
}

func forgetRenewals(tx *database.Tx, which string, args ...any) error {
	rows, err := tx.Query(`SELECT outside_id FROM accounts WHERE outside_id IS NOT NULL AND `+which, args...)
	if err != nil {
		return err
	}
	var all []string
	for rows.Next() {
		var outside string
		err = errors.Join(err, rows.Scan(&outside))
		all = append(all, outside)
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return err
	}
	for _, outside := range all {
		if _, err := tx.Exec(`DELETE FROM secrets WHERE ref = ?`, renewal(outside)); err != nil {
			return err
		}
	}
	return nil
}
