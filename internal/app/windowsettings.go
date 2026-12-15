package app

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
)

// WindowSettings is what a window drawn in Go reads of the settings document
// the webview writes (`settings`, see state.go), with settingsStore's defaults
// where the document says nothing: the same values both windows show.
type WindowSettings struct {
	Theme  string `json:"theme"`
	Locale string `json:"locale"`
	// Targets is the list as the settings hold it, one per line.
	Targets     string `json:"targets"`
	SnmpVersion string `json:"snmpVersion"`
	TrapPort    int    `json:"trapPort"`
}

// The defaults of frontend/src/stores/settingsStore.js for what is read here.
var windowDefaults = WindowSettings{Targets: "127.0.0.1", SnmpVersion: "v2c", TrapPort: 162}

// TargetList is the targets, one per line and blank lines left out, as the
// header counts them (App.svelte, targetCount).
func (s WindowSettings) TargetList() []string {
	var out []string
	for _, t := range strings.Split(s.Targets, "\n") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (a *App) windowSettings() WindowSettings {
	s := windowDefaults
	docs, err := a.StateLoad()
	if err != nil {
		log.Printf("settings: %v; the window opens on the defaults", err)
		return s
	}
	raw, ok := docs["settings"]
	if !ok {
		return s
	}
	// Field by field, as withDefaults merges: a value of the wrong type is
	// the default, and the others are kept.
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil {
		return s
	}
	str := func(key string, into *string) {
		var v string
		if r, ok := fields[key]; ok && json.Unmarshal(r, &v) == nil {
			*into = v
		}
	}
	str("theme", &s.Theme)
	str("locale", &s.Locale)
	str("targets", &s.Targets)
	str("snmpVersion", &s.SnmpVersion)
	var port int
	if r, ok := fields["trapPort"]; ok && json.Unmarshal(r, &port) == nil && port > 0 && port < 65536 {
		s.TrapPort = port
	}
	return s
}

// settingsMu serialises a read, change and write of the settings document by
// a window drawn in Go. The webview writes it whole from the renderer, and
// the two windows are never open at once (Lifecycle.Claim).
var settingsMu sync.Mutex

// setSetting writes one field of the settings document and keeps every other
// as it was written, the sealed credentials included.
func (a *App) setSetting(key string, value any) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	docs, err := a.StateLoad()
	if err != nil {
		return err
	}
	fields := map[string]json.RawMessage{}
	if raw, ok := docs["settings"]; ok {
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			// Writing over a document that cannot be read would lose it.
			return fmt.Errorf("the settings cannot be read: %w", err)
		}
	}
	v, err := json.Marshal(value)
	if err != nil {
		return err
	}
	fields[key] = v
	out, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return a.StateSave("settings", string(out))
}
