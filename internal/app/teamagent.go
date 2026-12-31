package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/library"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/snmp"
)

// The AI agent of somebody who works on a server (design/server.md). Its process answers it
// with the same tools as on a computer alone (agentreader.go), and asks the server for what a
// window would. It comes in by a token of its own, which the window has the server make: a
// connection made with that one reads, and does nothing else.

var (
	// ErrEarlierServer is a question that a server of an earlier version answers no agent, or
	// does not know.
	ErrEarlierServer = errors.New("the server SnmpLens works on runs an earlier version, which does not answer this for an agent: an administrator updates it first")

	// ErrAgentOut is a question while the server does not let this agent in.
	ErrAgentOut = errors.New("the server SnmpLens works on does not let this agent in: an administrator allows it, account by account, and the person then switches it on in SnmpLens, Settings > Agent")

	errAgentVersion = errors.New("the server SnmpLens works on runs a version this one does not work with: the person updates one of the two")
	errAgentTrust   = errors.New("the server SnmpLens works on does not show the certificate it is known by: the person sees to it in SnmpLens's window")
	errNoTeamMibs   = errors.New("SnmpLens has not taken the server's MIBs yet: its window does once it is connected, and has to be opened for that")
)

// --- Where its access is kept ---

// agentDir is where what an agent may ask is kept, with what it asked: beside everything else
// for a computer alone, and for a server apart, by who works on it from here. What one person
// ticked is not another's.
func (a *App) agentDir() string {
	if a.team == nil {
		return a.dataDir
	}
	a.team.mu.Lock()
	id, user := a.team.at.ID, a.team.at.User
	a.team.mu.Unlock()
	sum := sha256.Sum256([]byte(strings.ToLower(user)))
	return filepath.Join(serverDir(a.dataDir, id), "agent-"+hex.EncodeToString(sum[:8]))
}

// --- In the window ---

// agentCalls is how long the server is given to say what it makes of an agent.
const agentCalls = 10 * time.Second

func (t *teamWindow) callFor(method string, params []any, results ...any) error {
	ctx, cancel := context.WithTimeout(context.Background(), agentCalls)
	defer cancel()
	return t.Call(ctx, nil, method, params, results...)
}

func (t *teamWindow) agentToken() (string, error) {
	if t.a.secrets == nil {
		return "", errors.New("this computer cannot keep what the agent comes to the server with")
	}
	return agentTokenIn(t.a.secrets)
}

// agentTokenIn is the one a store holds, "" for none.
func agentTokenIn(store secrets.Store) (string, error) {
	token, err := store.Get(secrets.ServerAgentRef())
	if errors.Is(err, secrets.ErrNotFound) {
		return "", nil
	}
	return token, err
}

// newAgentToken has the server make one, and keeps it.
func (t *teamWindow) newAgentToken() error {
	var token string
	if err := t.callFor("AgentCome", nil, &token); err != nil {
		return err
	}
	if err := t.a.secrets.Set(secrets.ServerAgentRef(), token); err != nil {
		_ = t.callFor("AgentGo", []any{token})
		return err
	}
	return nil
}

// takeAgentBack has the server forget what the agent comes in with. When it cannot be told
// now it is at the next connection: until then the access kept here says no.
func (t *teamWindow) takeAgentBack() error {
	token, err := t.agentToken()
	if err != nil || token == "" {
		return err
	}
	if err := t.callFor("AgentGo", []any{token}); err != nil {
		return err
	}
	return t.a.secrets.Delete(secrets.ServerAgentRef())
}

// allowAgent switches the agent of whoever is here on or off.
func (t *teamWindow) allowAgent(on bool) error {
	t.agents.Lock()
	defer t.agents.Unlock()
	allow := func(on bool) error {
		_, err := agent.Change(t.a.agentDir(), func(acc *agent.Access) { acc.Enabled = on })
		return err
	}
	if !on {
		if err := allow(false); err != nil {
			return err
		}
		if err := t.takeAgentBack(); err != nil {
			logs.Warnf("server: it will be told at the next connection that the agent is switched off: %v", err)
		}
		return nil
	}
	if _, err := t.agentToken(); err != nil {
		return err
	}
	if err := t.newAgentToken(); err != nil {
		return err
	}
	return allow(true)
}

// settleAgent has the agent of p, who is here now, come in with something that is good while
// they allow one, and with nothing otherwise. A password that changed is worth another; a
// right that was taken back switches it off, and is for the person to use again once they
// have it.
func (t *teamWindow) settleAgent(p team.Person) {
	t.agents.Lock()
	defer t.agents.Unlock()
	acc, err := agent.Load(t.a.agentDir())
	if err != nil {
		logs.Warnf("server: what the agent may ask cannot be read, and it is not let in: %v", err)
	}
	if is := (agent.Access{Enabled: acc.Enabled && p.Agent, Writes: acc.Writes && p.Writes}); is.Enabled != acc.Enabled || is.Writes != acc.Writes {
		if _, err = agent.Change(t.a.agentDir(), func(acc *agent.Access) { acc.Enabled, acc.Writes = is.Enabled, is.Writes }); err != nil {
			logs.Warnf("server: what the agent may do cannot be written here: %v", err)
		}
		acc.Enabled = is.Enabled
	}
	if !acc.Enabled {
		err = t.takeAgentBack()
	} else {
		var token string
		good := false
		if token, err = t.agentToken(); err == nil && token != "" {
			err = t.callFor("AgentStays", []any{token}, &good)
		}
		if err == nil && !good {
			err = t.newAgentToken()
		}
	}
	if err != nil {
		logs.Warnf("server: what the agent comes in with cannot be seen to: %v", err)
	}
}

// --- In the agent's process ---

// AgentReaders gives the reader an agent's questions go to: over this computer's own targets,
// or over the server its window works on. The agent's program runs for days, and the window
// joins a server or leaves it meanwhile.
type AgentReaders struct {
	dir string

	mu sync.Mutex
	at connection
	is *AgentReader
}

// NewAgentReaders reads dir, SnmpLens's configuration directory. Nothing is opened before
// something is asked: an agent's program starts its servers whether or not anything will be.
func NewAgentReaders(dir string) *AgentReaders { return &AgentReaders{dir: dir} }

// Now is the reader for a question asked now.
func (r *AgentReaders) Now() *AgentReader {
	at := agentConnection(r.dir)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.is == nil || !reflect.DeepEqual(at, r.at) {
		if r.is != nil {
			go r.is.Close() // which waits for a call on the wire
		}
		r.at, r.is = at, newAgentReader(r.dir, at)
	}
	return r.is
}

// Close leaves the server there is one.
func (r *AgentReaders) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.is != nil {
		r.is.Close()
	}
}

// agentConnection is the server the window works on, nothing when it works on its own, as the
// classic one always does. What the server calls itself is left out, and whether the person
// stays signed in: neither makes it another one.
func agentConnection(dir string) connection {
	at, ok := loadConnection(dir)
	if !ok || !CanJoin || windowpref.Load(dir).Window == windowpref.WebView {
		return connection{}
	}
	at.Name, at.Keep = "", false
	return at
}

func newAgentReader(dir string, at connection) *AgentReader {
	own := snmp.NewClient()
	a := &App{dataDir: dir, snmpClient: own}
	own.SetDisabled(a.versionsOff)
	if at.Address != "" {
		a.team = newTeamWindow(a, at)
		a.team.agent = true
		a.shared = teamDocs{a.team}
		a.teamFiles = newTeamFiles(serverDir(dir, at.ID), nil, func([]library.Kind) {})
		a.snmpClient = farDevices{Devices: team.Devices{Asker: a.team}, own: own}
	}
	a.mibService = mib.NewService(a.mibDir())
	return &AgentReader{a: a, busy: map[string]chan struct{}{}, each: agentScans{atOnce: eachAtOnce}}
}

// agentIdle is how long the connection to the server outlives the last question.
const agentIdle = 10 * time.Minute

// agentLine is the connection of an agent's process: made when something is asked, and closed
// once nothing has been for a while. A program somebody left open does not hold a place there.
type agentLine struct {
	mu     sync.Mutex
	open   bool
	token  string // what it was opened with
	asking int
	idle   *time.Timer
}

// Close leaves the server.
func (r *AgentReader) Close() {
	l := &r.line
	l.mu.Lock()
	defer l.mu.Unlock()
	r.hangUp()
}

// hangUp closes the connection. The caller holds the line's lock.
func (r *AgentReader) hangUp() {
	if l := &r.line; l.open {
		r.a.team.link.Close()
		l.open = false
	}
}

// Asks is a question being asked, before anything is answered: whether one may be, and on a
// server that it is written down there. The device it names is from then on called by its
// address, since a label can be given to another one some day. done is called once it is
// answered, whatever err says.
func (r *AgentReader) Asks(ctx context.Context, call *agent.Call) (done func(), err error) {
	done = func() {}
	if err := r.Allowed(); err != nil {
		return done, err
	}
	t := r.a.team
	if t != nil {
		done = r.asking()
		if err = r.reach(ctx); err != nil {
			return done, err
		}
	}
	if call.Target != "" {
		if dev, err := r.Device(call.Target); err == nil {
			call.Target = dev.Address
		}
	}
	if t == nil {
		return done, nil
	}
	ask := func() error {
		return t.Call(ctx, nil, "AgentAsks", []any{team.AgentQuestion{Client: call.Client, Tool: call.Tool, Target: call.Target, Asked: call.Asked}})
	}
	if err = ask(); errors.Is(err, team.SignedOut) || errors.Is(err, team.Away) {
		// The connection was ending as it was asked: the window may have been given
		// something else to come in with since.
		r.Close()
		if err = r.reach(ctx); err != nil {
			return done, err
		}
		err = ask()
	}
	if err != nil {
		err = agentAway(err)
	}
	return done, err
}

// asking keeps the connection while something is being asked, until done.
func (r *AgentReader) asking() (done func()) {
	l := &r.line
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asking++
	if l.idle != nil {
		l.idle.Stop()
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.asking--; l.asking > 0 {
			return
		}
		l.idle = time.AfterFunc(agentIdle, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.asking == 0 {
				r.hangUp()
			}
		})
	}
}

// reach has the server there for a question.
func (r *AgentReader) reach(ctx context.Context) error {
	l := &r.line
	l.mu.Lock()
	was, err := r.pickUp()
	l.mu.Unlock()
	if err != nil {
		return err
	}
	for {
		s := r.a.team.link.State()
		if s.Connected {
			return nil
		}
		if s.Err != nil && !(was.Err != nil && s.Next.Equal(was.Next)) {
			return agentAway(s.Err)
		}
		select {
		case <-ctx.Done():
			return agentAway(cmp.Or(s.Err, ctx.Err()))
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// pickUp has the connection be there, or on its way, and gives what it was before. The caller
// holds the line's lock.
func (r *AgentReader) pickUp() (was team.State, err error) {
	l, t := &r.line, r.a.team
	if l.open {
		if was = t.link.State(); !was.Blocked() {
			if was.Err != nil && !was.Connected {
				t.link.Retry()
			}
			return was, nil
		}
	}
	// The store is opened each time: the window writes another token in it.
	store, err := secrets.Open(r.a.dataDir)
	if err != nil {
		return was, fmt.Errorf("what brings the agent to the server cannot be read: %w", err)
	}
	token, err := agentTokenIn(store)
	if err != nil {
		return was, fmt.Errorf("what brings the agent to the server cannot be read: %w", err)
	}
	if token == "" || l.open && token == l.token && errors.Is(was.Err, team.SignedOut) {
		return was, ErrAgentOut
	}
	r.hangUp()
	l.open, l.token = true, token
	t.openBy(store, token)
	return team.State{}, nil
}

// agentAway is why the server is not there, as an agent is told.
func agentAway(err error) error {
	var changed *team.Untrusted
	switch {
	case errors.Is(err, team.SignedOut), errors.Is(err, team.Disabled), errors.Is(err, team.Refused):
		return ErrAgentOut
	case errors.Is(err, team.Other):
		return errAgentVersion
	case errors.As(err, &changed):
		return errAgentTrust
	}
	return fmt.Errorf("SnmpLens works on a server, which asks the devices for it and cannot be reached: %w", err)
}

// lastReading is when a session was last answered, zero when it never was.
func (r *AgentReader) lastReading(ctx context.Context, s agentSupervision, session string) (at time.Time, err error) {
	if t := r.a.team; t != nil {
		err = t.readings(ctx, 1, []string{session}, func(c team.SessionCurves) {
			for _, curve := range c.Curves {
				for _, v := range curve.Readings() {
					if is := time.UnixMilli(v.AtMs); is.After(at) {
						at = is
					}
				}
			}
		})
		return at, err
	}
	last, err := s.MonitorLoadSessionData(session, 1)
	if err != nil || len(last) == 0 {
		return at, err
	}
	at, _ = time.Parse(time.RFC3339, last[0].Timestamp)
	return at, nil
}

// theServer is the supervision a team's questions go to.
func (t *teamWindow) theServer() *remote.Client {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.client
}

// dropTeamGrants is dropGrants for what was granted on a server: the targets it no longer has,
// or that this person no longer sees.
func (t *teamWindow) dropTeamGrants(keys []string) {
	if slices.Contains(keys, settingsKey) {
		t.a.dropGrantsOf(t.a.agentDir(), t.a.documents())
	}
}

// ForAgent is an error as an agent is told it. It only ever asks what this version answers, so
// a server that refuses it for being an agent's, or knows nothing of it, is an earlier one.
func ForAgent(err error) error {
	if errors.Is(err, team.OnlyReads) || errors.Is(err, team.NotHere) {
		return ErrEarlierServer
	}
	return err
}
