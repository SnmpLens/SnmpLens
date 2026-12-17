//go:build !js

package network

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// What only the network says is the system's, and pinging it is a failure,
// before anything is sent.
func TestAPingRefusesWhatIsNoTarget(t *testing.T) {
	ok := PingOptions{Count: 1, Interval: time.Second, Timeout: time.Second, Size: DefaultPingSize}
	for _, target := range []string{"", "-h", "a b"} {
		o := ok
		o.Target = target
		if _, err := PingLive(t.Context(), o, nil); err == nil {
			t.Errorf("%q pinged", target)
		}
	}
	o := ok
	o.Target, o.Size = "127.0.0.1", 1
	if _, err := PingLive(t.Context(), o, nil); err == nil {
		t.Error("an echo of 1 byte pinged")
	}
}

// pinged runs a ping and keeps what it reported, skipping where the system
// refuses the socket an echo needs.
func pinged(t *testing.T, o PingOptions) (PingResult, []PingReply) {
	t.Helper()
	var got []PingReply
	res, err := PingLive(t.Context(), o, func(r PingReply) { got = append(got, r) })
	if err != nil {
		if s := err.Error(); o.Port == 0 && (strings.Contains(s, "permitted") || strings.Contains(s, "permission")) {
			t.Skipf("this system refuses the echo's socket: %v", err)
		}
		t.Fatalf("ping: %v", err)
	}
	return res, got
}

func TestAnEchoIsAnsweredOnLoopback(t *testing.T) {
	res, got := pinged(t, PingOptions{Target: "127.0.0.1", Count: 3, Interval: MinPingInterval, Timeout: 2 * time.Second, Size: 100})
	if res.Sent != 3 || res.Received != 3 || len(got) != 3 {
		t.Fatalf("%+v, replies %+v", res, got)
	}
	for i, r := range got {
		if r.Seq != i+1 || r.Status != PingAnswered || r.From != "127.0.0.1" || r.Bytes < 100 {
			t.Errorf("reply %d: %+v", i+1, r)
		}
	}
	// The classic window's ping, through the same.
	if r, err := Ping("127.0.0.1", 2); err != nil || r.Received != 2 || len(r.Replies) != 2 {
		t.Errorf("Ping: %+v, %v", r, err)
	}
}

// An echo nothing answers is said to be lost when its own timeout passes,
// and a counted ping then ends by itself: pro-bing alone waits for its
// deadline for the whole ping.
func TestAnEchoNobodyAnswersIsLostOnTime(t *testing.T) {
	start := time.Now()
	// TEST-NET-1: routed nowhere, or not at all, which is a failure to send.
	_, got := pinged(t, PingOptions{Target: "192.0.2.1", Count: 1, Interval: MinPingInterval, Timeout: 300 * time.Millisecond, Size: DefaultPingSize})
	if len(got) != 1 || got[0].Answered() {
		t.Fatalf("replies %+v", got)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("one lost echo took %v", took)
	}
}

// A TCP ping times connections: accepted is an answer, reset is a host with
// the port closed, both with their round trip.
func TestATCPPingTimesConnections(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	res, got := pinged(t, PingOptions{Target: "127.0.0.1", Port: port, Count: 3, Interval: MinPingInterval, Timeout: 2 * time.Second})
	if res.Sent != 3 || res.Received != 3 {
		t.Fatalf("%+v", res)
	}
	for i, r := range got {
		if r.Seq != i+1 || r.Status != PingAnswered || r.From != "127.0.0.1" {
			t.Errorf("connection %d: %+v", i+1, r)
		}
	}

	// A port nothing listens on: Windows tries for two seconds before it
	// says so, which the timeout leaves room for.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	res, got = pinged(t, PingOptions{Target: "127.0.0.1", Port: free, Count: 1, Interval: MinPingInterval, Timeout: 5 * time.Second})
	if len(got) != 1 || got[0].Status != PingRefused || res.Received != 1 {
		t.Errorf("a closed port: %+v, %+v", got, res)
	}
}

// Until stopped is until the context ends, which is not a failure, and what
// was said before it is the result.
func TestAPingUntilStoppedEndsWithItsContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	res, err := PingLive(ctx, PingOptions{Target: "localhost", Port: ln.Addr().(*net.TCPAddr).Port, Interval: MinPingInterval, Timeout: time.Second},
		func(PingReply) {
			if n++; n == 2 {
				cancel()
			}
		})
	if err != nil || res.Sent != 2 || res.Received != 2 {
		t.Errorf("stopped after two: %+v, %v", res, err)
	}
}
