package server

import (
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/fido"
)

// entering is somebody whose password was right, and of whom more is asked before they come
// in. Their window goes and comes again with what it is asked (team.Answer), so that nothing
// is held open for somebody who looks for a word to choose.
type entering struct {
	account accounts.Account
	// computer is where they are, which is the only one that may go on, and keep whether it
	// stays signed in.
	computer accounts.Computer
	keep     bool
	// token is what they are signed in by already, for a window that is locked, and invite the
	// code that lets in a computer that is not known.
	token  *accounts.Token
	invite string

	// What is left to answer, in this order. again is the password of a window that is locked;
	// code their second factor; due why they choose another password
	// (accounts.Account.Due), "" when they need not; secret what a second factor they have to
	// add says its codes by; recovery the codes they are to write down.
	again, code bool
	due, secret string
	recovery    []string
	// asked is which of them was asked last (team.Ask.For), and question what a security key
	// was given to sign with it.
	asked    string
	question []byte
	// shown is the certificate of the connection they are on.
	shown []byte

	until time.Time
	// answers is how many were given already.
	answers int
}

const (
	// stepsLast is how long somebody has to answer all that is asked of them, and mostAnswers
	// how many times they may.
	stepsLast   = 10 * time.Minute
	mostAnswers = 20
	// maxEntering is how many may be at it at once.
	maxEntering = 1000
)

// steps are those who are entering, by the ticket each was given, which is good for one answer.
type steps struct {
	now func() time.Time
	mu  sync.Mutex
	of  map[string]*entering
}

func newSteps() *steps { return &steps{now: time.Now, of: map[string]*entering{}} }

// begin is somebody whose password was just found right.
func (s *steps) begin(e *entering) *entering {
	e.until = s.now().Add(stepsLast)
	return e
}

// wait keeps somebody until they answer, by a new ticket.
func (s *steps) wait(e *entering) string {
	ticket := rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	now, first := s.now(), ""
	for t, x := range s.of {
		// One who began again from the same computer will not come back to what they left.
		if now.After(x.until) || x.account.Name == e.account.Name && x.computer.Key == e.computer.Key {
			delete(s.of, t)
		} else if first == "" || x.until.Before(s.of[first].until) {
			first = t
		}
	}
	if len(s.of) >= maxEntering {
		delete(s.of, first)
	}
	s.of[ticket] = e
	return ticket
}

// back is whoever was given a ticket, when they come from the same computer and in time.
func (s *steps) back(ticket, key string) (*entering, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.of[ticket]
	if e == nil || key == "" || e.computer.Key != key {
		return nil, team.TooLate
	}
	delete(s.of, ticket)
	if e.answers++; e.answers > mostAnswers || s.now().After(e.until) {
		return nil, team.TooLate
	}
	return e, nil
}

// asks is what somebody has to answer next, nil once they may come in.
func (e *entering) asks(s *Server, r accounts.Rules) *team.Ask {
	switch {
	case e.again:
		return &team.Ask{For: team.AsksAgain}
	case e.code:
		return s.asksKey(&team.Ask{For: team.AsksCode, With: kindsOf(e.account)}, e.account, newQuestion())
	case e.due != "":
		return &team.Ask{For: team.AsksPassword, Why: e.due, Least: r.Length}
	case e.token == nil && e.account.Lacks(r):
		if e.secret == "" {
			e.secret = accounts.NewCodeSecret()
		}
		return s.asksFactor(e.account, e.secret)
	case e.recovery != nil:
		return &team.Ask{For: team.AsksKept, Codes: e.recovery}
	}
	return nil
}

// answered takes an answer to what was asked last.
func (s *Server) answered(e *entering, a team.Answer) error {
	name, from, key := e.account.Name, e.computer.Place, e.computer.Key
	switch e.asked {
	case team.AsksAgain:
		if _, err := s.again(name, a, nil, from, key, false); err != nil {
			return err
		}
		e.again = false
	case team.AsksCode:
		if err := s.looksAtFactor(name, a, fido.ClientData(fido.Signing, e.question, e.shown), from, key); err != nil {
			return err
		}
		e.code = false
	case team.AsksPassword:
		now, err := s.book.ChangePassword(e.account, a.New)
		if err != nil {
			return err
		}
		e.account, e.due = now, ""
		s.record.Add(Done{Who: name, From: from, What: didOwnPassword})
	case team.AsksFactor:
		codes, err := s.adds(name, e.secret, a)
		if err != nil {
			return err
		}
		e.recovery = codes
		s.record.Add(Done{Who: name, From: from, What: didAddFactor, About: a.Name})
	case team.AsksKept:
		e.recovery = nil
	}
	return nil
}

// goesOn asks for what is still to be answered, with why the last answer was not one: nil when
// there is nothing more.
func (s *Server) goesOn(e *entering, wrong error) error {
	no := team.OneMore
	var weak *accounts.WeakError
	switch {
	case wrong == nil:
	case errors.As(wrong, &weak):
		no = &team.Refusal{Code: weak.Code, Text: weak.Error()}
	case errors.Is(wrong, accounts.ErrSameKey):
		no = team.SameKey
	case wrongFactor(wrong), errors.Is(wrong, accounts.ErrRefused) && e.again:
		s.wrong(e.account.Name, e.computer.Place, wrong)
		no = refusalOf(wrong).(*team.Refusal)
	case errors.Is(wrong, errNoDirectory) && e.again:
		no = team.DirectoryAway // they are who they were, and may ask again
	default:
		return wrong
	}
	rules, err := s.book.Rules()
	if err != nil {
		return err
	}
	now, err := s.book.Get(e.account.Name)
	if err != nil {
		return err
	}
	// What they are now, but for the password, which is the one they gave.
	e.account.Role, e.account.Factors = now.Role, now.Factors
	ask := e.asks(s, rules)
	if ask == nil {
		return wrong
	}
	e.asked, e.question = ask.For, ask.Question
	ask.Ticket = s.steps.wait(e)
	return &team.Held{Refusal: no, More: team.More{Ask: ask}}
}

// wrongFactor says that a second factor was given, and is not theirs.
func wrongFactor(err error) bool {
	return errors.Is(err, accounts.ErrWrongCode) || errors.Is(err, accounts.ErrWrongKey)
}

// wrong writes down that somebody got wrong what they were asked for.
func (s *Server) wrong(name, from string, err error) {
	if errors.Is(err, accounts.ErrRefused) || wrongFactor(err) {
		s.record.TurnedAway(Done{Who: name, From: from, What: didSignIn, Error: err.Error(), Code: engine.CodeOf(refusalOf(err))})
	}
}
