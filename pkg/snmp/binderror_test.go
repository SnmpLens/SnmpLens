package snmp

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/logs"
)

// A port another program holds is reported as taken — over a real socket, on
// every platform the listener ships for — through TrapListenerBound and in the
// event the Traps tab shows.
func TestATakenPortIsReportedAsTaken(t *testing.T) {
	probe, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	// On every address, as the listener binds and another process would.
	holder, err := net.ListenPacket("udp", net.JoinHostPort("", strconv.Itoa(port)))
	if err != nil {
		t.Skip(err)
	}
	defer holder.Close()

	c := NewClient()
	var mu sync.Mutex
	var shown []TrapListenerError
	c.SetEmitter(func(name string, data ...interface{}) {
		if e, ok := data[0].(TrapListenerError); ok && name == "trapError" {
			mu.Lock()
			shown = append(shown, e)
			mu.Unlock()
		}
	})
	if _, err := c.StartTrapListener(port, nil); err != nil {
		t.Fatal(err)
	}
	defer c.StopTrapListener()

	err = c.TrapListenerBound(2 * time.Second)
	if err == nil {
		t.Skip("the system let two sockets share the port")
	}
	var be *BindError
	if !errors.As(err, &be) || be.Cause != BindTaken || be.Port != port {
		t.Fatalf("a port another socket holds came back as %#v (%v)", err, err)
	}
	if !strings.Contains(err.Error(), "taken") {
		t.Errorf("the message does not say the port is taken: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(shown) != 1 || shown[0].Cause != BindTaken || shown[0].Port != port || shown[0].Detail == "" {
		t.Errorf("the Traps tab was told %+v", shown)
	}
}

// Why a port could not be opened is still said once the listener has given
// up and cleared itself, which on a taken port can be before Start's caller
// asks: the journal used to say "the trap listener is not running" then. A
// listener that starts afterwards forgets it.
func TestABindFailureOutlivesTheListener(t *testing.T) {
	probe, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	holder, err := net.ListenPacket("udp", net.JoinHostPort("", strconv.Itoa(port)))
	if err != nil {
		t.Skip(err)
	}
	c := NewClient()
	if _, err := c.StartTrapListener(port, nil); err != nil {
		t.Fatal(err)
	}
	gone := func() bool {
		c.trapMu.Lock()
		defer c.trapMu.Unlock()
		return c.trapListener == nil
	}
	for deadline := time.Now().Add(30 * time.Second); !gone(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			c.StopTrapListener()
			holder.Close()
			t.Skip("the system let two sockets share the port")
		}
	}
	var be *BindError
	if err := c.TrapListenerBound(10 * time.Millisecond); !errors.As(err, &be) || be.Cause != BindTaken {
		t.Errorf("once the listener cleared itself: %v", err)
	}
	holder.Close()
	if _, err := c.StartTrapListener(port, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.TrapListenerBound(2 * time.Second); err != nil {
		t.Errorf("a listener started on the freed port: %v", err)
	}
	c.StopTrapListener()
	if err := c.TrapListenerBound(10 * time.Millisecond); !errors.Is(err, errNotListening) {
		t.Errorf("once stopped: %v", err)
	}
}

// A port that stays refused is tried again every few seconds for as long as it is, and the log
// says it once.
func TestAPortThatStaysRefusedIsSaidOnce(t *testing.T) {
	holder, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Skip(err)
	}
	defer holder.Close()
	port := holder.LocalAddr().(*net.UDPAddr).Port
	was := slog.Default()
	defer slog.SetDefault(was)
	log := logs.New(logs.Options{Out: io.Discard, Level: slog.LevelDebug, Keep: 100})
	slog.SetDefault(slog.New(log))
	c := NewClient()
	for range 3 {
		if _, err := c.StartTrapListener(port, nil); err != nil {
			t.Fatal(err)
		}
		if err := c.TrapListenerBound(2 * time.Second); err == nil {
			c.StopTrapListener()
			t.Skip("the system let two sockets share the port")
		}
		for deadline := time.Now().Add(30 * time.Second); c.TrapListenerRunning() && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
	}
	// A listener of another test, going away meanwhile, may say something of its own.
	said := log.Newest(logs.Question{Level: slog.LevelWarn, Most: 10})
	of := 0
	for _, line := range said {
		if strings.Contains(fmt.Sprint(line), fmt.Sprintf("port %d ", port)) {
			of++
		}
	}
	if of != 1 {
		t.Errorf("said %d times: %v", of, said)
	}
}

// With nothing listening there is nothing to wait for, and that is said.
func TestTrapListenerBoundWithNoListener(t *testing.T) {
	if err := NewClient().TrapListenerBound(10 * time.Millisecond); !errors.Is(err, errNotListening) {
		t.Errorf("got %v", err)
	}
}

// What each cause tells the operator to do. An error with no cause is quoted.
func TestABindErrorSaysWhatToDo(t *testing.T) {
	sys := errors.New("listen udp :162: bind: something else")
	for cause, want := range map[string]string{
		BindTaken:      "another program listens on it",
		BindPrivileged: "system service",
		BindReserved:   "excludedportrange",
		"":             "bind: something else",
	} {
		be := &BindError{Port: 162, Cause: cause, Err: sys}
		if !strings.Contains(be.Error(), want) || !strings.Contains(be.Error(), "162") {
			t.Errorf("%q: %v", cause, be)
		}
		if !errors.Is(be, sys) {
			t.Errorf("%q: the system's error is not wrapped", cause)
		}
	}
}
