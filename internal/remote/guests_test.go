package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

type coded struct{ code string }

func (c coded) Error() string     { return "refused: " + c.code }
func (c coded) ErrorCode() string { return c.code }

var errAway = errors.New("away")

// desk is what answers one person.
type desk struct {
	name    string
	stopped chan struct{}
}

func (d desk) WhoAmI() string { return d.name }

func (d desk) Count(ctx context.Context, upTo int, part func(int)) error {
	for i := range upTo {
		part(i)
	}
	<-ctx.Done()
	close(d.stopped)
	return ctx.Err()
}

// hall is a server people come in by name.
func hall(t *testing.T, d Door) (addr string, srv *Server) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if d.Beat == 0 {
		d.Beat, d.Silence = time.Second, time.Minute
	}
	srv = NewGuarded(d, "v1")
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(srv.Close)
	return l.Addr().String(), srv
}

func come(t *testing.T, addr, name string, onEvent func(string, []json.RawMessage)) (*Client, error) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Join(conn, name, onEvent, nil, errAway)
	if err == nil {
		t.Cleanup(c.Close)
	}
	return c, err
}

func nameOf(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// Each person is let in by name, answered by what is theirs alone, refused what
// they may not call by a code, and told what they are to hear.
func TestEachPersonIsAnsweredByTheirOwn(t *testing.T) {
	var mu sync.Mutex
	ended := map[string]error{}
	left := make(chan string, 4)
	addr, srv := hall(t, Door{Enter: func(raw json.RawMessage, _ string, _ net.Conn) (Guest, error) {
		name := nameOf(raw)
		if name == "mallory" {
			return Guest{}, coded{"stranger"}
		}
		return Guest{
			Serves: desk{name: name}, Greeting: "hello " + name,
			Before: func(method string, params []json.RawMessage) (func(error), error) {
				if name == "bob" {
					return nil, fmt.Errorf("%s: %w", method, coded{"notYours"})
				}
				return func(err error) {
					mu.Lock()
					defer mu.Unlock()
					ended[method] = err
				}, nil
			},
			Hears: func(event string, data []any) ([]any, bool) {
				if event == "secret" {
					return nil, name == "alice"
				}
				if name == "bob" {
					return []any{"cut for bob"}, true
				}
				return nil, true
			},
			Left: func() { left <- name },
		}, nil
	}})

	if _, err := come(t, addr, "mallory", nil); !errors.Is(err, coded{"stranger"}) || errors.Is(err, coded{"notYours"}) {
		t.Errorf("mallory: %v", err)
	}
	heard := make(chan string, 8)
	hears := func(who string) func(string, []json.RawMessage) {
		return func(name string, data []json.RawMessage) { heard <- who + " " + name + " " + nameOf(data[0]) }
	}
	alice, err := come(t, addr, "alice", hears("alice"))
	if err != nil {
		t.Fatal(err)
	}
	bob, err := come(t, addr, "bob", hears("bob"))
	if err != nil {
		t.Fatal(err)
	}
	if got := nameOf(alice.Hello().Guest); got != "hello alice" {
		t.Errorf("alice is greeted %q", got)
	}
	var who string
	if err := alice.Call(t.Context(), nil, "WhoAmI", nil, &who); err != nil || who != "alice" {
		t.Errorf("alice is %q, %v", who, err)
	}
	if err := bob.Call(t.Context(), nil, "WhoAmI", nil, &who); !errors.Is(err, coded{"notYours"}) {
		t.Errorf("bob may call: %v", err)
	}
	// Nothing of the supervision is answered but by what is given.
	if err := alice.MonitorStart("x"); err == nil || !strings.Contains(err.Error(), "no method") {
		t.Errorf("a method nobody gave: %v", err)
	}
	mu.Lock()
	if err, ok := ended["WhoAmI"]; !ok || err != nil {
		t.Errorf("the end of a call: %v, %v", err, ok)
	}
	mu.Unlock()

	srv.Emit("secret", "x")
	srv.Emit("news", "whole")
	got := map[string]bool{}
	for range 3 {
		select {
		case s := <-heard:
			got[s] = true
		case <-time.After(30 * time.Second):
			t.Fatalf("heard only %v", got)
		}
	}
	for _, want := range []string{"alice secret x", "alice news whole", "bob news cut for bob"} {
		if !got[want] {
			t.Errorf("%q was not heard: %v", want, got)
		}
	}
	bob.Close()
	if name := <-left; name != "bob" {
		t.Errorf("%s left", name)
	}
}

// A call that is given up is stopped where it runs, and says what it had found.
func TestACallIsFollowedAndGivenUp(t *testing.T) {
	stopped := make(chan struct{})
	addr, _ := hall(t, Door{Enter: func(json.RawMessage, string, net.Conn) (Guest, error) {
		return Guest{Serves: desk{stopped: stopped}}, nil
	}})
	c, err := come(t, addr, "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	n := 0
	err = c.Call(ctx, func(json.RawMessage) {
		if n++; n == 3 {
			cancel()
		}
	}, "Count", []any{3})
	if !errors.Is(err, context.Canceled) || n != 3 {
		t.Errorf("%d parts, %v", n, err)
	}
	select {
	case <-stopped:
	case <-time.After(30 * time.Second):
		t.Error("it goes on where it runs")
	}
}

// Somebody who says nothing, too much, or comes too many at once holds nothing.
func TestAStrangerHoldsNothing(t *testing.T) {
	was := loginTimeout
	loginTimeout = time.Second
	t.Cleanup(func() { loginTimeout = was })
	addr, srv := hall(t, Door{Enter: func(json.RawMessage, string, net.Conn) (Guest, error) { return Guest{Serves: desk{}}, nil }})
	dial := func(first string) net.Conn {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		_, _ = io.WriteString(conn, first)
		return conn
	}
	closed := func(conn net.Conn, within time.Duration) bool {
		_ = conn.SetReadDeadline(time.Now().Add(within))
		_, err := bufio.NewReader(conn).ReadByte()
		var timeout net.Error
		return err != nil && !(errors.As(err, &timeout) && timeout.Timeout())
	}
	if !closed(dial(`{"login":"`+strings.Repeat("x", maxLogin)), 900*time.Millisecond) {
		t.Error("one that says too much is still read")
	}
	if !closed(dial(`{"id":1,"method":"WhoAmI"}`+"\n"), 900*time.Millisecond) {
		t.Error("one that calls before saying who it is is answered")
	}
	first := time.Now()
	held := func() int {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return len(srv.waiting)
	}
	var waiting []net.Conn
	for i := range maxWaitingFrom {
		waiting = append(waiting, dial(""))
		for end := time.Now().Add(30 * time.Second); held() <= i && time.Now().Before(end); time.Sleep(time.Millisecond) {
		}
	}
	// Whoever does say who they are comes in all the same, in the place of the oldest.
	if _, err := come(t, addr, "alice", nil); err != nil {
		t.Errorf("eight that say nothing keep everybody out: %v", err)
	}
	if !closed(waiting[0], 500*time.Millisecond) && time.Since(first) < loginTimeout {
		t.Error("the oldest keeps its place")
	}
	if n := held(); n > maxWaitingFrom {
		t.Errorf("%d of one address are waited for", n)
	}
	for _, conn := range waiting {
		if !closed(conn, 5*time.Second) {
			t.Error("one that says nothing is waited for")
		}
	}
	if n := held(); n != 0 {
		t.Errorf("%d are still waited for", n)
	}
}

// Those that say nothing give their places, from where most of them come, and those
// whose password is being looked up keep theirs.
func TestWhoGivesTheirPlace(t *testing.T) {
	s := NewGuarded(Door{}, "")
	of := map[net.Conn]string{}
	comes := func(from string, heard bool) *comer {
		mine, _ := net.Pipe()
		t.Cleanup(func() { mine.Close() })
		of[mine] = from
		c := s.await(mine, from)
		if c != nil && heard {
			s.heard(c)
		}
		return c
	}
	first := comes("a", true)
	second := comes("a", false)
	for range maxWaitingFrom - 2 {
		comes("a", false)
	}
	third := comes("a", false)
	if third == nil || slices.Contains(s.waiting, second) || !slices.Contains(s.waiting, first) || len(s.waiting) != maxWaitingFrom {
		t.Fatalf("a ninth of one address: %v, %d waited for", third != nil, len(s.waiting))
	}
	for i := 0; len(s.waiting) < maxWaiting; i++ {
		comes(fmt.Sprint(i), false)
	}
	if comes("somebody", false) == nil || len(s.waiting) != maxWaiting {
		t.Fatal("somebody from an address of their own finds no place")
	}
	n := map[string]int{}
	for _, w := range s.waiting {
		n[w.from]++
	}
	if n["a"] != maxWaitingFrom-1 || n["0"] != 1 {
		t.Errorf("it is not one from where most come that gives its place: %v", n)
	}
	for _, w := range s.waiting {
		w.heard = true
	}
	if comes("somebody else", false) != nil {
		t.Error("one that is being looked up gives its place")
	}
	// Strangers are no matter to those who come from where somebody did before.
	s.door.Knows = func(from string) bool { return from == "home" }
	theirs := comes("home", false)
	s.waiting[1].heard = false
	if comes("yet another", false) == nil || theirs == nil || !slices.Contains(s.waiting, theirs) || len(s.waiting) != maxWaiting+1 {
		t.Error("somebody who came before gives their place to a stranger")
	}
	for range maxWaitingFrom {
		comes("home", false)
	}
	if n := len(s.waiting); n != maxWaiting+maxWaitingFrom {
		t.Errorf("%d are waited for", n)
	}
	s.awaited(first)
	if s.awaited(second); len(s.waiting) != maxWaiting+maxWaitingFrom-1 {
		t.Errorf("%d are waited for", len(s.waiting))
	}
}

// A connection whose other end is gone without a word is ended, and one that is
// only quiet is not.
func TestASilentConnectionEnds(t *testing.T) {
	left := make(chan string, 2)
	addr, _ := hall(t, Door{Beat: 50 * time.Millisecond, Silence: time.Second, Enter: func(raw json.RawMessage, _ string, _ net.Conn) (Guest, error) {
		return Guest{Serves: desk{name: nameOf(raw)}, Left: func() { left <- nameOf(raw) }}, nil
	}})
	quiet, err := come(t, addr, "quiet", nil)
	if err != nil {
		t.Fatal(err)
	}
	quiet.Beat(50 * time.Millisecond)
	if _, err := come(t, addr, "gone", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case name := <-left:
		if name != "gone" {
			t.Errorf("%s was ended", name)
		}
	case <-time.After(30 * time.Second):
		t.Error("one that is gone is kept")
	}
	var who string
	if err := quiet.Call(t.Context(), nil, "WhoAmI", nil, &who); err != nil || who != "quiet" {
		t.Errorf("the quiet one: %q, %v", who, err)
	}
}

// A frame is held to a size whoever sends it, each one anew.
func TestAFrameIsHeldToASize(t *testing.T) {
	in := newFrames(strings.NewReader(strings.Repeat(`{"id":1}`+"\n", 40)+`{"method":"`+strings.Repeat("x", 100)+`"}`), 64)
	for i := range 40 {
		if f, err := in.next(); err != nil || f.ID != 1 {
			t.Fatalf("frame %d: %+v, %v", i, f, err)
		}
	}
	if _, err := in.next(); err == nil {
		t.Error("one past the size was read")
	}
}

// What a connection has the server hold is bounded: what it asks at once, by its weight, and
// what it does not read of what it is sent.
func TestWhatAConnectionHoldsIsBounded(t *testing.T) {
	in := newFrames(strings.NewReader(`{"id":1}`+"\n"+`{"id":2,"method":"Long"}`+"\n"), 64)
	for _, want := range []int64{8, 24} {
		if _, err := in.next(); err != nil || in.weighs != want {
			t.Errorf("a frame weighs %d, not %d: %v", in.weighs, want, err)
		}
	}

	var c calls
	begins := func(id uint64, weighs int64) bool { _, ok := c.begin(t.Context(), id, weighs); return ok }
	if !begins(1, maxAsked-10) || !begins(2, 10) || begins(3, 1) {
		t.Error("what is asked at once is not held to its weight")
	}
	if c.end(1); !begins(3, maxAsked-10) || c.weighs != maxAsked {
		t.Errorf("what is answered still counts: %d", c.weighs)
	}
	c.end(2)
	if c.end(3); c.weighs != 0 {
		t.Errorf("nothing is under way, and weighs %d", c.weighs)
	}

	here, there := net.Pipe()
	defer there.Close()
	sc := newServerConn(here)
	go sc.writeLoop()
	piece := make([]byte, 64<<20)
	for range maxUnread / len(piece) {
		if !sc.send(piece) {
			t.Fatal("ended before it is too much")
		}
	}
	if sc.send(piece) {
		t.Error("one that reads nothing is kept")
	}
	select {
	case <-sc.done:
	default:
		t.Error("the connection goes on")
	}

	here, there = net.Pipe()
	defer there.Close()
	sc = newServerConn(here)
	defer sc.close()
	go sc.writeLoop()
	go func() { _, _ = io.Copy(io.Discard, there) }()
	for range 100 {
		sc.send(piece[:1000])
		sc.offer(piece[:10])
	}
	for end := time.Now().Add(30 * time.Second); sc.unread.Load() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("all of it was read, and %d still count", sc.unread.Load())
		}
	}
}

// leaver ends its own connection while it is being answered, twice.
type leaver struct{ leave func() }

func (l *leaver) SignOut() string {
	l.leave()
	time.Sleep(5 * time.Millisecond)
	l.leave()
	return "signed out"
}

func (l *leaver) Long(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }

// late is a connection whose writer hears that it has written once the answer is there.
type late struct{ net.Conn }

func (l late) Write(b []byte) (int, error) {
	defer time.Sleep(20 * time.Millisecond)
	return l.Conn.Write(b)
}

// Whoever is sent away is told of what they asked before, and is not waited for.
func TestAConnectionEndsOnceWhatWasAskedIsAnswered(t *testing.T) {
	l := &leaver{}
	addr, _ := hall(t, Door{Enter: func(json.RawMessage, string, net.Conn) (Guest, error) {
		return Guest{Serves: l, Came: func(leave func()) { l.leave = leave }}, nil
	}})
	var said string
	for range 10 { // the answer and the end are there together
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		c, err := Join(late{conn}, "ann", nil, nil, errAway)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := c.call("SignOut", nil, &said); err != nil || said != "signed out" {
			t.Fatalf("%q, %v", said, err)
		}
		select {
		case <-c.Done():
		case <-time.After(leaveWithin / 2):
			t.Fatal("the connection goes on with nothing to answer")
		}
	}

	c, err := come(t, addr, "ann", nil)
	if err != nil {
		t.Fatal(err)
	}
	long := make(chan error, 1)
	go func() { long <- c.call("Long", nil) }()
	time.Sleep(50 * time.Millisecond)
	if err := c.call("SignOut", nil, &said); err != nil {
		t.Error(err)
	}
	select {
	case err := <-long:
		if !errors.Is(err, errAway) {
			t.Errorf("a call that does not end: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Error("a call that does not end holds the connection open")
	}
}

// A frame is a line: what a long one took is let go of with the next, and what follows a
// login in the same packet is not lost.
func TestAFrameIsALine(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	for _, most := range []int{maxFrame, math.MaxInt} {
		in := newFrames(iotest.HalfReader(strings.NewReader(`{"id":1}`+"\n"+`{"id":2,"method":"`+long+`"}`+"\n"+`{"id":3}`+"\n"+`{"id":4}`)), most)
		for want := range uint64(4) {
			f, err := in.next()
			if err != nil || f.ID != want+1 || want == 1 && f.Method != long {
				t.Fatalf("frame %d: %d, %v", want+1, f.ID, err)
			}
		}
		if len(in.room) != frameRoom {
			t.Errorf("%d bytes are kept", len(in.room))
		}
		if _, err := in.next(); !errors.Is(err, io.EOF) {
			t.Errorf("at the end: %v", err)
		}
	}
	for text, want := range map[string]error{
		`[{"a":[1,2]},"[,[,[,"]`:  nil,
		strings.Repeat("[", 65):   errDeep,
		strings.Repeat("{},", 80): errMany,
		`"\",\",\",[[["`:          nil,
	} {
		if err := bounded([]byte(text), 70); !errors.Is(err, want) {
			t.Errorf("%.20s: %v", text, err)
		}
	}
	in := newFrames(strings.NewReader(`{"id":1,"params":[`+strings.Repeat("1,", 1000)+`1]}`+"\n"+`{"id":2,"params":[["`+strings.Repeat(`","`, 1000)+`"]]}`), maxFrame)
	in.asks = true
	if _, err := in.next(); !errors.Is(err, errMany) {
		t.Errorf("a thousand parameters: %v", err)
	}
	if _, err := in.next(); err != nil {
		t.Errorf("one parameter of a thousand: %v", err)
	}
}

// slow answers once it is let go, and counts those who are there at once.
type slow struct {
	now, most atomic.Int32
	turn      chan struct{}
}

func (s *slow) Heavy(ctx context.Context) error {
	n := s.now.Add(1)
	defer s.now.Add(-1)
	for m := s.most.Load(); n > m && !s.most.CompareAndSwap(m, n); m = s.most.Load() {
	}
	select {
	case <-s.turn:
	case <-ctx.Done():
	}
	return ctx.Err()
}

func (s *slow) Light() string { return "light" }

// Of what is heavy a person has a few under way at once, whatever the number of their
// connections, and the rest goes on meanwhile.
func TestWhatIsHeavyWaitsForItsTurn(t *testing.T) {
	s, few := &slow{turn: make(chan struct{})}, make(chan struct{}, 2)
	addr, _ := hall(t, Door{Enter: func(json.RawMessage, string, net.Conn) (Guest, error) {
		return Guest{Serves: s, Few: few, Bounds: func(m string) Bounds { return Bounds{Heavy: m == "Heavy"} }}, nil
	}})
	var all sync.WaitGroup
	var clients []*Client
	for range 2 {
		c, err := come(t, addr, "ann", nil)
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, c)
		for range 5 {
			all.Go(func() {
				if err := c.Call(t.Context(), nil, "Heavy", nil); err != nil {
					t.Error(err)
				}
			})
		}
	}
	for end := time.Now().Add(30 * time.Second); s.now.Load() < 2 && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	for _, c := range clients {
		var said string
		if err := c.Call(t.Context(), nil, "Light", nil, &said); err != nil || said != "light" {
			t.Errorf("the rest waits for it: %q, %v", said, err)
		}
	}
	// One that is given up while it waits does not take a turn.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := clients[0].Call(ctx, nil, "Heavy", nil); err == nil {
		t.Error("it did not wait")
	}
	close(s.turn)
	all.Wait()
	if n := s.most.Load(); n != 2 {
		t.Errorf("%d at once", n)
	}
}
