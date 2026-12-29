package datadir

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// unheld does something to a file that somebody else may have open at that instant, which
// Windows refuses, and does it again for as long as patience says: what is counted is the
// time waited and not the time that passed, since a computer may stop meanwhile.
func unheld(patience time.Duration, do func() error) error {
	for wait := time.Millisecond; ; wait = min(2*wait, 50*time.Millisecond) {
		err := do()
		if patience <= 0 || !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return err
		}
		time.Sleep(wait)
		patience -= wait
	}
}
