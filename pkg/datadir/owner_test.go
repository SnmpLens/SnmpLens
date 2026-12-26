//go:build !windows && !js

package datadir

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A folder nobody here may write in is said to be whose it is.
func TestAFolderOfAnotherAccount(t *testing.T) {
	dir := t.TempDir()
	if err := Writable(dir); err != nil {
		t.Errorf("one's own: %v", err)
	}
	if err := Writable(filepath.Join(dir, "nowhere")); err != nil {
		t.Errorf("one that is not there is for what comes next to say: %v", err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := Writable(dir); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("of the account %d", os.Geteuid())) {
		t.Errorf("%v", err)
	}
}
