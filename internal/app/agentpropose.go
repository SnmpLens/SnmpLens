package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
)

// What the agent's process reads and checks to correct a MIB or write a
// preset. It writes neither: a proposal is the window's to show and the
// person's to apply (internal/agent).

// MibText is a MIB file's text as the person sees it.
type MibText struct {
	File, Text string
	// Unsaved is set when it is the editor's, with changes not saved yet.
	Unsaved bool
}

// MibFile reads a file of the library by its name: the editor's unsaved text
// of it when there is one, else the file.
func (r *AgentReader) MibFile(ctx context.Context, file string) (MibText, error) {
	if _, err := r.MIBs(ctx); err != nil {
		return MibText{}, err
	}
	name, err := MibFileName(file)
	if err != nil {
		return MibText{}, err
	}
	path, err := mib.SafeMibPath(r.a.persistentMibDir, name)
	if err != nil {
		return MibText{}, err
	}
	draft, err := os.ReadFile(filepath.Join(r.dir, mibDraftDirName, name+".draft"))
	if err == nil && len(draft) > 0 {
		return MibText{File: name, Text: lines(string(draft)), Unsaved: true}, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if added, ok := r.a.mibService.FilePath(name); ok {
			raw, err = os.ReadFile(added)
		} else {
			return MibText{}, fmt.Errorf("SnmpLens has no MIB file named %q: mib_find_module gives the files", name)
		}
	}
	if err != nil {
		return MibText{}, err
	}
	text, _, _ := mib.DecodeSource(raw)
	return MibText{File: name, Text: lines(text)}, nil
}

// lines is text with the line ends the editor keeps.
func lines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// CheckMib is what the editor would find in a text: its problems, the worst
// first, and the names it uses and does not import.
func (r *AgentReader) CheckMib(ctx context.Context, text string) ([]mib.Diagnostic, []mib.MissingImport, error) {
	if _, err := r.MIBs(ctx); err != nil {
		return nil, nil, err
	}
	an, err := within(ctx, func() (mib.Analysis, error) {
		an := mib.AnalyseAll(text, mib.Symbols())
		rank := map[string]int{mib.SevError: 0, mib.SevWarning: 1}
		of := func(d mib.Diagnostic) int {
			if n, ok := rank[d.Severity]; ok {
				return n
			}
			return 2
		}
		slices.SortStableFunc(an.Diagnostics, func(a, b mib.Diagnostic) int { return of(a) - of(b) })
		return an, nil
	})
	return an.Diagnostics, an.Missing, err
}

// CheckPreset is what the import would find in a preset, and its cost.
func (r *AgentReader) CheckPreset(p preset.Preset) ([]preset.Error, PresetCost, error) {
	if err := r.Allowed(); err != nil {
		return nil, PresetCost{}, err
	}
	return checkPreset(p)
}

func checkPreset(p preset.Preset) ([]preset.Error, PresetCost, error) {
	body, err := json.Marshal(p)
	if err != nil {
		return nil, PresetCost{}, err
	}
	read, errs := preset.Parse(body)
	return errs, presetCost(read), nil
}

// CheckPreset is a proposed preset's problems and cost, for the window.
func (l *Lifecycle) CheckPreset(p preset.Preset) PresetDetail {
	errs, cost, err := checkPreset(p)
	if err != nil {
		errs = append(errs, preset.Error{Message: err.Error()})
	}
	return PresetDetail{Preset: p, Errors: nonNilErrors(errs), Cost: cost}
}

// AddPreset writes a proposed preset into the library, under a name drawn
// from its own that no file has, and gives that name.
func (l *Lifecycle) AddPreset(p preset.Preset) (string, error) {
	if errs, _, err := checkPreset(p); err != nil {
		return "", err
	} else if len(errs) > 0 {
		return "", errs[0]
	}
	body, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	stem := presetStem(p.Name)
	for n := 1; ; n++ {
		name := stem + ".json"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.json", stem, n)
		}
		path, err := l.a.resolvePresetPath(name)
		if err != nil {
			return "", err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) && n < 1000 {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(append(body, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(path)
			return "", err
		}
		return name, nil
	}
}

// presetStem is a preset's name as a file's: letters and digits of ASCII,
// what is between them a hyphen.
func presetStem(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	stem := strings.Join(words, "-")
	if len(stem) > 60 {
		stem = strings.TrimRight(stem[:60], "-")
	}
	if stem == "" {
		return "preset"
	}
	// CON, NUL and the like are devices on Windows, whatever their extension.
	if len(stem) <= 4 {
		return "preset-" + stem
	}
	return stem
}

// assistantCommand is the MCP server as the Assistant starts it: with the
// tools that propose.
func assistantCommand() []string { return append(agentCommand(), "--"+agent.AssistantFlag) }
