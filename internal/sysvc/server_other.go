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

// UpdateDir is nowhere: see InstallServer.
const UpdateDir = ""

// Owner is the package a program came in.
type Owner struct{ Manager, Package string }

// Before is the program an update took the place of.
type Before struct {
	Version, Program string
	Steps            map[string]int
}

// ServerProgram is "": see ServerDir. So is what follows, which is of the server of a computer
// that has none.
func ServerProgram() string { return "" }

func OwnerOf(string) Owner                   { return Owner{} }
func ServerAlone(string) bool                { return false }
func VersionOf(string) string                { return "" }
func BeginUpdate() (func(), error)           { return nil, ErrServerByHand }
func KeepBefore(Before) error                { return ErrServerByHand }
func KeptBefore() (Before, error)            { return Before{}, ErrServerByHand }
func PutBack(Before) error                   { return ErrServerByHand }
func PutProgram(string, Owner, string) error { return ErrServerByHand }
func StopServer() error                      { return ErrServerByHand }
func StartServer() error                     { return ErrServerByHand }
