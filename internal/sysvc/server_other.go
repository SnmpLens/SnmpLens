//go:build !linux

package sysvc

// ServerDir is "": the server is a service on Linux alone.
func ServerDir() string { return "" }

// InstallServer is refused: the server is a service on Linux alone, and runs in the
// foreground elsewhere.
func InstallServer(string, string, func(string) error, func(string) error) error {
	return ErrServerByHand
}

// UninstallServer is refused: see InstallServer.
func UninstallServer(bool) error { return ErrServerByHand }
