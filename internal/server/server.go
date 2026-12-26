// Package server is SnmpLens for several people (design/server.md): the application
// with no window, reached over TLS by the windows of those who have an account.
//
// internal/app answers them, and decides what of its devices each sees. Here is who
// comes in, what each may call (rights.go), and what is written down of it
// (record.go): everything is refused but what is listed.
package server

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/dirlock"
)

// Options say where a server is and what it is made of.
type Options struct {
	// DataDir is where everything is kept: never the directory of an account's own
	// SnmpLens.
	DataDir string
	// Listen is where the windows connect.
	Listen  string
	Version string
	// App is the application's: the files embedded in the binary, the programs its
	// notifications may run.
	App app.Options
	// Started runs once the application has started and before anybody comes in.
	Started func(*app.App, *app.Lifecycle)
}

// Server is one that runs.
type Server struct {
	version string
	id      string
	book    *accounts.Book
	guard   *guard
	record  *Record
	life    *app.Lifecycle
	team    *app.TeamServer
	windows *remote.Server
	socket  net.Listener
	shown   *certificate

	stop    chan struct{}
	working sync.WaitGroup

	mu     sync.Mutex
	visits map[*visit]struct{}
}

// checkEvery is how often those who are here are looked at again: an account taken
// away by the command line is out within that, whatever its window does.
var checkEvery = 5 * time.Second

// Start opens the server and lets people in.
func Start(o Options) (_ *Server, err error) {
	if o.DataDir == "" {
		return nil, errors.New("a server is given a directory of its own")
	}
	// Said before anything starts, and the engine says it again if it comes to it.
	release, err := dirlock.Lock(o.DataDir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o.DataDir, err)
	}
	release()
	// A directory that was there already may be open to everybody on the computer.
	if err := os.Chmod(o.DataDir, 0o700); err != nil {
		log.Printf("server: others who use this computer may read %s: %v", o.DataDir, err)
	}
	s := &Server{version: o.Version, book: accounts.Open(o.DataDir), guard: newGuard(), record: OpenRecord(o.DataDir),
		stop: make(chan struct{}), visits: map[*visit]struct{}{}}
	if none, err := s.book.Empty(); err != nil {
		return nil, err
	} else if none {
		return nil, ErrNobody
	}
	if s.id, err = serverID(o.DataDir); err != nil {
		return nil, err
	}
	if s.shown, err = openCertificate(o.DataDir); err != nil {
		return nil, err
	}
	// Before anything starts: a port that is taken is said, and nothing has to be
	// stopped again.
	if s.socket, err = net.Listen("tcp", o.Listen); err != nil {
		return nil, err
	}
	s.windows = remote.NewGuarded(remote.Door{Enter: s.enter, Beat: team.Beat, Silence: team.ServerSilence}, o.Version)

	o.App.DataDir, o.App.Serves = o.DataDir, true
	a, life := app.New(o.App)
	s.life = life
	life.Start(context.Background(), app.NoDesktop{Say: s.windows.Emit})
	if o.Started != nil {
		o.Started(a, life)
	}
	if s.team, err = life.Serve(s.windows.Emit); err != nil {
		life.Stop()
		s.socket.Close()
		return nil, err
	}
	s.team.Held = s.held
	s.working.Go(func() {
		err := s.windows.Serve(tls.NewListener(s.socket, &tls.Config{
			MinVersion: tls.VersionTLS13, NextProtos: []string{team.Protocol}, GetCertificate: s.shown.get,
		}))
		if err != nil {
			log.Printf("server: %v", err)
		}
	})
	s.working.Go(s.check)
	return s, nil
}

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
	s.record.Close()
}

// identityFile is where a server keeps who it is.
const identityFile = "server.json"

// serverID is what a server is known by, made once.
func serverID(dir string) (string, error) {
	path := filepath.Join(dir, identityFile)
	var is struct {
		ID string `json:"id"`
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(raw, &is); err == nil && is.ID == "" {
			err = errors.New("it has no id")
		}
		if err != nil {
			err = fmt.Errorf("%s cannot be read: %w", path, err)
		}
		return is.ID, err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	id := make([]byte, 16)
	rand.Read(id)
	is.ID = hex.EncodeToString(id)
	if raw, err = json.Marshal(is); err != nil {
		return "", err
	}
	return is.ID, datadir.Write(path, raw)
}

// check looks again at who is here, and has those stay signed in who go on using it.
func (s *Server) check() {
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		for _, v := range s.here() {
			if err := v.still(); err != nil {
				v.away()
				continue
			}
			v.renew()
		}
	}
}

// held are the groups each account that is held to some is held to, those that are
// switched off included: they may be switched on again.
func (s *Server) held() [][]string {
	list, err := s.book.List()
	if err != nil {
		log.Printf("server: the accounts cannot be read: %v", err)
	}
	var out [][]string
	for _, a := range list {
		if p := personOf(a); p.Scoped() {
			out = append(out, p.Groups)
		}
	}
	return out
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
