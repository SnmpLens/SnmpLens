package mibindex

import (
	"fmt"
	"strings"
)

// Changes is what one index has that another has not, source by source.
type Changes struct {
	Sources []SourceChanges
}

// SourceChanges is one source's part of Changes.
type SourceChanges struct {
	ID string
	// From and To are the commits compared; From is "" for a source the old
	// index did not have.
	From, To string
	// Modules is how many the new index holds of this source.
	Modules int
	Added   []string
	Removed []string
	// Changed are modules whose file is not the same bytes.
	Changed []string
	// Moved are modules whose file is the same bytes at another path.
	Moved []string
	// Dropped is true for a source the new index no longer has.
	Dropped bool
}

// Empty is true when nothing a copy of SnmpLens reads differs. The commits may
// have moved without any module changing: a source's README, its scripts.
func (c Changes) Empty() bool {
	for _, s := range c.Sources {
		if s.Dropped || s.From == "" || len(s.Added)+len(s.Removed)+len(s.Changed)+len(s.Moved) > 0 {
			return false
		}
	}
	return true
}

// Diff compares two indexes. old may be nil: everything is then added.
func Diff(old, new *Index) Changes {
	before := map[string]map[string]Module{}
	from := map[string]string{}
	if old != nil {
		for _, s := range old.Sources {
			from[s.ID] = s.Commit
			before[s.ID] = map[string]Module{}
		}
		for _, m := range old.Modules {
			before[m.Source][m.Name] = m
		}
	}
	var out Changes
	kept := map[string]bool{}
	for _, s := range new.Sources {
		kept[s.ID] = true
		sc := SourceChanges{ID: s.ID, From: from[s.ID], To: s.Commit}
		prev := before[s.ID]
		seen := map[string]bool{}
		for _, m := range new.Modules {
			if m.Source != s.ID {
				continue
			}
			sc.Modules++
			seen[m.Name] = true
			p, had := prev[m.Name]
			switch {
			case !had:
				sc.Added = append(sc.Added, m.Name)
			case p.SHA256 != m.SHA256:
				sc.Changed = append(sc.Changed, m.Name)
			case p.Path != m.Path:
				sc.Moved = append(sc.Moved, m.Name)
			}
		}
		if old != nil {
			for _, m := range old.Modules {
				if m.Source == s.ID && !seen[m.Name] {
					sc.Removed = append(sc.Removed, m.Name)
				}
			}
		}
		out.Sources = append(out.Sources, sc)
	}
	if old != nil {
		for _, s := range old.Sources {
			if !kept[s.ID] {
				out.Sources = append(out.Sources, SourceChanges{ID: s.ID, From: s.Commit, Dropped: true})
			}
		}
	}
	return out
}

// Markdown says what changed, for a release's notes and a job's summary. Names
// are module names, which Validate holds to letters, digits, '-' and '_', so
// nothing here needs escaping.
func (c Changes) Markdown(limit int) string {
	var b strings.Builder
	b.WriteString("| Source | Commit | Modules | Added | Changed | Moved | Removed |\n|---|---|---|---|---|---|---|\n")
	for _, s := range c.Sources {
		if s.Dropped {
			fmt.Fprintf(&b, "| %s | dropped (was %s) | | | | | |\n", s.ID, short(s.From))
			continue
		}
		commit := short(s.To)
		if s.From != "" && s.From != s.To {
			commit = short(s.From) + " → " + short(s.To)
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %d |\n", s.ID, commit, s.Modules,
			len(s.Added), len(s.Changed), len(s.Moved), len(s.Removed))
	}
	for _, s := range c.Sources {
		for _, part := range []struct {
			what  string
			names []string
		}{{"added", s.Added}, {"changed", s.Changed}, {"moved", s.Moved}, {"removed", s.Removed}} {
			if len(part.names) == 0 || s.From == "" && part.what == "added" {
				continue
			}
			fmt.Fprintf(&b, "\n**%s, %s** (%d): ", s.ID, part.what, len(part.names))
			shown := part.names
			if len(shown) > limit {
				shown = shown[:limit]
			}
			b.WriteString(strings.Join(shown, ", "))
			if len(part.names) > limit {
				fmt.Fprintf(&b, ", and %d more", len(part.names)-limit)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}
