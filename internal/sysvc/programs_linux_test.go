//go:build linux

package sysvc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests do not run as root, so what root alone can change is what the
// system has of it.
func TestTheServiceRunsOnlyWhatRootAlonePutThere(t *testing.T) {
	sh, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Skip("no shell")
	}
	dir := filepath.Dir(sh)
	if err := checkProgram(dir, sh); err != nil {
		t.Errorf("%s: %v", sh, err)
	}

	mine := t.TempDir()
	own := filepath.Join(mine, "notify.sh")
	if err := os.WriteFile(own, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(mine, "sh")
	if err := os.Symlink(sh, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, path, why string }{
		{dir, own, "is not in it"},
		{dir, dir, "is not in it"},
		{dir, dir + "/../../etc/passwd", "is not in it"},
		{dir, "sh", "is not in it"},
		{dir + "/python", dir + "/python3", "is not in it"}, // a name that begins like the folder's
		{mine, link, "links"},
		{dir, filepath.Join(dir, "no-such-program"), "there is no program"},
	} {
		if err := checkProgram(c.dir, c.path); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s in %s: %v", c.path, c.dir, err)
		}
	}
	if os.Geteuid() != 0 {
		if err := checkProgram(mine, own); err == nil || !strings.Contains(err.Error(), "root alone") {
			t.Errorf("a program of mine: %v", err)
		}
	}
}
