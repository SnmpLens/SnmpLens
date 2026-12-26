package server

import (
	"errors"
	"maps"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
)

// presence is how sure the server is that who is at a window is whose window it is. It is
// kept by the computer that stays signed in, and not by the connection: a window that is
// closed and opened again, or whose network went, is where it was.
type presence struct {
	mu sync.Mutex
	// touched is when somebody was last seen to use the window, and proved when they last gave
	// all that proves who they are.
	touched, proved time.Time
	// locked says that they locked it, or left it alone for too long.
	locked bool
}

// sureFor is how long somebody who proved who they are does what matters without being asked
// again.
const sureFor = 10 * time.Minute

// touch says that somebody uses the window, unless it is locked: then they are asked first.
func (p *presence) touch(r accounts.Rules, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.isLocked(r, now) {
		p.touched = now
	}
}

func (p *presence) shut(r accounts.Rules, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.isLocked(r, now)
}

func (p *presence) isLocked(r accounts.Rules, now time.Time) bool {
	if r.IdleMinutes > 0 && now.Sub(p.touched) >= time.Duration(r.IdleMinutes)*time.Minute {
		p.locked = true // whatever the rules become: nobody has said who they are since
	}
	return p.locked
}

func (p *presence) lock() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.locked = true
}

// open is somebody who gave their password again, and all is that they gave whatever else
// they have.
func (p *presence) open(now time.Time, all bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.locked, p.touched = false, now
	if all {
		p.proved = now
	}
}

func (p *presence) sure(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.proved.IsZero() && now.Sub(p.proved) < sureFor
}

// presences are those of the computers that are signed in, by their token.
type presences struct {
	mu sync.Mutex
	of map[string]*presence
}

// at is that of a token. One nothing is known of, since the server started again, is locked
// where a window that is left alone is: how long it was is not known.
func (p *presences) at(token string, r accounts.Rules, now time.Time) *presence {
	p.mu.Lock()
	defer p.mu.Unlock()
	is := p.of[token]
	if is == nil {
		is = &presence{touched: now, locked: r.IdleMinutes > 0}
		p.of[token] = is
	}
	return is
}

// begins is that of somebody who has just proved who they are.
func (p *presences) begins(token string, now time.Time) *presence {
	is := &presence{touched: now, proved: now}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.of[token] = is
	return is
}

// keep forgets those of the tokens that are no more.
func (p *presences) keep(list []accounts.Account) {
	there := map[string]bool{}
	for _, a := range list {
		for _, t := range a.Tokens {
			there[t.ID] = true
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	maps.DeleteFunc(p.of, func(token string, _ *presence) bool { return !there[token] })
}

// --- What a window says of it ---

// Touched says that somebody uses the window, and gives for how many minutes it may be left
// alone, 0 for as long as they like.
func (g *guest) Touched() (int, error) {
	r, err := g.v.s.book.Rules()
	if err != nil {
		return 0, err
	}
	g.v.presence().touch(r, time.Now())
	return r.IdleMinutes, nil
}

// Prove is whoever is here saying again who they are, before what matters: their password, and
// a code when they have something that says one.
func (g *guest) Prove(a team.Answer) error {
	v := g.v
	account, err := v.s.again(v.person().Name, a, v.from, v.key, true)
	if err != nil {
		v.s.wrong(v.person().Name, v.from, err)
		return refusalOf(err)
	}
	if err := v.s.book.Proved(account, v.key); err != nil {
		return refusalOf(err)
	}
	v.presence().open(time.Now(), true)
	return nil
}

// again looks at what somebody who is signed in gives once more, all of it or the password
// alone.
func (s *Server) again(name string, a team.Answer, from, key string, all bool) (accounts.Account, error) {
	account, _, err := s.looks(name, a.Again, from, key)
	if err != nil || !all || len(account.Factors) == 0 {
		return account, err
	}
	return account, s.looksAtCode(name, a.Code, from, key)
}

// looksAtCode is whether a code is one of theirs, which counts for a try as a password does.
func (s *Server) looksAtCode(name, code, from, key string) error {
	try, err := s.book.Try(name, key)
	if err != nil {
		return err
	}
	spent, err := s.book.ProveCode(name, code)
	if errors.Is(err, accounts.ErrWrongCode) {
		if try.Locks {
			s.locks(name, from)
		}
		return err
	}
	if undone := try.Undone(); err == nil {
		err = undone
	}
	if err == nil && spent {
		s.record.Add(Done{Who: name, From: from, What: didRecover})
	}
	return err
}

// asksAgain is what is asked of somebody who is signed in already, all of it or the password
// alone.
func asksAgain(a accounts.Account, all bool) *team.Ask {
	ask := &team.Ask{For: team.AsksAgain}
	if all {
		ask.With = kindsOf(a)
	}
	return ask
}

func kindsOf(a accounts.Account) (kinds []string) {
	for _, kind := range []string{accounts.ByCode} {
		if a.Has(kind) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}
