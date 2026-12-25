package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"reflect"
	"sync"
	"time"
)

// What a server several people connect to needs beyond a service one account
// drives: who is there, what they may call, and calls that are followed and
// given up (design/server.md). A service's window says no login and calls the
// same methods as ever.

// Login is who a window says it is, sent before anything is read.
type Login struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// Guest is a person connected.
type Guest struct {
	Name string
	// Allow refuses a method with an error, which is the answer to the call;
	// nil allows every one.
	Allow func(method string) error
}

type guestKey struct{}

// GuestOf is who made the call ctx is of.
func GuestOf(ctx context.Context) Guest {
	g, _ := ctx.Value(guestKey{}).(Guest)
	return g
}

const (
	loginTimeout = 10 * time.Second
	// maxLogin bounds what is read of somebody who has not said who they are.
	maxLogin = 4 << 10
)

// SayLogin tells a server who is there. NewClient reads its answer.
func SayLogin(conn net.Conn, l Login) error {
	b, err := json.Marshal(frame{Login: &l})
	if err != nil {
		return err
	}
	_, err = conn.Write(append(b, '\n'))
	return err
}

// ServeTeam accepts windows on l, each let in by enter, until l is closed.
func (s *Server) ServeTeam(l net.Listener, enter func(Login) (Guest, error)) error {
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			log.Printf("remote: could not accept a window: %v", err)
			time.Sleep(acceptRetryMin)
			continue
		}
		go s.greet(c, enter)
	}
}

func (s *Server) greet(c net.Conn, enter func(Login) (Guest, error)) {
	_ = c.SetDeadline(time.Now().Add(loginTimeout))
	first := json.NewDecoder(io.LimitReader(c, maxLogin))
	var f frame
	if err := first.Decode(&f); err != nil || f.Login == nil {
		c.Close()
		return
	}
	g, err := enter(*f.Login)
	if err != nil {
		_, _ = c.Write(mustEncode(frame{Error: err.Error()}))
		c.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	s.serve(c, json.NewDecoder(io.MultiReader(first.Buffered(), c)), g)
}

// Also has the server answer the exported methods of v, beside the host's.
func (s *Server) Also(v any) {
	x := reflect.ValueOf(v)
	for i := range x.NumMethod() {
		s.methods[x.Type().Method(i).Name] = x.Method(i)
	}
}

var contextType = reflect.TypeOf((*context.Context)(nil)).Elem()

// own says a parameter is the server's to give and not the window's: the
// context the call runs in, and the function it hands its parts to.
func own(t reflect.Type) bool { return t == contextType || t.Kind() == reflect.Func }

func (sc *serverConn) own(ctx context.Context, id uint64, t reflect.Type) reflect.Value {
	if t == contextType {
		return reflect.ValueOf(ctx)
	}
	return reflect.MakeFunc(t, func(args []reflect.Value) []reflect.Value {
		if b, err := json.Marshal(args[0].Interface()); err == nil {
			sc.send(mustEncode(frame{ID: id, Part: b}))
		}
		return nil
	})
}

func (sc *serverConn) begin(parent context.Context, id uint64) context.Context {
	ctx, cancel := context.WithCancel(parent)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.calls == nil {
		sc.calls = map[uint64]context.CancelFunc{}
	}
	sc.calls[id] = cancel
	return ctx
}

func (sc *serverConn) giveUp(id uint64) {
	sc.mu.Lock()
	cancel := sc.calls[id]
	delete(sc.calls, id)
	sc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Far is conn as it would be at a distance: what is written, and what comes,
// arrives oneWay later, in order, and as much at once as before. It counts what
// goes each way.
func Far(conn net.Conn, oneWay time.Duration) *FarConn {
	f := &FarConn{Conn: conn, oneWay: oneWay, in: make(chan parcel, 1<<14), out: make(chan parcel, 1<<14)}
	go func() {
		defer close(f.in)
		for {
			b := make([]byte, 32<<10)
			n, err := conn.Read(b)
			f.mu.Lock()
			f.Came += int64(n)
			f.mu.Unlock()
			f.in <- parcel{b[:n], time.Now().Add(oneWay), err}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for p := range f.out {
			time.Sleep(time.Until(p.at))
			if _, err := conn.Write(p.b); err != nil {
				return
			}
		}
	}()
	return f
}

type parcel struct {
	b   []byte
	at  time.Time
	err error
}

// FarConn is what Far gives.
type FarConn struct {
	net.Conn
	oneWay  time.Duration
	in, out chan parcel
	left    []byte
	mu      sync.Mutex
	// Came and Went are the octets that went each way.
	Came, Went int64
}

// Counts are the octets that came and went.
func (f *FarConn) Counts() (in, out int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Came, f.Went
}

func (f *FarConn) Read(b []byte) (int, error) {
	if len(f.left) == 0 {
		p, ok := <-f.in
		if !ok {
			return 0, net.ErrClosed
		}
		time.Sleep(time.Until(p.at))
		if p.err != nil {
			return 0, p.err
		}
		f.left = p.b
	}
	n := copy(b, f.left)
	f.left = f.left[n:]
	return n, nil
}

func (f *FarConn) Write(b []byte) (int, error) {
	f.mu.Lock()
	f.Went += int64(len(b))
	f.mu.Unlock()
	f.out <- parcel{b: append([]byte(nil), b...), at: time.Now().Add(f.oneWay)}
	return len(b), nil
}
