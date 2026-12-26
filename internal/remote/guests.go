package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"reflect"
	"slices"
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
	// Bounds says what a call of a method may ask of the server, and Few is a place for
	// each of the heavy ones they may have under way at once, on whatever connection.
	Bounds func(method string) Bounds
	Few    chan struct{}
	// Hears says what of an event reaches them: false for nothing of it, nil
	// for it as it is.
	Hears func(event string, data []any) (theirs []any, ok bool)
	// Greeting is what is said of them in the hello.
	Greeting any
	// Came is given what ends the connection, once what was asked before is answered,
	// and Left is called when it has ended.
	Came func(leave func())
	Left func()
}

// Bounds are what a call may ask of the server.
type Bounds struct {
	// Things is how many things what it is given may hold, 0 for mostThings.
	Things int
	// Heavy says that it reads, or answers, more than others do.
	Heavy bool
}

// Door lets people in.
type Door struct {
	// Enter says who somebody is by what they said first, from the Place they
	// are at and on this connection, or why they may not come in.
	Enter func(login json.RawMessage, from string, on net.Conn) (Guest, error)
	// Knows says that somebody let in before came from there: strangers, however many
	// places they come from, do not take the turn of those.
	Knows func(from string) bool
	// Beat is how often each side says that it is there, and Silence how long
	// one may be silent before it is taken for gone.
	Beat, Silence time.Duration
}

// loginTimeout is how long somebody has to say who they are.
var loginTimeout = 10 * time.Second

const (
	// maxLogin bounds what is read of somebody who has not said who they are,
	// and maxFrame what is read of somebody who has.
	maxLogin = 8 << 10 // what some providers have a browser come back with is long
	maxFrame = 32 << 20
	// maxAnswer bounds what a window reads of a server at once.
	maxAnswer = 256 << 20
	// maxWaiting is how many connections may be saying who they are at once, and
	// maxWaitingFrom how many of one address: each holds a descriptor and a
	// goroutine for loginTimeout, whoever it is. One more takes the place of one
	// that has said nothing, or saying nothing would be all it takes to keep
	// everybody out.
	maxWaiting     = 512
	maxWaitingFrom = 8
	// maxCalls is how many calls of one connection may be under way, maxAsked what they
	// weigh together, and maxUnread what may wait for it to be read. One call too many is
	// refused; a connection that asks and does not read is ended.
	maxCalls  = 2048
	maxAsked  = 64 << 20
	maxUnread = 300 << 20
	// maxRunning is how many of them run at once. The others wait, and a heavy one, by
	// what it does or by weighing heavyFrame, until less than fewUnread waits to be read.
	maxRunning = 256
	heavyFrame = 256 << 10
	fewUnread  = 8 << 20
	// maxParams is how many parameters a call may have, and mostThings how many lists,
	// objects and elements they may hold: a megabyte of empty objects is hundreds once
	// they are structures.
	maxParams  = 32
	mostThings = 100_000
	// maxDeep is how many lists and objects what a call is given may have one in
	// another. What is kept of it is read again with more around it, by others, and
	// their JSON decoder gives up on what is nested too deep: on all of it.
	maxDeep = 64
)

var (
	errDeep  = errors.New("this has too many things one in another")
	errMany  = errors.New("this has too many things in it")
	errLarge = errors.New("this is too long")
)

// bounded says whether raw, JSON or not, is nested deeper than maxDeep or holds more things
// than most, before anything is made of it.
func bounded(raw []byte, most int) error {
	depth, things, text := 0, 0, false
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case text && c == '\\':
			i++
		case c == '"':
			text = !text
		case text:
		case c == '[' || c == '{':
			if depth++; depth > maxDeep {
				return errDeep
			}
			things++
		case c == ']' || c == '}':
			depth--
		case c == ',':
			things++
		}
		if things > most {
			return errMany
		}
	}
	return nil
}

// NewGuarded is a server that lets people in through d, each answered by what
// Enter says answers them.
func NewGuarded(d Door, version string) *Server {
	s := newServer(version)
	s.door = &d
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

// comer is a connection that is not let in yet.
type comer struct {
	conn net.Conn
	from string
	// heard says that it has said who it is, which is being looked up, and known that it
	// comes from where somebody did before (Door.Knows).
	heard, known bool
}

// await gives a connection its place among those that are not let in yet, and nil when
// there is none: one that has said nothing gives its own, the oldest of those that come
// from where most of them do.
func (s *Server) await(conn net.Conn, from string) *comer {
	c := &comer{conn: conn, from: from, known: s.door.Knows != nil && s.door.Knows(from)}
	s.mu.Lock()
	defer s.mu.Unlock()
	of, strangers := map[string]int{}, 0
	for _, w := range s.waiting {
		if of[w.from]++; !w.known {
			strangers++
		}
	}
	if many := of[from] >= maxWaitingFrom; many || !c.known && strangers >= maxWaiting {
		at := -1
		for i, w := range s.waiting {
			if !w.heard && (many && w.from == from || !many && !w.known) && (at < 0 || of[w.from] > of[s.waiting[at].from]) {
				at = i
			}
		}
		if at < 0 {
			return nil
		}
		s.waiting[at].conn.Close()
		s.waiting = slices.Delete(s.waiting, at, at+1)
	}
	s.waiting = append(s.waiting, c)
	return c
}

func (s *Server) heard(c *comer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.heard = true
}

func (s *Server) awaited(c *comer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at := slices.Index(s.waiting, c); at >= 0 {
		s.waiting = slices.Delete(s.waiting, at, at+1)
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
	comes := s.await(c, Place(c.RemoteAddr()))
	if comes == nil {
		c.Close()
		return
	}
	g, dec, err := s.enter(comes)
	s.awaited(comes)
	if err != nil {
		c.Close()
		return
	}
	c = Watched(c, s.door.Silence)
	dec.follow(c)
	s.serve(c, dec, &g)
}

func (s *Server) enter(comes *comer) (Guest, *frames, error) {
	c := comes.conn
	_ = c.SetDeadline(time.Now().Add(loginTimeout))
	first := newFrames(c, maxLogin)
	first.asks = true
	f, err := first.next()
	if err == nil && f.Login == nil {
		err = errors.New("nobody said who they are")
	}
	if err != nil {
		return Guest{}, nil, err
	}
	s.heard(comes)
	g, err := s.door.Enter(f.Login, comes.from, c)
	if err != nil {
		_ = c.SetWriteDeadline(time.Now().Add(loginTimeout))
		var no frame
		no.fail(err)
		_, _ = c.Write(mustEncode(no))
		return Guest{}, nil, err
	}
	_ = c.SetDeadline(time.Time{})
	return g, first, nil
}

// frames reads frames, a line each, none longer than what it is held to. What a long one took
// is let go of once the next is asked for.
type frames struct {
	from io.Reader
	most int
	// asks says that they are what somebody asks, and hold no more parameters than a call
	// may have.
	asks bool
	// weighs is the size of the last one.
	weighs int64

	// has is what was read and not given yet, in what room is there for.
	has, room []byte
}

func newFrames(r io.Reader, most int) *frames { return &frames{from: r, most: most} }

// follow goes on reading from r, frames as long as those of somebody known.
func (f *frames) follow(r io.Reader) { f.from, f.most = r, maxFrame }

func (f *frames) next() (x frame, err error) {
	line, err := f.line()
	if err != nil {
		return x, err
	}
	f.weighs = int64(len(line))
	if f.asks && bytes.Count(line, comma) > maxParams && manyParams(line) {
		return x, errMany
	}
	return x, json.Unmarshal(line, &x)
}

// frameRoom is how much is read at a time, and kept from one frame to the next.
const frameRoom = 4 << 10

// line is the next one, good until the one after it is asked for.
func (f *frames) line() ([]byte, error) {
	if len(f.room) > frameRoom && len(f.has) < frameRoom {
		f.room = make([]byte, frameRoom)
		f.has = f.room[:copy(f.room, f.has)]
	}
	seen := 0
	for {
		if i := bytes.IndexByte(f.has[seen:], '\n'); i >= 0 {
			line := f.has[:seen+i]
			if f.has = f.has[seen+i+1:]; len(line) > f.most {
				return nil, errLarge
			}
			return line, nil
		}
		if seen = len(f.has); seen > f.most {
			return nil, errLarge
		}
		if len(f.has) == cap(f.has) || seen == 0 {
			if seen > 0 || f.room == nil {
				// What a window reads of its own service is held to nothing: most and more
				// is then past what an int holds.
				f.room = make([]byte, max(frameRoom, min(2*seen, max(f.most, f.most+frameRoom))))
			}
			f.has = f.room[:copy(f.room, f.has)]
		}
		n, err := f.from.Read(f.has[seen:cap(f.has)])
		if f.has = f.has[:seen+n]; n > 0 {
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) && seen > 0 {
				line := f.has
				f.has = nil
				return line, nil
			}
			return nil, err
		}
	}
}

var comma = []byte(",")

// manyParams says that what is directly in the lists of a frame is more than a call has
// parameters, each of which would be kept by itself.
func manyParams(line []byte) bool {
	depth, params, text := 0, 0, false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case text && c == '\\':
			i++
		case c == '"':
			text = !text
		case text:
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		case c == ',' && depth <= 2:
			if params++; params > 2*maxParams {
				return true
			}
		}
	}
	return false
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
	mu     sync.Mutex
	list   map[uint64]asked
	weighs int64
	// none is run once none is under way.
	none func()
}

// turn waits until a call may run, and gives what ends its turn: nil when there is nobody
// left to answer.
func (sc *serverConn) turn(ctx context.Context, f frame, weighs int64) func() {
	select {
	case sc.running <- struct{}{}:
	case <-ctx.Done():
		return nil
	}
	g := sc.guest
	if g == nil || g.Few == nil || weighs < heavyFrame && !(g.Bounds != nil && g.Bounds(f.Method).Heavy) {
		return func() { <-sc.running }
	}
	select {
	case g.Few <- struct{}{}:
	case <-ctx.Done():
		<-sc.running
		return nil
	}
	over := func() { <-g.Few; <-sc.running }
	if !sc.fewLeft(ctx.Done()) {
		over()
		return nil
	}
	// It has its place until most of what it is answered has been read: they would all be
	// kept at once otherwise.
	return func() { sc.fewLeft(nil); over() }
}

// fewLeft waits until not much is left to be read, and says whether it came to that.
func (sc *serverConn) fewLeft(stop <-chan struct{}) bool {
	for sc.unread.Load() > fewUnread {
		select {
		case <-time.After(20 * time.Millisecond):
		case <-stop:
			return false
		case <-sc.done:
			return false
		}
	}
	return true
}

type asked struct {
	cancel context.CancelFunc
	weighs int64
}

// begin counts one more, and refuses one too many.
func (c *calls) begin(parent context.Context, id uint64, weighs int64) (context.Context, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, twice := c.list[id]; twice || len(c.list) >= maxCalls || c.weighs+weighs > maxAsked {
		return nil, false
	}
	if c.list == nil {
		c.list = map[uint64]asked{}
	}
	ctx, cancel := context.WithCancel(parent)
	c.list[id] = asked{cancel, weighs}
	c.weighs += weighs
	return ctx, true
}

func (c *calls) cancel(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.list[id]; ok {
		a.cancel()
	}
}

func (c *calls) end(id uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.list[id]; ok {
		a.cancel()
		delete(c.list, id)
		c.weighs -= a.weighs
	}
	c.over()
}

func (c *calls) then(none func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.none = none
	c.over()
}

func (c *calls) over() {
	if len(c.list) == 0 && c.none != nil {
		c.none()
		c.none = nil
	}
}

// fail has a frame say an error: its code, when it has one, which a window says it by in the
// language of whoever reads it, and what else it has to say.
func (f *frame) fail(err error) {
	if f.Error = err.Error(); f.Error == "" {
		f.Error = "it failed without saying why"
	}
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		f.Code = coded.ErrorCode()
	}
	var says interface{ ErrorMore() any }
	if errors.As(err, &says) {
		f.More, _ = json.Marshal(says.ErrorMore())
	}
}
