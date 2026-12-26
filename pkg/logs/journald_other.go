//go:build !unix

package logs

import "os"

// IsJournald says that what is written to a file is read by journald, which is of Linux.
func IsJournald(*os.File) bool { return false }
