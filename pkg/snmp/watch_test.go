package snmp

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

func requestTo(targets ...string) SnmpRequest {
	return SnmpRequest{Targets: targets, OID: "1.3.6.1.2.1", Community: "public", Version: "v2c", Timeout: 30}
}

// What is waited for ends when it is stopped, and not when it would have been
// given up; the other targets go on.
func TestAWaitEndsWhenItIsStopped(t *testing.T) {
	mute := simtest.Start(t, simulator.Device{Faults: simulator.Faults{Mute: true}})
	up := simtest.Start(t, simulator.Device{})
	ctx, cancel := context.WithCancel(context.Background())
	req := requestTo(mute.Target(), up.Target())
	req.OID, req.Timeout, req.Retries = "1.3.6.1.2.1.1.5.0", 30, 5
	sent := make(chan string, 8)
	w := &Watch{
		Context: func(target string) context.Context {
			if target == mute.Target() {
				return ctx
			}
			return context.Background()
		},
		Sent: func(target string) {
			if target == mute.Target() {
				sent <- target
			}
		},
	}
	go func() { <-sent; cancel() }()
	start := time.Now()
	got := map[string]*BulkResult{}
	for _, r := range NewClient().GetWatched(req, w) {
		got[r.Target] = r
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("stopped after %s", took)
	}
	if r := got[mute.Target()]; r.Error != Stopped || r.Result != nil {
		t.Errorf("the one stopped: %+v", r)
	}
	if r := got[up.Target()]; r.Error != "" || r.Result == nil {
		t.Errorf("the other: %+v", r)
	}

	// The time allowed is said as such.
	late, end := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer end()
	req.Targets = req.Targets[:1]
	if r := NewClient().GetNextWatched(req, &Watch{Context: func(string) context.Context { return late }})[0]; r.Error != OutOfTime {
		t.Errorf("out of time: %q", r.Error)
	}
	many := NewClient().GetMany(late, req.Targets, []string{"1.3.6.1.2.1.1.5.0"}, "public", "v2c", 161, 30, 5, V3Params{})
	if why := many[0].Errors["1.3.6.1.2.1.1.5.0"]; why != OutOfTime {
		t.Errorf("several OIDs: %q", why)
	}
}

// pastDue is a context whose deadline has passed and whose timer has not gone
// off, which a socket with the same deadline may meet.
type pastDue struct{ context.Context }

func (pastDue) Deadline() (time.Time, bool) { return time.Now(), true }

func TestTheTimeAllowedIsSaidBeforeTheTimerGoesOff(t *testing.T) {
	if why := endedBy(pastDue{context.Background()}); why != OutOfTime {
		t.Errorf("past its deadline: %q", why)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	if why := endedBy(ctx); why != "" {
		t.Errorf("with a minute left: %q", why)
	}
	cancel()
	if why := endedBy(ctx); why != Stopped {
		t.Errorf("stopped with a minute left: %q", why)
	}
}

// What a GETBULK has no room for is refused, not sent as something else.
func TestAGetBulkOutOfBoundsIsRefused(t *testing.T) {
	d := simtest.Start(t, simulator.Device{})
	for _, n := range [][2]int{{256, 10}, {-1, 10}, {0, -1}, {0, 1 << 31}} {
		req := GetBulkRequest{SnmpRequest: requestTo(d.Target()), NonRepeaters: n[0], MaxRepetitions: n[1]}
		req.OID = "1.3.6.1.2.1.1"
		if r := NewClient().GetBulkWatched(req, nil)[0]; !strings.Contains(r.Error, "go from 0 to") {
			t.Errorf("%v: %+v", n, r)
		}
	}
}

// A walk that ends before its end keeps what it read, says why, and is gone on
// with from there: the two halves are the whole.
func TestAWalkIsGoneOnWith(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	req := requestTo(d.Target())
	oids := func(r *BulkResult) []string {
		var out []string
		if r.Result != nil {
			for _, o := range r.Result.Value.([]*Result) {
				out = append(out, o.Oid)
			}
		}
		return out
	}
	whole := oids(NewClient().WalkWatched(req, nil, nil)[0])
	if len(whole) < 1000 {
		t.Fatalf("walked %d objects", len(whole))
	}

	read, stopped := 0, false
	cut := NewClient().WalkWatched(req, nil, &Watch{Read: func(string, *Result) {
		if read++; read == 320 {
			d.Stop()
			stopped = true
		}
	}})[0]
	first := oids(cut)
	if !stopped || cut.Error != "" || !strings.HasPrefix(cut.Partial, "walk failed: ") || len(first) < 320 || len(first) >= len(whole) {
		t.Fatalf("cut after %d: %q, %q", len(first), cut.Error, cut.Partial)
	}
	d.Restart()
	rest := NewClient().WalkWatched(req, map[string]string{d.Target(): first[len(first)-1]}, nil)[0]
	if got := slices.Concat(first, oids(rest)); rest.Error != "" || rest.Partial != "" || !slices.Equal(got, whole) {
		t.Errorf("%d then %d objects of %d, %q", len(first), len(oids(rest)), len(whole), rest.Error)
	}

	// Nobody watching, a walk is whole or an error: whoever reads it would take
	// the part for the whole.
	calls := 0
	c := NewClient()
	half := c.operate(req, nil, func(target string, _ *gosnmp.GoSNMP) (*Result, error) {
		calls++
		return &Result{Oid: "1"}, context.DeadlineExceeded
	})[0]
	if calls != 1 || half.Result != nil || half.Error == "" || half.Partial != "" {
		t.Errorf("unwatched: %+v", half)
	}
}
