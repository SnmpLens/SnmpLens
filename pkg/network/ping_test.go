package network

import (
	"testing"
	"time"
)

// The statistics count a reset connection as an answer, since the host sent
// it, and a lost or failed echo as a loss.
func TestATallyCountsWhatAnswered(t *testing.T) {
	var tally PingTally
	if r := tally.Result("h"); r.Sent != 0 || r.LossPercent != 0 || r.AvgMs != 0 {
		t.Errorf("nothing yet: %+v", r)
	}
	for _, r := range []PingReply{
		{Seq: 1, Status: PingAnswered, RttMs: 10},
		{Seq: 2, Status: PingLost},
		{Seq: 3, Status: PingRefused, RttMs: 20},
		{Seq: 4, Status: PingFailed, Err: "message too long", TooBig: true},
		{Seq: 5, Status: PingAnswered, RttMs: 3},
	} {
		tally.Add(r)
	}
	r := tally.Result("h")
	if r.Target != "h" || r.Sent != 5 || r.Received != 3 || r.LossPercent != 40 || r.MinMs != 3 || r.MaxMs != 20 || r.AvgMs != 11 {
		t.Errorf("tallied %+v", r)
	}
}

func TestPingOptionsAreBounded(t *testing.T) {
	ok := PingOptions{Count: 4, Interval: time.Second, Timeout: 2 * time.Second, Size: DefaultPingSize}
	if err := ok.Check(); err != nil {
		t.Fatalf("the defaults: %v", err)
	}
	tcp := ok
	tcp.Port, tcp.Size, tcp.DontFragment = 443, 0, true
	if err := tcp.Check(); err != nil {
		t.Errorf("a TCP ping has no size and no DF: %v", err)
	}
	for name, change := range map[string]func(*PingOptions){
		"negative count":   func(o *PingOptions) { o.Count = -1 },
		"too many echoes":  func(o *PingOptions) { o.Count = MaxPingCount + 1 },
		"a flood":          func(o *PingOptions) { o.Interval = 10 * time.Millisecond },
		"no timeout":       func(o *PingOptions) { o.Timeout = 0 },
		"too small":        func(o *PingOptions) { o.Size = MinPingSize - 1 },
		"too large":        func(o *PingOptions) { o.Size = MaxPingSize + 1 },
		"no such port":     func(o *PingOptions) { o.Port = 65536 },
		"DF where refused": func(o *PingOptions) { o.DontFragment = !DontFragmentSupported },
	} {
		o := ok
		change(&o)
		if name == "DF where refused" && !o.DontFragment {
			continue // this system sets it
		}
		if o.Check() == nil {
			t.Errorf("%s accepted: %+v", name, o)
		}
	}
	o := ok
	o.Count = 0
	if err := o.Check(); err != nil {
		t.Errorf("until stopped: %v", err)
	}
}
