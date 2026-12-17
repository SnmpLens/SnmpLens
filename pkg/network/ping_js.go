package network

import (
	"context"
	"errors"
)

// ErrNoNetwork is the browser demo's answer: a page reaches no network of its
// own, and sends no echo.
var ErrNoNetwork = errors.New("a ping goes out on the network of the computer it runs on, which a web page has no access to: download SnmpLens to ping yours")

// PingLive answers ErrNoNetwork in a browser.
func PingLive(_ context.Context, o PingOptions, _ func(PingReply)) (PingResult, error) {
	return PingResult{Target: o.Target}, ErrNoNetwork
}
