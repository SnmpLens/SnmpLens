//go:build unix

package logs

import (
	"fmt"
	"os"
	"syscall"
)

// IsJournald says that what is written to a file is read by journald. The variable says which
// file it reads, and is left to whatever a service or a desktop starts: a terminal has it, whose
// lines journald does not read.
func IsJournald(f *os.File) bool {
	is, err := f.Stat()
	if err != nil {
		return false
	}
	s, ok := is.Sys().(*syscall.Stat_t)
	return ok && os.Getenv("JOURNAL_STREAM") == fmt.Sprintf("%d:%d", s.Dev, s.Ino)
}
