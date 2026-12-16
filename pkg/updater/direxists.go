//go:build !js

package updater

import "os"

// dirExists is how the platforms find a package manager's directory beside a
// copy (apply_*.go); a browser has neither.
func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}
