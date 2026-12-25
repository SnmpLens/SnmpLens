package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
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
	addr, srv := hall(t, Door{Enter: func(raw json.RawMessage, _ string) (Guest, error) {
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
		case <-time.After(5 * time.Second):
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
	addr, _ := hall(t, Door{Enter: func(json.RawMessage, string) (Guest, error) {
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
	case <-time.After(5 * time.Second):
		t.Error("it goes on where it runs")
	}
}

// Somebody who says nothing, too much, or comes too many at once holds nothing.
func TestAStrangerHoldsNothing(t *testing.T) {
	was := loginTimeout
	loginTimeout = time.Second
	t.Cleanup(func() { loginTimeout = was })
	addr, srv := hall(t, Door{Enter: func(json.RawMessage, string) (Guest, error) { return Guest{Serves: desk{}}, nil }})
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
	var waiting []net.Conn
	for range maxWaitingFrom {
		waiting = append(waiting, dial(""))
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		srv.mu.Lock()
		n := srv.waiting["127.0.0.1"]
		srv.mu.Unlock()
		if n == maxWaitingFrom {
			break
		}
	}
	if !closed(dial(""), 500*time.Millisecond) && time.Since(first) < loginTimeout {
		t.Error("one more from the same address is waited for")
	}
	for _, conn := range waiting {
		if !closed(conn, 5*time.Second) {
			t.Error("one that says nothing is waited for")
		}
	}
	if _, err := come(t, addr, "alice", nil); err != nil {
		t.Errorf("then nobody can come in: %v", err)
	}
}

// A connection whose other end is gone without a word is ended, and one that is
// only quiet is not.
func TestASilentConnectionEnds(t *testing.T) {
	left := make(chan string, 2)
	addr, _ := hall(t, Door{Beat: 50 * time.Millisecond, Silence: time.Second, Enter: func(raw json.RawMessage, _ string) (Guest, error) {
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
	case <-time.After(10 * time.Second):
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
