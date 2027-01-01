//go:build !linux && !darwin && !windows

package vitals

// Free is the room left for this account on the disk a directory is on.
func Free(string) (uint64, bool) { return 0, false }
