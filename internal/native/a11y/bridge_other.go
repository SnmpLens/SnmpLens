//go:build !linux

package a11y

import "errors"

// Connect has nobody to give the windows to on this system yet: a screen reader is given
// the classic window there (internal/screenreader).
func Connect(string, string, func(Deed)) (Bridge, error) {
	return nil, errors.New("no screen reader is spoken to on this system")
}

// Watch never says that one runs.
func Watch(func(bool)) (func(), error) { return func() {}, nil }
