package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mibindex"
)

// checkouts makes, for every declared source, a repository holding its
// declared folders and one module, as fetch would have left it.
func checkouts(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	for i, src := range mibindex.Sources() {
		root := filepath.Join(dir, src.ID)
		for _, p := range src.Paths {
			if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(p)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		module := fmt.Sprintf("EXAMPLE-%d-MIB", i)
		text := module + " DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\n" +
			fmt.Sprintf("example%d OBJECT IDENTIFIER ::= { enterprises %d }\nEND\n", i, 99990+i)
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(src.Paths[0]), module), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "x"}} {
			cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
				"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v: %s", args, err, out)
			}
		}
	}
	return dir
}

// silently runs f with standard output thrown away, and returns what it wrote.
func silently(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, _ := os.Pipe()
	stdout := os.Stdout
	os.Stdout = w
	err := f()
	w.Close()
	os.Stdout = stdout
	out, _ := io.ReadAll(r)
	return string(out), err
}

func TestAnIndexIsBuiltSignedAndVerified(t *testing.T) {
	dir := checkouts(t)
	out := t.TempDir()
	index := filepath.Join(out, "mib-index.gz")
	changed := filepath.Join(out, "changed")
	if _, err := silently(t, func() error {
		return build([]string{"-dir", dir, "-out", index, "-report", filepath.Join(out, "report.md"), "-changed", changed})
	}); err != nil {
		t.Fatal(err)
	}
	ix, err := readIndex(index)
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Sources) != len(mibindex.Sources()) || len(ix.Modules) != len(mibindex.Sources()) {
		t.Fatalf("%d sources, %d modules", len(ix.Sources), len(ix.Modules))
	}
	if got, _ := os.ReadFile(changed); strings.TrimSpace(string(got)) != "true" {
		t.Errorf("a first index is not a change: %q", got)
	}

	// The same sources again: nothing changed, and the report says so.
	again := filepath.Join(out, "again.gz")
	report := filepath.Join(out, "again.md")
	if _, err := silently(t, func() error {
		return build([]string{"-dir", dir, "-out", again, "-previous", index, "-report", report, "-changed", changed})
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(changed); strings.TrimSpace(string(got)) != "false" {
		t.Errorf("the same sources are a change: %q", got)
	}
	if md, _ := os.ReadFile(report); !bytes.Contains(md, []byte("No module changed.")) {
		t.Errorf("the report:\n%s", md)
	}

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Setenv("MIB_INDEX_PRIVATE_KEY", "")
	if err := sign([]string{index}); err == nil {
		t.Fatal("signed with no key: a secret that did not arrive would publish an unsigned index")
	}
	t.Setenv("MIB_INDEX_PRIVATE_KEY", hex.EncodeToString(priv))
	if err := sign([]string{index}); err != nil {
		t.Fatal(err)
	}
	if _, err := silently(t, func() error {
		return verify([]string{index, index + ".sig", "-key", hex.EncodeToString(pub)})
	}); err != nil {
		t.Errorf("its own signature: %v", err)
	}

	notAnIndex := filepath.Join(out, "report.md")
	if err := sign([]string{notAnIndex}); err == nil {
		t.Error("signed a file that is not an index")
	}
}

// A source that lost most of its modules is what a broken fetch looks like.
func TestASourceThatShrankIsRefused(t *testing.T) {
	dir := checkouts(t)
	out := t.TempDir()
	first := mibindex.Sources()[0]
	prev := &mibindex.Index{Built: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Engine: "gomib"}
	for _, s := range mibindex.Sources() {
		prev.Sources = append(prev.Sources, mibindex.BuiltSource{ID: s.ID, Repo: s.Repo, Commit: strings.Repeat("0", 40)})
	}
	for i := range 10 {
		prev.Modules = append(prev.Modules, mibindex.Module{Source: first.ID, Name: fmt.Sprintf("OLD-%02d-MIB", i),
			Path: "x/OLD", SHA256: strings.Repeat("a", 64), Size: 1})
	}
	var buf bytes.Buffer
	if err := prev.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(out, "previous.gz")
	os.WriteFile(previous, buf.Bytes(), 0o644)

	index := filepath.Join(out, "mib-index.gz")
	_, err := silently(t, func() error {
		return build([]string{"-dir", dir, "-out", index, "-previous", previous, "-report", filepath.Join(out, "r.md")})
	})
	if err == nil || !strings.Contains(err.Error(), "went from 10 modules to 1") {
		t.Fatalf("a source that lost nine modules of ten: %v", err)
	}
	if _, statErr := os.Stat(index); statErr == nil {
		t.Error("the refused index was written all the same")
	}
	if _, err := silently(t, func() error {
		return build([]string{"-dir", dir, "-out", index, "-previous", previous, "-report", filepath.Join(out, "r.md"), "-allow-shrink"})
	}); err != nil {
		t.Errorf("-allow-shrink: %v", err)
	}
}

// Each source's symbols come out of the same build as the index, one file per
// source; a build that makes them for the first time is a change even when no
// module moved, or they would never be published.
func TestEachSourcesSymbolsAreBuiltBesideTheIndex(t *testing.T) {
	dir := checkouts(t)
	out := t.TempDir()
	index := filepath.Join(out, "mib-index.gz")
	symbols := filepath.Join(out, "symbols")
	changed := filepath.Join(out, "changed")
	report := filepath.Join(out, "report.md")
	if _, err := silently(t, func() error {
		return build([]string{"-dir", dir, "-out", index, "-report", report})
	}); err != nil {
		t.Fatal(err)
	}
	ix, err := readIndex(index)
	if err != nil {
		t.Fatal(err)
	}

	// The same sources, now with their symbols: no module changed, and the
	// symbols are new.
	again := filepath.Join(out, "again.gz")
	if _, err := silently(t, func() error {
		return build([]string{"-dir", dir, "-out", again, "-previous", index, "-symbols", symbols,
			"-previous-symbols", filepath.Join(out, "none"), "-report", report, "-changed", changed})
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(changed); strings.TrimSpace(string(got)) != "true" {
		t.Errorf("symbols published for the first time are not a change: %q", got)
	}
	built, _ := readIndex(again)
	for i, src := range mibindex.Sources() {
		data, err := os.ReadFile(filepath.Join(symbols, mibindex.SymbolsAsset(src.ID)))
		if err != nil {
			t.Fatal(err)
		}
		file, err := mibindex.DecodeSymbols(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", src.ID, err)
		}
		want := fmt.Sprintf("EXAMPLE-%d-MIB example%d", i, i)
		if file.Source != built.Sources[i] || !file.Built.Equal(built.Built) || file.Engine != built.Engine ||
			len(file.Modules) != 1 || len(file.Modules[0].Symbols) != 1 ||
			file.Modules[0].Name+" "+file.Modules[0].Symbols[0].Name != want {
			t.Errorf("%s: %+v", src.ID, file)
		}
		if file.Modules[0].SHA256 != ix.Modules[i].SHA256 {
			t.Errorf("%s: symbols of %s, the index's is %s", src.ID, file.Modules[0].SHA256, ix.Modules[i].SHA256)
		}
	}
	if md, _ := os.ReadFile(report); !bytes.Contains(md, []byte("### Symbols")) || !bytes.Contains(md, []byte("none published")) {
		t.Errorf("the report:\n%s", md)
	}

	// A file of symbols is signed and verified as the index is, by the job
	// that signs the index.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Setenv("MIB_INDEX_PRIVATE_KEY", hex.EncodeToString(priv))
	first := filepath.Join(symbols, mibindex.SymbolsAsset(mibindex.Sources()[0].ID))
	if err := sign([]string{first}); err != nil {
		t.Fatal(err)
	}
	said, err := silently(t, func() error { return verify([]string{first, first + ".sig", "-key", hex.EncodeToString(pub)}) })
	if err != nil || !strings.Contains(said, "the symbols of "+mibindex.Sources()[0].ID) {
		t.Errorf("its own signature: %v, %q", err, said)
	}
	broken := filepath.Join(out, "broken.gz")
	data, _ := os.ReadFile(first)
	os.WriteFile(broken, data[:len(data)/2], 0o644)
	if err := sign([]string{broken}); err == nil {
		t.Error("signed half a file of symbols")
	}

	// And once more against them: nothing changed.
	if _, err := silently(t, func() error {
		return build([]string{"-dir", dir, "-out", filepath.Join(out, "third.gz"), "-previous", again,
			"-symbols", filepath.Join(out, "third"), "-previous-symbols", symbols, "-report", report, "-changed", changed})
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(changed); strings.TrimSpace(string(got)) != "false" {
		t.Errorf("the same symbols again are a change: %q", got)
	}
}

// A source whose symbols fell by more than a fifth is refused as one that lost
// its modules is: the same broken fetch, or an engine that reads less.
func TestASourceWhoseSymbolsShrankIsRefused(t *testing.T) {
	dir := checkouts(t)
	out := t.TempDir()
	first := mibindex.Sources()[0]
	prev := &mibindex.Symbols{Built: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Engine: "gomib",
		Source:  mibindex.BuiltSource{ID: first.ID, Repo: first.Repo, Commit: strings.Repeat("0", 40)},
		Modules: []mibindex.SymbolModule{{Name: "OLD-MIB", SHA256: strings.Repeat("a", 64)}}}
	for i := range 10 {
		prev.Modules[0].Symbols = append(prev.Modules[0].Symbols,
			mibindex.Symbol{Name: fmt.Sprintf("old%d", i), Kind: mibindex.SymbolNode, OID: []uint32{1, 3, uint32(i + 1)}})
	}
	previous := filepath.Join(out, "previous")
	os.MkdirAll(previous, 0o755)
	var buf bytes.Buffer
	if err := prev.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(previous, mibindex.SymbolsAsset(first.ID)), buf.Bytes(), 0o644)

	symbols := filepath.Join(out, "symbols")
	args := []string{"-dir", dir, "-out", filepath.Join(out, "mib-index.gz"), "-symbols", symbols,
		"-previous-symbols", previous, "-report", filepath.Join(out, "r.md")}
	_, err := silently(t, func() error { return build(args) })
	if err == nil || !strings.Contains(err.Error(), "went from 10 symbols to 1") {
		t.Fatalf("a source that lost nine symbols of ten: %v", err)
	}
	if _, statErr := os.Stat(symbols); statErr == nil {
		t.Error("the refused symbols were written all the same")
	}
	if _, err := silently(t, func() error { return build(append(args, "-allow-shrink")) }); err != nil {
		t.Errorf("-allow-shrink: %v", err)
	}
}

// The private key is written to a file its owner alone reads, and never
// printed: a terminal's output reaches logs and conversations.
func TestKeygenNeverPrintsThePrivateKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	printed, err := silently(t, func() error { return keygen([]string{"-out", path}) })
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	priv := strings.TrimSpace(string(raw))
	if strings.Contains(printed, priv) || strings.Contains(printed, priv[:64]) {
		t.Fatal("keygen printed the private key")
	}
	pub, _ := mibindex.PublicOf(priv)
	if !strings.Contains(printed, pub) {
		t.Errorf("keygen did not print the public key: %q", printed)
	}
	if info, _ := os.Stat(path); info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("the key file is %v", info.Mode().Perm())
	}
	if _, err := silently(t, func() error { return keygen([]string{"-out", path}) }); err == nil {
		t.Error("keygen wrote over a key that exists")
	}
}

func TestReportTextIsNotMarkup(t *testing.T) {
	if got := cell("a|b `c` <img> @team\nx"); got != "a\\|b 'c' &lt;img&gt; @\u200bteam x" {
		t.Errorf("cell = %q", got)
	}
}
