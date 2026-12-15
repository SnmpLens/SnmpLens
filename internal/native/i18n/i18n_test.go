package i18n

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func locales(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "..", "frontend", "src", "i18n")
}

// Every message of every locale is one this reads: a construct it does not know
// would otherwise be shown as written, braces and all. The exception is what
// intl-messageformat refuses too, which svelte-i18n shows as written: a doubled
// brace, how a webhook's {{secret}} placeholder is named to the person typing it.
func TestEveryMessageOfEveryLocaleIsRead(t *testing.T) {
	for _, l := range Supported {
		msgs, err := read(os.DirFS(locales(t)), l)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) < 1000 {
			t.Fatalf("%s: %d messages, the file was not read whole", l, len(msgs))
		}
		for key, msg := range msgs {
			if _, err := parse(msg); err != nil && !strings.Contains(msg, "{{") {
				t.Errorf("%s %s: %v\n%s", l, key, err, msg)
			}
		}
	}
}

func TestMessagesAreFormattedAsSvelteI18nFormatsThem(t *testing.T) {
	dir := os.DirFS(locales(t))
	en, err := Load(dir, "en")
	if err != nil {
		t.Fatal(err)
	}
	fr, err := Load(dir, "fr")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cat  *Catalog
		key  string
		args []any
		want string
	}{
		{en, "app.tabs.operations", nil, "SNMP Operations"},
		{fr, "app.tabs.operations", nil, "Opérations SNMP"},
		{en, "no.such.key", nil, "no.such.key"},
	} {
		if got := c.cat.T(c.key, c.args...); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.cat.Locale(), c.key, got, c.want)
		}
	}
}

func TestTheConstructsTheLocalesUse(t *testing.T) {
	cat := &Catalog{locale: "fr", parsed: map[string][]node{}, english: map[string]string{}, messages: map[string]string{
		"secret":  "Write {{secret}} in it",
		"plain":   "Don't ask again",
		"arg":     "Port {port} on {host}",
		"missing": "Port {port}",
		"quoted":  "A '{literal}' brace, and it''s",
		"plural":  "{count, plural, =0 {Nothing} one {# file} other {# files}}",
		"number":  "{mb, number} MB",
		"nested":  "{count, plural, one {# cible sur {host}} other {# cibles sur {host}}}",
	}}
	for _, c := range []struct {
		key  string
		args []any
		want string
	}{
		{"plain", nil, "Don't ask again"},
		{"arg", []any{"port", 161, "host", "sw1"}, "Port 161 on sw1"},
		// Asked without values, a message is returned as written; with a
		// value missing, or one intl-messageformat refuses, too.
		{"missing", nil, "Port {port}"},
		{"missing", []any{"host", "sw1"}, "Port {port}"},
		{"quoted", nil, "A '{literal}' brace, and it''s"},
		{"quoted", []any{"x", 1}, "A {literal} brace, and it's"},
		{"secret", []any{"x", 1}, "Write {{secret}} in it"},
		{"plural", []any{"count", 0}, "Nothing"},
		{"plural", []any{"count", 1}, "1 file"},
		// French counts zero as one, but =0 comes first.
		{"plural", []any{"count", 1234}, "1 234 files"},
		{"number", []any{"mb", 12.5}, "12,5 MB"},
		{"nested", []any{"count", 2, "host", "sw1"}, "2 cibles sur sw1"},
	} {
		if got := cat.T(c.key, c.args...); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.key, c.args, got, c.want)
		}
	}
}

func TestPluralCategories(t *testing.T) {
	for _, c := range []struct {
		locale string
		n      float64
		want   string
	}{
		{"en", 1, "one"}, {"en", 0, "other"}, {"en", 2, "other"}, {"en", 1.5, "other"},
		{"fr", 0, "one"}, {"fr", 1, "one"}, {"fr", 1.5, "one"}, {"fr", 2, "other"},
		{"de", 1, "one"}, {"es", 1, "one"}, {"zh", 1, "other"},
	} {
		if got := pluralCategory(c.locale, c.n); got != c.want {
			t.Errorf("%s %v: %s, want %s", c.locale, c.n, got, c.want)
		}
	}
}

func TestNumbersAreWrittenAsIntlWritesThem(t *testing.T) {
	for _, c := range []struct {
		locale string
		n      float64
		want   string
	}{
		{"en", 1234567.891, "1,234,567.891"},
		{"en", 999, "999"},
		{"fr", 1234.5, "1 234,5"},
		{"de", 1234.5, "1.234,5"},
		{"es", 1234, "1234"},
		{"es", 12345, "12.345"},
		{"zh", -1234, "-1,234"},
		{"en", 0.1234, "0.123"},
	} {
		if got := FormatNumber(c.locale, c.n); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.locale, c.n, got, c.want)
		}
	}
}

func TestTheLocaleIsTheSettingsThenTheSystems(t *testing.T) {
	for _, c := range []struct{ saved, system, want string }{
		{"fr", "de_DE.UTF-8", "fr"},
		{"", "de_DE.UTF-8", "de"},
		{"", "zh-CN", "zh"},
		{"it", "pt_BR", "en"},
		{"", "", "en"},
		{"", "C.UTF-8", "en"},
	} {
		if got := Choose(c.saved, c.system); got != c.want {
			t.Errorf("Choose(%q, %q) = %q, want %q", c.saved, c.system, got, c.want)
		}
	}
}

// The languages offered, their order and their names are the webview's
// SUPPORTED_LOCALES.
func TestTheLanguagesAreTheWebviews(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(locales(t), "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, m := range regexp.MustCompile(`\{ code: '([a-z]+)', label: '([^']+)' \}`).FindAllStringSubmatch(string(src), -1) {
		codes = append(codes, m[1])
		if Names[m[1]] != m[2] {
			t.Errorf("%s is %q in index.js and %q here", m[1], m[2], Names[m[1]])
		}
	}
	if !slices.Equal(codes, Supported) {
		t.Errorf("index.js offers %v, this window %v", codes, Supported)
	}
}
