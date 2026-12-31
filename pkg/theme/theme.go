// Package theme reads the colours the native window is drawn in (design/themes.md). A theme
// is a file and never Go code: the values of the colours the stylesheet names, for the dark
// side, the light one or both, and who made it. Those SnmpLens comes with are in themes/, a
// person may add their own, and the two are read by the same rules. The package is pure: it
// draws nothing and knows no window.
package theme

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	// Kind is what a theme's file says it is, and FormatVersion the only one there is yet.
	Kind          = "snmplens-theme"
	FormatVersion = 1
	// MaxFileBytes is more than ten times what the longest one takes.
	MaxFileBytes = 64 << 10
	// Default is the look SnmpLens has when nobody chose one. A theme takes what it leaves
	// out from it.
	Default = "lagune"
	// Custom is what the ID of a person's own theme begins with, so that it never takes the
	// place of one SnmpLens comes with, today's or a later one's.
	Custom = "custom:"
)

// Theme is one that was read.
type Theme struct {
	// ID names it in the settings: the file's own, after Custom for a person's.
	ID string
	// Name is shown as it is, in every language.
	Name string
	// Author, Source and Licence say whose palette it is and where it was taken from.
	Author, Source, Licence string

	given [2]map[string]uint32
	// moved are the colours that are not the palette's own, with what they are there: moved
	// until they read.
	moved [2]map[string]uint32
	whole [2]map[string]uint32
	once  sync.Once
}

func side(dark bool) int {
	if dark {
		return 0
	}
	return 1
}

// Has says whether it gives that side.
func (t *Theme) Has(dark bool) bool { return t.given[side(dark)] != nil }

// Colours are a side's, every token of Tokens in it, or nil when it does not give that side.
// They are not to be written into.
func (t *Theme) Colours(dark bool) map[string]uint32 {
	t.once.Do(func() {
		for i, g := range t.given {
			switch {
			case g == nil:
			case t.ID == Default:
				t.whole[i] = g
			default:
				t.whole[i] = complete(g, Get(Default).given[i])
			}
		}
	})
	return t.whole[side(dark)]
}

// Moved are the tokens of a side that are not the palette's own, with its value.
func (t *Theme) Moved(dark bool) map[string]uint32 { return maps.Clone(t.moved[side(dark)]) }

// IsCustom says that it is a person's own.
func (t *Theme) IsCustom() bool { return strings.HasPrefix(t.ID, Custom) }

// Slug is the ID its file gives it, which its file is named after.
func (t *Theme) Slug() string { return strings.TrimPrefix(t.ID, Custom) }

// What is wrong with a file, by a code the window has a sentence for.
const (
	NotATheme = "notATheme" // not JSON, or not of this kind
	NewFormat = "newFormat" // Value is the version it says
	TooLarge  = "tooLarge"
	Unknown   = "unknown" // a field or a colour the format has not
	Missing   = "missing" // one it cannot do without
	NotColour = "colour"  // Value is what is not #rrggbb
	NotText   = "text"    // too long, or with characters that are not printed
	BadID     = "id"      // Value is what is no ID
	NoSide    = "side"    // neither dark nor light
	WrongType = "wrongType"
)

// Codes are all of them.
func Codes() []string {
	return []string{NotATheme, NewFormat, TooLarge, Unknown, Missing, NotColour, NotText, BadID, NoSide, WrongType}
}

// Problem is one thing wrong with a file: where, what, and the value.
type Problem struct {
	Field, Code, Value string
}

func (p Problem) Error() string {
	what := map[string]string{
		NotATheme: "this is not a SnmpLens theme", NewFormat: "this format is newer than this version of SnmpLens reads",
		TooLarge: "a theme is a small file, and this one is not", Unknown: "a theme has no such field",
		Missing: "a theme cannot do without this", NotColour: "a colour is written #rrggbb",
		NotText: "this text is too long, or cannot be shown", BadID: "an ID is small letters, digits and hyphens",
		NoSide: "a theme gives a dark side, a light one, or both", WrongType: "this is not of the type it has to be",
	}[p.Code]
	if p.Value != "" {
		what += fmt.Sprintf(" (%q)", p.Value)
	}
	if p.Field != "" {
		what = p.Field + ": " + what
	}
	return what
}

var (
	slug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// Windows has a device by each of these names in every folder, whatever its extension.
	device = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
)

// IsSlug says whether s may be the ID in a file: what a file is named after, so nothing that
// could lead anywhere else.
func IsSlug(s string) bool { return len(s) <= 40 && slug.MatchString(s) && !device.MatchString(s) }

// Parse reads a theme a person has: its ID begins with Custom. A file is refused whole, with
// everything that is wrong with it.
func Parse(data []byte) (*Theme, error) {
	t, err := parse(data)
	if err != nil {
		return nil, err
	}
	t.ID = Custom + t.ID
	return t, nil
}

// Problems are those of an error of Parse.
func Problems(err error) []Problem {
	var one Problem
	if errors.As(err, &one) {
		if many, ok := err.(interface{ Unwrap() []error }); ok {
			var out []Problem
			for _, e := range many.Unwrap() {
				out = append(out, Problems(e)...)
			}
			return out
		}
		return []Problem{one}
	}
	return nil
}

// said are the fields that are said to a person, with how long each may be.
var said = []struct {
	name string
	max  int
	must bool
	of   func(*Theme) *string
}{
	{"name", 40, true, func(t *Theme) *string { return &t.Name }},
	{"author", 120, false, func(t *Theme) *string { return &t.Author }},
	{"source", 200, false, func(t *Theme) *string { return &t.Source }},
	{"licence", 60, false, func(t *Theme) *string { return &t.Licence }},
}

func parse(data []byte) (*Theme, error) {
	if len(data) > MaxFileBytes {
		return nil, Problem{Code: TooLarge}
	}
	var doc map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	if err := dec.Decode(&doc); err != nil || doc == nil {
		return nil, Problem{Code: NotATheme}
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, Problem{Code: NotATheme}
	}
	var kind string
	if json.Unmarshal(doc["kind"], &kind); kind != Kind {
		return nil, Problem{Field: "kind", Code: NotATheme, Value: shorten(kind)}
	}
	var version int
	if json.Unmarshal(doc["formatVersion"], &version); version != FormatVersion {
		return nil, Problem{Field: "formatVersion", Code: NewFormat, Value: shorten(string(doc["formatVersion"]))}
	}

	t := &Theme{}
	var errs []error
	wrong := func(field, code, value string) { errs = append(errs, Problem{field, code, shorten(value)}) }

	known := []string{"kind", "formatVersion", "id", "dark", "light", "moved"}
	for _, s := range said {
		known = append(known, s.name)
		raw, ok := doc[s.name]
		into := s.of(t)
		switch {
		case !ok:
			if s.must {
				wrong(s.name, Missing, "")
			}
		case json.Unmarshal(raw, into) != nil:
			wrong(s.name, WrongType, "")
		case !legible(*into, s.max) || s.must && strings.TrimSpace(*into) == "":
			wrong(s.name, NotText, *into)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(doc)) {
		if !slices.Contains(known, k) {
			wrong(k, Unknown, "")
		}
	}
	if raw, ok := doc["id"]; !ok {
		wrong("id", Missing, "")
	} else if json.Unmarshal(raw, &t.ID) != nil || !IsSlug(t.ID) {
		wrong("id", BadID, strings.Trim(string(raw), `"`))
	}

	sides := []string{"dark", "light"}
	for i, name := range sides {
		raw, ok := doc[name]
		if !ok {
			continue
		}
		t.given[i] = colours(raw, name, wrong)
		for _, k := range required {
			if _, ok := t.given[i][k]; !ok && t.given[i] != nil {
				wrong(name+"."+k, Missing, "")
			}
		}
	}
	if doc["dark"] == nil && doc["light"] == nil {
		wrong("", NoSide, "")
	}
	if raw, ok := doc["moved"]; ok {
		var moved map[string]json.RawMessage
		if json.Unmarshal(raw, &moved) != nil {
			wrong("moved", WrongType, "")
		}
		for _, k := range slices.Sorted(maps.Keys(moved)) {
			i := slices.Index(sides, k)
			if i < 0 {
				wrong("moved."+k, Unknown, "")
				continue
			}
			t.moved[i] = colours(moved[k], "moved."+k, wrong)
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return t, nil
}

// colours reads one side: tokens this format has, and #rrggbb.
func colours(raw json.RawMessage, at string, wrong func(field, code, value string)) map[string]uint32 {
	var given map[string]json.RawMessage
	if json.Unmarshal(raw, &given) != nil || given == nil {
		wrong(at, WrongType, "")
		return nil
	}
	out := make(map[string]uint32, len(given))
	for _, k := range slices.Sorted(maps.Keys(given)) {
		if !slices.Contains(stylesheet, k) && !slices.Contains(own, k) {
			wrong(at+"."+shorten(k), Unknown, "")
			continue
		}
		var s string
		if json.Unmarshal(given[k], &s) != nil {
			s = string(given[k])
		}
		v, ok := parseHex(s)
		if !ok {
			wrong(at+"."+k, NotColour, s)
		}
		// Given all the same: a colour written wrong is not one that is missing too.
		out[k] = v
	}
	return out
}

// legible says whether a text can be shown on one line as it is: a file is somebody else's,
// and a character that turns the rest of a line around has it read as something else.
func legible(s string, longest int) bool {
	if utf8.RuneCountInString(s) > longest {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// shorten is what a problem quotes of a file.
func shorten(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	if r := []rune(s); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return s
}

//go:embed themes/*.json
var files embed.FS

// embedded are the themes SnmpLens comes with, the default first, then by their names.
var embedded = sync.OnceValue(func() []*Theme {
	entries, err := files.ReadDir("themes")
	if err != nil {
		panic("theme: " + err.Error())
	}
	var out []*Theme
	for _, e := range entries {
		data, err := files.ReadFile("themes/" + e.Name())
		if err != nil {
			panic("theme: " + err.Error())
		}
		t, err := parse(data)
		if err != nil {
			// Built into the executable: this is a broken build, not somebody's file.
			panic("theme: " + e.Name() + ": " + err.Error())
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b *Theme) int {
		if (a.ID == Default) != (b.ID == Default) {
			if a.ID == Default {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
})

// Embedded are the themes SnmpLens comes with, the default first.
func Embedded() []*Theme { return slices.Clone(embedded()) }

// Get is one of them by its ID, nil when it is none.
func Get(id string) *Theme {
	for _, t := range embedded() {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// Copy is a theme written as a file to begin another from: every colour in it, those that
// were worked out as well, under an ID and a name that say it is a copy.
func (t *Theme) Copy() []byte {
	c := t.clone()
	c.ID = c.Slug()
	if !strings.HasSuffix(c.ID, "-copy") && len(c.ID) <= 35 {
		c.ID += "-copy"
	}
	if name := c.Name + " (copy)"; legible(name, 40) {
		c.Name = name
	}
	c.given, c.moved = t.sides(), [2]map[string]uint32{}
	return c.File()
}

func (t *Theme) sides() [2]map[string]uint32 {
	return [2]map[string]uint32{t.Colours(true), t.Colours(false)}
}

func (t *Theme) clone() *Theme {
	return &Theme{ID: t.ID, Name: t.Name, Author: t.Author, Source: t.Source, Licence: t.Licence, given: t.given, moved: t.moved}
}

// File is a theme as its file: its fields and its colours in one order, whoever wrote it.
func (t *Theme) File() []byte {
	var b bytes.Buffer
	line := func(name, value string) {
		if value != "" {
			q, _ := json.Marshal(value)
			fmt.Fprintf(&b, ",\n  %q: %s", name, bytes.TrimSpace(unescaped(q)))
		}
	}
	fmt.Fprintf(&b, "{\n  \"kind\": %q,\n  \"formatVersion\": %d", Kind, FormatVersion)
	line("id", t.Slug())
	line("name", t.Name)
	line("author", t.Author)
	line("source", t.Source)
	line("licence", t.Licence)
	block := func(indent, name string, c map[string]uint32) {
		fmt.Fprintf(&b, "%s%q: {", indent, name)
		sep := "\n"
		for _, k := range Tokens() {
			if v, ok := c[k]; ok {
				fmt.Fprintf(&b, "%s%s  %q: %q", sep, indent, k, Hex(v))
				sep = ",\n"
			}
		}
		fmt.Fprintf(&b, "\n%s}", indent)
	}
	for i, name := range []string{"dark", "light"} {
		if t.given[i] != nil {
			b.WriteString(",\n")
			block("  ", name, t.given[i])
		}
	}
	if t.moved[0] != nil || t.moved[1] != nil {
		b.WriteString(",\n  \"moved\": {")
		sep := "\n"
		for i, name := range []string{"dark", "light"} {
			if t.moved[i] != nil {
				b.WriteString(sep)
				block("    ", name, t.moved[i])
				sep = ",\n"
			}
		}
		b.WriteString("\n  }")
	}
	b.WriteString("\n}\n")
	return b.Bytes()
}

// unescaped is a JSON string as a person would write it: encoding/json escapes &, < and >
// for a page of HTML, which this is not.
func unescaped(q []byte) []byte {
	for _, r := range [][2]string{{`\u0026`, "&"}, {`\u003c`, "<"}, {`\u003e`, ">"}} {
		q = bytes.ReplaceAll(q, []byte(r[0]), []byte(r[1]))
	}
	return q
}
