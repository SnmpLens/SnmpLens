package server

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/authority"
	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/logs"
)

// company is the directory this server asks who people are, when it has one
// (accounts.Book.Directory): at the door, and now and again of those who are signed in.
type company struct {
	// known and strangers bound how many ask at once, apart as passwords are (accounts.Book):
	// whoever guesses does not have the others wait.
	known, strangers chan struct{}
	// look has those who are signed in be looked up now.
	look chan struct{}

	mu sync.Mutex
	at *directory.Directory
	is state
}

// state is how it goes with it.
type state struct {
	asked, failed time.Time
	by, why       string
}

func newCompany() *company {
	return &company{known: make(chan struct{}, 16), strangers: make(chan struct{}, 8), look: make(chan struct{}, 1)}
}

const (
	// atTheDoor is how long the directory has for somebody who comes in: their window waits for
	// no longer than twice that.
	atTheDoor = 8 * time.Second
	// asAdmin is the same of an administrator who tries it.
	asAdmin = 10 * time.Second
	// aRound is how long it has for all of those who are signed in.
	aRound = 4 * time.Minute
	// withoutIt is how long they stay so while it does not answer.
	withoutIt = 24 * time.Hour
)

// followEvery is how often they are looked up.
var followEvery = 5 * time.Minute

// errNoDirectory is one that could not be asked.
var errNoDirectory = errors.New("the directory cannot be asked")

// open begins to ask it.
func (s *Server) openDirectory(ctx context.Context, d accounts.Directory) (*directory.Session, error) {
	c := s.company
	password, err := s.book.PasswordFor(d.Config, "")
	var at *directory.Session
	if err == nil {
		c.mu.Lock()
		if c.at == nil || c.at.Password != password || !reflect.DeepEqual(c.at.Config, d.Config) {
			c.at = &directory.Directory{Config: d.Config, Password: password}
		}
		is := c.at
		c.mu.Unlock()
		at, err = is.Open(ctx)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		if c.is.why == "" {
			logs.Warnf("server: the directory cannot be asked: %v", err)
		}
		c.is.failed, c.is.why = time.Now(), err.Error()
		return nil, fmt.Errorf("%w: %w", errNoDirectory, err)
	}
	if c.is.why != "" {
		logs.Infof("server: the directory answers again: %s", at.Address)
	}
	c.is = state{asked: time.Now(), by: at.Address}
	return at, nil
}

// looksThere is looks, of a name this server has no account of its own for: the directory says
// whether the password is theirs, and what they may do.
func (s *Server) looksThere(d accounts.Directory, typed, password, invite, from, key string, known bool) (a accounts.Account, news bool, err error) {
	name, lane := d.NameOf(typed), s.company.strangers
	if known {
		lane = s.company.known
	}
	select {
	case lane <- struct{}{}:
	default:
		return a, false, accounts.ErrCrowded
	}
	defer func() { <-lane }()
	if err := s.book.LetsAny(key, invite); err != nil {
		return a, true, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), atTheDoor)
	defer cancel()
	there, err := s.openDirectory(ctx, d)
	if err != nil {
		return a, true, err
	}
	defer there.Close()
	p, err := there.Find(typed)
	if err != nil {
		return a, true, fmt.Errorf("%w: %w", errNoDirectory, err)
	}
	if p != nil {
		switch is, err := s.book.Get(p.Name); {
		case err == nil && is.Source != accounts.FromDirectory:
			p = nil // whose password is kept here, under the name it is kept by, or who has none
		case err != nil && !errors.Is(err, accounts.ErrNobody):
			return a, true, err
		default:
			name = p.Name
		}
	}
	if err := s.book.LetsIn(name, key, invite); err != nil {
		return a, true, err
	}
	try, err := s.book.Try(name, key)
	if err != nil {
		return a, false, err
	}
	if p == nil {
		err = there.ProvesNobody(password)
	} else {
		err = there.Proves(p, password)
	}
	var closed *directory.ClosedError
	if errors.Is(err, directory.ErrRefused) || errors.As(err, &closed) && closed.Why == directory.Locked {
		// That one is said whether the password is right or not, so it is for the record.
		if try.Locks {
			s.locks(name, from)
		}
		if closed != nil {
			return a, true, fmt.Errorf("%w: %w", accounts.ErrRefused, closed)
		}
		return a, true, accounts.ErrRefused
	}
	if undone := try.Undone(); err == nil {
		err = undone
	}
	switch {
	case closed != nil:
		return a, true, closed
	case err != nil:
		return a, true, fmt.Errorf("%w: %w", errNoDirectory, err)
	case p.Closed != "":
		return a, true, &directory.ClosedError{Why: p.Closed}
	}
	a, err = s.comes(there, d, p, from)
	return a, true, err
}

// arrives gives somebody of the directory what its groups give them now.
func (s *Server) arrives(there *directory.Session, d accounts.Directory, p *directory.Person) (a accounts.Account, is accounts.Arrived, err error) {
	in, err := there.In(p, d.Groups())
	if err != nil {
		return a, is, fmt.Errorf("%w: %w", errNoDirectory, err)
	}
	r, ok := d.RightsOf(in)
	if !ok {
		return a, is, accounts.ErrNoGroup
	}
	return s.book.Arrives(*p, r)
}

// comes is arrives of somebody who comes in, or is here, with what changed written down.
func (s *Server) comes(there *directory.Session, d accounts.Directory, p *directory.Person, from string) (accounts.Account, error) {
	a, is, err := s.arrives(there, d, p)
	if err != nil {
		return a, err
	}
	s.arrived(a, is, p.DN, from)
	return a, nil
}

// arrived writes down what came of an answer for somebody who is known elsewhere, by what they
// are called there.
func (s *Server) arrived(a accounts.Account, is accounts.Arrived, called, from string) {
	done := func(what, about string) { s.record.Add(Done{Who: a.Name, From: from, What: what, About: about}) }
	if is.Made {
		done(didArrive, AboutAccount(cmp.Or(called, a.Name), a.Rights()))
	}
	if is.Was != "" {
		done(didRename, is.Was+" → "+a.Name)
	}
	if is.Changed {
		done(didFollow, AboutAccount(a.Name, a.Rights()))
	}
}

// --- Those who are signed in ---

// follows looks up those of the directory who are signed in, now and again and when look says
// so.
func (s *Server) follows() {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		case <-s.company.look:
		}
		if err := s.follow(); err != nil {
			logs.Warnf("server: those who came in by the directory cannot be looked up: %v", err)
		}
		t.Reset(followEvery)
	}
}

// looksNow has them be looked up at once.
func (c *company) looksNow() {
	select {
	case c.look <- struct{}{}:
	default:
	}
}

// follow does it once.
func (s *Server) follow() error {
	d, err := s.book.Directory()
	if err != nil || !d.On {
		return err
	}
	list, err := s.book.List()
	if err != nil {
		return err
	}
	now := time.Now()
	var here []accounts.Account
	for _, a := range list {
		if a.Source == accounts.FromDirectory && a.SignedIn(now) {
			here = append(here, a)
		}
	}
	if len(here) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), aRound)
	defer cancel()
	s.working.Go(func() { // a server that stops waits for no directory
		select {
		case <-s.stop:
			cancel()
		case <-ctx.Done():
		}
	})
	there, err := s.openDirectory(ctx, d)
	if err != nil {
		return s.withoutDirectory(here, now, err)
	}
	defer there.Close()
	for i, a := range here {
		err := s.followOne(there, d, a)
		if err == nil {
			continue
		}
		if there.Gone(err) {
			return s.withoutDirectory(here[i:], now, err)
		}
		logs.Warnf("server: %s cannot be looked up in the directory: %v", a.Name, err)
		if err := s.withoutDirectory(here[i:i+1], now, err); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) followOne(there *directory.Session, d accounts.Directory, a accounts.Account) error {
	p, err := there.Again(a.Outside())
	switch {
	case err != nil:
		return err
	case p == nil:
		return s.leaves(a, team.NobodyThere)
	case p.Closed != "":
		return s.leaves(a, &team.Refusal{Code: team.ClosedThere.Code, Text: (&directory.ClosedError{Why: p.Closed}).Error()})
	}
	_, err = s.comes(there, d, p, "")
	switch {
	case errors.Is(err, accounts.ErrNoGroup):
		return s.leaves(a, team.NoGroup)
	case errors.Is(err, accounts.ErrOurs):
		return s.leaves(a, team.Ours)
	case errors.Is(err, accounts.ErrDisabled):
		return nil // here, which signs out by itself
	}
	return err
}

// leaves signs somebody out, and writes down why.
func (s *Server) leaves(a accounts.Account, why *team.Refusal) error {
	if err := s.book.Leaves(a.Name); err != nil {
		return err
	}
	s.record.Add(Done{Who: a.Name, What: didLeave, Error: why.Text, Code: why.Code})
	return nil
}

// withoutDirectory signs out those it has not answered for in a day.
func (s *Server) withoutDirectory(here []accounts.Account, now time.Time, why error) error {
	for _, a := range here {
		if now.Sub(a.Confirmed) < withoutIt {
			continue
		}
		if err := s.leaves(a, &team.Refusal{Code: team.DirectoryAway.Code, Text: why.Error()}); err != nil {
			return err
		}
	}
	return nil
}

// --- What an administrator does with it ---

// adminSays is an error of the directory as an administrator is told it: with what is behind it.
func adminSays(err error) error {
	if err == nil {
		return nil
	}
	var unknown *authority.Unknown
	if errors.As(err, &unknown) {
		return &team.Refusal{Code: team.NotTrusted.Code, Text: err.Error()}
	}
	// Several of its servers may each say something else: the one that says most comes first.
	for _, x := range []struct {
		is error
		no *team.Refusal
	}{{directory.ErrReader, team.NoReader}, {directory.ErrNoTLS, team.NoTLS}, {directory.ErrNowhere, team.NowhereThere}, {directory.ErrSeveral, team.SeveralThere},
		{directory.ErrAway, team.NoAnswer}, {accounts.ErrOurs, team.Ours}, {accounts.ErrNoGifts, team.NoGifts}, {accounts.ErrPasswordAgain, team.TypeAgain},
		{accounts.ErrMeanwhile, team.Meanwhile}, {accounts.ErrNoGroup, team.NoGroup}} {
		if errors.Is(err, x.is) {
			return &team.Refusal{Code: x.no.Code, Text: err.Error()}
		}
	}
	return problemOf(err)
}

// Directory is what is kept of the directory.
func (g *guest) Directory() (team.DirectoryNow, error) {
	s := g.v.s
	d, err := s.book.Directory()
	if err != nil {
		return team.DirectoryNow{}, err
	}
	_, none := s.book.PasswordFor(d.Config, "")
	s.company.mu.Lock()
	defer s.company.mu.Unlock()
	is := s.company.is
	return team.DirectoryNow{Directory: d, Password: none == nil, Asked: is.asked, By: is.by, Failed: is.failed, Why: is.why}, nil
}

// asks opens the directory as these changes would make it, by the password given or by the one
// there is when it was given to go there.
func (g *guest) asksIt(ctx context.Context, d directory.Config, password string) (*directory.Session, error) {
	password, err := g.v.s.book.PasswordFor(d, password)
	if err != nil {
		return nil, err
	}
	return (&directory.Directory{Config: d, Password: password}).Open(ctx)
}

func (g *guest) wouldBe(changes []team.Edit) (accounts.Directory, error) {
	d, err := g.v.s.book.Directory()
	if err != nil {
		return d, err
	}
	return team.With(d, changes)
}

// SetDirectory changes it, once it has answered as it would be: one that lets nobody in is
// said to whoever changes it, and not to those who come in the morning after.
func (g *guest) SetDirectory(changes []team.Edit, password string) error {
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	err := g.v.s.book.SetDirectory(func(d accounts.Directory) (accounts.Directory, error) {
		is, err := team.With(d, changes)
		if err != nil || !is.On {
			return is, err
		}
		there, err := g.asksIt(ctx, is.Config, password)
		if err != nil {
			return is, err
		}
		defer there.Close()
		// What it says of itself is kept: whoever answers there one day is asked as this one.
		is.Kind, is.Base = there.Kind, there.Base
		return is, there.Looks()
	}, password)
	if err == nil {
		g.v.s.company.looksNow()
	}
	return adminSays(err)
}

// TryDirectory asks it as these changes would make it, and who has a name when one is given.
func (g *guest) TryDirectory(changes []team.Edit, password, name string) (t team.DirectoryTrial, err error) {
	d, err := g.wouldBe(changes)
	if err != nil {
		return t, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	t, err = TryDirectory(ctx, g.v.s.book, d, password, name)
	if errors.Is(err, team.NobodyThere) {
		return t, err
	}
	return t, adminSays(err)
}

// TryDirectory asks a directory what it is, and who has a name when one is given: by the
// password given, or by the one that is kept.
func TryDirectory(ctx context.Context, book *accounts.Book, d accounts.Directory, password, name string) (t team.DirectoryTrial, err error) {
	if password, err = book.PasswordFor(d.Config, password); err != nil {
		return t, err
	}
	there, err := (&directory.Directory{Config: d.Config, Password: password}).Open(ctx)
	var unknown *authority.Unknown
	if errors.As(err, &unknown) {
		t.Certificate = shownOf(unknown)
		return t, nil
	}
	if err != nil {
		return t, err
	}
	defer there.Close()
	t.By = there.Address
	if t.Is, err = there.Root(); err != nil {
		return t, err
	}
	t.Is.Kind, t.Is.Base, t.Is.Locks = there.Kind, there.Base, there.Locks()
	if err := there.Looks(); err != nil || strings.TrimSpace(name) == "" {
		return t, err
	}
	p, err := there.Find(name)
	if err != nil {
		return t, err
	}
	if p == nil {
		return t, team.NobodyThere
	}
	t.Somebody = &team.Somebody{Person: *p}
	if is, err := book.Get(p.Name); err == nil {
		t.Somebody.Ours = is.Source != accounts.FromDirectory
	}
	in, err := there.In(p, d.Groups())
	if err != nil {
		return t, err
	}
	for _, id := range in {
		for _, x := range d.Gives {
			if x.Group == id {
				t.Somebody.Groups = append(t.Somebody.Groups, x.Name)
			}
		}
	}
	t.Somebody.Rights, _ = d.RightsOf(in)
	return t, nil
}

func shownOf(u *authority.Unknown) *team.ShownCertificate {
	c := u.Shown
	return &team.ShownCertificate{At: u.At, Subject: c.Subject.String(), Issuer: c.Issuer.String(), Until: c.NotAfter, Fingerprint: team.Fingerprint(c.Raw),
		PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))}
}

// mostGroups is how many groups are given to choose from at once.
const mostGroups = 100

// DirectoryGroups are its groups whose name has some text in it.
func (g *guest) DirectoryGroups(changes []team.Edit, password, text string) (l team.DirectoryGroups, err error) {
	d, err := g.wouldBe(changes)
	if err != nil {
		return l, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	there, err := g.asksIt(ctx, d.Config, password)
	if err != nil {
		return l, adminSays(err)
	}
	defer there.Close()
	l.List, l.More, err = there.Groups(text, mostGroups)
	return l, adminSays(err)
}

// AccountFrom makes the account of somebody of the directory before they come, by their name
// there: to invite a computer of theirs, or give them a second factor first.
func (g *guest) AccountFrom(name string) (accounts.Account, error) {
	s := g.v.s
	d, err := s.book.Directory()
	if err != nil {
		return accounts.Account{}, err
	}
	if !d.On {
		return accounts.Account{}, team.NobodyThere
	}
	ctx, cancel := context.WithTimeout(context.Background(), asAdmin)
	defer cancel()
	there, err := s.openDirectory(ctx, d)
	if err != nil {
		return accounts.Account{}, adminSays(err)
	}
	defer there.Close()
	p, err := there.Find(name)
	if err != nil {
		return accounts.Account{}, adminSays(err)
	}
	if p == nil {
		return accounts.Account{}, team.NobodyThere
	}
	if p.Closed != "" {
		return accounts.Account{}, &team.Refusal{Code: team.ClosedThere.Code, Text: (&directory.ClosedError{Why: p.Closed}).Error()}
	}
	a, _, err := s.arrives(there, d, p)
	return a, adminSays(err)
}

// aboutDirectory is what was changed of it, by name alone.
func aboutDirectory(_ *Server, p []json.RawMessage) string {
	what := changedOf(param[[]team.Edit](p, 0))
	if param[string](p, 1) != "" {
		what = append(what, "password")
	}
	return some(what)
}

func changedOf(changes []team.Edit) (what []string) {
	for _, e := range changes {
		if len(e.Path) == 0 {
			continue
		}
		name := e.Path[0].Field
		if name == "on" {
			name += " " + string(e.Value)
		}
		what = append(what, name)
	}
	return what
}
