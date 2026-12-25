package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"SnmpLens/internal/windowpref"
)

// What 1.11 or earlier kept is handed over at the first start after the update
// (HandOverDue), before Go holds a document of its own. Where the classic
// window could not open then, the native one was used meanwhile and wrote its
// own: a document Go holds wins over the webview's (persist.js), so one theme
// chosen here was enough for the targets and their credentials to stay behind
// for good. While a hand-over is owed, the two are laid together instead.

// InterfaceBringOver lays the documents an earlier version kept under those
// written since, where a hand-over is owed, and says whether it did. before
// holds the documents of the webview's storage that differ from Go's.
//
// Asked at every start of the classic window, and answered by nothing unless a
// hand-over is owed: what that storage holds otherwise is a copy of Go's, and
// an older one would bring back a target deleted since.
func (a *App) InterfaceBringOver(before map[string]string) (bool, error) {
	if !windowpref.Load(a.configDir).Owed {
		return false, nil
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	held, err := a.StateLoad()
	if err != nil {
		return false, err
	}
	keys := make([]string, 0, len(before))
	for key := range before {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var failed []error
	for _, key := range keys {
		doc := before[key]
		if now, ok := held[key]; ok {
			if doc, err = layOver(key, before[key], now); err != nil {
				// One of the two is not a document: Go's stays as it is.
				failed = append(failed, fmt.Errorf("%s: %w", key, err))
				continue
			}
		}
		if err := a.StateSave(key, doc); err != nil {
			failed = append(failed, err)
		}
	}
	if err := errors.Join(failed...); err != nil {
		return false, err
	}
	return true, windowpref.Settle(a.configDir)
}

// layOver is one document with now laid over before: an object's fields
// together, now's winning, and a list's entries together, now's in the place of
// before's where the two are one entry.
func layOver(key, before, now string) (string, error) {
	var b, n any
	if err := decodeNumbers(before, &b); err != nil {
		return "", err
	}
	if err := decodeNumbers(now, &n); err != nil {
		return "", err
	}
	merged := together(b, n)
	if key == "settings" {
		// The targets are one text, a line each.
		bs, _ := b.(map[string]any)
		ns, _ := n.(map[string]any)
		bt, _ := bs["targets"].(string)
		if nt, ok := ns["targets"].(string); ok {
			merged.(map[string]any)["targets"] = targetsTogether(bt, nt)
		}
	}
	out, err := json.Marshal(merged)
	return string(out), err
}

func decodeNumbers(s string, v *any) error {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber() // a time in milliseconds goes back as it came
	return d.Decode(v)
}

func together(before, now any) any {
	switch n := now.(type) {
	case map[string]any:
		b, ok := before.(map[string]any)
		if !ok {
			return now
		}
		out := make(map[string]any, len(b)+len(n))
		for k, v := range b {
			out[k] = v
		}
		for k, v := range n {
			if old, ok := b[k]; ok {
				v = together(old, v)
			}
			out[k] = v
		}
		return out
	case []any:
		b, ok := before.([]any)
		if !ok {
			return now
		}
		out := append([]any(nil), b...)
		at := map[string]int{}
		for i, v := range b {
			at[entryOf(v)] = i
		}
		for _, v := range n {
			if i, ok := at[entryOf(v)]; ok {
				out[i] = v
				continue
			}
			out = append(out, v)
		}
		return out
	}
	return now
}

// entryOf is what makes an entry of a document's list the one it is: a
// profile's or a saved query's id, a favourite's OID, and otherwise all of it.
func entryOf(v any) string {
	if m, ok := v.(map[string]any); ok {
		for _, field := range []string{"id", "oid"} {
			switch id := m[field].(type) {
			case string:
				return field + ":" + id
			case json.Number:
				return field + ":" + id.String()
			}
		}
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

// targetsTogether is the targets of both lists, before's first, a target in
// both as now has it.
func targetsTogether(before, now string) string {
	list := parseTargets(before)
	at := map[string]int{}
	for i, t := range list {
		at[t.Address] = i
	}
	for _, t := range parseTargets(now) {
		if i, ok := at[t.Address]; ok {
			list[i] = t
			continue
		}
		list = append(list, t)
	}
	return serializeTargets(list)
}
