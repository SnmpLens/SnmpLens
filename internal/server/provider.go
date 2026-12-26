package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/authority"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/openid"
)

// signer is the OpenID Connect provider this server has people sign in at, when it has one
// (accounts.Book.Provider): their browser goes there from their computer and comes back to it,
// and their window gives this server what it came back with, which is worth nothing to anybody
// else.
type signer struct {
	// asks bounds how many wait for it at once.
	asks chan struct{}

	mu sync.Mutex
	at *openid.Provider
	is state
}

func newSigner() *signer { return &signer{asks: make(chan struct{}, 32)} }

// browsing is somebody at their browser.
type browsing struct {
	*openid.Question
	// way is the provider it was asked of, as it was set then.
	way string
}

// errNoProvider is one that could not be asked.
var errNoProvider = errors.New("the provider cannot be asked")

// provider is the one there is, to be asked: team.NoProvider when nobody signs in by one.
func (s *Server) provider() (accounts.Provider, *openid.Provider, error) {
	p, err := s.book.Provider()
	if err != nil {
		return p, nil, err
	}
	if !p.On {
		return p, nil, team.NoProvider
	}
	secret, err := s.book.SecretFor(p.Config, nil)
	if err != nil {
		return p, nil, s.signer.went(err)
	}
	c, wants := s.signer, p.Claims()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at == nil || c.at.Secret != secret || !reflect.DeepEqual(c.at.Config, p.Config) || !reflect.DeepEqual(c.at.Wants, wants) {
		c.at = &openid.Provider{Config: p.Config, Secret: secret, Wants: wants}
	}
	return p, c.at, nil
}

// went is how it went with it: what is wrong with somebody, and not with the provider, says
// that it answers.
func (c *signer) went(err error) error {
	var no *openid.SaidNo
	theirs := err == nil || errors.Is(err, openid.ErrOver) || errors.Is(err, openid.ErrWrong) || errors.Is(err, openid.ErrNotAgain) ||
		errors.As(err, &no) && !errors.Is(err, openid.ErrClient)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !theirs {
		if c.is.why == "" {
			logs.Warnf("server: the provider cannot be asked: %v", err)
		}
		c.is.failed, c.is.why = time.Now(), err.Error()
		return fmt.Errorf("%w: %w", errNoProvider, err)
	}
	if c.is.why != "" {
		logs.Infof("server: the provider answers again")
	}
	c.is = state{asked: time.Now()}
	return err
}

// signsIn is what whoever signs people in by their browser is called, "" for nobody.
func (s *Server) signsIn() string {
	p, err := s.book.Provider()
	if err != nil || !p.On {
		return ""
	}
	return calledOf(p)
}

func calledOf(p accounts.Provider) string {
	u, _ := url.Parse(p.Issuer)
	return cmp.Or(p.Label, u.Host)
}

// asked draws what a provider is asked of somebody.
func (s *Server) asked(how openid.How, who string) (*browsing, error) {
	p, at, err := s.provider()
	if err != nil {
		return nil, err
	}
	select {
	case s.signer.asks <- struct{}{}:
	default:
		return nil, accounts.ErrCrowded
	}
	defer func() { <-s.signer.asks }()
	ctx, cancel := context.WithTimeout(context.Background(), atTheDoor)
	defer cancel()
	q, err := at.Ask(ctx, how, who)
	if err != nil {
		return nil, s.signer.went(err)
	}
	return &browsing{q, p.Way()}, nil
}

// browses begins with somebody who comes in by their browser: nothing is known of them yet.
func (s *Server) browses(l team.Login, on accounts.Computer) (*entering, error) {
	if ok, _ := s.guard.allows(on.Place); !ok {
		return nil, team.TooMany
	}
	s.guard.looked(on.Place, "", false)
	how := openid.Simply
	if l.Another {
		how = openid.Another
	}
	asked, err := s.asked(how, "")
	if err != nil {
		return nil, err
	}
	e := s.steps.begin(&entering{browser: asked, asked: team.AsksBrowser, computer: on, keep: l.Keep, invite: l.Invite})
	return e, &team.Held{Refusal: team.OneMore, More: team.More{Ask: &team.Ask{For: team.AsksBrowser, Browser: e.browser.URL, Ticket: s.steps.wait(e)}}}
}

// sends has whoever is at a window that is locked say who they are again, by their browser.
// One whose provider cannot be asked now stays who they are, and tries again.
func (s *Server) sends(e *entering) *team.Ask {
	var err error
	if e.browser, err = s.asked(openid.Again, e.account.Name); err != nil {
		return &team.Ask{For: team.AsksBrowser}
	}
	return &team.Ask{For: team.AsksBrowser, Browser: e.browser.URL}
}

// comesBack takes what the browser of somebody who enters came back with.
func (s *Server) comesBack(e *entering, back *openid.Back) (err error) {
	asked, from := e.browser, e.computer.Place
	e.browser = nil // it is good once
	if e.account.Name != "" && (asked == nil || back == nil) {
		return nil // which has it be asked again
	}
	if e.account.Name == "" {
		if ok, _ := s.guard.allows(from); !ok {
			return team.TooMany
		}
		defer func() { s.guard.looked(from, e.called, misled(err)) }()
	}
	a, called, err := s.answersFor(asked, back, e.account, from)
	if e.called = called; err != nil {
		return err
	}
	if e.account.Name == "" {
		if _, err := s.letsIn(a.Name, e.invite, from, e.computer.Key); err != nil {
			return err
		}
		e.code = len(a.Factors) > 0
	}
	e.account, e.again = a, false
	return nil
}

// misled says that an answer is one that somebody made up, or that the provider said no to.
func misled(err error) bool {
	var no *openid.SaidNo
	return errors.Is(err, openid.ErrWrong) || errors.As(err, &no) || errors.Is(err, team.SomebodyElse) || errors.Is(err, openid.ErrNotAgain)
}

// answersFor is the account of whoever a browser came back for, as the provider says that they
// are now, and what it calls them. is is whose window it is, nobody's for one that comes in.
func (s *Server) answersFor(asked *browsing, back *openid.Back, is accounts.Account, from string) (a accounts.Account, called string, err error) {
	p, at, err := s.provider()
	if err != nil {
		return a, "", err
	}
	if asked == nil || back == nil || asked.way != p.Way() {
		return a, "", team.TooLate
	}
	select {
	case s.signer.asks <- struct{}{}:
	default:
		return a, "", accounts.ErrCrowded
	}
	defer func() { <-s.signer.asks }()
	ctx, cancel := context.WithTimeout(context.Background(), atTheDoor)
	defer cancel()
	who, err := at.Answered(ctx, asked.Question, *back)
	if err = s.signer.went(err); err != nil {
		return a, "", err
	}
	if is.Name != "" && !p.IsOf(is, who) {
		return a, who.Name, team.SomebodyElse
	}
	a, err = s.comesBy(p, who, from)
	return a, who.Name, err
}

// comesBy gives somebody the provider answered for what its claims give them now, and writes
// down what changed.
func (s *Server) comesBy(p accounts.Provider, who *openid.Person, from string) (accounts.Account, error) {
	r, _, err := p.RightsOf(who)
	if err != nil {
		return accounts.Account{}, err
	}
	a, is, err := s.book.ArrivesBy(p, who, r)
	if err != nil {
		return a, err
	}
	s.arrived(a, is, who.Called, from)
	if who.Renews != "" {
		if err := s.book.KeepRenewal(a, who.Renews); err != nil {
			logs.Warnf("server: %s will be asked to sign in again in a day: %v", a.Name, err)
		}
	}
	return a, nil
}

// thereSays is what is said to somebody whom a provider answered for, or did not, nil for an
// error that is none of its.
func thereSays(err error) error {
	var no *openid.SaidNo
	for _, x := range []struct {
		is error
		no *team.Refusal
	}{{errNoProvider, team.ProviderAway}, {team.NoProvider, team.NoProvider}, {openid.ErrNotAgain, team.NotAsked}, {openid.ErrWrong, team.NoAnswerOfIt}, {openid.ErrOver, team.NoAnswerOfIt},
		{team.SomebodyElse, team.SomebodyElse}, {accounts.ErrNoClaim, team.NoClaim}, {accounts.ErrOverflow, team.TooManyClaims}, {accounts.ErrNameless, team.Nameless},
		{accounts.ErrNameTaken, team.NameTaken}} {
		if errors.Is(err, x.is) {
			return x.no
		}
	}
	if errors.As(err, &no) {
		return &team.Held{Refusal: team.ProviderSaidNo, More: team.More{Said: cmp.Or(no.Text, no.Code)}}
	}
	return nil
}

// plainly is a refusal without what else it says, and what a provider said with it.
func plainly(err error) (*team.Refusal, string) {
	if held := (*team.Held)(nil); errors.As(err, &held) {
		return held.Refusal, held.More.Said
	}
	no, _ := err.(*team.Refusal)
	return no, ""
}

// --- Whoever is at a window, asked again ---

// asksThere has whoever is here say again who they are, by their browser.
func (v *visit) asksThere(a accounts.Account) *team.Ask {
	asked, err := v.s.asked(openid.Again, a.Name)
	v.presence().goes(asked)
	if err != nil {
		return &team.Ask{For: team.AsksBrowser}
	}
	return &team.Ask{For: team.AsksBrowser, Browser: asked.URL}
}

// provesThere is Prove of somebody a provider answers for: it does first, then their second
// factor of here is asked for, when they have one.
func (v *visit) provesThere(is accounts.Account, a team.Answer) error {
	s, at := v.s, v.presence()
	held := func(no *team.Refusal, said string, ask *team.Ask) error {
		return &team.Held{Refusal: no, More: team.More{Ask: ask, Said: said}}
	}
	code := func() *team.Ask {
		return s.asksKey(&team.Ask{For: team.AsksCode, With: kindsOf(is)}, is, at.asks())
	}
	if a.Back != nil {
		now, _, err := s.answersFor(at.went(), a.Back, is, v.from)
		if err != nil {
			s.wrong(is.Name, v.from, err)
			no, said := plainly(refusalOf(err))
			return held(no, said, v.asksThere(is))
		}
		if len(now.Factors) > 0 {
			at.came(time.Now())
			is = now
			return held(team.OneMore, "", code())
		}
		at.open(time.Now(), true)
		return nil
	}
	if a.Code == "" && a.Key == nil || !at.isBack(time.Now()) {
		ask, no := v.asksThere(is), team.SayAgain
		if ask.Browser == "" {
			no = team.ProviderAway
		}
		return held(no, "", ask)
	}
	if err := s.looksAtFactor(is.Name, a, signedBy(at.asked(), v.shown), v.from, v.key); err != nil {
		s.wrong(is.Name, v.from, err)
		no, _ := plainly(refusalOf(err))
		return held(no, "", code())
	}
	if err := s.book.Proved(is, v.key); err != nil {
		return refusalOf(err)
	}
	at.open(time.Now(), true)
	return nil
}

// --- Those who are signed in ---

// renewEach is how often a sign-in is renewed: what a provider that was not asked for long
// ones gives is good for half an hour in some of them.
var renewEach = 15 * time.Minute

// followsThere is follows, of those a provider answers for.
func (s *Server) followsThere() {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		if err := s.followThere(); err != nil {
			logs.Warnf("server: those who signed in by the provider cannot be looked up: %v", err)
		}
		t.Reset(renewEach)
	}
}

// followThere does it once.
func (s *Server) followThere() error {
	p, at, err := s.provider()
	if errors.Is(err, team.NoProvider) {
		return nil
	}
	list, wrong := s.book.List()
	if wrong != nil {
		return wrong
	}
	ctx, cancel := context.WithTimeout(context.Background(), aRound)
	defer cancel()
	s.working.Go(func() {
		select {
		case <-s.stop:
			cancel()
		case <-ctx.Done():
		}
	})
	now, away := time.Now(), err
	for _, a := range list {
		if a.Source != accounts.FromProvider || !a.SignedIn(now) {
			continue
		}
		err := away
		if err == nil {
			err = s.renews(ctx, p, at, a)
		}
		if errors.Is(err, openid.ErrAway) {
			away = err // the others would wait as long
		}
		var out *team.Refusal
		switch {
		case errors.As(err, &out):
		case err != nil && now.Sub(a.Confirmed) >= withoutIt:
			out = &team.Refusal{Code: team.LongAgo.Code, Text: err.Error()}
		case err != nil:
			if away == nil {
				logs.Warnf("server: the sign-in of %s cannot be renewed: %v", a.Name, err)
			}
			continue
		default:
			continue
		}
		if err := s.leaves(a, out); err != nil {
			return err
		}
	}
	return nil
}

// errNothingRenews is a sign-in that the provider gave nothing to renew by.
var errNothingRenews = errors.New("the provider gave nothing to renew their sign-in by")

// renews has a provider answer for somebody again: a team.Refusal says that they are to sign
// in again.
func (s *Server) renews(ctx context.Context, p accounts.Provider, at *openid.Provider, a accounts.Account) error {
	by, err := s.book.Renews(a)
	if err != nil {
		return err
	}
	if by == "" {
		return errNothingRenews
	}
	who, err := at.Renewed(ctx, p.Known(a), by)
	if who != nil && who.Renews != "" && who.Renews != by {
		// First of all: the one there was may be worth nothing any more.
		if err := s.book.KeepRenewal(a, who.Renews); err != nil {
			logs.Warnf("server: what the sign-in of %s is renewed by cannot be kept: %v", a.Name, err)
		}
	}
	if err = s.signer.went(err); errors.Is(err, openid.ErrOver) {
		return &team.Refusal{Code: team.NotRenewed.Code, Text: err.Error()}
	} else if err != nil {
		return err
	}
	who.Renews = "" // which is kept
	_, err = s.comesBy(p, who, "")
	switch {
	case errors.Is(err, accounts.ErrDisabled):
		return nil // here, which signs out by itself
	case errors.Is(err, accounts.ErrNoClaim), errors.Is(err, accounts.ErrOverflow), errors.Is(err, accounts.ErrNameless):
		return thereSays(err)
	}
	return err
}

// --- What an administrator does with it ---

// adminSaysThere is an error of the provider as an administrator is told it, with what is
// behind it.
func adminSaysThere(err error) error {
	if err == nil {
		return nil
	}
	var unknown *authority.Unknown
	if errors.As(err, &unknown) {
		return &team.Refusal{Code: team.NotTrusted.Code, Text: err.Error()}
	}
	for _, x := range []struct {
		is error
		no *team.Refusal
	}{{openid.ErrClient, team.NotItsClient}, {openid.ErrIssuer, team.OtherIssuer}, {openid.ErrNotOne, team.NoneThere}, {openid.ErrAway, team.ProviderSilent},
		{accounts.ErrNoClaims, team.NoClaims}, {accounts.ErrAnybody, team.Anybody}, {accounts.ErrSecretAgain, team.SecretAgain}, {accounts.ErrMeanwhile, team.Meanwhile}} {
		if errors.Is(err, x.is) {
			return &team.Refusal{Code: x.no.Code, Text: err.Error()}
		}
	}
	if there := thereSays(err); there != nil {
		return there
	}
	return problemOf(err)
}

// Provider is what is kept of it.
func (g *guest) Provider() (team.ProviderNow, error) {
	s := g.v.s
	p, err := s.book.Provider()
	if err != nil {
		return team.ProviderNow{}, err
	}
	secret, _ := s.book.SecretFor(p.Config, nil)
	s.signer.mu.Lock()
	defer s.signer.mu.Unlock()
	is := s.signer.is
	return team.ProviderNow{Provider: p, Secret: secret != "", Asked: is.asked, Failed: is.failed, Why: is.why}, nil
}

// asSet is the provider as these changes would make it.
func (g *guest) asSet(changes []team.Edit, secret *string) (p accounts.Provider, at *openid.Provider, err error) {
	if p, err = g.v.s.book.Provider(); err != nil {
		return p, nil, err
	}
	if p, err = team.With(p, changes); err != nil {
		return p, nil, err
	}
	word, err := g.v.s.book.SecretFor(p.Config, secret)
	return p, &openid.Provider{Config: p.Config, Secret: word, Wants: p.Claims()}, err
}

// SetProvider changes it, once it has said that it knows this server as it would be: secret is
// what it does by, "" for nothing, and nil for the one that is kept.
func (g *guest) SetProvider(changes []team.Edit, secret *string) error {
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	s := g.v.s
	err := s.book.SetProvider(func(p accounts.Provider) (accounts.Provider, error) {
		is, err := team.With(p, changes)
		if err != nil || !is.On {
			return is, err
		}
		word, err := s.book.SecretFor(is.Config, secret)
		if err != nil {
			return is, err
		}
		_, err = (&openid.Provider{Config: is.Config, Secret: word}).Try(ctx)
		return is, err
	}, secret)
	if err == nil {
		s.signer.mu.Lock()
		s.signer.at, s.signer.is = nil, state{}
		s.signer.mu.Unlock()
	}
	return adminSaysThere(err)
}

// TryProvider asks it what it is, as these changes would make it, and whether it knows this
// server.
func (g *guest) TryProvider(changes []team.Edit, secret *string) (t team.ProviderTrial, err error) {
	_, at, err := g.asSet(changes, secret)
	if err != nil {
		return t, adminSaysThere(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	t, err = TryProvider(ctx, at)
	return t, adminSaysThere(err)
}

// TryProvider asks a provider what it is.
func TryProvider(ctx context.Context, at *openid.Provider) (t team.ProviderTrial, err error) {
	t.About, err = at.Try(ctx)
	var unknown *authority.Unknown
	if errors.As(err, &unknown) {
		t.Certificate = shownOf(unknown)
		return t, nil
	}
	return t, err
}

// trying is an administrator who signs in at a provider to see what it says of them.
type trying struct {
	of accounts.Provider
	at *openid.Provider
	q  *openid.Question
}

// SignInAtProvider has whoever is here sign in at it, as these changes would make it, which
// changes nothing: where their browser goes. ProviderSaysOf is what comes of it.
func (g *guest) SignInAtProvider(changes []team.Edit, secret *string) (team.Ask, error) {
	p, at, err := g.asSet(changes, secret)
	if err != nil {
		return team.Ask{}, adminSaysThere(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	// Again, since that is what a provider may not do.
	q, err := at.Ask(ctx, openid.Again, "")
	if err != nil {
		return team.Ask{}, adminSaysThere(err)
	}
	g.v.mu.Lock()
	defer g.v.mu.Unlock()
	g.v.trying = &trying{p, at, q}
	return team.Ask{For: team.AsksBrowser, Browser: q.URL}, nil
}

// ProviderSaysOf is what the provider says of whoever signed in at it.
func (g *guest) ProviderSaysOf(back openid.Back) (t team.ProviderSays, err error) {
	g.v.mu.Lock()
	x := g.v.trying
	g.v.trying = nil
	g.v.mu.Unlock()
	if x == nil {
		return t, team.TooLate
	}
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	who, err := x.at.Answered(ctx, x.q, back)
	if err != nil {
		return t, adminSaysThere(err)
	}
	t = team.ProviderSays{Person: *who, Says: who.Says(), Renewed: who.Renews != "", When: !who.Asked.IsZero()}
	if t.Rights, t.By, err = x.of.RightsOf(who); err == nil && who.Name == "" {
		err = accounts.ErrNameless
	}
	if is, wrong := g.v.s.book.Get(who.Name); err == nil && wrong == nil && is.Source != accounts.FromProvider {
		err = accounts.ErrNameTaken
	}
	if no, _ := plainly(thereSays(err)); no != nil {
		t.No = no.Code
	}
	return t, nil
}

// aboutProvider is what was changed of it, by name alone.
func aboutProvider(_ *Server, p []json.RawMessage) string {
	what := changedOf(param[[]team.Edit](p, 0))
	if param[*string](p, 1) != nil {
		what = append(what, "secret")
	}
	return some(what)
}
