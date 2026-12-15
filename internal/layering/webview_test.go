package layering

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// webviewOnly lists the packages that may depend on Wails, directly or not.
//
// Everything else in the module must build and run without it. The
// supervision engine, --headless and the system service run with no window,
// and a package that reaches for the Wails runtime there is handed a context
// the runtime did not issue — which it answers by ENDING THE PROCESS. And the
// interface is to be replaceable (design/native-ui.md): a package that drew
// Wails in, three of them in pkg/ until December 2026, is one more place the
// webview has to be cut out of.
var webviewOnly = map[string]bool{
	"SnmpLens":              true,
	"SnmpLens/internal/app": true,
}

func TestOnlyTheWindowDependsOnWails(t *testing.T) {
	for pkg, deps := range modulePackages(t) {
		if webviewOnly[pkg] {
			continue
		}
		for _, dep := range deps {
			if strings.HasPrefix(dep, "github.com/wailsapp/") {
				t.Errorf("%s depends on %s: only %v may", pkg, dep, sortedKeys(webviewOnly))
				break
			}
		}
	}
}

// modulePackages lists every package of the module with all its dependencies,
// test files left out. -e, because the root package embeds frontend/dist, which
// a checkout does not have until the interface is built: listed with an error,
// its imports are still read.
func modulePackages(t *testing.T) map[string][]string {
	t.Helper()
	gobin := filepath.Join(runtime.GOROOT(), "bin", "go")
	cmd := exec.Command(gobin, "list", "-e", "-f", "{{.ImportPath}} {{join .Deps \" \"}}", "SnmpLens/...")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	pkgs := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		pkgs[fields[0]] = fields[1:]
	}
	if len(pkgs) < 20 || pkgs["SnmpLens/internal/engine"] == nil {
		t.Fatalf("go list found %d packages, the engine's not among them: the rule checks nothing", len(pkgs))
	}
	return pkgs
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
