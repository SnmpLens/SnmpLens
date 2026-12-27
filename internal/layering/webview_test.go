package layering

import (
	"bytes"
	"os/exec"
	"slices"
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
	"SnmpLens":                  true,
	"SnmpLens/internal/webview": true,
}

// nativeOnly lists the packages that may depend on Gio: the window drawn
// without a webview, with the packages it is built from (its components, its
// icons, its translations), and the root that opens it. The application below
// both windows knows neither.
var nativeOnly = map[string]bool{
	"SnmpLens":                     true,
	"SnmpLens/internal/native/...": true,
}

// agentOnly lists the packages that may depend on the MCP SDK: the server an
// AI agent's program starts, and the command line that starts it. What an
// agent may do is decided below it (internal/app, internal/agent), where a
// protocol's version changes nothing.
var agentOnly = map[string]bool{
	"SnmpLens":                    true,
	"SnmpLens/internal/cli":       true,
	"SnmpLens/internal/mcpserver": true,
}

// serverOnly lists the packages that may depend on the server several people share:
// the command line that starts it. What it serves is below it (internal/app), what it
// says as well (internal/team, internal/accounts), and a window that comes to one needs
// nothing of what lets people in.
var serverOnly = map[string]bool{
	"SnmpLens":              true,
	"SnmpLens/internal/cli": true,
}

func TestOnlyTheCommandLineStartsAServer(t *testing.T) {
	only(t, modulePackages(t), "SnmpLens/internal/server", serverOnly)
}

// Built serveronly, the executable has no window: neither toolkit is in it, so that it
// runs where nothing of a desktop is installed.
func TestTheServerAloneHasNoWindow(t *testing.T) {
	root := map[string][]string{"SnmpLens": modulePackages(t, "-tags", "serveronly")["SnmpLens"]}
	for _, toolkit := range []string{"github.com/wailsapp/", "gioui.org"} {
		only(t, root, toolkit, nil)
	}
	if !slices.Contains(root["SnmpLens"], "SnmpLens/internal/server") {
		t.Error("and it has no server")
	}
}

func TestOnlyTheAgentsServerDependsOnMCP(t *testing.T) {
	only(t, modulePackages(t), "github.com/modelcontextprotocol/", agentOnly)
}

func TestOnlyTheWindowDependsOnWails(t *testing.T) {
	only(t, modulePackages(t), "github.com/wailsapp/", webviewOnly)
}

func TestOnlyTheNativeWindowDependsOnGio(t *testing.T) {
	only(t, modulePackages(t), "gioui.org", nativeOnly)
}

// Built nowebview, the executable carries no Wails at all: what SnmpLens is
// once every page is drawn without the webview, held to it from the start so
// that nothing new comes to need it.
func TestTheBuildWithoutTheWebviewHasNoWails(t *testing.T) {
	pkgs := modulePackages(t, "-tags", "nowebview")
	only(t, pkgs, "github.com/wailsapp/", map[string]bool{"SnmpLens/internal/webview": true})
}

// What signs a release for a test has a key trusted: no program has it in it.
func TestNoProgramTrustsATestsKey(t *testing.T) {
	only(t, modulePackages(t), "SnmpLens/pkg/updater/updatertest", nil)
}

// only fails for each package outside allowed that depends on a package whose
// path starts with prefix.
func only(t *testing.T, pkgs map[string][]string, prefix string, allowed map[string]bool) {
	t.Helper()
	for pkg, deps := range pkgs {
		if allows(allowed, pkg) {
			continue
		}
		for _, dep := range deps {
			if strings.HasPrefix(dep, prefix) {
				t.Errorf("%s depends on %s: %v alone may", pkg, dep, sortedKeys(allowed))
				break
			}
		}
	}
}

// allows says whether pkg is in allowed, by its path or under an entry
// ending in /..., which allows the package and every one below it.
func allows(allowed map[string]bool, pkg string) bool {
	if allowed[pkg] {
		return true
	}
	for a := range allowed {
		if tree, ok := strings.CutSuffix(a, "/..."); ok && (pkg == tree || strings.HasPrefix(pkg, tree+"/")) {
			return true
		}
	}
	return false
}

// modulePackages lists every package of the module with all its dependencies,
// test files left out. -e, because the root package embeds frontend/dist, which
// a checkout does not have until the interface is built: listed with an error,
// its imports are still read.
func modulePackages(t *testing.T, flags ...string) map[string][]string {
	t.Helper()
	args := append([]string{"list", "-e"}, flags...)
	args = append(args, "-f", "{{.ImportPath}} {{join .Deps \" \"}}", "SnmpLens/...")
	cmd := exec.Command("go", args...)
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
