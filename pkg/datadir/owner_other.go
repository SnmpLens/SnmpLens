//go:build windows || js

package datadir

// ActAsOwner has nothing to do here: on Windows, a file takes the rights of its
// directory.
func ActAsOwner(string) error { return nil }

// Writable leaves it to whatever writes there to say that it cannot.
func Writable(string) error { return nil }
