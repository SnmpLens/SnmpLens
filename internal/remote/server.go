package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"SnmpLens/pkg/logs"
)

// eventQueue is how many frames a window may fall behind by before it is
// disconnected. Samples arrive once a poll round and a journalled event when
// it happens, so this is a window that stopped reading: a frozen one, which
// reconnects and reloads when it recovers. Waiting for it instead would hold
// up the engine that emits.
const eventQueue = 512

// errorType is the type of a method's trailing error result.
var errorType = reflect.TypeOf((*error)(nil)).Elem()

// Server answers the methods of a Host to the windows connected to it, and
// broadcasts what the host's engine emits to all of them. It is the engine's
// Emitter: hand it to the engine, and every window sees what a window in the
// same process would have.
type Server struct {
	methods map[string]reflect.Value
	hello   Hello
	// door is there when people say who they are, each answered by what is
	// theirs (guests.go).
	door *Door

	mu    sync.Mutex
	conns map[*serverConn]struct{}
	// waiting are those that are not let in yet, the oldest first.
	waiting   []*comer
	listeners map[net.Listener]struct{}
	closed    bool
	// done is closed by Close, to wake Serve from its wait between retries.
	done chan struct{}
}

// NewServer serves host's methods — those of the Host interface, and no other
// — reporting version in its hello.
func NewServer(host Host, version string) *Server {
	s := newServer(version)
	v := reflect.ValueOf(host)
	t := reflect.TypeOf((*Host)(nil)).Elem()
	for i := 0; i < t.NumMethod(); i++ {
		name := t.Method(i).Name
		s.methods[name] = v.MethodByName(name)
	}
	return s
}

// NewOf serves the exported methods of v to the processes of the same account: the window
// answers an AI agent's of what no supervision knows.
func NewOf(v any, version string) *Server {
	s := newServer(version)
	s.methods = methodsOf(v)
	return s
}

func newServer(version string) *Server {
	return &Server{
		methods:   map[string]reflect.Value{},
		hello:     Hello{Protocol: ProtocolVersion, Version: version, PID: os.Getpid(), Build: BuildID()},
		conns:     map[*serverConn]struct{}{},
		listeners: map[net.Listener]struct{}{},
		done:      make(chan struct{}),
	}
}

// How long Serve waits after a failed accept, doubling from the first.
const (
	acceptRetryMin = 100 * time.Millisecond
	acceptRetryMax = 30 * time.Second
)

// Serve accepts windows on l until l is closed or the server is.
func (s *Server) Serve(l net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		l.Close()
		return net.ErrClosed
	}
	s.listeners[l] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.listeners, l)
		s.mu.Unlock()
	}()

	// A failed accept is not the end of the listener — a named pipe reports an
	// instance it could not open and carries on. Giving up would leave the
	// service supervising with no window able to reach it until it restarts, so
	// it says why and tries again, less and less often.
	delay := acceptRetryMin
	for {
		c, err := l.Accept()
		if err == nil {
			delay = acceptRetryMin
			go s.ServeConn(c)
			continue
		}
		if errors.Is(err, net.ErrClosed) || s.isClosed() {
			return nil
		}
		logs.Warnf("remote: could not accept a window, retrying in %v: %v", delay, err)
		select {
		case <-time.After(delay):
		case <-s.done:
			return nil
		}
		if delay *= 2; delay > acceptRetryMax {
			delay = acceptRetryMax
		}
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// ServeConn talks to one window until it disconnects.
func (s *Server) ServeConn(c net.Conn) {
	if s.door != nil {
		s.greet(c)
		return
	}
	s.serve(c, newFrames(c, maxFrame), nil)
}

// serve answers a connection until it ends: g is who is there, nil for a window
// of the service.
func (s *Server) serve(c net.Conn, in *frames, g *Guest) {
	sc := newServerConn(c)
	sc.guest, sc.methods = g, s.methods
	hello := s.hello
	if g != nil {
		sc.methods = methodsOf(g.Serves)
		hello.Guest, _ = json.Marshal(g.Greeting)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The hello goes first, queued before the connection can receive any
	// event: a window expects it before anything else.
	sc.out <- mustEncode(frame{Hello: &hello})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		c.Close()
		return
	}
	s.conns[sc] = struct{}{}
	s.mu.Unlock()
	if g != nil && g.Came != nil {
		g.Came(sc.leave)
	}

	defer func() {
		sc.close()
		s.mu.Lock()
		delete(s.conns, sc)
		s.mu.Unlock()
		if g != nil && g.Left != nil {
			g.Left()
		}
	}()

	go sc.writeLoop()
	if s.door != nil {
		go sc.beatLoop(s.door.Beat)
	}

	for {
		f, err := in.next()
		if err != nil {
			return
		}
		if f.Cancel {
			sc.under.cancel(f.ID)
			continue
		}
		if f.Method == "" || f.ID == 0 {
			continue
		}
		call, ok := sc.under.begin(ctx, f.ID, in.weighs)
		if !ok {
			sc.send(mustEncode(frame{ID: f.ID, Error: "too many calls at once"}))
			continue
		}
		// Each call on its own goroutine: a long history query must not hold up
		// the counts the same window asks for meanwhile.
		go func(weighs int64) {
			defer sc.under.end(f.ID)
			if over := sc.turn(call, f, weighs); over != nil {
				defer over()
				sc.send(mustEncode(s.call(call, sc, f)))
			} else {
				sc.send(mustEncode(frame{ID: f.ID, Error: context.Canceled.Error()}))
			}
		}(in.weighs)
	}
}

// call runs one request and builds its response. A panic in the engine is
// answered as an error: one bad call must not take the supervision down.
func (s *Server) call(ctx context.Context, sc *serverConn, f frame) (resp frame) {
	resp.ID = f.ID
	var after func(error)
	defer func() {
		if after != nil {
			var err error
			if resp.Error != "" {
				err = &RemoteError{Message: resp.Error, Code: resp.Code, More: resp.More}
			}
			after(err)
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			logs.Errorf("remote: a call from a window panicked: %s: %v", f.Method, r)
			resp = frame{ID: f.ID, Error: fmt.Sprintf("%s failed in the service: %v", f.Method, r)}
		}
	}()

	m, ok := sc.methods[f.Method]
	if !ok {
		resp.Error, resp.Code = fmt.Sprintf("the service has no method %.100q", f.Method), NoMethod
		return resp
	}
	if sc.guest != nil {
		most := mostThings
		if sc.guest.Bounds != nil {
			most = cmp.Or(sc.guest.Bounds(f.Method).Things, most)
		}
		for _, p := range f.Params {
			if err := bounded(p, most); err != nil {
				resp.Error = err.Error()
				return resp
			}
		}
	}
	if sc.guest != nil && sc.guest.Before != nil {
		var err error
		if after, err = sc.guest.Before(f.Method, f.Params); err != nil {
			resp.fail(err)
			return resp
		}
	}
	mt := m.Type()
	params, wants := f.Params, 0
	for i := range mt.NumIn() {
		if !own(mt.In(i)) {
			wants++
		}
	}
	if len(params) != wants {
		resp.Error = fmt.Sprintf("%s takes %d parameters, not %d", f.Method, wants, len(params))
		return resp
	}
	args := make([]reflect.Value, mt.NumIn())
	for i := range args {
		if own(mt.In(i)) {
			args[i] = sc.own(ctx, f.ID, mt.In(i))
			continue
		}
		p := reflect.New(mt.In(i))
		raw := params[0]
		params = params[1:]
		if err := json.Unmarshal(raw, p.Interface()); err != nil {
			resp.Error = fmt.Sprintf("%s: parameter %d: %v", f.Method, i+1, err)
			return resp
		}
		args[i] = p.Elem()
	}

	out := m.Call(args)
	for i, v := range out {
		if i == len(out)-1 && mt.Out(i) == errorType {
			if !v.IsNil() {
				resp.fail(v.Interface().(error))
			}
			break
		}
		data, err := json.Marshal(v.Interface())
		if err != nil {
			resp.Error = fmt.Sprintf("%s: result %d: %v", f.Method, i+1, err)
			resp.Result = nil
			return resp
		}
		resp.Result = append(resp.Result, data)
	}
	return resp
}

// Emit broadcasts an event to every connected window. It never waits for one:
// a window too far behind is disconnected instead.
func (s *Server) Emit(name string, data ...interface{}) {
	s.mu.Lock()
	if len(s.conns) == 0 {
		s.mu.Unlock()
		return
	}
	conns := make([]*serverConn, 0, len(s.conns))
	for sc := range s.conns {
		conns = append(conns, sc)
	}
	s.mu.Unlock()

	var whole []byte // what most of them are sent, encoded once
	for _, sc := range conns {
		var theirs []any
		if sc.guest != nil && sc.guest.Hears != nil {
			var ok bool
			if theirs, ok = sc.guest.Hears(name, data); !ok {
				continue
			}
		}
		b, err := whole, error(nil)
		switch {
		case theirs != nil:
			b, err = encodeEvent(name, theirs)
		case whole == nil:
			b, err = encodeEvent(name, data)
			whole = b
		}
		if err != nil {
			logs.Warnf("remote: cannot send %s to the windows: %v", name, err)
			return
		}
		if !sc.offer(b) {
			logs.Warnf("remote: a window stopped reading at %s; disconnecting it", name)
			sc.close()
		}
	}
}

func encodeEvent(name string, data []any) ([]byte, error) {
	f := frame{Event: name}
	for _, d := range data {
		raw, err := json.Marshal(d)
		if err != nil {
			return nil, err
		}
		f.Data = append(f.Data, raw)
	}
	return mustEncode(f), nil
}

// Windows is how many windows are connected.
func (s *Server) Windows() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// Close stops accepting and disconnects every window.
func (s *Server) Close() {
	s.mu.Lock()
	if !s.closed {
		close(s.done)
	}
	s.closed = true
	listeners, conns := s.listeners, s.conns
	s.listeners = map[net.Listener]struct{}{}
	s.conns = map[*serverConn]struct{}{}
	s.mu.Unlock()
	for l := range listeners {
		l.Close()
	}
	for sc := range conns {
		sc.close()
	}
}

// serverConn is one window's connection. Everything sent to it goes through one
// writer, so frames never interleave.
type serverConn struct {
	c       net.Conn
	guest   *Guest
	methods map[string]reflect.Value
	under   calls

	running chan struct{}
	out     chan []byte
	unread  atomic.Int64
	done    chan struct{}
	once    sync.Once
}

func newServerConn(c net.Conn) *serverConn {
	return &serverConn{c: c, running: make(chan struct{}, maxRunning), out: make(chan []byte, eventQueue), done: make(chan struct{})}
}

func (sc *serverConn) writeLoop() {
	for {
		select {
		case b := <-sc.out:
			if b == nil {
				sc.close()
				return
			}
			if _, err := sc.c.Write(b); err != nil {
				sc.close()
				return
			}
			sc.unread.Add(-int64(len(b)))
		case <-sc.done:
			return
		}
	}
}

// send queues a response, waiting for room: a window gets every answer it asked
// for, or none because it went away.
func (sc *serverConn) send(b []byte) bool {
	if sc.unread.Add(int64(len(b))) > maxUnread {
		sc.close()
		return false
	}
	select {
	case sc.out <- b:
		return true
	case <-sc.done:
		return false
	}
}

// offer queues an event if there is room.
func (sc *serverConn) offer(b []byte) bool {
	if sc.unread.Add(int64(len(b))) > maxUnread {
		return false
	}
	select {
	case sc.out <- b:
		return true
	case <-sc.done:
		return true
	default:
		return false
	}
}

func (sc *serverConn) close() {
	sc.once.Do(func() {
		close(sc.done)
		sc.c.Close()
	})
}

// leaveWithin is how long somebody whose connection is ended has what they asked before
// answered.
const leaveWithin = time.Second

// leave ends the connection once what was asked before has been answered: whoever signs
// out, or changes what they may do, is told that it is done.
func (sc *serverConn) leave() {
	time.AfterFunc(leaveWithin, sc.close)
	sc.under.then(func() { go sc.send(nil) })
}

// mustEncode writes a frame as one line. Frames are built from values that
// already marshalled, so this cannot fail.
func mustEncode(f frame) []byte {
	b, err := json.Marshal(f)
	if err != nil {
		panic(fmt.Sprintf("remote: encode frame: %v", err))
	}
	return append(b, '\n')
}
