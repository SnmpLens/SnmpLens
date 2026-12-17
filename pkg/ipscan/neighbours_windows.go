package ipscan

import (
	"context"
	"net/netip"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// neighbours runs arp, with no console: SnmpLens is a GUI program, and one
// would flash on the screen for each scan.
func neighbours() map[netip.Addr]string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "arp", "-a")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseArpA(string(out))
}
