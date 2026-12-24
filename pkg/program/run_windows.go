//go:build windows

package program

import (
	"errors"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func runnable(path string) error {
	switch ext := strings.ToLower(filepath.Ext(path)); ext {
	case ".exe", ".com", ".bat", ".cmd":
		return nil
	case ".ps1":
		return cannot("Windows does not run a .ps1 by itself: choose powershell.exe, with -File and the script's path as its arguments")
	default:
		return cannot("%s is not a program: Windows runs .exe, .com, .bat and .cmd files", path)
	}
}

// runTree runs cmd in a job of its own, so that what it started is stopped with
// it, and with no console: a supervision that opened a window at every alert
// would take the keyboard from whoever is typing.
func runTree(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return cmd.Run() // the program alone is stopped, by its own handle
	}
	defer windows.CloseHandle(job)
	cmd.Cancel = func() error {
		err := cmd.Process.Kill()
		_ = windows.TerminateJobObject(job, 1)
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
		_ = windows.AssignProcessToJobObject(job, h)
		_ = windows.CloseHandle(h)
	}
	return cmd.Wait()
}

func notOurs(err error) bool {
	return errors.Is(err, windows.ERROR_BAD_EXE_FORMAT) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)
}
