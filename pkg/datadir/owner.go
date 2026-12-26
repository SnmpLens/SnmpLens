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
	uid, gid, err := ownerFor(dir)
	if err != nil || uid == 0 {
		return err
	}
	return errors.Join(syscall.Setgroups([]int{gid}), syscall.Setgid(gid), syscall.Setuid(uid))
}

// AsOwner has root do one thing as ActAsOwner has it do all the rest, and be root again.
func AsOwner(dir string, do func() error) error {
	uid, gid, err := ownerFor(dir)
	if err != nil {
		return err
	}
	if uid == 0 {
		return do()
	}
	groups, err := syscall.Getgroups()
	if err != nil {
		return err
	}
	if err = errors.Join(syscall.Setgroups([]int{gid}), syscall.Setegid(gid), syscall.Seteuid(uid)); err == nil {
		err = do()
	}
	return errors.Join(err, syscall.Seteuid(0), syscall.Setegid(0), syscall.Setgroups(groups))
}

// ownerFor is whom root is to be for a directory, 0 when whoever this is goes on as they are.
func ownerFor(dir string) (uid, gid int, err error) {
	if os.Geteuid() != 0 {
		return 0, 0, nil
	}
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, nil
	}
	return int(st.Uid), int(st.Gid), nil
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
