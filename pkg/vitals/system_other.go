//go:build !linux && !darwin && !windows

package vitals

// System is what the system calls itself, "" when it does not say.
func System() string { return "" }
