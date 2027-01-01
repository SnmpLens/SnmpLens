//go:build !linux && !(windows && amd64)

package a11y

import "errors"

// Connect has nobody to give the windows to on this system yet: a screen reader is given
// the classic window there (internal/screenreader).
func Connect(string, string, func(Deed)) (Bridge, error) {
	return nil, errors.New("no screen reader is spoken to on this system")
}

// Attach has no reader to answer.
func Attach(string, uintptr) {}

// Watch never says that one runs.
func Watch(func(bool)) (func(), error) { return func() {}, nil }
