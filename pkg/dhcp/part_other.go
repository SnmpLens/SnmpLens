//go:build !linux

package dhcp

// part is not known elsewhere than on Linux.
func part(string) bool { return false }
