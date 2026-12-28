package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/preset"
)

// visit is somebody's window, from when it was let in until it goes.
type visit struct {
	s    *Server
	from string
	// key is what the computer it is on is known by (team.ComputerOf).
	key string
	// shown is the certificate this connection was shown.
	shown []byte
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
	// at is how sure it is that it is them, nil for an AI agent.
	at *presence
	// changing says that they are changing their own password: what they came in by
	// is worth nothing, and what takes its place is not known yet.
	changing bool
	// trying is an administrator who is trying a provider (SignInAtProvider).
	trying *trying
}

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
		name += "\x00agent" // which no account is called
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
		logs.Warnf("server: %s: where they are cannot be kept: %v", v.account.Name, err)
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

// problemOf is one said to an administrator who changes an account.
func problemOf(err error) error {
	switch {
	case errors.Is(err, accounts.ErrTaken):
		return team.Taken
	case errors.Is(err, accounts.ErrNobody):
		return team.Nobody
	case errors.Is(err, accounts.ErrLastAdmin):
		return team.LastAdmin
	case errors.Is(err, accounts.ErrWrongCode):
		return team.WrongCode
	case errors.Is(err, accounts.ErrWrongKey):
		return team.WrongKey
	case errors.Is(err, accounts.ErrSameKey):
		return team.SameKey
	case errors.Is(err, accounts.ErrNoFactor):
		return team.NoFactor
	case errors.Is(err, accounts.ErrNeeded):
		return team.Needed
	case errors.Is(err, accounts.ErrElsewhere):
		return team.Elsewhere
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
		logs.Warnf("server: the accounts cannot be read: %v", err)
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
		logs.Warnf("server: %s: the token cannot be renewed: %v", v.account.Name, err)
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
	if err := v.sees(); err != nil {
		v.away()
		return nil, err
	}
	p := v.person()
	err := cmp.Or(v.asks(method, r), r.allows(p))
	if err == nil && r.sure && !v.presence().sure(time.Now()) {
		// Nothing is done, and nothing written down: they are asked, and ask again.
		account, err := v.s.book.Get(p.Name)
		if err != nil {
			return nil, problemOf(err)
		}
		return nil, &team.Held{Refusal: team.SayAgain, More: team.More{Ask: v.asksAgain(account)}}
	}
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
	if v.agent {
		return nil, nil // its question is written down already, among those of its like (AgentAsks)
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

// presence is how sure it is that it is them.
func (v *visit) presence() *presence {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.at
}

// sees says why nothing is said to a window: it is locked, and is asked who is there when it
// comes again.
func (v *visit) sees() error {
	if v.agent {
		return nil
	}
	rules, err := v.s.book.Rules()
	if err != nil {
		return nil // a database that is away locks nobody out
	}
	if v.presence().shut(rules, time.Now()) {
		return team.IsLocked
	}
	return nil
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
	*giver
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
	v, s := g.v, g.v.s
	if own, err := g.Own(); err != nil || own.Source != "" {
		return team.Welcome{}, cmp.Or(err, error(team.Elsewhere))
	}
	rules, err := s.book.Rules()
	if err == nil {
		// Before the one they had is looked at, which counts for a try.
		err = rules.CheckPassword(is, v.person().Name)
	}
	if err != nil {
		return team.Welcome{}, refusalOf(err)
	}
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
	entered, _, err := s.looks(account.Name, was, "", v.from, v.key)
	if err == nil {
		err = s.book.Proved(entered, v.key)
	}
	if err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	if entered, err = s.book.ChangePassword(entered, is); err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	secret, next, err := s.book.SignIn(entered, accounts.Computer{Name: token.From, Place: v.from, Key: v.key}, token.Kept)
	if err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	now, err := s.book.Get(account.Name)
	if err != nil {
		return team.Welcome{}, refusalOf(err)
	}
	account, token = now, next
	v.mu.Lock()
	v.at = s.presences.begins(next.ID, time.Now())
	v.mu.Unlock()
	return team.Welcome{Team: team.Number, Format: preset.FormatVersion, ID: s.id, Server: s.team.Name(), Person: personOf(now), Token: secret, Until: next.Until}, nil
}

// Own is what is kept of whoever is here, by which they see where they are signed in.
func (g *guest) Own() (accounts.Account, error) {
	a, err := g.v.s.book.Get(g.v.person().Name)
	return a, problemOf(err)
}

// OwnForget has a computer of whoever is here be one they never came from.
func (g *guest) OwnForget(key string) error {
	return problemOf(g.v.s.book.ForgetComputer(g.v.person().Name, key))
}

// OwnFactor begins to add a second factor: what an application that says codes is given, and
// what a security key is asked. Nothing is kept before OwnFactorAdd.
func (g *guest) OwnFactor() (*team.Ask, error) {
	a, err := g.v.s.book.Get(g.v.person().Name)
	if err != nil {
		return nil, problemOf(err)
	}
	return g.v.s.asksFactor(a, accounts.NewCodeSecret()), nil
}

// OwnFactorAdd adds it, by a code the application says or by what the key made, and gives the
// codes to write down with the first one.
func (g *guest) OwnFactorAdd(secret string, a team.Answer) ([]string, error) {
	codes, err := g.v.s.adds(g.v.person().Name, secret, a)
	return codes, problemOf(err)
}

// OwnFactorRemove takes away one of theirs, and OwnRecovery gives them other codes to write
// down.
func (g *guest) OwnFactorRemove(id string) error {
	return problemOf(g.v.s.book.RemoveFactor(g.v.person().Name, id))
}

func (g *guest) OwnRecovery() ([]string, error) {
	codes, err := g.v.s.book.NewRecovery(g.v.person().Name)
	return codes, problemOf(err)
}

// AgentCome gives this computer what the AI agent of whoever is here comes in with: a token
// that reads, and does nothing else (rights).
func (g *guest) AgentCome() (string, error) {
	g.v.mu.Lock()
	account, by := g.v.account, g.v.token
	g.v.mu.Unlock()
	token, _, err := g.v.s.book.SignInAgent(account, accounts.Computer{Name: by.From, Place: g.v.from, Key: g.v.key}, by)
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
	a, t, err := g.v.s.book.Resume(token, g.v.key)
	if errors.Is(err, accounts.ErrSignedOut) || errors.Is(err, accounts.ErrCopied) || err == nil && (!t.Agent || a.Name != name) {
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
		logs.Errorf("server: what the AI agent of %s asks cannot be written down, and is not answered: %v", who, err)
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
	return problemOf(g.v.s.book.Give(name, password, r))
}

// AccountSetRights changes what somebody may do: what was changed, made to what they
// may do now, or an account one administrator switches off would be on again with what
// another had open.
func (g *guest) AccountSetRights(name string, changes []team.Edit) error {
	return problemOf(g.v.s.book.ChangeRights(name, func(r accounts.Rights) (accounts.Rights, error) { return team.With(r, changes) }))
}

// AccountSetPassword gives somebody another password, and signs them out everywhere.
func (g *guest) AccountSetPassword(name, password string) error {
	return problemOf(g.v.s.book.GivePassword(name, password))
}

// AccountInvite makes a code that lets one more computer of somebody in, and AccountUnfactor
// takes away the second factors of somebody who lost them.
func (g *guest) AccountInvite(name string) (team.Invite, error) {
	code, until, err := g.v.s.book.Invite(name)
	return team.Invite{Code: code, Until: until}, problemOf(err)
}

func (g *guest) AccountUnfactor(name string) error {
	return problemOf(g.v.s.book.RemoveFactors(name))
}

// AccountUnlock opens an account to whoever was locked out of it.
func (g *guest) AccountUnlock(name string) error { return problemOf(g.v.s.book.Unlock(name)) }

// AccountForget has a computer of somebody be one they never came from.
func (g *guest) AccountForget(name, key string) error {
	return problemOf(g.v.s.book.ForgetComputer(name, key))
}

// SignInRules are what coming in to this server takes, and SetSignInRules changes them.
func (g *guest) SignInRules() (accounts.Rules, error) { return g.v.s.book.Rules() }

func (g *guest) SetSignInRules(changes []team.Edit) error {
	return g.v.s.book.SetRules(func(r accounts.Rules) (accounts.Rules, error) { return team.With(r, changes) })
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
