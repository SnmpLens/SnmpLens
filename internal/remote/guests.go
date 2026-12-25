package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"reflect"
	"sync"
	"time"
)

// What a server several people connect to needs beyond a service one account
// drives (design/server.md): somebody who says who they are before anything is
// read of them, answered by what is theirs alone; calls that say where they are
// and may be given up; and a connection known to be dead. A service's window
// says no login, and none of this concerns it.

// Guest is somebody connected, and what answers them.
type Guest struct {
	// Serves answers their calls: its exported methods and no other.
	Serves any
	// Before is asked before each call, and refuses it with an error. What it
	// gives, when it gives something, is told how the call ended.
	Before func(method string, params []json.RawMessage) (after func(error), err error)
	// Hears says what of an event reaches them: false for nothing of it, nil
	// for it as it is.
	Hears func(event string, data []any) (theirs []any, ok bool)
	// Greeting is what is said of them in the hello.
	Greeting any
	// Came is given what ends the connection, and Left is called when it has
	// ended.
	Came func(leave func())
	Left func()
}

// Door lets people in.
type Door struct {
	// Enter says who somebody is by what they said first, from the Place they
	// are at, or why they may not come in.
	Enter func(login json.RawMessage, from string) (Guest, error)
	// Beat is how often each side says that it is there, and Silence how long
	// one may be silent before it is taken for gone.
	Beat, Silence time.Duration
}

// loginTimeout is how long somebody has to say who they are.
var loginTimeout = 10 * time.Second

const (
	// maxLogin bounds what is read of somebody who has not said who they are,
	// and maxFrame what is read of somebody who has.
	maxLogin = 4 << 10
	maxFrame = 32 << 20
	// maxWaiting is how many connections may be saying who they are at once, and
	// maxWaitingFrom how many of one address: each holds a descriptor and a
	// goroutine for loginTimeout, whoever it is.
	maxWaiting     = 128
	maxWaitingFrom = 8
	// maxCalls is how many calls of one connection may be under way.
	maxCalls = 2048
)

// NewGuarded is a server that lets people in through d, each answered by what
// Enter says answers them.
func NewGuarded(d Door, version string) *Server {
	s := newServer(version)
	s.door, s.waiting = &d, map[string]int{}
	return s
}

func sayLogin(conn net.Conn, login any) error {
	raw, err := json.Marshal(login)
	if err != nil {
		return err
	}
	_, err = conn.Write(mustEncode(frame{Login: raw}))
	return err
}

// await counts a connection that has not said who it is yet, and refuses one too
// many.
func (s *Server) await(from string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, k := range s.waiting {
		n += k
	}
	if n >= maxWaiting || s.waiting[from] >= maxWaitingFrom {
		return false
	}
	s.waiting[from]++
	return true
}

func (s *Server) awaited(from string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting[from]--; s.waiting[from] <= 0 {
		delete(s.waiting, from)
	}
}

// Place is where a connection comes from, as whoever is there cannot change it: its
// address, or the network of it for IPv6, where one computer has all of them.
func Place(a net.Addr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if ip = ip.Unmap().WithZone(""); ip.Is4() || ip.IsLoopback() {
		return ip.String()
	}
	net, _ := ip.Prefix(64)
	return net.String()
}

// greet hears who is there and answers them until they leave.
func (s *Server) greet(c net.Conn) {
	from := Place(c.RemoteAddr())
	if !s.await(from) {
		c.Close()
		return
	}
	g, dec, err := s.enter(c)
	s.awaited(from)
	if err != nil {
		c.Close()
		return
	}
	c = Watched(c, s.door.Silence)
	dec.follow(c)
	s.serve(c, dec, &g)
}

func (s *Server) enter(c net.Conn) (Guest, *frames, error) {
	_ = c.SetDeadline(time.Now().Add(loginTimeout))
	first := newFrames(c, maxLogin)
	f, err := first.next()
	if err == nil && f.Login == nil {
		err = errors.New("nobody said who they are")
	}
	if err != nil {
		return Guest{}, nil, err
	}
	g, err := s.door.Enter(f.Login, Place(c.RemoteAddr()))
	if err != nil {
		_ = c.SetWriteDeadline(time.Now().Add(loginTimeout))
		_, _ = c.Write(mustEncode(frame{Error: err.Error(), Code: codeOf(err)}))
		return Guest{}, nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return g, first, nil
}

// frames reads frames, none larger than what it is held to.
type frames struct {
	in  *io.LimitedReader
	max int64
	dec *json.Decoder
}

func newFrames(r io.Reader, most int64) *frames {
	f := &frames{in: &io.LimitedReader{R: r, N: most}, max: most}
	f.dec = json.NewDecoder(f.in)
	return f
}

// follow goes on reading from r, frames as large as those of somebody known.
func (f *frames) follow(r io.Reader) { f.in.R, f.max, f.in.N = r, maxFrame, maxFrame }

func (f *frames) next() (frame, error) {
	var x frame
	err := f.dec.Decode(&x)
	f.in.N = f.max
	return x, err
}

// Watched is conn, ended when nothing is read of it for silence, or when what is
// written waits as long: TCP alone may take a quarter of an hour to say that the
// other end is gone, and says nothing at all while nothing is sent.
func Watched(conn net.Conn, silence time.Duration) net.Conn { return watched{conn, silence} }

type watched struct {
	net.Conn
	silence time.Duration
}

func (w watched) Read(b []byte) (int, error) {
	if err := w.SetReadDeadline(time.Now().Add(w.silence)); err != nil {
		return 0, err
	}
	return w.Conn.Read(b)
}

// Write goes a piece at a time: megabytes over a slow line take longer than any
// silence, and are none.
func (w watched) Write(b []byte) (n int, err error) {
	for first := true; first || len(b) > 0; first = false {
		if err := w.SetWriteDeadline(time.Now().Add(w.silence)); err != nil {
			return n, err
		}
		k, err := w.Conn.Write(b[:min(len(b), 64<<10)])
		n += k
		if err != nil {
			return n, err
		}
		b = b[k:]
	}
	return n, nil
}

// beat is a frame that says nothing but that its sender is there.
var beat = []byte("{}\n")

// Beat has c say that it is there every so often, until it is closed.
func (c *Client) Beat(every time.Duration) {
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if c.write(frame{}) != nil {
					return
				}
			case <-c.done:
				return
			}
		}
	}()
}

func (sc *serverConn) beatLoop(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			sc.offer(beat) // one that has things waiting says more by them
		case <-sc.done:
			return
		}
	}
}

// methodsOf are the exported methods of v, by name.
func methodsOf(v any) map[string]reflect.Value {
	x := reflect.ValueOf(v)
	out := make(map[string]reflect.Value, x.NumMethod())
	for i := range x.NumMethod() {
		out[x.Type().Method(i).Name] = x.Method(i)
	}
	return out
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

// calls are what a connection asked and has no answer to yet.
type calls struct {
	mu   sync.Mutex
	list map[uint64]context.CancelFunc
}

// begin counts one more, and refuses one too many.
func (c *calls) begin(parent context.Context, id uint64) (context.Context, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, twice := c.list[id]; twice || len(c.list) >= maxCalls {
		return nil, false
	}
	if c.list == nil {
		c.list = map[uint64]context.CancelFunc{}
	}
	ctx, cancel := context.WithCancel(parent)
	c.list[id] = cancel
	return ctx, true
}

func (c *calls) cancel(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cancel := c.list[id]; cancel != nil {
		cancel()
	}
}

func (c *calls) end(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cancel := c.list[id]; cancel != nil {
		cancel()
		delete(c.list, id)
	}
}

// codeOf is the code of an error that has one: what a window says it by, in the
// language of whoever reads it.
func codeOf(err error) string {
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		return coded.ErrorCode()
	}
	return ""
}
