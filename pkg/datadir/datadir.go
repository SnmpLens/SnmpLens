// Package datadir says where an account's SnmpLens keeps everything: the MIBs,
// the settings, the history, the secrets. The window, --headless and the server
// an AI agent's program starts must all find the same place, so it is said here
// and nowhere else; whoever is given another one (--data-dir) passes it down.
package datadir

import (
	"os"
	"path/filepath"
)

// Name is the directory's own, below the account's configuration directory.
const Name = "SnmpLens"

// Default is the account's: %APPDATA%\SnmpLens, ~/Library/Application
// Support/SnmpLens or ~/.config/SnmpLens.
func Default() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, Name), nil
}
