package accounts

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/openid"
)

func claimed(claim, value string, r Rights) Claimed {
	return Claimed{Claim: claim, Value: value, Rights: r}
}

func withProvider(t *testing.T, b *Book, gives ...Claimed) Provider {
	t.Helper()
	p := Provider{On: true, Label: "Corp", Gives: gives, Config: openid.Config{Issuer: "https://sso.corp.example", Client: "snmplens"}}
	secret := "Client-secret-7"
	if err := b.SetProvider(func(Provider) (Provider, error) { return p, nil }, &secret); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWhatClaimsGive(t *testing.T) {
	p := Provider{Gives: []Claimed{
		claimed("groups", "readers", Rights{Role: Reader, Groups: []string{"paris"}}),
		claimed("roles", "Night", Rights{Role: Operator, Groups: []string{"lyon"}, Writes: true}),
	}}
	who := func(claims map[string]any) *openid.Person { return &openid.Person{ID: "1", Claims: claims} }
	r, by, err := p.RightsOf(who(map[string]any{"groups": []any{"others", "readers"}, "roles": "Night"}))
	if err != nil || len(by) != 2 || !r.sameBut(Rights{Role: Operator, Writes: true, Groups: []string{"lyon", "paris"}}) {
		t.Errorf("%+v, %v, %v", r, by, err)
	}
	for _, claims := range []map[string]any{nil, {"groups": "others"}, {"roles": "night"}, {"name": "readers"}} {
		if r, _, err := p.RightsOf(who(claims)); !errors.Is(err, ErrNoClaim) {
			t.Errorf("%v: %+v, %v", claims, r, err)
		}
	}
	// Less than all that they are in may be more than they are to do, or less: nobody guesses.
	if r, _, err := p.RightsOf(who(map[string]any{"roles": "Night", "_claim_names": map[string]any{"groups": "src1"}})); !errors.Is(err, ErrOverflow) {
		t.Errorf("%+v, %v", r, err)
	}
	p.Gives = append(p.Gives, claimed("", "", Rights{Role: Reader}))
	if r, _, err := p.RightsOf(who(nil)); err != nil || r.Role != Reader {
		t.Errorf("%+v, %v", r, err)
	}
}

func TestSomebodyOfTheProvider(t *testing.T) {
	b, now := sealedBook(t, "root", "ana")
	p := withProvider(t, b, claimed("groups", "ops", Rights{Role: Operator}))
	may := Rights{Role: Operator, Groups: []string{"paris"}}
	jane := &openid.Person{ID: "sub-1", Name: "jane@corp.example", Called: "Jane Doe"}
	a, is, err := b.ArrivesBy(p, jane, may)
	if err != nil || is != (Arrived{Made: true}) || a.Source != FromProvider || a.Called != "Jane Doe" || !p.IsOf(a, jane) || p.Known(a) != "sub-1" || !a.Rights().sameBut(may) || !a.Confirmed.Equal(*now) {
		t.Fatalf("%+v, %+v, %v", a, is, err)
	}
	other := p
	if other.Issuer = "https://sso.corp.exampl"; other.Known(a) != "" || other.IsOf(a, jane) {
		t.Error("somebody of another provider")
	}
	token, _, err := b.SignIn(a, laptop, true)
	if err != nil {
		t.Fatal(err)
	}
	for what, err := range map[string]error{
		"a password": b.SetPassword(a.Name, good),
		"rights":     b.SetRights(a.Name, Rights{Role: Admin}),
	} {
		if !errors.Is(err, ErrElsewhere) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := b.Enter(a.Name, good); !errors.Is(err, ErrRefused) {
		t.Errorf("by a password: %v", err)
	}

	// What renews their sign-in is among the secrets, and goes with them.
	left := func() (n int) {
		if err := b.db.QueryRow(`SELECT COUNT(*) FROM secrets WHERE ref LIKE 'account/renewal/%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if by, err := b.Renews(a); err != nil || by != "" {
		t.Error(by, err)
	}
	if err := b.KeepRenewal(a, "one"); err != nil {
		t.Fatal(err)
	}
	jane.Name = "jane.doe@corp.example"
	a, is, err = b.ArrivesBy(p, jane, may)
	if err != nil || is.Was != "jane@corp.example" {
		t.Fatalf("%+v, %v", is, err)
	}
	if by, err := b.Renews(a); err != nil || by != "one" || left() != 1 {
		t.Error(by, err)
	}
	if err := b.Remove(a.Name); err != nil || left() != 0 {
		t.Errorf("%v, %d of nobody are left", err, left())
	}
	if _, _, err := b.Resume(token, laptop.Key); !errors.Is(err, ErrSignedOut) {
		t.Error(err)
	}

	// One that is switched off, or that is another one, answers for nobody who is here.
	for what, change := range map[string]func(*Provider){
		"off":            func(p *Provider) { p.On = false },
		"another client": func(p *Provider) { p.Client = "another" },
		"another one":    func(p *Provider) { p.Issuer = "https://sso.other.example" },
	} {
		p := withProvider(t, b, claimed("groups", "ops", Rights{Role: Operator}))
		a, _, err := b.ArrivesBy(p, jane, may)
		if err != nil {
			t.Fatal(err)
		}
		token, _, err := b.SignIn(a, laptop, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.KeepRenewal(a, "one"); err != nil {
			t.Fatal(err)
		}
		secret := "x"
		if err := b.SetProvider(func(p Provider) (Provider, error) { change(&p); return p, nil }, &secret); err != nil {
			t.Fatal(err)
		}
		if _, _, err := b.Resume(token, laptop.Key); !errors.Is(err, ErrSignedOut) || left() != 0 {
			t.Errorf("%s: %v, %d", what, err, left())
		}
		if _, _, err := b.SignIn(a, laptop, true); (err != nil) != (what == "off") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestANameIsNotTakenByAProvider(t *testing.T) {
	b, _ := sealedBook(t, "root", "ana")
	withDirectory(t, b, gift("ops", Rights{Role: Operator}))
	p := withProvider(t, b, claimed("groups", "ops", Rights{Role: Operator}))
	may := Rights{Role: Operator}
	if _, _, err := b.Arrives(directory.Person{ID: "objectGUID:01", Name: "dan"}, may); err != nil {
		t.Fatal(err)
	}
	arrives := func(p Provider, id, name string) (Account, Arrived, error) {
		return b.ArrivesBy(p, &openid.Person{ID: id, Name: name}, may)
	}
	for _, name := range []string{"root", "ana", "dan"} {
		if _, _, err := arrives(p, "1", name); !errors.Is(err, ErrNameTaken) {
			t.Errorf("%s was taken over: %v", name, err)
		}
	}
	if _, _, err := arrives(p, "1", ""); !errors.Is(err, ErrNameless) {
		t.Error(err)
	}
	if _, _, err := arrives(p, "1", "jane"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := arrives(p, "2", "jane"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("whoever calls themselves so has it: %v", err)
	}
	if _, _, err := b.Arrives(directory.Person{ID: "objectGUID:02", Name: "jane"}, may); !errors.Is(err, ErrOurs) {
		t.Errorf("the directory has it: %v", err)
	}
	// Somebody who is here already, and calls themselves as another, stays who they are.
	if _, _, err := arrives(p, "2", "bob"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"jane", "root", "dan"} {
		if a, is, err := arrives(p, "2", name); err != nil || a.Name != "bob" || is.Was != "" {
			t.Errorf("%s: %+v, %+v, %v", name, a, is, err)
		}
	}
	// Entra ID knows everybody by something else for another application.
	other := p
	other.Client = "another"
	if a, is, err := arrives(other, "3", "jane"); err != nil || !is.Made || a.Outside() != "oidc:https://sso.corp.example#3" {
		t.Errorf("%+v, %+v, %v", a, is, err)
	}
}

func TestTheProviderThatIsKept(t *testing.T) {
	b, _ := sealedBook(t, "root")
	set := func(change func(*Provider), secret *string) error {
		return b.SetProvider(func(p Provider) (Provider, error) { change(&p); return p, nil }, secret)
	}
	p := withProvider(t, b, claimed("groups", "ops", Rights{Role: Operator, Groups: []string{"paris"}}))
	other, err := Open(b.db)
	if err != nil {
		t.Fatal(err)
	}
	other.KeepsIn(b.sealed)
	if is, err := other.Provider(); err != nil || !is.On || is.Way() != p.Way() || is.Label != "Corp" || is.Gives[0].Rights.Groups[0] != "paris" {
		t.Errorf("%+v, %v", is, err)
	}
	if secret, err := other.SecretFor(p.Config, nil); err != nil || secret != "Client-secret-7" {
		t.Error(secret, err)
	}
	var text string
	if err := b.db.QueryRow(`SELECT value FROM kept_values WHERE name = 'provider'`).Scan(&text); err != nil || strings.Contains(text, "Client-secret") {
		t.Errorf("the secret is with the rest: %s, %v", text, err)
	}
	for what, change := range map[string]func(*Provider){
		"another place":     func(p *Provider) { p.Issuer = "https://evil.example" },
		"another client":    func(p *Provider) { p.Client = "evil" },
		"other authorities": func(p *Provider) { p.Authorities = authorityOfNobody },
	} {
		if err := set(change, nil); !errors.Is(err, ErrSecretAgain) {
			t.Errorf("%s: %v", what, err)
		}
		if err := set(func(p *Provider) { change(p); p.On = false }, nil); err != nil {
			t.Error(err)
		}
		if err := set(func(p *Provider) { p.On = true }, nil); !errors.Is(err, ErrSecretAgain) {
			t.Errorf("%s, by way of one that is off: %v", what, err)
		}
		p = withProvider(t, b, p.Gives...)
	}
	// One without a secret is one that is said to have none.
	none := ""
	if err := set(func(p *Provider) { p.Client = "public" }, &none); err != nil {
		t.Fatal(err)
	}
	if err := set(func(p *Provider) { p.Client = "open" }, nil); err != nil {
		t.Errorf("there was no secret to type again: %v", err)
	}
	for what, change := range map[string]func(*Provider){
		"no claim":           func(p *Provider) { p.Gives = nil },
		"no address":         func(p *Provider) { p.Issuer = "" },
		"in clear":           func(p *Provider) { p.Issuer = "http://sso.corp.example" },
		"a claim twice":      func(p *Provider) { p.Gives = append(slices.Clone(p.Gives), p.Gives[0]) },
		"no such role":       func(p *Provider) { p.Gives = []Claimed{claimed("groups", "x", Rights{Role: "king"})} },
		"a claim of off":     func(p *Provider) { p.Gives = []Claimed{claimed("groups", "x", Rights{Role: Reader, Disabled: true})} },
		"a claim of nothing": func(p *Provider) { p.Gives = []Claimed{claimed("groups", "", Rights{Role: Reader})} },
		"what they write":    func(p *Provider) { p.Gives = []Claimed{claimed("name", "admin", Rights{Role: Admin})} },
		"anybody of Google's": func(p *Provider) {
			p.Issuer, p.Gives = "https://accounts.google.com", []Claimed{claimed("", "", Rights{Role: Reader})}
		},
	} {
		if err := set(change, &none); err == nil {
			t.Errorf("%s is taken", what)
		}
	}
	if err := b.SetProvider(func(p Provider) (Provider, error) {
		if err := other.SetProvider(func(p Provider) (Provider, error) { p.Label = "Theirs"; return p, nil }, nil); err != nil {
			t.Fatal(err)
		}
		p.Label = "Mine"
		return p, nil
	}, nil); !errors.Is(err, ErrMeanwhile) {
		t.Errorf("two at once: %v", err)
	}
}

func TestTheSecondFactorOfAProviderIsItsOwn(t *testing.T) {
	b, _ := sealedBook(t, "root")
	p := withProvider(t, b, claimed("groups", "ops", Rights{Role: Operator}))
	a, _, err := b.ArrivesBy(p, &openid.Person{ID: "1", Name: "jane"}, Rights{Role: Operator})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := b.SignIn(a, laptop, true)
	if err != nil {
		t.Fatal(err)
	}
	set := func(change func(*Rules)) Rules {
		t.Helper()
		if err := b.SetRules(func(r Rules) (Rules, error) { change(&r); return r, nil }); err != nil {
			t.Fatal(err)
		}
		r, _ := b.Rules()
		return r
	}
	if r := set(func(r *Rules) { r.Second = OfAll }); a.Lacks(r) {
		t.Error("one is asked for here as well")
	}
	if _, _, err := b.Resume(token, laptop.Key); err != nil {
		t.Error(err)
	}
	if r := set(func(r *Rules) { r.SecondToo = true }); !a.Lacks(r) {
		t.Error("none is asked for")
	}
	if _, _, err := b.Resume(token, laptop.Key); !errors.Is(err, ErrSignedOut) {
		t.Errorf("without one, they are still here: %v", err)
	}
}

// authorityOfNobody is a certificate whose key was thrown away.
const authorityOfNobody = `-----BEGIN CERTIFICATE-----
MIIBeDCCAR+gAwIBAgIUI6RxMk5B36rB9gXM8c3fQ4kngm4wCgYIKoZIzj0EAwIw
ETEPMA0GA1UEAwwGTm9ib2R5MCAXDTI2MTIyNjE2NDczM1oYDzIxMjYxMjAyMTY0
NzMzWjARMQ8wDQYDVQQDDAZOb2JvZHkwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNC
AAQAJdJqHaR7f6vMKwmyx0TzuFarmOqm2ioLyQ4UrJGR+vMcTX3PnHJtx6BouUiC
WP7KjPqDz5XgNwQj8O36PeKPo1MwUTAdBgNVHQ4EFgQU9zJASwJT0XpZgzPmvZnI
VSxxgUkwHwYDVR0jBBgwFoAU9zJASwJT0XpZgzPmvZnIVSxxgUkwDwYDVR0TAQH/
BAUwAwEB/zAKBggqhkjOPQQDAgNHADBEAiAxJwHO8ErA8tNfwPkQ8IUsRwLZaqgd
22sCkXe0K+P40QIgflkFMwgU4DjTqhRbpF0cjhr3c4VDjZ7wQCE/0T5Yfk0=
-----END CERTIFICATE-----
`
