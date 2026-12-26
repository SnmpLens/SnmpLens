package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"sync"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/logs"
)

// helloTimeout bounds the wait for the service's first frame. A service that
// accepts and then says nothing is not one this window can use. A server for
// several people is waited for longer: it has a password to work out first, and
// others' before it.
const (
	helloTimeout = 5 * time.Second
	joinTimeout  = 30 * time.Second
)

// Client drives a service's engine. It satisfies Host, and so Backend: the
// generated methods in client_gen.go turn each call into a request and wait for
// its answer.
//
// A method with no error result cannot report a lost connection; it returns its
// zero value, and Done says why soon enough — the window watches it and goes
// back to its own engine.
type Client struct {
	conn    net.Conn
	hello   Hello
	onEvent func(name string, data []json.RawMessage)

	writeMu sync.Mutex

	// events holds what the service broadcast until onEvent takes it.
	events chan frame

	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]chan frame
	// parts are what the calls under way take of what they are given.
	parts map[uint64]func(json.RawMessage)
	err   error
	done  chan struct{}

	// say gives the error a refusal is told by, and lost the one of a call made
	// once the connection is gone: Join's.
	say  func(code, message string, more json.RawMessage) error
	lost error
	// most is how long what is sent may be, zero for as long as it is: a server
	// for several people hangs up on whoever sends more.
	most int
}

// NewClient takes over conn, reads the service's hello and checks it against
// this build: the version must match exactly, since the two are one
// executable. An empty version accepts any, for tests.
//
// onEvent receives what the service broadcasts, in order, on a goroutine of its
// own, so that it may call the client: the answer is read meanwhile. A handler
// that falls eventQueue events behind loses the connection, as on the
// service's side.
func NewClient(conn net.Conn, version string, onEvent func(name string, data []json.RawMessage)) (*Client, error) {
	return newClient(conn, version, helloTimeout, math.MaxInt64, onEvent, nil, ErrClosed)
}

// Join is NewClient for a server several people come to, told who is there: any
// version of it is accepted, and what it says of whoever it let in is in the
// hello. say gives the error a refusal is told by, and lost is what a call gives
// once the connection is gone.
func Join(conn net.Conn, login any, onEvent func(name string, data []json.RawMessage), say func(code, message string, more json.RawMessage) error, lost error) (*Client, error) {
	if err := sayLogin(conn, login); err != nil {
		conn.Close()
		return nil, err
	}
	c, err := newClient(conn, "", joinTimeout, maxAnswer, onEvent, say, lost)
	if err != nil {
		return nil, err
	}
	c.most = maxFrame
	return c, nil
}

// Gone is a client whose connection is lost already: each call of it fails at
// once, with lost.
func Gone(lost error) *Client {
	c := &Client{err: lost, lost: lost, done: make(chan struct{})}
	close(c.done)
	return c
}

func newClient(conn net.Conn, version string, wait time.Duration, most int, onEvent func(name string, data []json.RawMessage), say func(code, message string, more json.RawMessage) error, lost error) (*Client, error) {
	in := newFrames(conn, most)
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	f, err := in.next()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("the service did not introduce itself: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	if f.Error != "" {
		// A server for several people that does not let them in.
		conn.Close()
		return nil, refusal(f, say)
	}
	if f.Hello == nil {
		conn.Close()
		return nil, errors.New("the service did not introduce itself")
	}
	h := *f.Hello
	if h.Protocol != ProtocolVersion || (version != "" && h.Version != version) {
		conn.Close()
		return nil, &VersionError{Service: h.Version, Window: version, ServiceProtocol: h.Protocol, WindowProtocol: ProtocolVersion}
	}
	// Two unversioned builds share a name, not their code: a window built today
	// would drive a service built last week, and call methods it does not have.
	if version == devVersion && h.Build != BuildID() {
		conn.Close()
		return nil, &VersionError{
			Service: h.Version + " (" + shortBuild(h.Build) + ")", Window: version + " (" + shortBuild(BuildID()) + ")",
			ServiceProtocol: h.Protocol, WindowProtocol: ProtocolVersion,
		}
	}

	c := &Client{
		conn:    conn,
		hello:   h,
		onEvent: onEvent,
		pending: map[uint64]chan frame{},
		parts:   map[uint64]func(json.RawMessage){},
		done:    make(chan struct{}),
		say:     say,
		lost:    lost,
	}
	if onEvent != nil {
		c.events = make(chan frame, eventQueue)
		go c.eventLoop()
	}
	go c.readLoop(in)
	return c, nil
}

// Hello is what the service said about itself.
func (c *Client) Hello() Hello { return c.hello }

// Done is closed when the connection is lost or closed.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is why the connection ended, once Done is closed.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close disconnects.
func (c *Client) Close() { c.shutdown(ErrClosed) }

func (c *Client) shutdown(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	close(c.done)
	c.mu.Unlock()
	c.conn.Close()
}

func (c *Client) readLoop(in *frames) {
	for {
		f, err := in.next()
		if err != nil {
			c.shutdown(fmt.Errorf("%w: %v", ErrClosed, err))
			return
		}
		if f.Event != "" {
			if c.events == nil {
				continue
			}
			select {
			case c.events <- f:
			default:
				c.shutdown(fmt.Errorf("%w: the window fell too far behind the service's events", ErrClosed))
				return
			}
			continue
		}
		c.mu.Lock()
		if f.Part != nil {
			take := c.parts[f.ID]
			c.mu.Unlock()
			if take != nil {
				take(f.Part)
			}
			continue
		}
		ch, ok := c.pending[f.ID]
		delete(c.pending, f.ID)
		delete(c.parts, f.ID)
		c.mu.Unlock()
		if ok {
			ch <- f
		}
	}
}

// eventLoop hands the service's events to onEvent, in the order they came.
// Those still queued when the connection ends are dropped: the window reloads
// from whichever engine it drives next.
func (c *Client) eventLoop() {
	for {
		select {
		case f := <-c.events:
			c.onEvent(f.Event, f.Data)
		case <-c.done:
			return
		}
	}
}

// call sends a request and decodes the answer into results, which point at the
// method's non-error results in order.
func (c *Client) call(method string, params []any, results ...any) error {
	return c.Call(context.Background(), nil, method, params, results...)
}

// Call is call for a method that may be given up, and that gives part of what it
// finds as it finds it: take is told each, on the goroutine that reads the
// connection, so it hands it over and does nothing else.
func (c *Client) Call(ctx context.Context, take func(json.RawMessage), method string, params []any, results ...any) error {
	raw := make([]json.RawMessage, len(params))
	for i, p := range params {
		b, err := json.Marshal(p)
		if err != nil {
			return fmt.Errorf("%s: parameter %d: %w", method, i+1, err)
		}
		raw[i] = b
	}

	ch := make(chan frame, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return c.lost
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = ch
	if take != nil {
		c.parts[id] = take
	}
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		delete(c.parts, id)
		c.mu.Unlock()
	}
	if err := c.write(frame{ID: id, Method: method, Params: raw}); err != nil {
		forget()
		return err
	}

	var f frame
	select {
	case f = <-ch:
	case <-c.done:
		select {
		case f = <-ch: // the answer came first
		default:
			return c.lost
		}
	case <-ctx.Done():
		forget()
		_ = c.write(frame{ID: id, Cancel: true})
		return ctx.Err()
	}
	if f.Error != "" {
		return refusal(f, c.say)
	}
	for i, r := range results {
		if i >= len(f.Result) {
			break
		}
		if err := json.Unmarshal(f.Result[i], r); err != nil {
			return fmt.Errorf("%s: result %d: %w", method, i+1, err)
		}
	}
	return nil
}

func (c *Client) write(f frame) error {
	b, err := json.Marshal(f)
	if err == nil && c.most > 0 && len(b) >= c.most {
		return fmt.Errorf("%s: this is %d MB, more than the server takes at once", f.Method, len(b)>>20)
	}
	if err == nil {
		c.writeMu.Lock()
		_, err = c.conn.Write(append(b, '\n'))
		c.writeMu.Unlock()
	}
	if err != nil {
		c.shutdown(fmt.Errorf("%w: %v", ErrClosed, err))
		return c.lost
	}
	return nil
}

// refusal is the error an answer says.
func refusal(f frame, say func(code, message string, more json.RawMessage) error) error {
	if say != nil && f.Code != "" {
		if err := say(f.Code, f.Error, f.More); err != nil {
			return err
		}
	}
	return &RemoteError{Message: f.Error, Code: f.Code, More: f.More}
}

// logLost records a failed call whose method cannot return the error. The lost
// connection itself is reported once, by whoever watches Done.
func (c *Client) logLost(method string, err error) {
	if err != nil && !errors.Is(err, c.lost) {
		logs.Warnf("remote: a call to the service failed: %s: %v", method, err)
	}
}

// The in-process engine answers everything a service does, a Client asks for
// all of it, and a Switch forwards the window's part.
var (
	_ Host = (*engine.Engine)(nil)
	_ Host = (*Client)(nil)
	_ Host = (*Switch)(nil)
)
