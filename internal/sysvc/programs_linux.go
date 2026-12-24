//go:build linux

package sysvc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const (
	configDir   = "/etc/snmplens"
	programsDir = configDir + "/programs"
)

// ProgramsDir is the only folder the service runs programs from.
func ProgramsDir() (string, error) { return programsDir, nil }

// checkOnlyAdministrators refuses a program anybody but root could change, or
// put another in place of: every directory down to it, and itself. No link is
// followed, since what it leads to may be changed without touching it.
func checkOnlyAdministrators(_, path string) error {
	for p := path; ; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) && p == path {
			return fmt.Errorf("there is no program at %s", path)
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("the service does not follow links to a program: %s is one", p)
		}
		if !rootsAlone(fi) {
			return fmt.Errorf("the service only runs what root alone can change, and %s is not: "+
				"chown root and chmod go-w make it so", p)
		}
		if p == "/" {
			return nil
		}
	}
}

// rootsAlone reports whether a file belongs to root and nobody else may write
// to it.
func rootsAlone(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && fi.Mode().Perm()&0o022 == 0
}

// makeProgramsDir makes the folder, empty, for an administrator to fill.
func makeProgramsDir() error {
	for _, dir := range []string{configDir, programsDir} {
		err := os.Mkdir(dir, 0o755)
		if errors.Is(err, fs.ErrExist) {
			continue // as its administrator left it
		}
		if err == nil {
			err = os.Chmod(dir, 0o755) // whatever the umask took off
		}
		if err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return nil
}

// removeProgramsDir takes the folder away when nothing was put in it.
func removeProgramsDir() {
	_ = os.Remove(programsDir)
	_ = os.Remove(configDir)
}
