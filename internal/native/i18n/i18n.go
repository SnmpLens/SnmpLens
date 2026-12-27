// Package i18n is the native window's translations: the webview's own files,
// read in Go, so that the five locales stay one set of files with the parity
// test kept (design/native-ui.md). It reads a message the way svelte-i18n does
// (message.go), with the same fallback to English for a key a locale lacks and
// the key itself for one nobody has.
package i18n

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"sync"
)

// Supported are the locales the interface is translated into, in the order the
// settings offer them (frontend/src/i18n/index.js).
var Supported = []string{"en", "fr", "de", "es", "zh"}

// Names are the locales' names in their own language, as the settings list
// them (SUPPORTED_LOCALES).
var Names = map[string]string{"en": "English", "fr": "Français", "de": "Deutsch", "es": "Español", "zh": "中文"}

// fallback is svelte-i18n's fallbackLocale.
const fallback = "en"

// Catalog is one locale's messages, with English behind them.
type Catalog struct {
	locale   string
	messages map[string]string
	english  map[string]string

	mu     sync.Mutex
	parsed map[string][]node
}

// Load reads the locale's file and English's from fsys, which holds the
// webview's <locale>.json files.
func Load(fsys fs.FS, locale string) (*Catalog, error) {
	if !supported(locale) {
		locale = fallback
	}
	english, err := read(fsys, fallback)
	if err != nil {
		return nil, err
	}
	messages := english
	if locale != fallback {
		if messages, err = read(fsys, locale); err != nil {
			return nil, err
		}
	}
	return &Catalog{locale: locale, messages: messages, english: english, parsed: map[string][]node{}}, nil
}

// read flattens a locale's file into keys with dots, as svelte-i18n names them.
func read(fsys fs.FS, locale string) (map[string]string, error) {
	raw, err := fs.ReadFile(fsys, locale+".json")
	if err != nil {
		return nil, err
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("%s.json: %w", locale, err)
	}
	out := map[string]string{}
	var walk func(prefix string, v any) error
	walk = func(prefix string, v any) error {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				key := k
				if prefix != "" {
					key = prefix + "." + k
				}
				if err := walk(key, child); err != nil {
					return err
				}
			}
		case string:
			out[prefix] = v
		default:
			return fmt.Errorf("%s.json: %s is not a message", locale, prefix)
		}
		return nil
	}
	if err := walk("", tree); err != nil {
		return nil, err
	}
	return out, nil
}

// Locale is the locale the catalog speaks.
func (c *Catalog) Locale() string { return c.locale }

// Has says whether English has the key: every key the window asks for must.
func (c *Catalog) Has(key string) bool {
	_, ok := c.english[key]
	return ok
}

// Name is what is called by a key, "" when there is no such key.
func (c *Catalog) Name(key string) string {
	if !c.Has(key) {
		return ""
	}
	return c.T(key)
}

// T is the message for key in the catalog's locale, English when the locale
// lacks it, and the key itself when nobody has it. The values are given in
// pairs: T("targets.title", "count", 3).
//
// svelte-i18n's answers, which the webview shows: a message asked for without
// values is returned AS WRITTEN, never formatted; and one that cannot be
// formatted — a syntax intl-messageformat refuses, a value not given — is
// returned as written too.
func (c *Catalog) T(key string, pairs ...any) string {
	if c == nil {
		return key
	}
	msg, ok := c.messages[key]
	if !ok {
		if msg, ok = c.english[key]; !ok {
			return key
		}
	}
	if len(pairs) == 0 {
		return msg
	}
	nodes, err := c.parse(msg)
	if err != nil {
		return msg
	}
	values := map[string]any{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if name, ok := pairs[i].(string); ok {
			values[name] = pairs[i+1]
		}
	}
	var b strings.Builder
	if err := c.render(&b, nodes, values, nil); err != nil {
		return msg
	}
	return b.String()
}

func (c *Catalog) parse(msg string) ([]node, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if nodes, ok := c.parsed[msg]; ok {
		return nodes, nil
	}
	nodes, err := parse(msg)
	if err != nil {
		return nil, err
	}
	c.parsed[msg] = nodes
	return nodes, nil
}

func (c *Catalog) render(b *strings.Builder, nodes []node, values map[string]any, hash *float64) error {
	for _, n := range nodes {
		if n.arg != "" {
			if _, ok := values[n.arg]; !ok {
				return fmt.Errorf("no value for %s", n.arg)
			}
		}
		switch {
		case n.hash:
			if hash != nil {
				b.WriteString(FormatNumber(c.locale, *hash))
			}
		case n.arg == "":
			b.WriteString(n.text)
		case n.kind == "":
			b.WriteString(fmt.Sprint(values[n.arg]))
		case n.kind == "number":
			if f, ok := number(values[n.arg]); ok {
				b.WriteString(FormatNumber(c.locale, f))
			} else {
				b.WriteString(fmt.Sprint(values[n.arg]))
			}
		case n.kind == "plural":
			f, _ := number(values[n.arg])
			body, ok := n.cases["="+strconv.FormatFloat(f, 'f', -1, 64)]
			if !ok {
				if body, ok = n.cases[pluralCategory(c.locale, f)]; !ok {
					body = n.cases["other"]
				}
			}
			if err := c.render(b, body, values, &f); err != nil {
				return err
			}
		}
	}
	return nil
}

func number(v any) (float64, bool) {
	switch v := v.(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint64:
		return float64(v), true
	case float64:
		return v, true
	case float32:
		return float64(v), true
	}
	return 0, false
}

// pluralCategory is CLDR's cardinal category for the five locales: French
// counts 0 and 1 as one, Chinese has no singular.
func pluralCategory(locale string, n float64) string {
	integer := n == math.Trunc(n)
	switch locale {
	case "zh":
		return "other"
	case "fr":
		if n >= 0 && n < 2 {
			return "one"
		}
	default:
		if n == 1 && integer {
			return "one"
		}
	}
	return "other"
}

// FormatNumber writes n as Intl.NumberFormat does in the locale: grouped
// thousands, at most three decimals.
func FormatNumber(locale string, n float64) string {
	group, decimal, minGroup := ",", ".", 4
	switch locale {
	case "fr":
		group, decimal = " ", ","
	case "de":
		group, decimal = ".", ","
	case "es":
		// Spanish groups from five digits: 1234, 12.345.
		group, decimal, minGroup = ".", ",", 5
	}
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatFloat(math.Round(n*1000)/1000, 'f', -1, 64)
	whole, frac, _ := strings.Cut(s, ".")
	if len(whole) >= minGroup {
		var b strings.Builder
		for i, d := range whole {
			if i > 0 && (len(whole)-i)%3 == 0 {
				b.WriteString(group)
			}
			b.WriteRune(d)
		}
		whole = b.String()
	}
	out := whole
	if frac != "" {
		out += decimal + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

// Choose is the locale to speak: the one the settings name when it is
// translated, else the system's language when it is, else English — the
// webview's rule (setupI18n), with the system's language in place of the
// browser's.
func Choose(saved, system string) string {
	if supported(saved) {
		return saved
	}
	lang := strings.ToLower(system)
	if i := strings.IndexAny(lang, "_-.@"); i >= 0 {
		lang = lang[:i]
	}
	if supported(lang) {
		return lang
	}
	return fallback
}

func supported(locale string) bool {
	for _, l := range Supported {
		if l == locale {
			return true
		}
	}
	return false
}
