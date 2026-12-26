//go:build windows || js

package datadir

// ActAsOwner has nothing to do here: on Windows, a file takes the rights of its
// directory.
func ActAsOwner(string) error { return nil }

// AsOwner has nothing to do either.
func AsOwner(_ string, do func() error) error { return do() }

// Writable leaves it to whatever writes there to say that it cannot.
func Writable(string) error { return nil }
