package snmp

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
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

	c := newHeadlessClient()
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

// With nothing listening there is nothing to wait for, and that is said.
func TestTrapListenerBoundWithNoListener(t *testing.T) {
	if err := newHeadlessClient().TrapListenerBound(10 * time.Millisecond); !errors.Is(err, errNotListening) {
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
