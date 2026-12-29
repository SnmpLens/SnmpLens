//go:build !windows

package datadir

import "time"

// unheld has nothing to wait for: a file that somebody has open is replaced all the same.
func unheld(_ time.Duration, do func() error) error { return do() }
