package app

import (
	"context"

	"SnmpLens/pkg/network"
)

// Ping is the native window's ping: each echo's fate given as it is known,
// so a ping running until it is stopped is shown as it goes. The classic
// window's NetworkPing says everything at the end.
func (l *Lifecycle) Ping(ctx context.Context, o network.PingOptions, each func(network.PingReply)) (network.PingResult, error) {
	return network.PingLive(ctx, o, each)
}
