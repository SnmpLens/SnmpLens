//go:build !windows && !js

package datadir

import (
	"errors"
	"os"
	"syscall"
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
