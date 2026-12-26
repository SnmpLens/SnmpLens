package cli

import (
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/server"
	"SnmpLens/pkg/openid/openidtest"
)

func TestTheProviderFromTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	try := func(args ...string) (int, string, string) {
		t.Helper()
		return command("", false, append(args, "--data-dir", dir)...)
	}
	do := func(args ...string) string {
		t.Helper()
		code, out, errs := try(args...)
		if code != 0 {
			t.Fatalf("%q: %d, %s", args, code, errs)
		}
		return out
	}
	do("user", "add", "admin", "--role", "admin")
	if out := do("provider"); !strings.Contains(out, "the server has no provider") {
		t.Errorf("%q", out)
	}
	if code, _, errs := try("provider", "check"); code != 1 || !strings.Contains(errs, "the server has no provider") {
		t.Errorf("%d, %q", code, errs)
	}

	b := openidtest.New(t)
	place := server.Place{Dir: dir}
	book := bookAt(t, place)
	store, err := place.Secrets(book.db)
	if err != nil {
		t.Fatal(err)
	}
	book.KeepsIn(store)
	set := func(secret string, change func(*accounts.Provider)) {
		t.Helper()
		if err := book.SetProvider(func(p accounts.Provider) (accounts.Provider, error) { change(&p); return p, nil }, &secret); err != nil {
			t.Fatal(err)
		}
	}
	set(b.Secret, func(p *accounts.Provider) {
		p.On, p.Config = true, b.Config
		p.Gives = []accounts.Claimed{{Claim: "groups", Value: openidtest.Operators, Name: "The network", Rights: accounts.Rights{Role: accounts.Operator, Writes: true}}}
	})
	if out := do("provider"); !strings.Contains(out, "People sign in by their browser at "+b.Issuer) || !strings.Contains(out, "The network") || !strings.Contains(out, "operator, writes") || strings.Contains(out, b.Secret) {
		t.Errorf("%q", out)
	}
	if out := do("provider", "check"); !strings.Contains(out, "It answers") {
		t.Errorf("%q", out)
	}
	set("another secret", func(*accounts.Provider) {})
	if code, _, errs := try("provider", "check"); code != 1 || !strings.Contains(errs, "secret") || strings.Contains(errs, "another secret") {
		t.Errorf("%d, %q", code, errs)
	}
	set(b.Secret, func(p *accounts.Provider) { p.Authorities = "" })
	if code, _, errs := try("provider", "check"); code != 1 || !strings.Contains(errs, "Its fingerprint: ") {
		t.Errorf("%d, %q", code, errs)
	}
	do("provider", "off")
	if out := do("provider"); !strings.Contains(out, "switched off") {
		t.Errorf("%q", out)
	}
	if out := do("provider", "off"); !strings.Contains(out, "already") {
		t.Errorf("%q", out)
	}
	done := strings.Join(did(t, book), "\n")
	for _, want := range []string{"provider.try", "provider.change"} {
		if !strings.Contains(done, want) {
			t.Errorf("%s is not written down: %s", want, done)
		}
	}
}
