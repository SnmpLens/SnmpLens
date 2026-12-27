// Package moment is the time as finely as the system knows it, for what is measured in
// parts of a millisecond: how long a server took, how far its clock is from this one's.
package moment

import "time"

// Since is how long ago t was.
func Since(t time.Time) time.Duration { return Now().Sub(t) }
