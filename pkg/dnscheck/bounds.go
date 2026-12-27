//go:build !js

package dnscheck

import (
	"fmt"
	"slices"
	"time"
)

// usual are the types asked for when all of them are.
var usual = []string{"A", "AAAA", "MX", "NS", "SOA", "TXT", "CAA", "HTTPS"}

// The bounds of a check: what leaves, at most.
const (
	maxServers  = 16 // that are asked beside each other
	maxExamined = 3
	maxWalk     = 60 // questions on the way from the root
	maxChain    = 60 // and for the keys
	maxTimeout  = 10 * time.Second
	defaultWait = 2 * time.Second
	// MaxTransfer is how many records of a zone are counted before it is left.
	MaxTransfer  = 10_000
	transferWait = 5 * time.Second
)

// parse holds a request to its bounds.
func (q *Request) parse() ([]Server, error) {
	var servers []Server
	for _, text := range q.Servers {
		s, err := ParseServer(text)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(servers, s) {
			servers = append(servers, s)
		}
	}
	if len(servers) > maxServers {
		return nil, fmt.Errorf("%d servers at most are asked at once", maxServers)
	}
	if q.Timeout <= 0 {
		q.Timeout = defaultWait
	}
	q.Timeout = min(q.Timeout, maxTimeout)
	return servers, nil
}
