package app

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

// What changed in a document is what is sent, never the document: two people who
// change two targets at once each send their own, and neither writes over the
// other's. It is a merge patch (RFC 7386) — an object holding what is new, null
// for what is gone — but for the target list, which the settings keep as one text:
// a line of it is a target, and changes alone, in its place.

// docChange is a change of one document.
type docChange struct {
	Patch   map[string]any `json:"patch,omitempty"`
	Targets []lineChange   `json:"targets,omitempty"`
}

// lineChange is a target's line as it now is, "" for one taken away.
type lineChange struct {
	Address string `json:"address"`
	Line    string `json:"line,omitempty"`
}

func (c docChange) nothing() bool { return len(c.Patch) == 0 && len(c.Targets) == 0 }

func object(raw string) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

// changeOf is what was done to was to give is.
func changeOf(was, is string) docChange {
	a, b := object(was), object(is)
	var c docChange
	ta, _ := a["targets"].(string)
	if tb, ok := b["targets"].(string); ok {
		la, lb := parseTargets(ta), parseTargets(tb)
		for _, t := range lb {
			if !slices.Contains(la, t) {
				c.Targets = append(c.Targets, lineChange{t.Address, serializeTargets([]Target{t})})
			}
		}
		for _, t := range la {
			if !slices.ContainsFunc(lb, func(x Target) bool { return x.Address == t.Address }) {
				c.Targets = append(c.Targets, lineChange{Address: t.Address})
			}
		}
		delete(a, "targets")
		delete(b, "targets")
	}
	c.Patch = patchOf(a, b)
	return c
}

func patchOf(a, b map[string]any) map[string]any {
	p := map[string]any{}
	for k := range a {
		if _, ok := b[k]; !ok {
			p[k] = nil
		}
	}
	for k, v := range b {
		old, had := a[k]
		if had && reflect.DeepEqual(old, v) || !had && holdsNothing(v) {
			continue
		}
		x, ok1 := old.(map[string]any)
		y, ok2 := v.(map[string]any)
		if ok1 && ok2 {
			v = patchOf(x, y)
		}
		p[k] = v
	}
	return p
}

// holdsNothing says a field written for the first time says no more than its
// absence did: every writing of the targets writes their overrides, none of them
// included.
func holdsNothing(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	}
	return false
}

// on is the document with the change made to it.
func (c docChange) on(raw string) (string, error) {
	m := object(raw)
	applyPatch(m, c.Patch)
	if len(c.Targets) > 0 {
		t, _ := m["targets"].(string)
		list := parseTargets(t)
		for _, x := range c.Targets {
			i := slices.IndexFunc(list, func(t Target) bool { return t.Address == x.Address })
			now := parseTargets(x.Line)
			switch {
			case len(now) > 1 || len(now) == 1 && now[0].Address != x.Address:
				return "", fmt.Errorf("%q is not the line of %q", x.Line, x.Address)
			case len(now) == 0 && i >= 0:
				list = slices.Delete(list, i, i+1)
			case len(now) == 1 && i >= 0:
				list[i] = now[0]
			case len(now) == 1:
				list = append(list, now[0])
			}
		}
		m["targets"] = serializeTargets(list)
	}
	b, err := json.Marshal(m)
	return string(b), err
}

func applyPatch(m, p map[string]any) {
	for k, v := range p {
		if v == nil {
			delete(m, k)
			continue
		}
		sub, ok := v.(map[string]any)
		if !ok {
			m[k] = v
			continue
		}
		into, ok := m[k].(map[string]any)
		if !ok {
			into = map[string]any{}
			m[k] = into
		}
		applyPatch(into, sub)
	}
}
