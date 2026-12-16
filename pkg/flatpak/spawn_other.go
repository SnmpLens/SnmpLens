//go:build !linux

package flatpak

import "errors"

// Spawn is Linux's: there is no Flatpak anywhere else.
func Spawn(argv []string) error {
	return errors.New("flatpak: no sandbox on this system")
}
