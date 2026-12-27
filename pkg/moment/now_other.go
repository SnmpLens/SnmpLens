//go:build !windows

package moment

import "time"

// Now is the time.
func Now() time.Time { return time.Now() }
