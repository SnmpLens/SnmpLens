package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
)

// visit is somebody's window, from when it was let in until it goes.
type visit struct {
	s     *Server
	from  string
	since time.Time
	leave func()

	// mu is never held while a password is worked out: what is received from the
	// devices waits for who is told of it.
	mu      sync.Mutex
	account accounts.Account
	token   accounts.Token
	// agent says that it is no window but an AI agent, and asked that it has said what it
	// asks: nothing is answered to one before.
	agent, asked bool
	// changing says that they are changing their own password: what they came in by
	// is worth nothing, and what takes its place is not known yet.
	changing bool
}

// maxNameShown bounds what is written down of a name nobody has.
const maxNameShown = 64

// enter hears who somebody is, and lets them in or says why not.
func (s *Server) enter(raw json.RawMessage, from string) (remote.Guest, error) {
	var l team.Login
	if err := json.Unmarshal(raw, &l); err != nil {
		return remote.Guest{}, errors.New("this does not say who is there")
	}
	v := &visit{s: s, from: from, since: time.Now(), leave: func() {}}
	name := strings.ToLower(l.User)
	refuse := func(err error) (remote.Guest, error) {
		s.record.TurnedAway(Done{Who: shortened(name, maxNameShown), From: from, What: didSignIn, Error: err.Error(), Code: engine.CodeOf(err)})
		return remote.Guest{}, refusalOf(err)
	}

	var err error
	if l.Token != "" {
		if v.account, v.token, err = s.book.Resume(l.Token); err == nil {
			v.agent = v.token.Agent
			s.guard.known(from, v.account.Name)
			v.arrives()
		} else if errors.Is(err, accounts.ErrSignedOut) && !s.guard.oddToken(from) {
			return remote.Guest{}, refusalOf(err)
		}
	} else {
		if ok, news := s.guard.allows(from, name); !ok {
			if news {
				return refuse(team.TooMany)
			}
			return remote.Guest{}, team.TooMany
		}
		look := s.book.EnterStranger
		if s.guard.expects(from, name) {
			look = s.book.Enter
		}
		v.account, err = look(name, l.Password)
		s.guard.looked(from, name, errors.Is(err, accounts.ErrRefused))
		if errors.Is(err, accounts.ErrCrowded) {
			return remote.Guest{}, team.Crowded
		}
	}
	if err != nil {
		return refuse(err)
	}
	if v.agent && !v.account.Agent {
		return refuse(accounts.ErrSignedOut)
	}
	name = v.account.Name
	if l.Team != team.Number {
		// They are who they say, so they are told what this server runs, and nothing
		// else: their window says which version it takes.
		return remote.Guest{Serves: struct{}{}, Greeting: team.Welcome{Team: team.Number},
			Hears: func(string, []any) ([]any, bool) { return nil, false },
			Came:  func(leave func()) { time.AfterFunc(sayVersion, leave) }}, nil
	}
	w := team.Welcome{Team: team.Number, ID: s.id, Server: s.team.Name(), Person: v.person()}
	if l.Token == "" {
		s.guard.passed(from, name)
		if w.Token, v.token, err = s.book.SignIn(v.account, l.From, from, l.Keep); err != nil {
			return refuse(err)
		}
		// With the token, which is looked for at each call.
		if v.account, err = s.book.Get(name); err != nil {
			return refuse(err)
		}
		s.record.Add(Done{Who: name, From: from, What: didSignIn, About: v.token.From})
	}
	w.Until = v.token.Until
	return remote.Guest{
		Serves: &guest{Answerer: s.team.For(v.person), v: v}, Greeting: w,
		Before: v.before, Bounds: boundsOf, Few: s.fewOf(name, v.agent),
		Hears: func(event string, data []any) ([]any, bool) {
			if v.agent && event != team.EventEdited {
				return nil, false // it asks, and is told nothing by itself
			}
			return s.team.Hears(v.person(), event, data)
		},
		Came: func(leave func()) {
			s.mu.Lock()
			v.leave, s.visits[v] = leave, struct{}{}
			s.mu.Unlock()
			if one := s.tooManyOf(v); one != nil {
				one.away()
			}
		},
		Left: func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.visits, v)
		},
	}, nil
}

// sayVersion is how long a window of another version is left to hear which one this is.
var sayVersion = 10 * time.Second

const (
	// maxWindows is how many windows one person may have connected: the oldest goes for one
	// more, or an account would be all it takes to hold as much of the server as one likes.
	maxWindows = 10
	// fewAtOnce is how many of the heavy calls a person may have under way (right.heavy).
	fewAtOnce = 4
)

// fewOf is the place there is for what somebody asks that is heavy, on all their windows. Their
// AI agent has as much of its own: it asks all day long, and they do not wait behind it.
func (s *Server) fewOf(name string, agent bool) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if agent {
		name += " agent" // which no account is called
	}
	if s.few[name] == nil {
		s.few[name] = make(chan struct{}, fewAtOnce)
	}
	return s.few[name]
}

// tooManyOf is the oldest window of whoever has just opened one too many, nil when they have
// not. The AI agents are counted among themselves, or one more would close a window.
func (s *Server) tooManyOf(v *visit) (oldest *visit) {
	name, n := v.person().Name, 0
	for _, o := range s.here() {
		if o.person().Name != name || o.agent != v.agent {
			continue
		}
		if n++; oldest == nil || o.since.Before(oldest.since) {
			oldest = o
		}
	}
	if n <= maxWindows {
		return nil
	}
	return oldest
}

// arrives writes down that a computer which stays signed in comes back from another place
// than it was last seen at: what it shows may have been copied.
func (v *visit) arrives() {
	if v.token.Place == v.from {
		return
	}
	did := didSignIn
	if v.agent {
		did = didAgentCome
	}
	v.s.record.Add(Done{Who: v.account.Name, From: v.from, What: did, About: v.token.From})
	if err := v.used(); err != nil {
		log.Printf("server: %s: where they are cannot be kept: %v", v.account.Name, err)
	}
}

// used has what they came in by last as long again.
func (v *visit) used() error {
	t, err := v.s.book.Used(v.token, v.from)
	if err == nil {
		v.token = t
	}
	return err
}

// refusalOf is an error of the accounts, as a window has words for it, said to whoever
// comes in: an account that was taken away is a computer that is signed out.
func refusalOf(err error) error {
	switch {
	case errors.Is(err, accounts.ErrRefused):
		return team.Refused
	case errors.Is(err, accounts.ErrDisabled):
		return team.Disabled
	case errors.Is(err, accounts.ErrSignedOut), errors.Is(err, accounts.ErrNobody):
		return team.SignedOut
	case errors.Is(err, accounts.ErrCrowded):
		return team.Crowded
	case errors.Is(err, team.TooMany):
		return err
	}
	// What is wrong with the accounts is said in the server's log, and to nobody who
	// has not come in.
	log.Printf("server: somebody could not come in: %v", err)
	return team.Broken
}

// problemOf is one said to an administrator who changes an account.
func problemOf(err error) error {
	switch {
	case errors.Is(err, accounts.ErrTaken):
		return team.Taken
	case errors.Is(err, accounts.ErrNobody):
		return team.Nobody
	case errors.Is(err, accounts.ErrLastAdmin):
		return team.LastAdmin
	}
	return err
}

func personOf(a accounts.Account) team.Person {
	return team.Person{Name: a.Name, Role: a.Role, Writes: a.Writes, Mibs: a.Mibs || a.Role == accounts.Admin, Agent: a.Agent, Groups: a.Groups}
}

func (v *visit) person() team.Person {
	v.mu.Lock()
	defer v.mu.Unlock()
	p := personOf(v.account)
	if v.agent {
		p.Writes, p.Mibs = false, false // what it may do is in rights, and this is none of it
	}
	return p
}

// still says why they are no longer who they were let in as: the account was taken
// away, switched off, given other rights or another password, or this computer was
// signed out. Their window comes back by itself when it may, as they are now.
func (v *visit) still() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	now, err := v.s.book.Get(v.account.Name)
	if err != nil && !errors.Is(err, accounts.ErrNobody) {
		// A database that cannot be read for a moment takes nobody's account away.
		log.Printf("server: the accounts cannot be read: %v", err)
		return nil
	}
	if v.changing && err == nil {
		// The password, and the token with it, are what is changing. The rest is not.
		now = now.Like(v.account)
	}
	if err != nil || !now.SameRights(v.account) || !now.Holds(v.token.ID, time.Now()) {
		return team.SignedOut
	}
	return nil
}

// away ends the visit.
func (v *visit) away() {
	v.s.mu.Lock()
	leave := v.leave
	v.s.mu.Unlock()
	leave()
}

// renewEvery is how often a token that is in use is said to be.
const renewEvery = 6 * time.Hour

func (v *visit) renew() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.changing || time.Since(v.token.Seen) < renewEvery {
		return
	}
	if err := v.used(); err != nil {
		log.Printf("server: %s: the token cannot be renewed: %v", v.account.Name, err)
	}
}

// before is asked of each call: whether they are still who they were, whether they
// may, and what is written down of it once it is done.
func (v *visit) before(method string, params []json.RawMessage) (func(error), error) {
	if err := v.still(); err != nil {
		v.away()
		return nil, err
	}
	r, ok := rights[method]
	if !ok {
		return nil, team.NotHere
	}
	p := v.person()
	err := cmp.Or(v.asks(method, r), r.allows(p))
	if r.did == "" {
		return nil, err
	}
	d := Done{Who: p.Name, From: v.from, What: r.did}
	if r.about != nil && (err == nil || lighter(params, aboutRefused)) {
		// Before it is done: what is deleted has no name afterwards.
		d.About = r.about(v.s, params)
	}
	if err != nil {
		d.Error, d.Code = err.Error(), engine.CodeOf(err)
		v.s.record.Refused(d)
		return nil, err
	}
	// What could not be written down is not done.
	if err := v.s.db.Answers(); err != nil {
		return nil, err
	}
	return func(err error) {
		if err != nil {
			d.Error, d.Code = err.Error(), engine.CodeOf(err)
		}
		v.s.record.Add(d)
	}, nil
}

// asks says why this visitor is not one who may call this: an AI agent, which reads what is
// marked for it and says first what it asks, or a window, which has nothing to say of one.
func (v *visit) asks(method string, r right) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case !v.agent:
		if method == saysAsked {
			return team.NotHere
		}
	case !r.agent:
		return team.OnlyReads
	case !v.asked && method != saysAsked && method != "TeamDocuments":
		return errors.New("an AI agent says what it asks before anything is answered")
	}
	return nil
}

// aboutRefused is how much is read of what was refused, to write down what it was about.
const aboutRefused = 4 << 10

func lighter(params []json.RawMessage, than int) bool {
	for _, p := range params {
		than -= len(p)
	}
	return than > 0
}

// guest is what somebody calls: the application's answers to them, and what is said
// of the accounts.
type guest struct {
	*app.Answerer
	v *visit
}

// SignOut has this computer signed in no longer.
func (g *guest) SignOut() error {
	v := g.v
	v.mu.Lock()
	token := v.token.ID
	v.mu.Unlock()
	if err := v.s.book.SignOut(token); err != nil {
		return err
	}
	v.away()
	return nil
}

// OwnPassword changes the password of whoever is here, who gives the one they had. It
// signs them out everywhere else, and gives what brings this window back.
func (g *guest) OwnPassword(was, is string) (team.Welcome, error) {
	if err := accounts.CheckPassword(is); err != nil {
		return team.Welcome{}, err
	}
	v, s := g.v, g.v.s
	v.mu.Lock()
	account, token, busy := v.account, v.token, v.changing
	v.changing = true
	v.mu.Unlock()
	if busy {
		return team.Welcome{}, errors.New("the password is being changed already")
	}
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.account, v.token, v.changing = account, token, false
	}()
	if ok, _ := s.guard.allows(v.from, account.Name); !ok {
		return team.Welcome{}, team.TooMany
	}
	entered, err := s.book.Enter(account.Name, was)
	s.guard.looked(v.from, account.Name, errors.Is(err, accounts.ErrRefused))
	if err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	if entered, err = s.book.ChangePassword(entered, is); err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	secret, next, err := s.book.SignIn(entered, token.From, v.from, token.Kept)
	if err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	now, err := s.book.Get(account.Name)
	if err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	account, token = now, next
	return team.Welcome{Team: team.Number, ID: s.id, Server: s.team.Name(), Person: personOf(now), Token: secret, Until: next.Until}, nil
}

// AgentCome gives this computer what the AI agent of whoever is here comes in with: a token
// that reads, and does nothing else (rights).
func (g *guest) AgentCome() (string, error) {
	g.v.mu.Lock()
	account, by := g.v.account, g.v.token
	g.v.mu.Unlock()
	token, _, err := g.v.s.book.SignInAgent(account, by.From, g.v.from, by.Kept)
	if err != nil {
		return "", refusalOf(err)
	}
	return token, nil
}

// AgentStays says whether the one it was given is still good, which it then is for as long
// again.
func (g *guest) AgentStays(token string) (bool, error) {
	g.v.mu.Lock()
	name := g.v.account.Name
	g.v.mu.Unlock()
	a, t, err := g.v.s.book.Resume(token)
	if errors.Is(err, accounts.ErrSignedOut) || err == nil && (!t.Agent || a.Name != name) {
		return false, nil
	}
	if err == nil {
		_, err = g.v.s.book.Used(t, cmp.Or(t.Place, g.v.from))
	}
	if err != nil {
		return false, refusalOf(err)
	}
	return true, nil
}

// AgentGo takes it back.
func (g *guest) AgentGo(token string) error {
	g.v.mu.Lock()
	name := g.v.account.Name
	g.v.mu.Unlock()
	return g.v.s.book.SignOutAgent(name, token)
}

// AgentAsks is what an AI agent is about to ask, which is written down or not answered.
func (g *guest) AgentAsks(q team.AgentQuestion) error {
	v := g.v
	v.mu.Lock()
	who := v.account.Name
	v.mu.Unlock()
	if err := v.s.record.Asked(Done{Who: who, From: v.from, What: didAgentAsk, About: q.String()}); err != nil {
		log.Printf("server: what the AI agent of %s asks cannot be written down, and is not answered: %v", who, err)
		return errors.New("the server could not write this question down, and answers none that it cannot")
	}
	v.mu.Lock()
	v.asked = true
	v.mu.Unlock()
	return nil
}

// Accounts are the people who have one, without what proves who they are.
func (g *guest) Accounts() ([]accounts.Account, error) { return g.v.s.book.List() }

// AccountAdd gives somebody an account.
func (g *guest) AccountAdd(name, password string, r accounts.Rights) error {
	return problemOf(g.v.s.book.Add(name, password, r))
}

// AccountSetRights changes what somebody may do: what was changed, made to what they
// may do now, or an account one administrator switches off would be on again with what
// another had open.
func (g *guest) AccountSetRights(name string, changes []team.Edit) error {
	return problemOf(g.v.s.book.ChangeRights(name, func(r accounts.Rights) (accounts.Rights, error) { return team.With(r, changes) }))
}

// AccountSetPassword gives somebody another password, and signs them out everywhere.
func (g *guest) AccountSetPassword(name, password string) error {
	return problemOf(g.v.s.book.SetPassword(name, password))
}

// AccountRemove takes an account away.
func (g *guest) AccountRemove(name string) error { return problemOf(g.v.s.book.Remove(name)) }

// AccountsHere are the windows that are connected now.
func (g *guest) AccountsHere() []team.Here {
	out := []team.Here{}
	for _, v := range g.v.s.here() {
		v.mu.Lock()
		out = append(out, team.Here{Name: v.account.Name, From: v.from, What: v.token.From, Since: v.since, Agent: v.agent})
		v.mu.Unlock()
	}
	return out
}

// Record is who did what, the newest first.
func (g *guest) Record(q team.RecordQuestion) ([]Done, error) { return g.v.s.record.Newest(q) }
