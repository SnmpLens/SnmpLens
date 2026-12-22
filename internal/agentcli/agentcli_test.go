package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var server = []string{"/opt/Snmp Lens/SnmpLens", "mcp"}

// exited is the error of a command that ran and failed.
func exited(t *testing.T) error {
	t.Helper()
	_, err := run(context.Background(), os.Args[0], "-test.run=^$", "-no-such-flag")
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("%v is not a command's failure", err)
	}
	return err
}

// What each program prints, as the versions of December 2026 print it.
func TestWhetherAProgramStartsThisCopyIsRead(t *testing.T) {
	failed := exited(t)
	const claude = "snmplens:\n  Scope: User config (available in all your projects)\n  Status: ✔ Connected\n  Type: stdio\n  Command: /opt/Snmp Lens/SnmpLens\n  Args: mcp\n\nTo remove this server, run: claude mcp remove snmplens -s user\n"
	const codex = `{"name":"snmplens","enabled":true,"transport":{"type":"stdio","command":"/opt/Snmp Lens/SnmpLens","args":["mcp"],"env":null}}`
	for _, c := range []struct {
		what string
		got  State
		want State
	}{
		{"claude, this copy", claudeState(claude, nil, server), Connected},
		{"claude, another", claudeState(claude, nil, []string{"/usr/bin/snmplens", "mcp"}), Elsewhere},
		{"claude, none", claudeState("", failed, server), Absent},
		{"claude, too slow", claudeState("", context.DeadlineExceeded, server), Unknown},
		{"codex, this copy", codexState(codex, nil, server), Connected},
		{"codex, another", codexState(codex, nil, []string{"/other", "mcp"}), Elsewhere},
		{"codex, none", codexState("", failed, server), Absent},
		{"codex, not JSON", codexState("hello", nil, server), Unknown},
	} {
		if c.got != c.want {
			t.Errorf("%s: %s, want %s", c.what, c.got, c.want)
		}
	}
	dir := t.TempDir()
	file := func(body string) string {
		path := filepath.Join(dir, "f.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, c := range []struct {
		body string
		at   []string
		want State
	}{
		{`{"mcpServers":{"snmplens":{"command":"/opt/Snmp Lens/SnmpLens","args":["mcp"]}}}`, []string{"mcpServers"}, Connected},
		{`{"mcp":{"servers":{"snmplens":{"type":"local","command":["/opt/Snmp Lens/SnmpLens","mcp"]}}}}`, []string{"mcp", "servers"}, Connected},
		{`{"mcp":{"snmplens":{"type":"local","command":["/other","mcp"]}}}`, []string{"mcp"}, Elsewhere},
		{`{"mcpServers":{}}`, []string{"mcpServers"}, Absent},
		{`{"theme":"dark"}`, []string{"mcpServers"}, Absent},
		{"", []string{"mcpServers"}, Absent},
		{"{ // mine\n}", []string{"mcpServers"}, Unknown},
	} {
		if got := fileState(file(c.body), server, c.at...); got != c.want {
			t.Errorf("%s: %s, want %s", c.body, got, c.want)
		}
	}
	if got := fileState(filepath.Join(dir, "none.json"), server, "mcpServers"); got != Absent {
		t.Errorf("no file: %s", got)
	}
}

func TestClaudeDesktopsFileKeepsTheRest(t *testing.T) {
	home := t.TempDir()
	m := &machine{home: home, goos: "darwin", env: func(string) string { return "" }}
	path := m.desktopFile()
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const before = `{"globalShortcut":"Alt+<Space>","mcpServers":{"files":{"command":"npx","env":{"KEY":"k"}}},"big":12345678901234567890}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.connect(ctx, ClaudeDesktop, server); err != nil {
		t.Fatal(err)
	}
	list := m.list(ctx, server)
	if i := slices.IndexFunc(list, func(p Program) bool { return p.ID == ClaudeDesktop }); i < 0 || list[i].State != Connected {
		t.Errorf("once connected: %+v", list)
	}
	body, _ := os.ReadFile(path)
	for _, kept := range []string{`"Alt+<Space>"`, `"KEY": "k"`, "12345678901234567890"} {
		if !strings.Contains(string(body), kept) {
			t.Errorf("%s is lost: %s", kept, body)
		}
	}
	if err := m.disconnect(ctx, ClaudeDesktop); err != nil {
		t.Fatal(err)
	}
	body, _ = os.ReadFile(path)
	var doc map[string]map[string]any
	_ = json.Unmarshal(body, &doc)
	if doc["mcpServers"]["files"] == nil || doc["mcpServers"][ServerName] != nil {
		t.Errorf("once taken out: %s", body)
	}
	// One that cannot be read is another program's to repair.
	if err := os.WriteFile(path, []byte("{ // mine\n}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.connect(ctx, ClaudeDesktop, server); err == nil {
		t.Error("a file that cannot be read was written over")
	}
	if body, _ := os.ReadFile(path); string(body) != "{ // mine\n}" {
		t.Errorf("it is now %s", body)
	}
}

func TestAProgramIsFoundOutsideThePathAndMustAnswer(t *testing.T) {
	home := t.TempDir()
	calls := []string{}
	m := &machine{home: home, goos: "linux", env: func(string) string { return "" },
		run: func(_ context.Context, path string, args ...string) (string, error) {
			calls = append(calls, strings.Join(args, " "))
			switch {
			case args[0] != "--version":
				return "", exited(t)
			case strings.Contains(path, "opencode"):
				return "not installed: run it in a terminal", nil
			}
			return "2.1.355 (Claude Code)\n", nil
		}}
	for _, name := range []string{".nvm/versions/node/v9.1.0/bin/claude", ".nvm/versions/node/v24.13.0/bin/claude", ".opencode/bin/opencode"} {
		path := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	path, version, ok := m.installed(ctx, kinds[0])
	if !ok || version != "2.1.355" || !strings.Contains(path, "v24.13.0") {
		t.Errorf("claude: %s %s %v", path, version, ok)
	}
	if _, _, ok := m.installed(ctx, kinds[3]); ok {
		t.Error("a command that only says how to install it is taken for the program")
	}
	calls = nil
	if err := m.connect(ctx, ClaudeCode, server); err == nil || calls[len(calls)-1] != "mcp add --scope user snmplens -- /opt/Snmp Lens/SnmpLens mcp" {
		t.Errorf("connecting: %v, %q", err, calls)
	}
}
