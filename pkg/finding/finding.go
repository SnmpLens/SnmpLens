// Package finding is what a tool concludes: how much it matters, and a code that the
// window words in its language. A package that looks at something says what it found this
// way and never in a sentence of its own, which would be English in five languages.
package finding

// Grade is how much a finding matters.
type Grade int

const (
	Good Grade = iota
	Note
	Warn
	Bad
)

// Finding is something to know. Args are the names of what the sentence takes, each
// followed by its value.
type Finding struct {
	Grade Grade  `json:"grade"`
	Code  string `json:"code"`
	Args  []any  `json:"args,omitempty"`
}
