package server

import (
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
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
	// due is why they choose another password (accounts.Account.Due), "" when they need not.
	due string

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
func (e *entering) asks(r accounts.Rules) *team.Ask {
	if e.due != "" {
		return &team.Ask{For: team.AsksPassword, Why: e.due, Least: r.Length}
	}
	return nil
}

// answered takes an answer to what was asked last.
func (s *Server) answered(e *entering, a team.Answer) error {
	if e.due == "" {
		return nil
	}
	now, err := s.book.ChangePassword(e.account, a.New)
	if err != nil {
		return err
	}
	e.account, e.due = now, ""
	s.record.Add(Done{Who: now.Name, From: e.computer.Place, What: didOwnPassword})
	return nil
}

// goesOn asks for what is still to be answered, with why the last answer was not one: nil when
// there is nothing more.
func (s *Server) goesOn(e *entering, wrong error) error {
	rules, err := s.book.Rules()
	if err != nil {
		return err
	}
	ask := e.asks(rules)
	if ask == nil {
		return wrong
	}
	no := team.OneMore
	var weak *accounts.WeakError
	switch {
	case wrong == nil:
	case errors.As(wrong, &weak):
		no = &team.Refusal{Code: weak.Code, Text: weak.Error()}
	default:
		return wrong
	}
	ask.Ticket = s.steps.wait(e)
	return &team.Held{Refusal: no, More: team.More{Ask: ask}}
}
