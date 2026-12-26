package network

import (
	"context"
	"errors"
)

// ErrNoTrace is the browser demo's answer: a page sends no datagram.
var ErrNoTrace = errors.New("a route is found from the network of the computer it leaves from, which a web page has no access to: download SnmpLens to trace yours")

func trace(context.Context, string, func(TracerouteHop)) error { return ErrNoTrace }
