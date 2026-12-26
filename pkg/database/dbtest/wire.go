package dbtest

import (
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
)

// Wire is the way to a PostgreSQL server, which a test cuts and mends: a server that is
// stopped, to whoever asks it something.
type Wire struct {
	t  testing.TB
	to string

	mu    sync.Mutex
	at    string
	in    net.Listener
	conns map[net.Conn]bool
}

// Wired is Postgres through a Wire.
func Wired(t testing.TB) (address string, w *Wire) {
	t.Helper()
	u, err := url.Parse(Postgres(t))
	if err != nil {
		t.Fatal(err)
	}
	w = &Wire{t: t, to: u.Host, at: "127.0.0.1:0", conns: map[net.Conn]bool{}}
	w.Mend()
	t.Cleanup(w.Cut)
	u.Host = w.at
	return u.String(), w
}

// Cut ends what is under way, and refuses whoever comes.
func (w *Wire) Cut() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.in != nil {
		w.in.Close()
		w.in = nil
	}
	for c := range w.conns {
		c.Close()
	}
	clear(w.conns)
}

// Mend has it answer again.
func (w *Wire) Mend() {
	w.t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	in, err := net.Listen("tcp", w.at)
	if err != nil {
		w.t.Fatal(err)
	}
	w.in, w.at = in, in.Addr().String()
	go func() {
		for {
			c, err := in.Accept()
			if err != nil {
				return
			}
			go w.carry(in, c)
		}
	}()
}

func (w *Wire) carry(in net.Listener, c net.Conn) {
	defer c.Close()
	far, err := net.Dial("tcp", w.to)
	if err != nil {
		return
	}
	defer far.Close()
	w.mu.Lock()
	if w.in != in {
		w.mu.Unlock()
		return
	}
	w.conns[c], w.conns[far] = true, true
	w.mu.Unlock()
	go func() {
		io.Copy(far, c)
		far.Close()
	}()
	io.Copy(c, far)
}
