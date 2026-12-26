package native

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/openid"
)

// theirBrowser is the browser of whoever is at a window: where it was sent, and what it comes
// back with.
type theirBrowser struct {
	t    *testing.T
	went []string
}

func (s *shell) hasBrowser() *theirBrowser {
	b := &theirBrowser{t: s.t}
	s.u.browse = func(url string) { b.went = append(b.went, url) }
	return b
}

// back is the provider sending it back, from where it went last.
func (b *theirBrowser) back(said url.Values) string {
	b.t.Helper()
	at, err := url.Parse(b.went[len(b.went)-1])
	if err != nil {
		b.t.Fatal(err)
	}
	said.Set("state", at.Query().Get("state"))
	r, err := http.Get(at.Query().Get("redirect_uri") + "/?" + said.Encode())
	if err != nil {
		b.t.Fatal(err)
	}
	defer r.Body.Close()
	text, _ := io.ReadAll(r.Body)
	if r.StatusCode != http.StatusOK {
		b.t.Fatalf("%s %s", r.Status, text)
	}
	return string(text)
}

func browserAsk(ticket string) team.Ask {
	return team.Ask{Ticket: ticket, For: team.AsksBrowser, Browser: "https://sso.corp.example/auth?client_id=snmplens&state=of-" + ticket}
}

// Whoever has their account at their company's provider comes in by their browser: it opens by
// itself once they pressed the button, and what it comes back with is given to the server.
func TestComingInByTheBrowserAtTheDoor(t *testing.T) {
	s := newShell(t, 1200)
	s.size.Y = 1100
	b := s.hasBrowser()
	raised := 0
	s.u.raise = func() { raised++ }
	s.app.last = app.ServerLogin{Address: "nms.example", Keep: true, Browser: true, Provider: "Corp account"}
	d := &s.u.team.door
	s.app.isAt(atServer(accounts.Reader, lostWith(team.SignedOut)))
	s.frame()
	s.wants("Sign in with Corp account", "Or with an account of this server:")
	s.push(&d.byBrowser)
	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(browserAsk("1"), team.OneMore))))
	s.frame()
	s.frame()
	if len(b.went) != 1 || !strings.HasPrefix(b.went[0], "https://sso.corp.example/auth?") {
		t.Fatalf("went to %q", b.went)
	}
	s.wants("Say who you are in your browser", "Waiting for your browser, at sso.corp.example", "http://localhost", "Use another account")
	s.push(&d.asked.send)
	if len(b.went) != 2 || b.went[1] != b.went[0] {
		t.Errorf("opened again at %q", b.went)
	}
	if page := b.back(url.Values{"code": {"the-code"}}); !strings.Contains(page, "You can go back to SnmpLens") {
		t.Errorf("the browser shows %s", page)
	}
	s.settle("the answer", func() bool { return len(s.app.teamAsked()) == 2 })
	if raised != 1 {
		t.Errorf("raised %d times", raised)
	}

	// The provider lets them through as somebody who may not come in, and they choose another.
	s.app.isAt(atServer(accounts.Reader, lostWith(team.NoClaim)))
	s.frame()
	s.frame()
	s.wants("nothing it says of you may come in here", "Sign in with Corp account")
	s.push(&d.byBrowser)
	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(browserAsk("2"), team.OneMore))))
	s.frame()
	s.frame()
	s.push(&d.asked.browser.another)
	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(browserAsk("3"), team.OneMore))))
	s.frame()
	s.frame()
	if len(b.went) != 4 || !strings.Contains(b.went[3], "state=of-3") {
		t.Fatalf("went to %q", b.went)
	}
	b.back(url.Values{"error": {"access_denied"}})
	s.settle("the other answer", func() bool { return len(s.app.teamAsked()) == 5 })
	said := &team.Held{Refusal: team.ProviderSaidNo, More: team.More{Said: "not of this tenant"}}
	s.app.isAt(atServer(accounts.Reader, lostWith(said)))
	s.frame()
	s.frame()
	s.wants("The provider did not let you in: not of this tenant")
	s.u.anon.on = true
	s.frame()
	if drawn := s.drawn(); strings.Contains(drawn, "tenant") || strings.Contains(drawn, "Corp account") {
		t.Error("shown in Anonymous Mode")
	}
	s.u.anon.on = false

	s.app.isAt(atServer(accounts.Reader, nil))
	s.frame()
	if d.asked.browser.run != nil {
		t.Error("a browser is still waited for")
	}
	want := []string{`by browser false "" true`, "answer ticket=1 back=the-code", `by browser false "" true`, `by browser true "" true`, "answer ticket=3 back=access_denied"}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A window that locked by itself opens no browser: whoever comes back to it does, and on a
// question that was just made.
func TestALockedWindowWaitsForSomebodyToOpenTheirBrowser(t *testing.T) {
	s := newMember(t, 1200, accounts.Operator)
	b := s.hasBrowser()
	d := &s.u.team.door
	s.app.isAt(atServer(accounts.Operator, lockedAt(browserAsk("1"), team.OneMore)))
	s.frame()
	s.frame()
	s.wants("This window is locked", "This is ana’s window.", "Your browser goes to sso.corp.example.", "Open the browser")
	if len(b.went) != 0 {
		t.Fatalf("went to %q by itself", b.went)
	}
	d.asked.browser.since = time.Now().Add(-time.Hour) // the night
	s.push(&d.asked.send)
	if len(b.went) != 0 {
		t.Fatal("went with the question of last night")
	}
	s.app.isAt(atServer(accounts.Operator, lockedAt(browserAsk("2"), team.OneMore)))
	s.frame()
	s.frame()
	if len(b.went) != 1 || !strings.Contains(b.went[0], "state=of-2") {
		t.Fatalf("went to %q", b.went)
	}
	s.push(&d.asked.browser.giveUp)
	s.frame()
	s.wants("Open the browser")

	// The provider could not be asked: nothing opens, and it is said.
	away := browserAsk("3")
	away.Browser = ""
	s.app.isAt(atServer(accounts.Operator, lockedAt(away, team.ProviderAway)))
	s.frame()
	s.frame()
	s.wants("The provider that says who people are does not answer the server")
	s.push(&d.asked.send)
	want := []string{"answer ticket=1", "answer ticket=3"}
	if got := s.app.teamAsked(); !slices.Equal(got, want) || len(b.went) != 1 {
		t.Errorf("asked %q, went to %q", got, b.went)
	}
}

// What matters is asked for first of somebody of a provider too, in their browser, which the
// person opens: another account there is not them, and giving up leaves it undone.
func TestSomebodyOfAProviderSaysWhoTheyAreBeforeWhatMatters(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	b := s.hasBrowser()
	s.app.people = []accounts.Account{{Name: "ana", Role: accounts.Admin, Source: accounts.FromProvider}, {Name: "eve", Role: accounts.Reader}}
	s.app.unsure, s.app.inBrowser = true, true
	f := s.openServer()
	p := &f.people
	f.view.Selected = serverPeople
	s.settle("the accounts", func() bool { return p.read })
	s.push(&p.rows["eve"].remove)
	s.frame()
	ask := &s.u.sure
	s.push(&p.removeYes)
	s.settle("the question", func() bool { return ask.open })
	s.frame()
	s.frame()
	s.wants("has your company ask you again who you are", "Your browser goes to sso.corp.example.")
	if strings.Contains(s.drawn(), "Use another account") || len(b.went) != 0 {
		t.Errorf("went to %q", b.went)
	}
	s.push(&ask.asked.send)
	b.back(url.Values{"code": {"somebody-else"}})
	s.settle("the refusal", func() bool { return ask.refused != nil && team.SomebodyElse.Is(ask.refused) })
	s.frame()
	s.wants("Your browser is signed in as somebody else")

	ask.asked.browser.since = time.Now().Add(-time.Hour)
	s.push(&ask.asked.send)
	s.settle("a question of now", func() bool { return len(b.went) == 2 })
	if !strings.Contains(b.went[1], "state=of-3") {
		t.Errorf("went to %q", b.went)
	}
	b.back(url.Values{"code": {"it-is-me"}})
	s.settle("that it is done", func() bool { return !ask.open && len(s.app.teamAsked()) == 3 })
	if got := s.app.teamAsked(); !slices.Equal(got, []string{"ask again", "prove by it-is-me", "remove eve"}) {
		t.Errorf("asked %q", got)
	}
}

// Coming to a server for the first time by the browser takes its address and nothing else, a
// certificate to compare included.
func TestComingToAServerByTheBrowser(t *testing.T) {
	s := newShell(t, 1400)
	b := s.hasBrowser()
	f := &s.openServer().join
	if s.shows(&f.byBrowser) {
		t.Error("the browser would be sent by no server")
	}
	f.address.SetText("nms.example")
	asks := browserAsk("1")
	s.app.joinErr = func(l app.ServerLogin) error {
		switch {
		case l.Answer.Back != nil:
			return nil
		case !l.Trusted:
			return &team.Untrusted{Shown: []byte("the first")}
		}
		return oneMore(asks, team.OneMore)
	}
	s.frame()
	s.push(&f.byBrowser)
	s.settle("the certificate", func() bool { return f.untrusted != nil })
	s.frame()
	s.push(&f.trust)
	s.settle("the browser", func() bool { return len(b.went) == 1 })
	b.back(url.Values{"code": {"the-code"}})
	s.settle("they are in", func() bool { got := s.app.teamAsked(); return strings.Contains(got[len(got)-1], "back=the-code") })
	for _, did := range s.app.teamAsked() {
		if strings.HasPrefix(did, "join") && !strings.Contains(did, "by browser false") {
			t.Errorf("%q", did)
		}
	}
}

func openProvider(t *testing.T, is team.ProviderNow) (*shell, *providerForm) {
	t.Helper()
	s := newMember(t, 1400, accounts.Admin)
	s.app.fakeTeam.provider = is
	f := s.openServer()
	s.size.Y = 2600
	f.view.Selected = serverProvider
	s.settle("the provider", func() bool { return f.provider.read })
	s.frame()
	return s, &f.provider
}

// A provider is told of, tried, signed in at to see what it says, given claims and saved.
func TestAProviderIsToldOf(t *testing.T) {
	s, d := openProvider(t, team.ProviderNow{})
	b := s.hasBrowser()
	s.wants("Nobody signs in by the browser", "http://localhost", "nobody would come in by the browser")
	s.push(&d.shapes[2])
	if got := d.issuer.Text(); got != "https://HOST/realms/REALM" {
		t.Errorf("the shape is %q", got)
	}
	d.issuer.SetText("http://sso.corp.example")
	s.frame()
	s.wants("The address begins with https://")
	s.push(&d.try)
	if got := s.app.teamAsked(); len(got) != 0 {
		t.Fatalf("asked %q", got)
	}
	d.issuer.SetText("https://sso.corp.example/realms/corp/.well-known/openid-configuration")
	d.client.SetText("snmplens")
	d.secret.SetText("The-secret-7")
	s.app.fakeTeam.tries = func(is accounts.Provider, secret string) (team.ProviderTrial, error) {
		if is.Authorities == "" {
			return team.ProviderTrial{Certificate: &team.ShownCertificate{At: "sso.corp.example:443", Subject: "CN=sso", Issuer: "CN=corp CA", Fingerprint: "AB:CD", PEM: "the certificate"}}, nil
		}
		return team.ProviderTrial{About: openid.About{Host: "sso.corp.example"}}, nil
	}
	s.frame()
	s.push(&d.try)
	s.settle("the certificate", func() bool { return d.trial != nil })
	s.frame()
	s.wants("CN=corp CA", foldedFingerprint("AB:CD"))
	s.push(&d.trust)
	s.settle("the answer", func() bool { return d.trial != nil && d.trial.Certificate == nil })
	s.frame()
	s.wants("People sign in at sso.corp.example", "It gives nothing to look a sign-in up again by")

	s.app.fakeTeam.asks = browserAsk("")
	s.app.fakeTeam.says = func(openid.Back) (team.ProviderSays, error) {
		return team.ProviderSays{Person: openid.Person{ID: "7", Name: "jdoe", Called: "Jane Doe"}, No: team.NoClaim.Code, Renewed: true,
			Says: []openid.Said{{Claim: "groups", Value: "net-admins", Gives: true}, {Claim: "name", Value: "Jane Doe"}}}, nil
	}
	s.push(&d.signIn)
	s.settle("the browser", func() bool { return len(b.went) == 1 })
	b.back(url.Values{"code": {"to-see"}})
	s.settle("what it says", func() bool { return d.says != nil })
	s.frame()
	s.wants("jdoe · Jane Doe", "nothing it says of you may come in here", "net-admins", "It does not say when it asked you")

	s.push(d.adds[saidKey(d.says.Says[0])])
	s.frame()
	if d.edit == nil {
		t.Fatal("nothing to say what it gives")
	}
	d.edit.name.SetText("Network team")
	s.frame()
	s.push(&d.edit.ok)
	s.frame()
	if len(d.gives) != 1 || d.gives[0].Name != "Network team" || d.gives[0].Claim != "groups" || d.gives[0].Value != "net-admins" {
		t.Fatalf("%+v", d.gives)
	}
	s.wants("Network team", "groups = net-admins")
	if strings.Contains(s.drawn(), "nothing it says of you may come in here") {
		t.Error("what was just given is not counted")
	}
	d.claim.SetText("preferred_username")
	d.value.SetText("jdoe")
	s.frame()
	s.push(&d.add)
	s.frame()
	s.wants("preferred_username does not say what somebody may do")
	s.tick(&d.on)
	s.push(&d.save)
	s.settle("it is saved", func() bool { return !d.saving && d.of.On })
	s.frame()
	if d.secret.Len() != 0 || !d.now.Secret || !d.same() {
		t.Errorf("after it was saved: %d %v %v", d.secret.Len(), d.now.Secret, d.same())
	}
	const at = "https://sso.corp.example/realms/corp"
	want := []string{"try provider " + at + " The-secret-7", "try provider " + at + " The-secret-7", "sign in at " + at + " The-secret-7", "says of to-see", "provider true " + at + " snmplens The-secret-7"}
	if got := s.app.teamAsked(); !slices.Equal(got, want) {
		t.Errorf("asked\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The secret that is kept goes where it was given for: said to be none, or typed again for
// anywhere else.
func TestTheSecretOfAProviderGoesNowhereElse(t *testing.T) {
	is := accounts.Provider{On: true, Config: openid.Config{Issuer: "https://sso.corp.example", Client: "snmplens"},
		Gives: []accounts.Claimed{{Claim: "groups", Value: "net-ops", Rights: accounts.Rights{Role: accounts.Reader}}}}
	s, d := openProvider(t, team.ProviderNow{Provider: is, Secret: true, Failed: time.Now(), Why: "no route to host"})
	s.wants("The provider could not be asked on", "no route to host", "Kept by the server", "groups = net-ops")
	if d.given() != nil || !d.same() {
		t.Error("the secret that is kept is given again")
	}
	d.issuer.SetText("https://evil.example")
	s.frame()
	s.wants("To be typed again if there is one", "everybody who came in by it is signed out")
	if got := ofSecret(d.given()); got != "none" {
		t.Errorf("the secret would go somewhere else: %s", got)
	}
	s.push(&d.back)
	s.frame()
	if !d.same() {
		t.Error("not as it was")
	}
	s.push(&d.forgets)
	s.frame()
	s.wants("Forgotten once this is saved")
	s.app.changes(func(f *fakeTeam) { f.teamFail = errors.New("no") })
	s.push(&d.save)
	s.settle("it is refused", func() bool { return !d.saving && d.saveFailed != "" })
	s.app.changes(func(f *fakeTeam) { f.teamFail = nil })
	s.push(&d.save)
	s.settle("it is saved", func() bool { return !d.saving && d.same() })
	if d.now.Secret {
		t.Error("the secret is still there")
	}
	if got := s.app.teamAsked(); got[len(got)-1] != "provider true https://sso.corp.example snmplens none" {
		t.Errorf("asked %q", got)
	}
}

// Somebody of a provider in the list of the accounts, and what the rules ask of them.
func TestAnAccountOfAProvider(t *testing.T) {
	s := newMember(t, 1400, accounts.Admin)
	s.app.people = []accounts.Account{{Name: "ana", Role: accounts.Admin, Source: accounts.FromProvider}, {Name: "jdoe", Role: accounts.Operator, Source: accounts.FromProvider}}
	f := s.openServer()
	s.settle("their own", func() bool { return f.mine.read })
	s.frame()
	s.wants("You sign in by the browser, with the account of your company")
	p := &f.people
	f.view.Selected = serverPeople
	s.settle("the accounts", func() bool { return p.read })
	s.frame()
	s.wants("jdoe", "browser")
	s.push(&p.rows["jdoe"].remove)
	s.frame()
	s.wants("while the provider lets them in")
	s.push(&p.removeNo)
	s.push(&p.rows["jdoe"].edit)
	s.frame()
	s.wants("This account signs in by the browser", "what the provider asks for lets them in")
}
