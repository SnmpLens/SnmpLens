package openid_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/authority"
	"SnmpLens/pkg/openid"
	"SnmpLens/pkg/openid/openidtest"
)

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func ask(t *testing.T, p *openid.Provider, how openid.How) *openid.Question {
	t.Helper()
	q, err := p.Ask(ctx(t), how, "")
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func comes(t *testing.T, p *openid.Provider, who *openidtest.Person, name string) *openid.Person {
	t.Helper()
	q := ask(t, p, openid.Simply)
	is, err := p.Answered(ctx(t), q, who.Answers(t, q.URL, name))
	if err != nil {
		t.Fatal(err)
	}
	return is
}

func TestSomebodySignsInByTheirBrowser(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		p := b.Provider()
		zoe := comes(t, p, b.Somebody(t), openidtest.Zoe)
		if zoe.ID == "" || zoe.Name != "zoe" || zoe.Called != "Zoé Müller" || zoe.Renews == "" || time.Since(zoe.Asked).Abs() > time.Minute {
			t.Errorf("%+v", zoe)
		}
		if !zoe.Holds("groups", openidtest.Readers) || zoe.Holds("groups", openidtest.Admins) || !zoe.Holds("email", "Zoe@example.com") {
			t.Errorf("%v", zoe.Claims)
		}
		bob := comes(t, p, b.Somebody(t), openidtest.Bob)
		if bob.ID == zoe.ID || !bob.Holds("groups", openidtest.Readers) || !bob.Holds("groups", openidtest.Operators) {
			t.Errorf("%+v, %v", bob, bob.Claims)
		}
		// An address nobody checked says nothing of whose it is.
		if no := comes(t, p, b.Somebody(t), openidtest.NoGroup); no.Holds("email", "nogroup@example.com") || no.Claims["groups"] != nil && len(no.Claims["groups"].([]any)) > 0 {
			t.Errorf("%v", no.Claims)
		}
		if _, err := b.Somebody(t).Visits(browse(t, ask(t, p, openid.Simply)), openidtest.Gone); !errors.Is(err, openidtest.ErrStuck) {
			t.Errorf("somebody who is switched off: %v", err)
		}
	})
}

// browse is where a browser goes for a question that nobody waits for the answer of.
func browse(t *testing.T, q *openid.Question) string {
	t.Helper()
	b, err := openid.Listen(q.URL, openid.Words{})
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	return b.URL
}

func TestAnApplicationWithoutASecret(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		p := &openid.Provider{Config: b.Open()}
		if _, err := p.Try(ctx(t)); err != nil {
			t.Fatal(err)
		}
		if is := comes(t, p, b.Somebody(t), openidtest.Jane); is.Name != "jdoe" {
			t.Errorf("%+v", is)
		}
	})
}

func TestTryingAProviderSaysWhatIsWrong(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		a, err := b.Provider().Try(ctx(t))
		if err != nil || a.Host == "" || !a.Renews || !slices.Contains(a.Scopes, "offline_access") {
			t.Fatalf("%+v, %v", a, err)
		}
		for what, c := range map[string]struct {
			change func(*openid.Provider)
			is     error
		}{
			"another secret":  {func(p *openid.Provider) { p.Secret = "another" }, openid.ErrClient},
			"no secret":       {func(p *openid.Provider) { p.Secret = "" }, openid.ErrClient},
			"another client":  {func(p *openid.Provider) { p.Client = "nobody" }, openid.ErrClient},
			"a slash more":    {func(p *openid.Provider) { p.Issuer += "/" }, openid.ErrIssuer},
			"something else":  {func(p *openid.Provider) { p.Issuer += "/there/is/none" }, openid.ErrNotOne},
			"nobody listens":  {func(p *openid.Provider) { p.Issuer = "https://localhost:1" }, openid.ErrAway},
			"not in the DNS":  {func(p *openid.Provider) { p.Issuer = "https://nothing.invalid" }, openid.ErrAway},
			"nobody vouches":  {func(p *openid.Provider) { p.Authorities = "" }, nil},
			"in clear":        {func(p *openid.Provider) { p.Issuer = strings.Replace(p.Issuer, "https", "http", 1) }, nil},
			"no address":      {func(p *openid.Provider) { p.Issuer = "corp" }, nil},
			"with a question": {func(p *openid.Provider) { p.Issuer += "?x=y" }, nil},
		} {
			p := b.Provider()
			c.change(p)
			_, err := p.Try(ctx(t))
			var unknown *authority.Unknown
			if err == nil || c.is != nil && !errors.Is(err, c.is) || (what == "nobody vouches") != errors.As(err, &unknown) {
				t.Errorf("%s: %v", what, err)
			}
		}
	})
}

func TestWhoeverIsSignedInIsRenewed(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		p := b.Provider()
		bob := comes(t, p, b.Somebody(t), openidtest.Bob)
		again := func(by string) *openid.Person {
			t.Helper()
			is, err := p.Renewed(ctx(t), bob.ID, by)
			if err != nil {
				t.Fatal(err)
			}
			return is
		}
		is := again(bob.Renews)
		if is.ID != bob.ID || is.Name != "bob" || !is.Holds("groups", openidtest.Operators) || is.Renews == "" {
			t.Fatalf("%+v, %v", is, is.Claims)
		}
		b.Put(t, openidtest.Bob, false, openidtest.Readers)
		if is = again(is.Renews); is.Holds("groups", openidtest.Operators) || !is.Holds("groups", openidtest.Readers) {
			t.Errorf("their groups are what they were: %v", is.Claims)
		}
		b.Rename(t, openidtest.Bob, "robert")
		if is = again(is.Renews); is.ID != bob.ID || is.Name != "robert" {
			t.Errorf("%+v", is)
		}
		// Somebody else's is not theirs.
		if _, err := p.Renewed(ctx(t), "another", is.Renews); !errors.Is(err, openid.ErrWrong) {
			t.Errorf("%v", err)
		}
	})
}

func TestWhoeverIsSwitchedOffIsNotRenewed(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		p := b.Provider()
		zoe := comes(t, p, b.Somebody(t), openidtest.Zoe)
		b.Put(t, openidtest.Zoe, true, openidtest.Readers)
		if _, err := p.Renewed(ctx(t), zoe.ID, zoe.Renews); !errors.Is(err, openid.ErrOver) {
			t.Errorf("%v", err)
		}
		wrong := b.Provider()
		wrong.Secret = "another"
		if _, err := wrong.Renewed(ctx(t), zoe.ID, zoe.Renews); !errors.Is(err, openid.ErrClient) || errors.Is(err, openid.ErrOver) {
			t.Errorf("a secret that is no more says that somebody left: %v", err)
		}
	})
}

func TestSomebodyIsAskedAgain(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		p, who := b.Provider(), b.Somebody(t)
		// By something else than this: a Keycloak keeps no browser signed in by what renews.
		other := b.Provider()
		other.Scopes = []string{"openid"}
		first := comes(t, other, who, openidtest.Jane)
		// Their browser is signed in: it is not asked again, unless it is to be.
		if at, err := who.Visits(browse(t, ask(t, p, openid.Simply)), "somebody else"); err != nil || at.Query().Get("code") == "" {
			t.Fatalf("%v, %v", at, err)
		}
		time.Sleep(1100 * time.Millisecond) // it counts in seconds
		q := ask(t, p, openid.Again)
		is, err := p.Answered(ctx(t), q, who.Answers(t, q.URL, openidtest.Jane))
		if err != nil || !is.Asked.After(first.Asked) {
			t.Errorf("%+v, %v; the first time %v", is, err, first.Asked)
		}
	})
}

func TestOneThatDoesNotAskAgain(t *testing.T) {
	b := openidtest.New(t)
	p, who := b.Provider(), b.Somebody(t)
	comes(t, p, who, openidtest.Jane)
	b.Server.Change(func(s *openidtest.Server) {
		s.Lazy = true
		s.Signs = func(c map[string]any) { c["auth_time"] = time.Now().Add(-time.Minute).Unix() }
	})
	q := ask(t, p, openid.Again)
	if _, err := p.Answered(ctx(t), q, who.Answers(t, q.URL, "")); !errors.Is(err, openid.ErrNotAgain) {
		t.Errorf("%v", err)
	}
	// It is only known by what it says of when: without it, whoever set it was told.
	b.Server.Change(func(s *openidtest.Server) { s.Signs, s.Silent = nil, true })
	q = ask(t, p, openid.Again)
	if is, err := p.Answered(ctx(t), q, who.Answers(t, q.URL, "")); err != nil || !is.Asked.IsZero() {
		t.Errorf("%+v, %v", is, err)
	}
}

func TestWhatDoesNotAnswerWhatWasAsked(t *testing.T) {
	openidtest.Each(t, func(t *testing.T, b *openidtest.Bench) {
		p := b.Provider()
		for what, change := range map[string]func(*openid.Back){
			"another state":    func(b *openid.Back) { b.State = "another" },
			"no state":         func(b *openid.Back) { b.State = "" },
			"another provider": func(b *openid.Back) { b.Issuer = "https://accounts.example.com" },
			"no provider":      func(b *openid.Back) { b.Issuer = "" },
			"no code":          func(b *openid.Back) { b.Code = "" },
			"another code":     func(b *openid.Back) { b.Code = "another" },
			"another place":    func(b *openid.Back) { b.At = "https://example.com" },
			"another port":     func(b *openid.Back) { b.At = "http://localhost:1" },
		} {
			q := ask(t, p, openid.Simply)
			back := b.Somebody(t).Answers(t, q.URL, openidtest.Jane)
			change(&back)
			if is, err := p.Answered(ctx(t), q, back); !errors.Is(err, openid.ErrWrong) && !errors.Is(err, openid.ErrOver) {
				t.Errorf("%s: %+v, %v", what, is, err)
			}
		}
		// Nor one that is somebody else's: what was drawn for them does not go with it.
		mine, theirs := ask(t, p, openid.Simply), ask(t, p, openid.Simply)
		back := b.Somebody(t).Answers(t, theirs.URL, openidtest.Jane)
		at, _ := url.Parse(mine.URL)
		back.State = at.Query().Get("state")
		if is, err := p.Answered(ctx(t), mine, back); !errors.Is(err, openid.ErrOver) {
			t.Errorf("another's code: %+v, %v", is, err)
		}
		// And each is good once.
		back = b.Somebody(t).Answers(t, mine.URL, openidtest.Jane)
		if _, err := p.Answered(ctx(t), mine, back); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Answered(ctx(t), mine, back); !errors.Is(err, openid.ErrOver) {
			t.Errorf("twice: %v", err)
		}
	})
}

func TestWhatIsNotSignedAsItShouldBe(t *testing.T) {
	b := openidtest.New(t)
	claim := func(name string, v any) func(*openidtest.Server) {
		return func(s *openidtest.Server) { s.Signs = func(c map[string]any) { c[name] = v } }
	}
	for what, change := range map[string]func(*openidtest.Server){
		"by the secret both have":   func(s *openidtest.Server) { s.With = openidtest.BySecret },
		"by nobody":                 func(s *openidtest.Server) { s.With = openidtest.ByNobody },
		"by another key":            func(s *openidtest.Server) { s.With = openidtest.ByAnother(t) },
		"by another provider":       claim("iss", "https://accounts.example.com"),
		"for another application":   claim("aud", "another"),
		"at another's asking":       claim("azp", "another"),
		"for another question":      claim("nonce", "another"),
		"for no question":           claim("nonce", nil),
		"of nobody":                 claim("sub", ""),
		"with another access token": claim("at_hash", "AAAAAAAAAAAAAAAAAAAAAA"),
		"long ago":                  claim("exp", time.Now().Add(-time.Minute).Unix()),
	} {
		b.Server.Change(func(s *openidtest.Server) { s.Signs, s.With = nil, nil; change(s) })
		p := b.Provider()
		q := ask(t, p, openid.Simply)
		if is, err := p.Answered(ctx(t), q, b.Somebody(t).Answers(t, q.URL, openidtest.Jane)); !errors.Is(err, openid.ErrWrong) {
			t.Errorf("%s: %+v, %v", what, is, err)
		}
	}
}

func TestAProviderThatIsNoneToBeAsked(t *testing.T) {
	b := openidtest.New(t)
	for what, change := range map[string]func(map[string]any){
		"signs in clear":      func(is map[string]any) { is["authorization_endpoint"] = "http://example.com/auth" },
		"exchanges in clear":  func(is map[string]any) { is["token_endpoint"] = "http://example.com/token" },
		"its keys are nought": func(is map[string]any) { delete(is, "jwks_uri") },
	} {
		b.Server.Change(func(s *openidtest.Server) { s.Says = change })
		if _, err := b.Provider().Ask(ctx(t), openid.Simply, ""); !errors.Is(err, openid.ErrNotOne) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// One like Google signs the groups of nobody, and says who somebody is to whoever asks.
func TestWhatIsNotSignedIsAskedFor(t *testing.T) {
	b := openidtest.New(t)
	b.Server.Change(func(s *openidtest.Server) { s.OnlyAsked, s.Unsigned = true, true })
	p := b.Provider()
	jane := comes(t, p, b.Somebody(t), openidtest.Jane)
	if !jane.Holds("groups", openidtest.Admins) {
		t.Fatalf("%v", jane.Claims)
	}
	is, err := p.Renewed(ctx(t), jane.ID, jane.Renews)
	if err != nil || !is.Holds("groups", openidtest.Admins) || is.Name != "jdoe" {
		t.Errorf("%+v, %v", is, err)
	}
}

func TestAProviderThatIsAway(t *testing.T) {
	b := openidtest.New(t)
	p := b.Provider()
	jane := comes(t, p, b.Somebody(t), openidtest.Jane)
	q := ask(t, p, openid.Simply)
	back := b.Somebody(t).Answers(t, q.URL, openidtest.Jane)
	b.Server.Change(func(s *openidtest.Server) { s.Away = true })
	if _, err := p.Answered(ctx(t), q, back); !errors.Is(err, openid.ErrAway) {
		t.Errorf("%v", err)
	}
	if _, err := p.Renewed(ctx(t), jane.ID, jane.Renews); !errors.Is(err, openid.ErrAway) {
		t.Errorf("%v", err)
	}
	if _, err := b.Provider().Ask(ctx(t), openid.Simply, ""); !errors.Is(err, openid.ErrAway) {
		t.Errorf("%v", err)
	}
}

func TestSomebodyWhoCancels(t *testing.T) {
	b := openidtest.New(t)
	p := b.Provider()
	q := ask(t, p, openid.Simply)
	_, err := p.Answered(ctx(t), q, b.Somebody(t).Answers(t, q.URL, ""))
	var no *openid.SaidNo
	if !errors.As(err, &no) || no.Code != "access_denied" || no.Text != "They pressed cancel." {
		t.Errorf("%v", err)
	}
}

func TestHowSomebodyIsAsked(t *testing.T) {
	b := openidtest.New(t)
	p := b.Provider()
	query := func(p *openid.Provider, how openid.How) url.Values {
		t.Helper()
		q, err := p.Ask(ctx(t), how, "jdoe")
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(q.URL)
		if err != nil {
			t.Fatal(err)
		}
		return u.Query()
	}
	if is := query(p, openid.Simply); is.Get("prompt") != "" || is.Get("max_age") != "" || is.Get("login_hint") != "jdoe" || is.Get("redirect_uri") != "" ||
		len(is.Get("state")) < 26 || len(is.Get("nonce")) < 26 || is.Get("state") == is.Get("nonce") || is.Get("scope") != "openid profile email offline_access" {
		t.Errorf("%v", is)
	}
	if is := query(p, openid.Again); is.Get("prompt") != "login" || is.Get("max_age") != "0" {
		t.Errorf("%v", is)
	}
	if is := query(p, openid.Another); is.Get("prompt") != "select_account" || is.Get("login_hint") != "" {
		t.Errorf("%v", is)
	}
	b.Server.Change(func(s *openidtest.Server) {
		s.Says = func(is map[string]any) { is["prompt_values_supported"] = []string{"none", "login"} }
	})
	p = b.Provider()
	if is := query(p, openid.Another); is.Get("prompt") != "login" {
		t.Errorf("%v", is)
	}
	p.Scopes = []string{"groups"}
	if is := query(p, openid.Simply); is.Get("scope") != "openid groups" {
		t.Errorf("%v", is)
	}
}

func TestTheBrowserIsHeardOnlyForWhatWasAsked(t *testing.T) {
	for _, no := range []string{"", "http://sso.example.com/auth?state=x", "file:///etc/passwd", "javascript:alert(1)", "https:///auth"} {
		if _, err := openid.Listen(no, openid.Words{}); err == nil {
			t.Errorf("%q would be opened", no)
		}
	}
	b, err := openid.Listen("https://sso.example.com/auth?state=mine&x=a+b", openid.Words{Language: "fr", Title: "<script>", Text: "Fini"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	u, _ := url.Parse(b.URL)
	at := u.Query().Get("redirect_uri")
	if u.Query().Get("x") != "a b" || !strings.HasPrefix(at, "http://localhost:") || strings.HasSuffix(at, "/") {
		t.Fatal(b.URL)
	}
	status := func(method, address, host string) int {
		t.Helper()
		r, _ := http.NewRequest(method, address, nil)
		if host != "" {
			r.Host = host
		}
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		if a.Header.Get("Cache-Control") != "no-store" || a.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%v", a.Header)
		}
		return a.StatusCode
	}
	for _, x := range [][3]string{{"GET", at + "/?state=another&code=x"}, {"GET", at + "/?code=x"}, {"GET", at + "/favicon.ico"}, {"POST", at + "/?state=mine&code=x"},
		{"GET", at + "/x?state=mine&code=x"}, {"GET", at + "/?state=mine&code=x", "evil.example"}} {
		if n := status(x[0], x[1], x[2]); n != 404 {
			t.Errorf("%v: %d", x, n)
		}
	}
	none, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if back, err := b.Wait(none); err == nil {
		t.Fatalf("%+v", back)
	}
	// Both addresses that the name may be, and the first answer is the one.
	for _, a := range []string{at, strings.Replace(at, "localhost", "127.0.0.1", 1)} {
		if n := status("GET", a+"/?state=mine&code="+a[7:9], strings.TrimPrefix(at, "http://")); n != 200 {
			t.Errorf("%s: %d", a, n)
		}
	}
	if back, err := b.Wait(ctx(t)); err != nil || back.Code != "lo" || back.At != at {
		t.Errorf("%+v, %v", back, err)
	}
}

func TestWhatAClaimHolds(t *testing.T) {
	p := &openid.Person{Claims: map[string]any{
		"roles": []any{"NOC.Read", "NOC.Admin"}, "realm_access": map[string]any{"roles": []any{"net"}}, "https://corp.example/dep.t": "IT", "a": map[string]any{"b.c": map[string]any{"d": true}},
		"hd": "Corp.example", "email": "me@corp.example", "name": "admin", "_claim_names": map[string]any{"groups": "src1"},
	}}
	for claim, value := range map[string]string{"roles": "NOC.Admin", "realm_access.roles": "net", "https://corp.example/dep.t": "IT", "a.b.c.d": "true", "hd": "corp.example"} {
		if !p.Holds(claim, value) || p.Holds(claim, value+"x") || p.Holds(claim, "") {
			t.Errorf("%s", claim)
		}
	}
	if p.Holds("email", "me@corp.example") || p.Holds("roles", "noc.admin") || p.Holds("realm_access", "net") {
		t.Error("something is held that is not")
	}
	if !p.Overflows("groups") || p.Overflows("roles") {
		t.Error("more groups than are written down")
	}
	for _, claim := range []string{"name", "preferred_username", "upn", "address.country", "_claim_names", "", "email_verified", "aud"} {
		if openid.Gives(claim) {
			t.Errorf("%q would say what somebody may do", claim)
		}
	}
	says := p.Says()
	if says[0].Claim != "a.b.c.d" || !says[0].Gives || says[len(says)-1].Gives || !slices.ContainsFunc(says, func(s openid.Said) bool { return s == openid.Said{Claim: "name", Value: "admin"} }) {
		t.Errorf("%+v", says)
	}
}

func TestANewWayAsksForTheSecretAgain(t *testing.T) {
	c := openid.Config{Issuer: "https://a.example", Client: "x"}
	way := c.Way()
	c.Scopes, c.Login = []string{"groups"}, "email"
	if c.Way() != way {
		t.Error("the secret goes nowhere else")
	}
	for _, change := range []func(*openid.Config){func(c *openid.Config) { c.Issuer = "https://b.example" }, func(c *openid.Config) { c.Client = "y" }, func(c *openid.Config) { c.Authorities = "z" }} {
		d := c
		if change(&d); d.Way() == way {
			t.Errorf("%+v", d)
		}
	}
}
