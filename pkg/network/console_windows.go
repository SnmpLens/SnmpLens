package network

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// withoutConsole has a program run with no console of its own: a window that has none is
// given one otherwise, black, over what the person is looking at.
func withoutConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
