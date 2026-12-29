// Package agent is what an AI agent may do through SnmpLens, and what it did:
// the access the person gave it in Settings > Agent (agent.json) and the
// record of its calls (agent-log.jsonl), both beside service.json.
//
// Two processes share them: the window, which writes the access and shows the
// record, and `SnmpLens mcp` (internal/mcpserver), started by the agent's own
// program, which reads the access at every call and writes the record. So an
// access taken back holds from the agent's next question, without anything to
// restart.
package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// FileName is the access's name in the SnmpLens configuration directory.
const FileName = "agent.json"

// Access is what the person allows.
type Access struct {
	// Enabled is whether an agent may use SnmpLens at all.
	Enabled bool `json:"enabled"`
	// Targets are the addresses it may query, as the target list writes them.
	// One that is not in that list any more gives access to nothing.
	Targets []string `json:"targets"`
	// Writes is whether an agent that may propose may propose values to write to them.
	// Each is shown to the person, and sent by the window when they say so.
	Writes bool `json:"writes,omitempty"`
	// Proposes is whether an agent connected from outside may propose too, as the Assistant
	// does: the window shows what it does in the same cards.
	Proposes bool `json:"proposes,omitempty"`
	// Tests is whether it may test the network, and Places where it may besides
	// the targets above and the reference servers of the settings: addresses,
	// ranges and domains, as ParsePlace reads them.
	Tests  bool     `json:"tests,omitempty"`
	Places []string `json:"places,omitempty"`
}

// Allows says whether the agent may query address.
func (a Access) Allows(address string) bool {
	return a.Enabled && slices.Contains(a.Targets, address)
}

// Path is the file in dir.
func Path(dir string) string { return filepath.Join(dir, FileName) }

// Load reads the access. A file that is absent allows nothing, and neither
// does one that cannot be read, whose error is returned beside it: a damaged
// file must never be read as a permission.
func Load(dir string) (Access, error) {
	raw, err := os.ReadFile(Path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return Access{Targets: []string{}}, nil
	}
	if err != nil {
		return Access{Targets: []string{}}, err
	}
	var a Access
	if err := json.Unmarshal(raw, &a); err != nil {
		return Access{Targets: []string{}}, err
	}
	if a.Targets == nil {
		a.Targets = []string{}
	}
	return a, nil
}

// changing serialises the window's changes, each of which reads the file,
// changes it and writes it.
var changing sync.Mutex

// Change reads the access, has change change it, and writes it. A file that
// cannot be read is written over: it allowed nothing.
func Change(dir string, change func(*Access)) (Access, error) {
	changing.Lock()
	defer changing.Unlock()
	a, _ := Load(dir)
	change(&a)
	if a.Targets == nil {
		a.Targets = []string{}
	}
	raw, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return a, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return a, err
	}
	return a, replace(Path(dir), append(raw, '\n'))
}

// replace writes path through a temporary file renamed over it, so that the
// other process reads the old file or the new one whole.
func replace(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".agent-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		// Windows refuses a rename over a file the other process has open at
		// that instant. Read half-written, it does not parse and allows
		// nothing.
		if errors.Is(err, fs.ErrPermission) {
			return os.WriteFile(path, body, 0o600)
		}
		return err
	}
	return nil
}
