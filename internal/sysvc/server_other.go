//go:build !linux

package sysvc

// ServerDir is "": the server is a service on Linux alone.
func ServerDir() string { return "" }

// ServerListens is "": see ServerDir.
func ServerListens() string { return "" }

// InstallServer is refused: the server is a service on Linux alone, and runs in the
// foreground elsewhere.
func InstallServer(string, string, []string, func(string) error, func() error) error {
	return ErrServerByHand
}

// UninstallServer is refused: see InstallServer.
func UninstallServer(bool, []string) error { return ErrServerByHand }

// ServerCredentials are none: systemd gives them.
func ServerCredentials([]string) (map[string][]byte, map[string]error) { return nil, nil }

// SetAside is refused: see InstallServer.
func SetAside([]string, []string) error { return ErrServerByHand }

// SealServerKey is refused: see InstallServer.
func SealServerKey(Sealing) (bool, error) { return false, ErrServerByHand }
