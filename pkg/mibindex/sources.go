package mibindex

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// Source is a source of MIBs as SnmpLens declares it (sources.json): where it
// is, which of its folders hold MIBs, and what it says of its files. The index
// records the commit each build read; the declaration names a branch, so that
// every build reads the source as it is that day and the report says what
// moved.
type Source struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	// Paths are the folders read, "." for the whole repository, in the order
	// a module several of them hold is looked for: Cisco's SMIv2 folder before
	// its SMIv1 copies of the same modules.
	Paths []string `json:"paths"`
	// Exclude are folders under Paths that hold no MIBs worth reading.
	Exclude []string `json:"exclude,omitempty"`
	URL     string   `json:"url"`
	// Licence is what the source says of its files, shown beside it in the
	// settings: none of these licenses the MIBs themselves, which is why
	// SnmpLens ships none of them and fetches a file when it is asked for.
	Licence string `json:"licence"`
}

//go:embed sources.json
var sourcesJSON []byte

var loadSources = sync.OnceValues(func() ([]Source, error) { return ParseSources(sourcesJSON) })

// Sources are the sources SnmpLens declares, in order.
func Sources() []Source {
	s, err := loadSources()
	if err != nil {
		// The file is embedded and its test reads it: this is a build that
		// should not exist.
		panic(err)
	}
	return append([]Source(nil), s...)
}

// ParseSources reads a declaration strictly: an unknown field is a mistake.
func ParseSources(data []byte) ([]Source, error) {
	var doc struct {
		Sources []Source `json:"sources"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("sources: %w", err)
	}
	if len(doc.Sources) == 0 {
		return nil, fmt.Errorf("sources: none declared")
	}
	seen := map[string]bool{}
	for _, s := range doc.Sources {
		switch {
		case !sourceID.MatchString(s.ID):
			return nil, fmt.Errorf("sources: ID %q", s.ID)
		case seen[s.ID]:
			return nil, fmt.Errorf("sources: %s declared twice", s.ID)
		case !repoName.MatchString(s.Repo):
			return nil, fmt.Errorf("sources: %s: repository %q", s.ID, s.Repo)
		case s.Branch == "" || strings.ContainsAny(s.Branch, " \t\n:") || strings.HasPrefix(s.Branch, "-"):
			return nil, fmt.Errorf("sources: %s: branch %q", s.ID, s.Branch)
		case s.Name == "" || s.Licence == "" || !strings.HasPrefix(s.URL, "https://"):
			return nil, fmt.Errorf("sources: %s needs a name, a licence note and an https URL", s.ID)
		case len(s.Paths) == 0:
			return nil, fmt.Errorf("sources: %s reads no folder", s.ID)
		}
		seen[s.ID] = true
		for _, p := range append(append([]string(nil), s.Paths...), s.Exclude...) {
			if p != "." {
				if err := checkPath(p); err != nil {
					return nil, fmt.Errorf("sources: %s: %w", s.ID, err)
				}
			}
		}
	}
	return doc.Sources, nil
}
