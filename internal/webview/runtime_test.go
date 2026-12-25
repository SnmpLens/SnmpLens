package webview

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ready_windows.go asks what Wails asks when it starts, so that a start never
// reaches Wails's own answer to a missing runtime: the version it wants is in a
// package nobody else may import, and is read from its source.
func TestTheOldestRuntimeIsWailss(t *testing.T) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v2").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	theirs, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "internal", "wv2installer", "wv2installer.go"))
	if err != nil {
		t.Fatal(err)
	}
	ours, err := os.ReadFile("ready_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	version := func(src []byte, name string) string {
		m := regexp.MustCompile(`(?i)const ` + name + `(?: string)? = "([0-9.]+)"`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("no %s", name)
		}
		return string(m[1])
	}
	if a, b := version(theirs, "MinimumRuntimeVersion"), version(ours, "minimumRuntime"); a != b {
		t.Errorf("Wails opens a window from WebView2 %s, and SnmpLens looks for %s", a, b)
	}
}
