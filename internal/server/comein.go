package server

import (
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/logs"
)

// maxNameShown bounds what is written down of a name nobody has.
const maxNameShown = 64

// enter hears who somebody is, and lets them in or says why not.
func (s *Server) enter(raw json.RawMessage, from string, on net.Conn) (remote.Guest, error) {
	var l team.Login
	if err := json.Unmarshal(raw, &l); err != nil {
		return remote.Guest{}, errors.New("this does not say who is there")
	}
	v := &visit{s: s, from: from, key: team.ComputerOf(on), shown: certificateOf(on), since: time.Now(), leave: func() {}}
	name := strings.ToLower(strings.TrimSpace(l.User))
	refuse := func(err error) (remote.Guest, error) {
		s.record.TurnedAway(Done{Who: shortened(name, maxNameShown), From: from, What: didSignIn, Error: err.Error(), Code: engine.CodeOf(err)})
		return remote.Guest{}, refusalOf(err)
	}

	var err error
	var e *entering
	if l.Ticket != "" {
		if e, err = s.steps.back(l.Ticket, v.key); err != nil {
			return remote.Guest{}, refusalOf(err)
		}
		e.shown = v.shown
		wrong := s.answered(e, l.Answer)
		if name = e.account.Name; name == "" {
			name = e.called // nobody has come in as them yet
		}
		if err = wrong; name != "" && (wrong != nil || l.Team == team.Number) {
			err = s.goesOn(e, wrong)
		}
	} else if l.Browser && l.Token == "" {
		if e, err = s.browses(l, accounts.Computer{Name: l.From, Place: from, Key: v.key}); team.AskOf(err) == nil {
			return remote.Guest{}, refusalOf(err)
		}
	} else if l.Token != "" {
		if v.account, v.token, err = s.book.Resume(l.Token, v.key); err == nil {
			v.agent = v.token.Agent
			s.guard.known(from)
			v.arrives()
			e, err = s.resumes(v, l.Locked)
		} else if errors.Is(err, accounts.ErrCopied) {
			name = v.account.Name // whose it is
		} else if errors.Is(err, accounts.ErrSignedOut) && !s.guard.oddToken(from) {
			return remote.Guest{}, refusalOf(err)
		}
	} else {
		var news bool
		if v.account, news, err = s.looks(name, l.Password, l.Invite, from, v.key); err != nil && !news {
			return remote.Guest{}, refusalOf(err)
		}
		if err == nil && l.Team == team.Number {
			e, err = s.begins(v.account, l, accounts.Computer{Name: l.From, Place: from, Key: v.key})
		}
	}
	if team.AskOf(err) != nil {
		return remote.Guest{}, err
	}
	if err != nil {
		return refuse(err)
	}
	if e != nil {
		v.account = e.account
		if e.token != nil {
			// They are signed in, and were asked who they are.
			v.token = *e.token
		}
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
	w := team.Welcome{Team: team.Number, ID: s.id, Server: s.team.Name(), Computer: v.key, Provider: s.signsIn(), Person: v.person()}
	if e != nil {
		s.guard.passed(from, name)
		if err := s.book.Proved(v.account, v.key); err != nil {
			return refuse(err)
		}
	}
	if e != nil && e.token != nil {
		if v.at, err = s.presenceOf(v.token.ID); err != nil {
			return refuse(err)
		}
		v.at.open(time.Now(), len(v.account.Factors) == 0)
		s.record.Add(Done{Who: name, From: from, What: didOpen, About: v.token.From})
	} else if e != nil {
		if w.Token, v.token, err = s.book.SignInBy(e.invite, v.account, e.computer, e.keep); err != nil {
			return refuse(err)
		}
		// With the token, which is looked for at each call.
		if v.account, err = s.book.Get(name); err != nil {
			return refuse(err)
		}
		v.at = s.presences.begins(v.token.ID, time.Now())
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
			v.came()
			if one := s.tooManyOf(v); one != nil {
				one.away()
			}
		},
		Left: func() {
			s.mu.Lock()
			delete(s.visits, v)
			s.mu.Unlock()
			v.went()
		},
	}, nil
}

// begins is somebody whose password is right: they come in, or are asked for more.
func (s *Server) begins(a accounts.Account, l team.Login, on accounts.Computer) (*entering, error) {
	rules, err := s.book.Rules()
	if err != nil {
		return nil, err
	}
	e := s.steps.begin(&entering{account: a, computer: on, keep: l.Keep, invite: l.Invite, code: len(a.Factors) > 0, due: a.Due(l.Password, rules, time.Now())})
	return e, s.goesOn(e, nil)
}

// resumes is a window that comes back by what its computer stays signed in with: nobody is
// asked anything, unless it is locked, as it is when it says so.
func (s *Server) resumes(v *visit, locked bool) (*entering, error) {
	if v.agent {
		return nil, nil // there is nobody at one
	}
	rules, err := s.book.Rules()
	if err != nil {
		return nil, err
	}
	v.at = s.presences.at(v.token.ID, rules, time.Now())
	if locked {
		v.at.lock()
	}
	if !v.at.shut(rules, time.Now()) {
		return nil, nil
	}
	token := v.token
	e := s.steps.begin(&entering{account: v.account, token: &token, again: true,
		computer: accounts.Computer{Name: token.From, Place: v.from, Key: v.key}})
	return e, s.goesOn(e, nil)
}

func (s *Server) presenceOf(token string) (*presence, error) {
	rules, err := s.book.Rules()
	return s.presences.at(token, rules, time.Now()), err
}

// letsIn says why a computer may not try, before anything is looked at, and whether that is
// worth writing down.
func (s *Server) letsIn(name, invite, from, key string) (news bool, err error) {
	if err := s.book.LetsIn(name, key, invite); !errors.Is(err, accounts.ErrBadInvite) {
		return true, err
	}
	// Somebody who tries codes waits as whoever tries passwords does.
	ok, news := s.guard.allows(from)
	if !ok {
		return news, team.TooMany
	}
	s.guard.looked(from, name, true)
	return true, accounts.ErrBadInvite
}

// looks is the account of name, when the password is theirs, tried from an address by the
// computer of this key, which may bring a code to be let in by. news says that an error is
// worth writing down: what is tried while an account is locked, or an address waits, is not.
func (s *Server) looks(name, password, invite, from, key string) (a accounts.Account, news bool, err error) {
	d, err := s.book.Directory()
	if err != nil {
		return a, true, err
	}
	is, err := s.book.Get(name)
	if err != nil && d.On {
		is, _ = s.book.Get(d.NameOf(name))
	}
	there := d.On && (is.Name == "" || is.Source == accounts.FromDirectory)
	if !there {
		if news, err := s.letsIn(name, invite, from, key); err != nil {
			return a, news, err
		}
	}
	look, known := s.book.Enter, is.Knows(key)
	if !known {
		look = s.book.EnterStranger
		ok, news := s.guard.allows(from)
		if !ok {
			return a, news, team.TooMany
		}
		defer func() {
			s.guard.looked(from, name, errors.Is(err, accounts.ErrRefused) || errors.Is(err, accounts.ErrBadInvite))
		}()
	}
	if there {
		return s.looksThere(d, name, password, invite, from, key, known)
	}
	try, err := s.book.Try(name, key)
	if err != nil {
		return a, false, err
	}
	a, err = look(name, password)
	if !errors.Is(err, accounts.ErrRefused) {
		if undone := try.Undone(); err == nil {
			err = undone
		}
		return a, !errors.Is(err, accounts.ErrCrowded), err
	}
	if try.Locks {
		s.locks(name, from)
	}
	return a, true, err
}

// locks writes down that an account was just locked.
func (s *Server) locks(name, from string) {
	s.record.TurnedAway(Done{Who: shortened(name, maxNameShown), From: from, What: didLock, Error: accounts.ErrLocked.Error(), Code: team.Locked.Code})
}

// sayVersion is how long a window of another version is left to hear which one this is.
var sayVersion = 10 * time.Second

// refusalOf is an error of the accounts, as a window has words for it, said to whoever
// comes in: an account that was taken away is a computer that is signed out.
func refusalOf(err error) error {
	switch {
	case errors.Is(err, accounts.ErrRefused):
		return team.Refused
	case errors.Is(err, accounts.ErrDisabled):
		return team.Disabled
	case errors.Is(err, accounts.ErrSignedOut), errors.Is(err, accounts.ErrNobody), errors.Is(err, accounts.ErrCopied):
		return team.SignedOut
	case errors.Is(err, accounts.ErrCrowded):
		return team.Crowded
	case errors.Is(err, accounts.ErrNotKnown):
		return team.NotKnown
	case errors.Is(err, accounts.ErrBadInvite):
		return team.BadInvite
	case errors.Is(err, accounts.ErrWrongCode):
		return team.WrongCode
	case errors.Is(err, accounts.ErrWrongKey):
		return team.WrongKey
	case errors.Is(err, team.TooMany), errors.Is(err, team.TooLate):
		return err
	case thereSays(err) != nil:
		return thereSays(err)
	case errors.Is(err, errNoDirectory):
		return team.DirectoryAway
	case errors.Is(err, accounts.ErrNoGroup):
		return team.NoGroup
	case errors.Is(err, accounts.ErrElsewhere):
		return team.Elsewhere
	}
	var closed *directory.ClosedError
	if errors.As(err, &closed) {
		if closed.Why == directory.Password {
			return team.PasswordThere
		}
		return team.ClosedThere
	}
	var weak *accounts.WeakError
	if errors.As(err, &weak) {
		return weak
	}
	var locked *accounts.LockedError
	if errors.As(err, &locked) {
		return &team.Held{Refusal: team.Locked, More: team.More{Until: locked.Until}}
	}
	// What is wrong with the accounts is said in the server's log, and to nobody who
	// has not come in.
	logs.Warnf("server: somebody could not come in: %v", err)
	return team.Broken
}
