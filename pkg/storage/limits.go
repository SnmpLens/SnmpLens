package storage

import (
	"math"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
)

// limits are how much is kept of what comes by itself: a journal, or a history, that
// grows until the disk is full takes the sessions and the credentials with it.
type limits struct {
	// events is how many of each category. Traps arrive unsolicited and in bursts while
	// system events trickle, so one shared cap would let a trap storm evict everything else.
	events map[string]int
	// payloads is how many of them keep their details.
	payloads int
	// trimEvery is after how many of them the oldest are taken out.
	trimEvery int
	// historyBytes is what the history may weigh.
	historyBytes int64
}

// A person's own database keeps what one person goes back to.
var ownLimits = limits{
	events: map[string]int{
		events.CategoryTrap:         20000,
		events.CategoryThreshold:    20000,
		events.CategoryReachability: 20000,
		events.CategorySystem:       5000,
		events.CategoryOperation:    5000,
	},
	payloads:     2000,
	trimEvery:    256,
	historyBytes: math.MaxInt64, // whatever they walked is theirs
}

// A server's keeps what a team goes back to, and has the room: a million events are a
// gigabyte.
var serverLimits = limits{
	events: map[string]int{
		events.CategoryTrap:         500000,
		events.CategoryThreshold:    250000,
		events.CategoryReachability: 250000,
		events.CategorySystem:       50000,
		events.CategoryOperation:    50000,
	},
	payloads:     100000,
	trimEvery:    4096,
	historyBytes: 4 << 30,
}

func limitsOf(kind database.Kind) limits {
	if kind == database.Postgres {
		return serverLimits
	}
	return ownLimits
}
