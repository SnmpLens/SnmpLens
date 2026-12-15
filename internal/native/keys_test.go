package native

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"SnmpLens/internal/native/i18n"
)

// A key the window asks for and English does not have is shown as the key
// itself, "native.status.every", in the middle of a sentence: svelte-i18n
// falls back that way and so does the catalog. So every key the window's Go
// names — always as a literal, which is what lets this read them — is one
// en.json answers; the parity test holds the other four locales to English.
func TestEveryKeyTheWindowAsksForIsTranslated(t *testing.T) {
	en, err := i18n.Load(os.DirFS(filepath.Join("..", "..", "frontend", "src", "i18n")), "en")
	if err != nil {
		t.Fatal(err)
	}
	asked := regexp.MustCompile(`(?:\.T\(|key:\s*)"([a-zA-Z0-9_.]*)"`)
	found := 0
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range asked.FindAllStringSubmatch(string(src), -1) {
			found++
			if strings.HasSuffix(m[1], ".") || !en.Has(m[1]) {
				t.Errorf("%s asks for %q, which en.json does not have", path, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 10 {
		t.Fatalf("found %d keys asked for: the pattern no longer reads the window's calls", found)
	}
}
