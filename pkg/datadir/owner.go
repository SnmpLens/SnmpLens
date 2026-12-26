//go:build !windows && !js

package datadir

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// ActAsOwner has a command root runs on dir go on as whoever dir belongs to: a
// service's own account, which must be able to read what is written beside its
// database, and which could otherwise have root write through a link it left
// there. It does nothing for anybody else, nor where dir is root's or is not
// there yet.
func ActAsOwner(dir string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return nil
	}
	return errors.Join(syscall.Setgroups([]int{int(st.Gid)}), syscall.Setgid(int(st.Gid)), syscall.Setuid(int(st.Uid)))
}

// Writable says whose dir is when whoever runs this may not write in it, as a container
// given a folder of its computer may not.
func Writable(dir string) error {
	if err := unix.Access(dir, unix.R_OK|unix.W_OK|unix.X_OK); !errors.Is(err, os.ErrPermission) {
		return nil // or what comes next says what is wrong
	}
	whose := "another account"
	if info, err := os.Stat(dir); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			whose = fmt.Sprintf("the account %d", st.Uid)
		}
	}
	return fmt.Errorf("%s is of %s, and the account %d, which runs this, may not write in it", dir, whose, os.Geteuid())
}
