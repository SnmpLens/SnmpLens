package flatpak

import (
	"fmt"
	"os"
	"syscall"

	"github.com/godbus/dbus/v5"
)

const (
	portalName = "org.freedesktop.portal.Flatpak"
	portalPath = dbus.ObjectPath("/org/freedesktop/portal/Flatpak")
)

// Spawn starts argv in a new sandbox of this application, through the Flatpak
// portal, and returns once the portal has started it. A child of this process
// would live in this sandbox's process namespace and end with it.
//
// flatpak-spawn asks the same portal and then WAITS for what it started, to
// pass its exit status on. Started by a copy about to quit, it was left behind
// in that copy's sandbox, which stayed up — a second instance in `flatpak ps` —
// for as long as the new copy ran, one more at every restart. Nothing of this
// sandbox waits for what the portal's Spawn starts.
//
// The new copy writes where this one writes, as flatpak-spawn's did: its
// standard output and error are this process's.
func Spawn(argv []string) error {
	if len(argv) == 0 {
		return fmt.Errorf("nothing to start")
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("reach the Flatpak portal: %w", err)
	}
	defer conn.Close()
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "/"
	}
	var fds []int
	if conn.SupportsUnixFDs() {
		fds = openOf(1, 2)
	}
	var pid uint32
	call := conn.Object(portalName, portalPath).Call(portalName+".Spawn", 0, spawnArgs(cwd, argv, fds)...)
	if err := call.Store(&pid); err != nil {
		return fmt.Errorf("the Flatpak portal did not start %s: %w", argv[0], err)
	}
	return nil
}

// spawnArgs are the portal's Spawn arguments, (ay cwd_path, aay argv, a{uh}
// fds, a{ss} envs, u flags, a{sv} options): the paths and arguments as byte
// strings ENDING IN A NUL, as the portal reads them — without one, it reads
// nothing. No environment and no flag: the sandbox of a new start, the version
// this one runs, as flatpak-spawn asks by default.
func spawnArgs(cwd string, argv []string, fds []int) []interface{} {
	args := make([][]byte, len(argv))
	for i, a := range argv {
		args[i] = byteString(a)
	}
	passed := map[uint32]dbus.UnixFD{}
	for _, fd := range fds {
		passed[uint32(fd)] = dbus.UnixFD(fd)
	}
	return []interface{}{byteString(cwd), args, passed, map[string]string{}, uint32(0), map[string]dbus.Variant{}}
}

func byteString(s string) []byte {
	return append([]byte(s), 0)
}

// openOf keeps the descriptors that are open: one that is not cannot be passed,
// and would fail the whole call.
func openOf(fds ...int) []int {
	var open []int
	for _, fd := range fds {
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) == nil {
			open = append(open, fd)
		}
	}
	return open
}
