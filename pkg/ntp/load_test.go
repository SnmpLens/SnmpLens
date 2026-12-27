package ntp

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func stress(t *testing.T, l Load) LoadReport {
	t.Helper()
	r, err := Stress(t.Context(), l, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Done {
		t.Fatal("not done")
	}
	return r
}

func loadCodes(r LoadReport) []string { return codes(Report{Findings: r.Findings}, Good) }

// A server that follows answers all it is asked, and what it does not answer is counted.
func TestALoadIsCounted(t *testing.T) {
	t.Parallel()
	key := &Key{ID: 3, Kind: "SHA1", Octets: []byte("shared")}
	s := serve(t, Serving{Key: key})
	r := stress(t, Load{Server: s.Addr().String(), What: LoadTime, Rate: 500, Seconds: 1, Key: key})
	total := r.Total()
	// A machine that is busy sends less than it was asked to, and the report says so.
	slow := total.Sent < 450
	if len(r.Seconds) != 1 || total.Sent == 0 || total.Sent > 510 || slow != slices.Contains(loadCodes(r), "load.behind") || total.Lost() > total.Sent/100 || r.Seconds[0].Half <= 0 || r.Seconds[0].Longest < r.Seconds[0].Most99 {
		t.Errorf("%+v", r)
	}
	if clients, asked, _ := s.Clients(); len(clients) != 1 || asked != total.Sent || !clients[0].KeyGood {
		t.Errorf("%d asked of %d: %+v", asked, total.Sent, clients)
	}
	if got := loadCodes(r); !slices.Contains(got, "load.followed") {
		t.Errorf("%v", got)
	}

	r = stress(t, Load{Server: serve(t, Serving{Lose: 50}).Addr().String(), What: LoadTime, Rate: 400, Seconds: 1})
	if total := r.Total(); total.Lost() < total.Sent/4 || !slices.Contains(loadCodes(r), "load.lost") {
		t.Errorf("%+v", r)
	}
	r = stress(t, Load{Server: serve(t, Serving{Kiss: "RATE"}).Addr().String(), What: LoadTime, Rate: 100, Seconds: 1})
	if total := r.Total(); total.Denied != total.Sent || r.Kiss != "RATE" || !slices.Contains(loadCodes(r), "load.limited") {
		t.Errorf("%+v", r)
	}
}

// One that climbs stops where the server does.
func TestALoadThatClimbs(t *testing.T) {
	t.Parallel()
	var second, n atomic.Int64
	at := answering(t, func(q []byte) [][]byte {
		if now := time.Now().UnixMilli() / 100; second.Swap(now) != now {
			n.Store(0)
		}
		if n.Add(1) > 30 { // 300 a second
			return nil
		}
		return [][]byte{told(q, func(*Packet) {})}
	})
	r := stress(t, Load{Server: at.String(), What: LoadTime, Rate: 5000, Seconds: 1, Climb: true})
	if r.Held < 100 || r.Held > 330 || r.Broke <= r.Held || r.Broke > 450 {
		t.Errorf("held %d, broke at %d: %+v", r.Held, r.Broke, r.Seconds)
	}
}

func TestALoadOfNTS(t *testing.T) {
	t.Parallel()
	s := newNTSServer(t, ntsHow{})
	for _, what := range []string{LoadSealed, LoadKeys} {
		rate := map[string]int{LoadSealed: 200, LoadKeys: 20}[what]
		r := stress(t, Load{Server: s.ke, What: what, Rate: rate, Seconds: 1, CA: s.ca})
		if total := r.Total(); total.Sent == 0 || total.Lost() > total.Sent/20 {
			t.Errorf("%s: %+v", what, r)
		}
	}
	if _, err := Stress(t.Context(), Load{Server: s.ke, What: LoadKeys, Rate: 1, Seconds: 1}, nil); err == nil {
		t.Error("a certificate that nobody signed is taken")
	}
}

// A load is for a server of one's own, within bounds, and is never sent elsewhere.
func TestALoadIsForOnesOwn(t *testing.T) {
	own := []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/20"), netip.MustParsePrefix("2001:db8:1::/64")}
	for a, want := range map[string]bool{"127.0.0.1": true, "10.1.2.3": true, "192.168.1.1": true, "::1": true, "fd00::1": true, "fe80::1": true, "198.51.100.7": true,
		"2001:db8:1::5": true, "203.0.113.9": false, "2001:db8:2::5": false, "8.8.8.8": false, "::ffff:8.8.8.8": false, "::ffff:10.0.0.1": true, "100.64.0.1": false, "0.0.0.0": false, "224.0.1.1": false, "255.255.255.255": false} {
		if got := yours(netip.MustParseAddr(a), own); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
	if _, err := Stress(t.Context(), Load{Server: "192.0.2.1", What: LoadTime, Rate: 1, Seconds: 1}, nil); !errors.Is(err, ErrNotYours) {
		t.Errorf("%v", err)
	}
	for _, l := range []Load{{What: LoadTime, Rate: MaxRate + 1, Seconds: 1}, {What: LoadTime, Rate: 0, Seconds: 1}, {What: LoadTime, Rate: 1, Seconds: MaxSeconds + 1},
		{What: LoadKeys, Rate: MaxKeysRate + 1, Seconds: 1}, {What: "other", Rate: 1, Seconds: 1}, {What: LoadTime, Rate: 1, Seconds: 1, Version: 5}} {
		l.Server = "127.0.0.1"
		if _, err := Stress(t.Context(), l, nil); err == nil {
			t.Errorf("%+v is taken", l)
		}
	}
}

// The second a stop cut short is no sign of a computer that cannot keep up.
func TestASecondCutShortSaysNothing(t *testing.T) {
	r := LoadReport{Seconds: []Second{{Rate: 100, Sent: 100, Answered: 100}, {At: 1, Rate: 100, Sent: 20, Answered: 20}}}
	behind := func() bool {
		return slices.ContainsFunc(r.judge(false), func(f Finding) bool { return f.Code == "load.behind" })
	}
	if behind() {
		t.Error("a stopped load says that the computer is slow")
	}
	if r.Done = true; !behind() {
		t.Error("a slow computer is not said")
	}
}

func TestALoadIsStopped(t *testing.T) {
	t.Parallel()
	s := serve(t, Serving{})
	ctx, stop := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer stop()
	start := time.Now()
	r, err := Stress(ctx, Load{Server: s.Addr().String(), What: LoadTime, Rate: 100, Seconds: 60}, nil)
	if err != nil || r.Done || len(r.Seconds) != 1 || r.Seconds[0].Sent == 0 || time.Since(start) > 20*time.Second {
		t.Errorf("%+v, %v after %v", r, err, time.Since(start))
	}
	_, asked, _ := s.Clients()
	time.Sleep(100 * time.Millisecond)
	if _, after, _ := s.Clients(); after != asked {
		t.Error("it goes on")
	}
}
