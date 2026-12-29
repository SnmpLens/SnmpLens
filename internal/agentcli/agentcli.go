// Package agentcli finds the AI agents installed for the person — Claude Code,
// Codex, Gemini CLI, opencode, Claude Desktop — and adds SnmpLens's MCP server
// to them (design/mcp.md).
//
// Each keeps its servers its own way. A program with a command for it is asked
// through that command, which knows its own file; Claude Desktop has none, and
// its file is written with everything else in it kept.
//
// Nothing here is started until the person opens the Agent section, and
// nothing is changed until they press a button. No credential is read: whether
// a program is signed in is its own business.
package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/datadir"
)

// ServerName is the name the server is added under.
const ServerName = "snmplens"

// State is whether a program would start this copy's server.
type State string

const (
	Absent    State = "absent"    // not added
	Connected State = "connected" // added, and starts this copy
	Elsewhere State = "elsewhere" // added, and starts another copy
	Unknown   State = "unknown"   // it could not be told
)

// Program is an agent found on this machine.
type Program struct {
	ID      string
	Name    string
	Version string
	// Path is what is run; for Claude Desktop, its configuration file.
	Path  string
	State State
	// CanRemove says there is a way to take the server out again.
	CanRemove bool
}

// The programs known, by ID.
const (
	ClaudeCode    = "claude-code"
	ClaudeDesktop = "claude-desktop"
	Codex         = "codex"
	Gemini        = "gemini"
	OpenCode      = "opencode"
)

// kind is how one program is found, read and changed.
type kind struct {
	id, name, command string
	// state reads whether server is what it would start.
	state func(ctx context.Context, m *machine, path string, server []string) State
	// add and remove are the arguments of its command; one without remove has
	// none.
	add    func(server []string) []string
	remove []string
}

var kinds = []kind{
	{
		id: ClaudeCode, name: "Claude Code", command: "claude",
		state: func(ctx context.Context, m *machine, path string, server []string) State {
			out, err := m.run(ctx, path, "mcp", "get", ServerName)
			return claudeState(out, err, server)
		},
		add: func(server []string) []string {
			return append([]string{"mcp", "add", "--scope", "user", ServerName, "--"}, server...)
		},
		remove: []string{"mcp", "remove", "--scope", "user", ServerName},
	},
	{
		id: Codex, name: "Codex", command: "codex",
		state: func(ctx context.Context, m *machine, path string, server []string) State {
			out, err := m.run(ctx, path, "mcp", "get", ServerName, "--json")
			return codexState(out, err, server)
		},
		add: func(server []string) []string {
			return append([]string{"mcp", "add", ServerName, "--"}, server...)
		},
		remove: []string{"mcp", "remove", ServerName},
	},
	{
		id: Gemini, name: "Gemini CLI", command: "gemini",
		state: func(_ context.Context, m *machine, _ string, server []string) State {
			return fileState(filepath.Join(m.home, ".gemini", "settings.json"), server, "mcpServers")
		},
		add: func(server []string) []string {
			return append([]string{"mcp", "add", "--scope", "user", ServerName}, server...)
		},
		remove: []string{"mcp", "remove", "--scope", "user", ServerName},
	},
	{
		id: OpenCode, name: "opencode", command: "opencode",
		state: func(_ context.Context, m *machine, _ string, server []string) State {
			dir := m.env("XDG_CONFIG_HOME")
			if dir == "" {
				dir = filepath.Join(m.home, ".config")
			}
			// Its second version put the servers one level lower.
			for _, name := range []string{"opencode.json", "opencode.jsonc"} {
				path := filepath.Join(dir, "opencode", name)
				for _, at := range [][]string{{"mcp", "servers"}, {"mcp"}} {
					if s := fileState(path, server, at...); s != Absent {
						return s
					}
				}
			}
			return Absent
		},
		add: func(server []string) []string {
			return append([]string{"mcp", "add", "--global", ServerName, "--"}, server...)
		},
	},
}

// machine is where the programs are looked for: this one, or a test's.
type machine struct {
	home, goos string
	env        func(string) string
	run        func(ctx context.Context, path string, args ...string) (string, error)
}

func here() *machine {
	home, _ := os.UserHomeDir()
	return &machine{home: home, goos: runtime.GOOS, env: os.Getenv, run: run}
}

// callTimeout bounds one command of a program. Claude Code starts the server
// to say how it is, which is a second or two.
const callTimeout = 25 * time.Second

// Command is path ready to run with args: no console on Windows, and its own
// directory on the PATH, where the node a script was installed with is — a
// program started from a desktop has none of what a shell's profile adds.
func Command(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	env := slices.DeleteFunc(os.Environ(), func(e string) bool {
		k, _, _ := strings.Cut(e, "=")
		return strings.EqualFold(k, "PATH")
	})
	cmd.Env = append(env, "PATH="+filepath.Dir(path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A project's configuration is read from the directory a program is
	// started in; the person's own is what is meant here.
	cmd.Dir, _ = os.UserHomeDir()
	hide(cmd)
	return cmd
}

func run(ctx context.Context, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	cmd := Command(ctx, path, args...)
	cmd.WaitDelay = time.Second
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if said := lastLine(errs.String() + "\n" + out.String()); said != "" {
			err = fmt.Errorf("%s: %w", said, err)
		}
	}
	return out.String(), err
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if r := []rune(line); len(r) > 200 {
		line = string(r[:200]) + "…"
	}
	return line
}

// dirs are where a program is installed that the PATH of an application
// started from a desktop does not hold.
func (m *machine) dirs() []string {
	h := func(parts ...string) string { return filepath.Join(append([]string{m.home}, parts...)...) }
	out := filepath.SplitList(m.env("PATH"))
	if m.goos == "windows" {
		return append(out, h(".local", "bin"), filepath.Join(m.env("APPDATA"), "npm"), h(".bun", "bin"), h("scoop", "shims"), h(".opencode", "bin"))
	}
	out = append(out, h(".local", "bin"), h(".claude", "local"), h(".opencode", "bin"), h(".bun", "bin"), h(".npm-global", "bin"),
		h(".volta", "bin"), "/usr/local/bin", "/opt/homebrew/bin", "/home/linuxbrew/.linuxbrew/bin")
	// The newest of nvm's versions first.
	nvm, _ := filepath.Glob(h(".nvm", "versions", "node", "*", "bin"))
	slices.SortFunc(nvm, func(a, b string) int { return versionOrder(b, a) })
	return append(out, nvm...)
}

// versionOrder compares two paths, the numbers in them as numbers.
func versionOrder(a, b string) int {
	numbers := regexp.MustCompile(`\d+`)
	pad := func(s string) string {
		return numbers.ReplaceAllStringFunc(s, func(n string) string { return strings.Repeat("0", max(0, 8-len(n))) + n })
	}
	return strings.Compare(pad(a), pad(b))
}

// find is where command is installed; "" when it is not.
func (m *machine) find(command string) string {
	names := []string{command}
	if m.goos == "windows" {
		names = []string{command + ".exe", command + ".cmd"}
	}
	for _, dir := range m.dirs() {
		// A relative entry is whatever directory this process is in.
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, name := range names {
			path := filepath.Join(dir, name)
			info, err := os.Stat(path)
			// Windows keeps no such bit, whichever system m stands for.
			if err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
				return path
			}
		}
	}
	return ""
}

var versionNumber = regexp.MustCompile(`\d+\.\d+[0-9A-Za-z.\-]*`)

// Find is where the program id is installed and the version it answers with.
// One that does not run is not found: an editor's extension leaves a command
// behind that only says how to install the real one.
func Find(ctx context.Context, id string) (path, version string, ok bool) {
	i := slices.IndexFunc(kinds, func(k kind) bool { return k.id == id })
	if i < 0 {
		return "", "", false
	}
	return here().installed(ctx, kinds[i])
}

func (m *machine) installed(ctx context.Context, k kind) (path, version string, ok bool) {
	path = m.find(k.command)
	if path == "" {
		return "", "", false
	}
	out, err := m.run(ctx, path, "--version")
	version = versionNumber.FindString(out)
	return path, version, err == nil && version != ""
}

// List is the programs found, each with whether it starts server, this copy's
// MCP server as a command and its arguments.
func List(ctx context.Context, server []string) []Program { return here().list(ctx, server) }

func (m *machine) list(ctx context.Context, server []string) []Program {
	found := make([]*Program, len(kinds))
	var wg sync.WaitGroup
	for i, k := range kinds {
		wg.Go(func() {
			path, version, ok := m.installed(ctx, k)
			if ok {
				found[i] = &Program{ID: k.id, Name: k.name, Version: version, Path: path,
					State: k.state(ctx, m, path, server), CanRemove: k.remove != nil}
			}
		})
	}
	wg.Wait()
	out := []Program{}
	for _, p := range found {
		if p != nil {
			out = append(out, *p)
		}
	}
	if path := m.desktopFile(); path != "" {
		if info, err := os.Stat(filepath.Dir(path)); err == nil && info.IsDir() {
			out = append(out, Program{ID: ClaudeDesktop, Name: "Claude Desktop", Path: path,
				State: fileState(path, server, "mcpServers"), CanRemove: true})
		}
	}
	return out
}

// ErrNotFound is a program that is no longer there.
var ErrNotFound = errors.New("this program is not installed any more")

// Connect adds the server to the program id, in the place of one of that name.
func Connect(ctx context.Context, id string, server []string) error {
	return here().connect(ctx, id, server)
}

func (m *machine) connect(ctx context.Context, id string, server []string) error {
	if id == ClaudeDesktop {
		return changeFile(m.desktopFile(), func(servers map[string]json.RawMessage) error {
			entry, err := json.Marshal(map[string]any{"command": server[0], "args": server[1:]})
			servers[ServerName] = entry
			return err
		})
	}
	k, path, err := m.known(id)
	if err != nil {
		return err
	}
	// Claude Code refuses a name it already has.
	if k.remove != nil && k.state(ctx, m, path, server) != Absent {
		if _, err := m.run(ctx, path, k.remove...); err != nil {
			return err
		}
	}
	_, err = m.run(ctx, path, k.add(server)...)
	return err
}

// Disconnect takes the server out of the program id.
func Disconnect(ctx context.Context, id string) error { return here().disconnect(ctx, id) }

func (m *machine) disconnect(ctx context.Context, id string) error {
	if id == ClaudeDesktop {
		return changeFile(m.desktopFile(), func(servers map[string]json.RawMessage) error {
			delete(servers, ServerName)
			return nil
		})
	}
	k, path, err := m.known(id)
	if err != nil {
		return err
	}
	if k.remove == nil {
		return fmt.Errorf("%s has no command that removes a server: it is taken out of its configuration by hand", k.name)
	}
	_, err = m.run(ctx, path, k.remove...)
	return err
}

func (m *machine) known(id string) (kind, string, error) {
	i := slices.IndexFunc(kinds, func(k kind) bool { return k.id == id })
	if i < 0 {
		return kind{}, "", ErrNotFound
	}
	path := m.find(kinds[i].command)
	if path == "" {
		return kind{}, "", ErrNotFound
	}
	return kinds[i], path, nil
}

// same says whether command is what server is.
func same(command, server []string) State {
	if slices.Equal(command, server) {
		return Connected
	}
	return Elsewhere
}

// claudeState reads `claude mcp get`: a line for the command and one for its
// arguments, joined by spaces.
func claudeState(out string, err error, server []string) State {
	field := func(name string) (string, bool) {
		for line := range strings.Lines(out) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), name+":"); ok {
				return strings.TrimSpace(v), true
			}
		}
		return "", false
	}
	command, ok := field("Command")
	if !ok {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return Absent
		}
		return Unknown
	}
	args, _ := field("Args")
	return same([]string{command, args}, []string{server[0], strings.Join(server[1:], " ")})
}

func codexState(out string, err error, server []string) State {
	var got struct {
		Transport struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"transport"`
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return Absent
		}
		return Unknown
	}
	if json.Unmarshal([]byte(out), &got) != nil {
		return Unknown
	}
	return same(append([]string{got.Transport.Command}, got.Transport.Args...), server)
}

// fileState reads the server's entry of a JSON file, in the object at the path
// at. A file with comments in it is not read, and says nothing.
func fileState(path string, server []string, at ...string) State {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(bytes.TrimSpace(body)) == 0 {
		return Absent
	}
	if err != nil {
		return Unknown
	}
	for _, key := range append(slices.Clone(at), ServerName) {
		var m map[string]json.RawMessage
		if json.Unmarshal(body, &m) != nil {
			return Unknown
		}
		inner, ok := m[key]
		if !ok {
			return Absent
		}
		body = inner
	}
	var entry struct {
		Command json.RawMessage `json:"command"`
		Args    []string        `json:"args"`
	}
	if json.Unmarshal(body, &entry) != nil {
		return Unknown
	}
	var word string
	var words []string
	if json.Unmarshal(entry.Command, &word) == nil {
		return same(append([]string{word}, entry.Args...), server)
	}
	if json.Unmarshal(entry.Command, &words) == nil {
		return same(words, server)
	}
	return Elsewhere
}

// desktopFile is where Claude Desktop keeps its servers; "" where there is no
// Claude Desktop.
func (m *machine) desktopFile() string {
	const name = "claude_desktop_config.json"
	switch m.goos {
	case "darwin":
		return filepath.Join(m.home, "Library", "Application Support", "Claude", name)
	case "windows":
		if dir := m.env("APPDATA"); dir != "" {
			return filepath.Join(dir, "Claude", name)
		}
	}
	return ""
}

// changeFile rewrites the mcpServers of a JSON file, everything else in it kept
// as it was written, and the file from before beside it. One that cannot be
// read is left alone: it is another program's, and may hold what this does not
// understand.
func changeFile(path string, change func(map[string]json.RawMessage) error) error {
	if path == "" {
		return ErrNotFound
	}
	body, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	doc, servers := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &doc); err != nil {
			return fmt.Errorf("%s cannot be read, and is left as it is: %w", path, err)
		}
		if raw, ok := doc["mcpServers"]; ok {
			if err := json.Unmarshal(raw, &servers); err != nil {
				return fmt.Errorf("%s cannot be read, and is left as it is: %w", path, err)
			}
		}
		if servers == nil {
			servers = map[string]json.RawMessage{}
		}
		if err := os.WriteFile(path+".before-snmplens", body, 0o600); err != nil {
			return err
		}
	}
	if err := change(servers); err != nil {
		return err
	}
	if doc["mcpServers"], err = json.Marshal(servers); err != nil {
		return err
	}
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(doc); err != nil {
		return err
	}
	tmp := path + ".snmplens-new"
	if err := os.WriteFile(tmp, out.Bytes(), 0o600); err != nil {
		return err
	}
	if err := datadir.Replace(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
