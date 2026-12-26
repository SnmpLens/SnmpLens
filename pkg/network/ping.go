package network

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
)

// PingResult holds a ping's statistics.
type PingResult struct {
	Target      string    `json:"target"`
	Sent        int       `json:"sent"`
	Received    int       `json:"received"`
	LossPercent float64   `json:"lossPercent"`
	MinMs       float64   `json:"minMs"`
	AvgMs       float64   `json:"avgMs"`
	MaxMs       float64   `json:"maxMs"`
	Replies     []float64 `json:"replies"`
}

// PingOptions is what a ping sends, and how.
type PingOptions struct {
	Target string `json:"target"`
	// Count is how many echoes are sent; 0 sends them until the context
	// ends.
	Count int `json:"count,omitempty"`
	// Interval is the time from one echo to the next.
	Interval time.Duration `json:"interval"`
	// Timeout is how long an echo waits for its answer before it is lost.
	Timeout time.Duration `json:"timeout"`
	// Size is an ICMP echo's data, as ping -s counts it: 1472 fills a
	// 1500-byte IPv4 link with its headers.
	Size int `json:"size,omitempty"`
	// DontFragment sets the IP header's DF bit, so a router meeting a
	// narrower link drops the echo rather than splitting it: an MTU test.
	// Only where DontFragmentSupported says.
	DontFragment bool `json:"dontFragment,omitempty"`
	// Port, when not 0, times a TCP connection to it instead of sending an
	// echo: a host behind a firewall that drops ICMP still answers one.
	Port int `json:"port,omitempty"`
}

// The bounds of PingOptions.
const (
	// MinPingSize is pro-bing's: its echo carries a time stamp and a tracker.
	MinPingSize = 24
	// MaxPingSize is the largest IPv4 datagram's data, less the IP and
	// ICMP headers.
	MaxPingSize     = 65507
	DefaultPingSize = 56
	MaxPingCount    = 10000
	MinPingInterval = 200 * time.Millisecond
	MaxPingInterval = time.Minute
	MinPingTimeout  = 100 * time.Millisecond
	MaxPingTimeout  = time.Minute
)

// DontFragmentSupported says whether this system lets an echo be sent with
// DF set: pro-bing sets it on Linux, and refuses on Windows and macOS.
var DontFragmentSupported = runtime.GOOS == "linux"

// Check refuses options out of their bounds.
func (o PingOptions) Check() error {
	switch {
	case o.Count < 0 || o.Count > MaxPingCount:
		return fmt.Errorf("a ping sends between 1 and %d echoes, or until it is stopped", MaxPingCount)
	case o.Interval < MinPingInterval || o.Interval > MaxPingInterval:
		return fmt.Errorf("the interval between echoes is between %v and %v", MinPingInterval, MaxPingInterval)
	case o.Timeout < MinPingTimeout || o.Timeout > MaxPingTimeout:
		return fmt.Errorf("an echo waits between %v and %v", MinPingTimeout, MaxPingTimeout)
	case o.Port < 0 || o.Port > 65535:
		return errors.New("the port is between 1 and 65535")
	case o.Port == 0 && (o.Size < MinPingSize || o.Size > MaxPingSize):
		return fmt.Errorf("an echo carries between %d and %d bytes", MinPingSize, MaxPingSize)
	case o.Port == 0 && o.DontFragment && !DontFragmentSupported:
		return errors.New("this system cannot send an echo that must not be fragmented")
	}
	return nil
}

// What became of an echo.
const (
	// PingAnswered is an echo answered, or a TCP connection accepted.
	PingAnswered = "answered"
	// PingRefused is a TCP connection the host reset: it is there, and
	// nothing listens on the port.
	PingRefused = "refused"
	// PingLost is an echo nothing answered within the timeout.
	PingLost = "lost"
	// PingFailed is an echo this machine could not send, or a connection
	// it could not make: Err says why.
	PingFailed = "failed"
)

// PingReply is what became of one echo.
type PingReply struct {
	// Seq numbers the echoes from 1, in the order they were sent.
	Seq    int     `json:"seq"`
	Status string  `json:"status"`
	From   string  `json:"from,omitempty"`
	RttMs  float64 `json:"rttMs"`
	TTL    int     `json:"ttl,omitempty"`
	Bytes  int     `json:"bytes,omitempty"`
	// TooBig is an echo this machine would not send unfragmented: larger
	// than its link, or than the path a router said it had found.
	TooBig bool   `json:"tooBig,omitempty"`
	Err    string `json:"err,omitempty"`
}

// Answered says the host answered: an echo's reply, or a connection
// accepted or reset.
func (r PingReply) Answered() bool { return r.Status == PingAnswered || r.Status == PingRefused }

// PingTally counts replies into a ping's statistics as they come, so that a
// ping running until it is stopped is described at every moment.
type PingTally struct {
	sent, received int
	min, max, sum  float64
}

// Add counts one reply.
func (t *PingTally) Add(r PingReply) {
	t.sent++
	if !r.Answered() {
		return
	}
	if t.received == 0 || r.RttMs < t.min {
		t.min = r.RttMs
	}
	if r.RttMs > t.max {
		t.max = r.RttMs
	}
	t.received++
	t.sum += r.RttMs
}

// Result is the statistics so far, without the replies.
func (t PingTally) Result(target string) PingResult {
	r := PingResult{Target: target, Sent: t.sent, Received: t.received}
	if t.sent > 0 {
		r.LossPercent = float64(t.sent-t.received) / float64(t.sent) * 100
	}
	if t.received > 0 {
		r.MinMs, r.MaxMs, r.AvgMs = t.min, t.max, t.sum/float64(t.received)
	}
	return r
}

// Ping sends count echoes a second apart, as the classic window's Network
// tab does, and says their round trips at the end.
func Ping(target string, count int) (PingResult, error) {
	if count <= 0 {
		count = 4
	}
	var rtts []float64
	res, err := PingLive(context.Background(), PingOptions{
		Target: target, Count: count, Interval: time.Second, Timeout: 5 * time.Second, Size: MinPingSize,
	}, func(r PingReply) {
		if r.Answered() {
			rtts = append(rtts, r.RttMs)
		}
	})
	res.Replies = rtts
	return res, err
}
