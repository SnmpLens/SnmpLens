// Package server is SnmpLens for several people (design/server.md): the application
// with no window, reached over TLS by the windows of those who have an account.
//
// internal/app answers them, and decides what of its devices each sees. Here is who
// comes in, what each may call (rights.go), and what is written down of it
// (record.go): everything is refused but what is listed.
package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/library"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/dirlock"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/secrets"
)

// Options say where a server is and what it is made of.
type Options struct {
	// Place is where everything is kept.
	Place
	// Listen is where the windows connect.
	Listen string
	// App is the application's: the files embedded in the binary, the programs its
	// notifications may run.
	App app.Options
	// Started runs once the application has started and before anybody comes in.
	Started func(*app.App, *app.Lifecycle)
	// Log is where this server says what it does, which it shows to its administrators, and
	// Forward what sends that and the record to a collector: nil for neither.
	Log     *logs.Log
	Forward *Forwarder
}

// Server is one that runs.
type Server struct {
	version string
	place   Place
	id      string
	db      *database.DB
	// lost is closed when another server works from the database.
	lost      chan struct{}
	release   func()
	book      *accounts.Book
	guard     *guard
	steps     *steps
	presences *presences
	company   *company
	signer    *signer
	record    *Record
	library   *library.Library
	life      *app.Lifecycle
	log       *logs.Log
	forward   *Forwarder
	started   time.Time
	team      *app.TeamServer
	windows   *remote.Server
	socket    net.Listener
	shown     *certificate

	stop    chan struct{}
	working sync.WaitGroup

	mu     sync.Mutex
	visits map[*visit]struct{}
	few    map[string]chan struct{} // by account (fewOf)
	others map[string]int           // by account (other)
}

// checkEvery is how often those who are here are looked at again: an account taken
// away by the command line is out within that, whatever its window does.
var checkEvery = 5 * time.Second

// Start opens the server and lets people in.
func Start(o Options) (_ *Server, err error) {
	if o.Dir == "" {
		return nil, errors.New("a server is given a directory of its own")
	}
	began := time.Now()
	// Said before anything starts, and the engine says it again if it comes to it.
	release, err := dirlock.Lock(o.Dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o.Dir, err)
	}
	release()
	// A directory that was there already may be open to everybody on the computer.
	if err := os.Chmod(o.Dir, 0o700); err != nil {
		logs.Warnf("server: others who use this computer may read %s: %v", o.Dir, err)
	}
	s := &Server{version: o.Version, place: o.Place, others: map[string]int{}, log: o.Log, started: began, guard: newGuard(), steps: newSteps(), company: newCompany(), signer: newSigner(), presences: &presences{of: map[string]*presence{}}, lost: make(chan struct{}), stop: make(chan struct{}), visits: map[*visit]struct{}{}, few: map[string]chan struct{}{}}
	var undo []func()
	defer func() {
		if err != nil {
			for _, f := range slices.Backward(undo) {
				f()
			}
		}
	}()
	forgetHalves(o.Dir)
	o.forgetBefore(began)
	secrets, err := s.open(o.Place, &undo)
	if err != nil {
		return nil, err
	}
	if o.Forward != nil {
		if err := o.Forward.follows(s.record); err != nil {
			return nil, err
		}
		s.forward = o.Forward
		undo = append(undo, s.forward.leaves)
	}
	if s.library, err = OpenLibrary(s.db, o.App); err != nil {
		return nil, err
	}
	if s.shown, err = o.openCertificate(); err != nil {
		return nil, err
	}
	// Before anything starts: a port that is taken is said, and nothing has to be
	// stopped again.
	if s.socket, err = net.Listen("tcp", o.Listen); err != nil {
		return nil, err
	}
	undo = append(undo, func() { s.socket.Close() })
	if err = datadir.Write(filepath.Join(o.Dir, ListenFile), []byte(s.Addr().String()+"\n")); err != nil {
		return nil, err
	}
	s.windows = remote.NewGuarded(remote.Door{Enter: s.enter, Knows: s.guard.place, Beat: team.Beat, Silence: team.ServerSilence}, o.Version)

	o.App.DataDir, o.App.Database, o.App.Secrets = o.Dir, s.db, secrets
	a, life := app.New(o.App)
	s.life = life
	undo = append(undo, life.Stop)
	life.Start(context.Background(), app.NoDesktop{Say: s.tells})
	if o.Started != nil {
		o.Started(a, life)
	}
	if s.team, err = life.Serve(s.tells); err != nil {
		return nil, err
	}
	s.team.Held, s.team.People = s.held, s.people
	s.team.Shares(s.library)
	s.working.Go(func() {
		err := s.windows.Serve(tls.NewListener(showing{s.socket}, team.Asks(&tls.Config{
			MinVersion: tls.VersionTLS13, NextProtos: []string{team.Protocol}, GetCertificate: s.shows,
		})))
		if err != nil {
			logs.Errorf("server: nobody can come in any more: %v", err)
		}
	})
	s.working.Go(s.check)
	s.working.Go(s.follows)
	s.working.Go(s.followsThere)
	s.began(a, o, time.Since(began), secrets.Backend())
	return s, nil
}

// patience is how long a database that does not answer yet is waited for: it is often
// started with the server.
const patience = time.Minute

// open opens the database, which this server is then the only one to work from, and what of
// it is the server's own.
func (s *Server) open(p Place, undo *[]func()) (secrets.Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	db, err := p.Open(ctx)
	if err != nil {
		return nil, err
	}
	s.db = db
	*undo = append(*undo, func() { db.Close() })
	if s.release, err = db.Hold(func() { close(s.lost) }); err != nil {
		return nil, fmt.Errorf("%s: %w", db, err)
	}
	*undo = append(*undo, s.release)
	// All of them before anything starts: one that cannot be brought up to date is said.
	if err := upToDate(db); err != nil {
		return nil, err
	}
	if s.book, err = accounts.Open(db); err != nil {
		return nil, err
	}
	if none, err := s.book.Empty(); err != nil {
		return nil, err
	} else if none {
		return nil, ErrNobody
	}
	list, err := s.book.List()
	if err != nil {
		return nil, err
	}
	// Where they came from before this server stopped.
	for _, a := range list {
		for _, t := range a.Tokens {
			if t.Place != "" {
				s.guard.known(t.Place)
			}
		}
	}
	if s.record, err = OpenRecord(db); err != nil {
		return nil, err
	}
	values, err := db.Values()
	if err != nil {
		return nil, err
	}
	if half, err := values.Get(beingFilled); err != nil {
		return nil, err
	} else if half != "" {
		return nil, fmt.Errorf("%s: %w", db, errHalf)
	}
	if s.id, err = values.Once("server id", newID); err != nil {
		return nil, err
	}
	store, err := p.Secrets(db)
	if err != nil {
		return nil, err
	}
	s.book.KeepsIn(store)
	return store, errors.Join(p.remember(db), s.ran(p))
}

// OpenLibrary is the files a team shares, with those that come with this version of SnmpLens.
func OpenLibrary(db *database.DB, o app.Options) (*library.Library, error) {
	mibs, presets, err := app.Supplies(o)
	if err != nil {
		return nil, err
	}
	l, err := library.Open(db, mibs)
	if err != nil {
		return nil, err
	}
	return l, l.Supply(presets)
}

// newID is what a server is known by.
func newID() string {
	id := make([]byte, 16)
	rand.Read(id)
	return hex.EncodeToString(id)
}

// Lost is closed when another server works from the database of this one, which is to stop:
// two would ask every device twice and send every alert twice.
func (s *Server) Lost() <-chan struct{} { return s.lost }

// ErrNobody is a server nobody has an account of.
var ErrNobody = errors.New("nobody has an account here yet")

// Addr is where it listens.
func (s *Server) Addr() net.Addr { return s.socket.Addr() }

// Fingerprint is that of the certificate it shows.
func (s *Server) Fingerprint() string { return s.shown.fingerprint() }

// Stop sends everybody away, then ends the supervision.
func (s *Server) Stop() {
	close(s.stop)
	s.windows.Close()
	s.working.Wait()
	s.team.Stop()
	s.life.Stop()
	if s.forward != nil {
		s.forward.leaves()
	}
	s.release()
	s.db.Close()
	logs.Infof("server: stopped")
}

// check looks again at who is here, and has those stay signed in who go on using it.
func (s *Server) check() {
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	day := time.Now()
	hour := day
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		now := time.Now()
		if now.Sub(hour) >= time.Hour {
			hour = now
			s.runs()
		}
		if now.Sub(day) >= 24*time.Hour {
			day = now
			s.certificateEnds(now)
			s.place.forgetBefore(now)
		}
		if list, err := s.book.List(); err == nil {
			s.presences.keep(list, now)
		}
		for _, v := range s.here() {
			if err := cmp.Or(v.still(), v.sees()); err != nil {
				v.away()
				continue
			}
			v.renew()
		}
		s.team.FilesChanged()
	}
}

// held are the groups each account that is held to some is held to, those that are
// switched off included: they may be switched on again.
func (s *Server) held() ([][]string, error) {
	list, err := s.book.List()
	if err != nil {
		return nil, err
	}
	var out [][]string
	for _, a := range list {
		if p := personOf(a); p.Scoped() {
			out = append(out, p.Groups)
		}
	}
	return out, nil
}

// people are those who may be given something to see to: whoever may do more than look, and
// still comes in.
func (s *Server) people() ([]team.Person, error) {
	list, err := s.book.List()
	if err != nil {
		return nil, err
	}
	var out []team.Person
	for _, a := range list {
		if p := personOf(a); !a.Disabled && p.Role.Covers(operator) {
			out = append(out, p)
		}
	}
	return out, nil
}

// here are the visits there are.
func (s *Server) here() []*visit {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]*visit, 0, len(s.visits))
	for v := range s.visits {
		list = append(list, v)
	}
	return list
}
