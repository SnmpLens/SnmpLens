package netaddr

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestASystemThatRefusesAnEchoIsExplained(t *testing.T) {
	refused := os.NewSyscallError("socket", syscall.EACCES)
	got := EchoError(refused)
	if !errors.Is(got, refused) || strings.Contains(got.Error(), "ping_group_range") != (runtime.GOOS == "linux") {
		t.Errorf("%v", got)
	}
	// A firewall's refusal is of what was sent.
	for _, other := range []error{nil, errors.New("no such host"), os.NewSyscallError("sendto", syscall.EPERM)} {
		if got := EchoError(other); got != other {
			t.Errorf("%v is said as %v", other, got)
		}
	}
}
