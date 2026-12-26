package network

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// way is a network of its own: the routers of a route, one after the other, and the host.
type way struct {
	hops []router
	sent int
	due  []dueAnswer
}

// router answers so many of the datagrams that end at it, each after so long.
type router struct {
	from    string
	after   time.Duration
	answers int
	// ends says that the way goes no further: the host, or a router that says so.
	ends bool
	had  int
}

type dueAnswer struct {
	at time.Time
	traceAnswer
}

func (w *way) send(hops, port int) error {
	w.sent++
	r := &w.hops[min(hops, len(w.hops))-1]
	if r.had++; r.had > r.answers {
		return nil
	}
	w.due = append(w.due, dueAnswer{time.Now().Add(r.after), traceAnswer{port: port, from: netip.MustParseAddr(r.from), end: r.ends}})
	slices.SortStableFunc(w.due, func(a, b dueAnswer) int { return a.at.Compare(b.at) })
	return nil
}

func (w *way) wait(most time.Duration) {
	if len(w.due) > 0 {
		most = min(most, max(0, time.Until(w.due[0].at)))
	}
	time.Sleep(most)
}

func (w *way) read() (traceAnswer, bool) {
	if len(w.due) == 0 || time.Until(w.due[0].at) > 0 {
		return traceAnswer{}, false
	}
	a := w.due[0]
	w.due = w.due[1:]
	return a.traceAnswer, true
}

// tracedWay is what is shown of a route, a line a hop, and how long it took.
func tracedWay(t *testing.T, ctx context.Context, w *way) (lines []string, took time.Duration, err error) {
	t.Helper()
	began := time.Now()
	err = follow(ctx, w, func(h TracerouteHop) {
		lines = append(lines, strings.Join([]string{h.IP, h.RTT1, h.RTT2, h.RTT3}, " "))
		if h.Hop != len(lines) || h.Timeout != (h.IP == "") {
			t.Errorf("hop %d is given in place %d: %+v", h.Hop, len(lines), h)
		}
	})
	return lines, time.Since(began), err
}

func TestARouteIsGivenHopByHop(t *testing.T) {
	ms := time.Millisecond
	for name, c := range map[string]struct {
		hops []router
		want []string
		most time.Duration
	}{
		"every router answers": {
			[]router{{from: "10.0.0.1", after: ms, answers: 9}, {from: "10.1.0.1", after: 20 * ms, answers: 9}, {from: "192.0.2.7", after: 30 * ms, answers: 99, ends: true}},
			[]string{"10.0.0.1 1.000 ms 1.000 ms 1.000 ms", "10.1.0.1 20.000 ms 20.000 ms 20.000 ms", "192.0.2.7 30.000 ms 30.000 ms 30.000 ms"},
			30 * ms,
		},
		// Its place is kept, and it is waited for no longer because of the others.
		"one says nothing": {
			[]router{{from: "10.0.0.1", after: ms, answers: 9}, {from: "10.1.0.1"}, {from: "192.0.2.7", after: 30 * ms, answers: 99, ends: true}},
			[]string{"10.0.0.1 1.000 ms 1.000 ms 1.000 ms", " * * *", "192.0.2.7 30.000 ms 30.000 ms 30.000 ms"},
			traceWait + traceLook,
		},
		// A host that says so once a second at most, as many do.
		"the host answers once": {
			[]router{{from: "10.0.0.1", after: ms, answers: 9}, {from: "192.0.2.7", after: 2 * ms, answers: 1, ends: true}},
			[]string{"10.0.0.1 1.000 ms 1.000 ms 1.000 ms", "192.0.2.7 2.000 ms * *"},
			traceNear + traceLook,
		},
		"a router says that it goes no further": {
			[]router{{from: "10.0.0.1", after: ms, answers: 9}, {from: "10.1.0.1", after: 5 * ms, answers: 99, ends: true}, {from: "192.0.2.7", answers: 9, ends: true}},
			[]string{"10.0.0.1 1.000 ms 1.000 ms 1.000 ms", "10.1.0.1 5.000 ms 5.000 ms 5.000 ms"},
			5 * ms,
		},
		// The computer looks for a neighbour that is not there for some three seconds.
		"nobody is there, which is said late": {
			[]router{{from: "10.0.0.9", after: 3 * time.Second, answers: 99, ends: true}},
			[]string{" * * *", " * * *", " * * *", " * * *", " * * *"},
			3 * time.Second,
		},
	} {
		synctest.Test(t, func(t *testing.T) {
			got, took, err := tracedWay(t, t.Context(), &way{hops: c.hops})
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("%s: %v\n%s\nwanted\n%s", name, err, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
			if took > c.most {
				t.Errorf("%s: it took %v", name, took)
			}
		})
	}
}

func TestARouteNobodyAnswersOnHasAnEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &way{hops: []router{{from: "10.0.0.1"}}}
		got, took, err := tracedWay(t, t.Context(), w)
		if err != nil || len(got) != traceHops || w.sent != traceHops*traceProbes || took > traceHops/traceAhead*(traceWait+traceLook) {
			t.Errorf("%d hops of %d datagrams in %v: %v", len(got), w.sent, took, err)
		}
	})
}

func TestARouteIsStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer stop()
		w := &way{hops: []router{{from: "10.0.0.1", after: time.Millisecond, answers: 9}, {from: "10.1.0.1"}}}
		got, took, err := tracedWay(t, ctx, w)
		if err == nil || len(got) != 1 || took > 300*time.Millisecond+traceLook {
			t.Errorf("stopped after %v with %q: %v", took, got, err)
		}
	})
	// Which is no failure.
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := Traceroute(ctx, "127.0.0.1", nil); err != nil {
		t.Errorf("stopped by whoever asked for it: %v", err)
	}
}

// The system itself, as far as this computer goes: it says that nothing listens on the port.
func TestTheSystemSaysWhatBecomesOfADatagram(t *testing.T) {
	for _, at := range []string{"127.0.0.1", "::1"} {
		if c, err := net.ListenPacket("udp", net.JoinHostPort(at, "0")); err != nil {
			t.Logf("%s is not here: %v", at, err)
			continue
		} else {
			c.Close()
		}
		var told []TracerouteHop
		hops, err := Traceroute(t.Context(), at, func(h TracerouteHop) { told = append(told, h) })
		if err != nil || len(hops) != 1 || !slices.Equal(told, hops) || hops[0].IP != at || hops[0].Timeout || !strings.HasSuffix(hops[0].RTT1, " ms") {
			t.Errorf("%s: %+v, told %+v: %v", at, hops, told, err)
		}
	}
	if _, err := Traceroute(t.Context(), "fe80::1%nowhere0", nil); err == nil || !strings.Contains(err.Error(), "nowhere0") {
		t.Errorf("an interface there is not: %v", err)
	}
}
