//go:build linux || windows

package sysvc

import (
	"fmt"
	"path/filepath"
	"strings"

	"SnmpLens/internal/engine"
)

// A notification may run a program, and the service runs it as its own account,
// which holds every credential. Whoever may drive the service is an ordinary
// user, so what it runs is only what an administrator put in ProgramsDir: a
// path of their choice, or a file there they could rewrite, would hand them
// that account. An interpreter put there would as well, since the arguments are
// theirs to write.

// ServicePrograms is that rule as the engine applies it. A server for several people
// (internal/server) is held to it too: those who set its destinations have no account
// on its computer.
func ServicePrograms() engine.Programs {
	dir, err := ProgramsDir()
	if err != nil {
		return engine.Programs{Check: func(string) error { return err }}
	}
	return engine.Programs{Folder: dir, Check: func(path string) error { return checkProgram(dir, path) }}
}

// checkProgram says why the service will not run a program.
func checkProgram(dir, path string) error {
	if !below(path, dir) {
		return fmt.Errorf("the service only runs programs from %s, where an administrator puts them: %s is not in it", dir, path)
	}
	return checkOnlyAdministrators(dir, filepath.Clean(path))
}

// below reports whether path is in dir, or in a folder of it.
func below(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && filepath.IsAbs(path) && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
