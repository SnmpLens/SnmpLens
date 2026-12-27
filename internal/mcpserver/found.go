package mcpserver

import "SnmpLens/pkg/finding"

// found is something a tool of the network says of what it looked at, in the sentence the
// window has for it (internal/worded).
type found struct {
	Severity string `json:"severity" jsonschema:"bad, warning, note, or good for something that is as it should be"`
	Says     string `json:"says"`
	Code     string `json:"code" jsonschema:"the same word each time the same thing is found"`
}

var grades = map[finding.Grade]string{finding.Good: "good", finding.Note: "note", finding.Warn: "warning", finding.Bad: "bad"}

func foundIn(list []finding.Finding, say func(finding.Finding) string) []found {
	out := make([]found, len(list))
	for i, f := range list {
		out[i] = found{Severity: grades[f.Grade], Says: cut(oneLine(say(f)), valueMax), Code: f.Code}
	}
	return out
}
