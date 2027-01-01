//go:build linux || darwin

package vitals

import "golang.org/x/sys/unix"

// Free is the room left for this account on the disk a directory is on.
func Free(dir string) (uint64, bool) {
	var s unix.Statfs_t
	if unix.Statfs(dir, &s) != nil {
		return 0, false
	}
	return uint64(s.Bavail) * uint64(s.Bsize), true
}
