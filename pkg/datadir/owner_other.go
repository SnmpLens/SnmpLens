//go:build windows || js

package datadir

// ActAsOwner has nothing to do here: on Windows, a file takes the rights of its
// directory.
func ActAsOwner(string) error { return nil }
