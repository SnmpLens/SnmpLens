//go:build !js

package network

import (
	"context"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// What each system really does, against this computer itself: the only host there surely is.

func followLive(t *testing.T, q PathRequest) PathReport {
	t.Helper()
	tally := NewPathTally(q)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := FollowPath(ctx, q, tally.Take); err != nil {
		t.Fatal(err)
	}
	return tally.Report()
}

func TestEveryKindOfProbeReachesThisComputer(t *testing.T) {
	offered := PathOffered()
	if !slices.Contains(offered.Over, PathICMP) {
		t.Logf("%s gives no echo here: %+v", runtime.GOOS, offered)
	}
	for _, address := range []string{"127.0.0.1", "::1"} {
		if address == "::1" {
			c, err := net.ListenPacket("udp", "[::1]:0")
			if err != nil {
				t.Logf("no IPv6 here: %v", err)
				continue
			}
			c.Close()
		}
		l, err := net.Listen("tcp", net.JoinHostPort(address, "0"))
		if err != nil {
			t.Fatal(err)
		}
		open := l.Addr().(*net.TCPAddr).Port
		for _, over := range offered.Over {
			t.Run(address+" over "+over, func(t *testing.T) {
				q := PathRequest{Target: address, Over: over, Rounds: 2, Every: MinPathEvery}
				if over == PathTCP {
					q.Port = open
				}
				r := followLive(t, q)
				if r.End != 1 || r.Rounds != 2 || r.Reached != 2 || len(r.Hops) != 1 || r.Hops[0].Who() != address || r.Hops[0].Worst > 2000 {
					t.Errorf("%+v", r)
				}
				if want := map[bool]string{true: "path.open", false: "path.reached"}[over == PathTCP]; len(r.Found) == 0 || r.Found[0].Code != want {
					t.Errorf("%v", r.Found)
				}
			})
		}
		l.Close()
		if slices.Contains(offered.Over, PathTCP) {
			r := followLive(t, PathRequest{Target: address, Over: PathTCP, Port: open, Rounds: 1, Every: time.Second})
			if len(r.Found) == 0 || r.Found[0].Code != "path.closed" {
				t.Errorf("a port nothing listens on: %v", r.Found)
			}
		}
	}
}

func TestTheLargestPacketToThisComputer(t *testing.T) {
	if !PathOffered().Largest {
		t.Skipf("not offered on %s", runtime.GOOS)
	}
	l, err := FindLargest(t.Context(), "127.0.0.1", func(PathLargest) {})
	if err != nil || l.Unknown || l.Black || l.Err != "" || l.Octets < 1500 || l.Octets > 65535 {
		t.Errorf("%+v, %v", l, err)
	}
}

func TestStoppingAPathIsNoFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	probes := 0
	begun := time.Now()
	err := FollowPath(ctx, PathRequest{Target: "127.0.0.1", Over: PathOffered().Over[0], Every: MinPathEvery}, func(n PathNews) {
		if probes += len(n.Probes); probes >= 2 {
			cancel()
		}
	})
	if err != nil || probes < 2 || time.Since(begun) > 20*time.Second {
		t.Errorf("%v after %d probes and %v", err, probes, time.Since(begun))
	}
}

// Whether a router's word gets back, on a system this was not written on: the first step to
// an address nobody has (RFC 5737) is the network's own router, which gets one probe and lets
// go of it. Where there is none, this says nothing.
func TestARouterIsHeard(t *testing.T) {
	for _, over := range PathOffered().Over {
		link, err := openPath(netip.MustParseAddr("192.0.2.1"), over, 443)
		if err != nil {
			t.Fatalf("over %s: %v", over, err)
		}
		a := link.probe(t.Context(), pathPacket{hops: 1, size: pathSize, wait: time.Second})
		link.close()
		t.Logf("over %s on %s, the first step: %q from %v in %v, %v", over, runtime.GOOS, a.what, a.from, a.took, a.err)
		if a.what == PathStep && (!a.from.IsValid() || a.from == netip.MustParseAddr("192.0.2.1")) {
			t.Errorf("over %s, a router with no address: %+v", over, a)
		}
	}
}

func TestANameIsOnlyWhatANameIsMadeOf(t *testing.T) {
	// Whoever holds an address gives it its name.
	for name, want := range map[string]string{
		"router-1.example.com.":  "router-1.example.com",
		"a\x1b[31mb.example.":    "",
		"a b.example.":           "",
		"a\nb.":                  "",
		strings.Repeat("a", 300): "",
		"":                       "",
	} {
		if got := cleanName(name); got != want {
			t.Errorf("%q is written %q", name, got)
		}
	}
}
