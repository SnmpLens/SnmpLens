package netaddr

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
)

// EchoError says what keeps this program from sending an echo when the system refused the
// socket for one: on Linux a setting names the groups that may have it. It is anybody on most
// systems and in a container, and nobody on a few.
func EchoError(err error) error {
	if runtime.GOOS == "linux" && errors.Is(err, syscall.EACCES) {
		return fmt.Errorf("%w; net.ipv4.ping_group_range says who may send an echo", err)
	}
	return err
}
