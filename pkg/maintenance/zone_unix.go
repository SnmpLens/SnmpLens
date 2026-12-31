//go:build !windows && !js

package maintenance

import (
	"os"
	"path/filepath"
	"strings"
)

// localNames are what the system may call its zone: a variable, the file its clock's rules are
// linked to, or a file that says so.
func localNames() []string {
	names := []string{strings.TrimPrefix(os.Getenv("TZ"), ":")}
	if to, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if _, name, there := strings.Cut(to, "/zoneinfo/"); there {
			names = append(names, strings.TrimPrefix(strings.TrimPrefix(name, "posix/"), "right/"))
		}
	}
	if said, err := os.ReadFile("/etc/timezone"); err == nil {
		names = append(names, strings.TrimSpace(string(said)))
	}
	return names
}
