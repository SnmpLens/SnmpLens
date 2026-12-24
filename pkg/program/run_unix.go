//go:build unix

package program

import (
	"errors"
	"io/fs"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func runnable(path string) error {
	if unix.Access(path, unix.X_OK) != nil {
		return cannot("%s is not marked as a program: chmod +x makes it one", path)
	}
	return nil
}

// runTree runs cmd in a process group of its own, so that what it started is
// stopped with it: killed alone, a script leaves the command it was waiting for.
func runTree(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd.Run()
}

// notOurs reports whether the system refused the file rather than was short of
// something: a script with no #! line, one whose interpreter is not there.
func notOurs(err error) bool {
	return errors.Is(err, syscall.ENOEXEC) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)
}
