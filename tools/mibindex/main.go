// Command mibindex builds the MIB Workshop's index (pkg/mibindex) from the
// sources SnmpLens declares (pkg/mibindex/sources.json), and signs it.
//
//	go run ./tools/mibindex fetch -dir DIR [-at index.gz]
//
// checks each source out into DIR/<id>: its branch as it is now, or the commit
// an index names with -at, which is how a published index is rebuilt to check
// it. Only the declared folders are fetched (a partial, sparse clone), and
// checked out byte for byte as the repository holds them, so a checksum is
// the checksum of the file a copy of SnmpLens will download.
//
//	go run ./tools/mibindex build -dir DIR -out index.gz [-previous old.gz] [-symbols DIR [-previous-symbols DIR]]
//	                              [-report report.md] [-changed FILE]
//
// reads every source the way SnmpLens reads its library (pkg/mib, IndexTree)
// and writes the index; with -previous, the report says what changed, and a
// source that lost more than a fifth of its modules is refused — a broken
// fetch looks exactly like that, and must not be published. With -symbols it
// also writes each source's full index, mib-symbols-<source>.gz, from the same
// load, and with -previous-symbols holds each to the one it follows as the
// index is held to its own.
//
//	MIB_INDEX_PRIVATE_KEY=<hex> go run ./tools/mibindex sign index.gz
//	go run ./tools/mibindex verify index.gz index.gz.sig [-key HEX]
//
// sign signs the index or a source's file of symbols, told apart by their
// first line; it refuses a file that decodes as neither, and fails when the
// key is not set: it runs in CI only, where a key that did not arrive must
// not publish an unsigned index. verify checks against the keys this source
// tree embeds (pkg/mibindex, PublicKeys), as SnmpLens will.
//
//	go run ./tools/mibindex take [-dir pkg/mibindex/index]
//
// takes SnmpLens/mib-index's latest release into the tree, where SnmpLens
// embeds it (pkg/mibindex, Embedded): the index and its signature, checked
// against the keys this tree embeds, and refused when it is older than the one
// there. It is how the index a release carries is refreshed, by a pull request.
//
//	go run ./tools/mibindex keygen -out FILE
//	MIB_INDEX_PRIVATE_KEY=<hex> go run ./tools/mibindex pubkey
//
// keygen writes a new private key to FILE, readable by its owner alone, and
// prints the public half; the private half is never printed, so it reaches no
// terminal log and no conversation. It goes into the MIB_INDEX_PRIVATE_KEY
// secret of SnmpLens/mib-index, and the public half into PublicKeys.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibindex"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "fetch":
		err = fetch(os.Args[2:])
	case "build":
		err = build(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	case "take":
		err = take(os.Args[2:])
	case "keygen":
		err = keygen(os.Args[2:])
	case "pubkey":
		err = pubkey()
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mibindex:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: mibindex fetch|build|sign|verify|take|keygen|pubkey (see the package comment)")
	os.Exit(2)
}

// fetch checks every declared source out into dir/<id>.
func fetch(args []string) error {
	fs := flag.NewFlagSet("fetch", flag.ExitOnError)
	dir := fs.String("dir", "", "where the sources are checked out")
	at := fs.String("at", "", "an index whose commits to check out, instead of each branch as it is now")
	fs.Parse(args)
	if *dir == "" {
		return errors.New("fetch needs -dir")
	}
	commits := map[string]string{}
	if *at != "" {
		ix, err := readIndex(*at)
		if err != nil {
			return err
		}
		for _, s := range ix.Sources {
			commits[s.ID] = s.Commit
		}
	}
	for _, src := range mibindex.Sources() {
		ref := src.Branch
		if *at != "" {
			if ref = commits[src.ID]; ref == "" {
				return fmt.Errorf("%s names no commit for %s", *at, src.ID)
			}
		}
		root := filepath.Join(*dir, src.ID)
		t0 := time.Now()
		commit, err := checkout(root, src, ref)
		if err != nil {
			return fmt.Errorf("%s: %w", src.ID, err)
		}
		fmt.Printf("%-9s %s  %s at %s (%v)\n", src.ID, commit, src.Repo, ref, time.Since(t0).Round(time.Second))
	}
	return nil
}

// checkout fetches ref of src into root, the declared folders alone, and
// checks it out with no conversion of any kind.
func checkout(root string, src mibindex.Source, ref string) (string, error) {
	if _, err := os.Stat(root); err == nil {
		return "", fmt.Errorf("%s already exists", root)
	}
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return strings.TrimSpace(string(out)), nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	steps := [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "https://github.com/" + src.Repo + ".git"},
		{"config", "core.autocrlf", "false"},
	}
	for _, s := range steps {
		if _, err := git(s...); err != nil {
			return "", err
		}
	}
	// The highest-precedence attributes: whatever the repository's own
	// .gitattributes asks, no line ending is converted and no filter runs, so
	// the bytes on disk are the bytes of the blob a copy of SnmpLens fetches.
	attrs := filepath.Join(root, ".git", "info", "attributes")
	if err := os.MkdirAll(filepath.Dir(attrs), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(attrs, []byte("* -text -filter -ident -working-tree-encoding\n"), 0o644); err != nil {
		return "", err
	}
	if _, err := git("fetch", "-q", "--depth", "1", "--filter=blob:none", "origin", ref); err != nil {
		return "", err
	}
	if !(len(src.Paths) == 1 && src.Paths[0] == ".") {
		if _, err := git(append([]string{"sparse-checkout", "set", "--cone", "--"}, src.Paths...)...); err != nil {
			return "", err
		}
	}
	if _, err := git("checkout", "-q", "FETCH_HEAD"); err != nil {
		return "", err
	}
	return git("rev-parse", "HEAD")
}

// build reads every source in dir and writes the index.
func build(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	dir := fs.String("dir", "", "where fetch checked the sources out")
	outPath := fs.String("out", "", "the index to write")
	previous := fs.String("previous", "", "the index this one follows, to say what changed")
	reportPath := fs.String("report", "", "where to write the report, in Markdown (standard output otherwise)")
	allowShrink := fs.Bool("allow-shrink", false, "accept a source that lost more than a fifth of its modules")
	changedPath := fs.String("changed", "", "a file to write true or false to: whether a module changed since -previous")
	symbolsDir := fs.String("symbols", "", "a folder to write each source's file of symbols to")
	previousSymbols := fs.String("previous-symbols", "", "the folder holding the files of symbols published with -previous")
	fs.Parse(args)
	if *dir == "" || *outPath == "" {
		return errors.New("build needs -dir and -out")
	}
	var old *mibindex.Index
	if *previous != "" {
		var err error
		if old, err = readIndex(*previous); err != nil {
			return err
		}
	}

	ix := &mibindex.Index{Built: time.Now().UTC().Truncate(time.Second), Engine: engineVersion()}
	var symbols []builtSymbols
	var notes strings.Builder
	notes.WriteString("| Source | Files | Not MIBs | Modules | Failed | Duplicates | Built in | Skipped | Time |\n|---|---|---|---|---|---|---|---|---|\n")
	var details strings.Builder
	for _, src := range mibindex.Sources() {
		root := filepath.Join(*dir, src.ID)
		commit, err := headOf(root)
		if err != nil {
			return fmt.Errorf("%s: %w", src.ID, err)
		}
		t0 := time.Now()
		tree, err := mib.IndexTree(context.Background(), root, src)
		if err != nil {
			return err
		}
		built := mibindex.BuiltSource{ID: src.ID, Repo: src.Repo, Commit: commit}
		ix.Sources = append(ix.Sources, built)
		ix.Modules = append(ix.Modules, tree.Modules...)
		if *symbolsDir != "" {
			// Encoded now, so that a source's symbols are not held while the
			// next source is read: pysnmp's are 1.3 million.
			file := &mibindex.Symbols{Built: ix.Built, Engine: ix.Engine, Source: built, Modules: tree.Symbols}
			var buf bytes.Buffer
			if err := file.Encode(&buf); err != nil {
				return fmt.Errorf("%s: %w", src.ID, err)
			}
			symbols = append(symbols, builtSymbols{source: src.ID, modules: len(tree.Symbols), count: file.Count(), data: buf.Bytes()})
		}
		fmt.Fprintf(&notes, "| %s | %d | %d | %d | %d | %d | %d | %d | %v |\n", src.ID, tree.Files, tree.NotMibs,
			len(tree.Modules), len(tree.Failed), len(tree.Duplicates), len(tree.BuiltIn), len(tree.Skipped),
			time.Since(t0).Round(time.Second))
		writeFailures(&details, src.ID, tree)
	}

	var buf bytes.Buffer
	if err := ix.Encode(&buf); err != nil {
		return err
	}
	changes := mibindex.Diff(old, ix)
	if old != nil && !*allowShrink {
		for _, s := range changes.Sources {
			if s.Dropped {
				return fmt.Errorf("%s is no longer in the index; -allow-shrink to accept it", s.ID)
			}
			if was := s.Modules + len(s.Removed) - len(s.Added); s.From != "" && s.Modules*5 < was*4 {
				return fmt.Errorf("%s went from %d modules to %d; -allow-shrink to accept it", s.ID, was, s.Modules)
			}
		}
	}
	// A file of symbols the previous build did not publish is a change, or
	// the first build to make them would publish nothing.
	missingSymbols := false
	for i, s := range symbols {
		was, err := previousCount(*previousSymbols, s.source)
		switch {
		case err != nil:
			return err
		case was < 0:
			missingSymbols = true
		case s.count*5 < was*4 && !*allowShrink:
			return fmt.Errorf("%s went from %d symbols to %d; -allow-shrink to accept it", s.source, was, s.count)
		}
		symbols[i].previous = was
	}
	if err := os.WriteFile(*outPath, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if len(symbols) > 0 {
		if err := os.MkdirAll(*symbolsDir, 0o755); err != nil {
			return err
		}
	}
	for _, s := range symbols {
		if err := os.WriteFile(filepath.Join(*symbolsDir, mibindex.SymbolsAsset(s.source)), s.data, 0o644); err != nil {
			return err
		}
	}
	if *changedPath != "" {
		changed := old == nil || !changes.Empty() || missingSymbols
		if err := os.WriteFile(*changedPath, []byte(fmt.Sprintln(changed)), 0o644); err != nil {
			return err
		}
	}

	var report strings.Builder
	fmt.Fprintf(&report, "## MIB index of %s\n\n%d modules from %d sources, read by %s; %s compressed.\n\n",
		ix.Built.Format(time.RFC3339), len(ix.Modules), len(ix.Sources), ix.Engine, humanBytes(buf.Len()))
	if old != nil {
		fmt.Fprintf(&report, "### Against the index of %s\n\n", old.Built.Format(time.RFC3339))
		if changes.Empty() {
			report.WriteString("No module changed.\n\n")
		}
	} else {
		report.WriteString("### Sources\n\n")
	}
	report.WriteString(changes.Markdown(40))
	report.WriteString("\n### Reading\n\n")
	report.WriteString(notes.String())
	if len(symbols) > 0 {
		report.WriteString("\n### Symbols\n\n| Source | Modules | Symbols | Compressed | Before |\n|---|---|---|---|---|\n")
		for _, s := range symbols {
			before := "none published"
			if s.previous >= 0 {
				before = fmt.Sprintf("%d symbols", s.previous)
			}
			fmt.Fprintf(&report, "| %s | %d | %d | %s | %s |\n", s.source, s.modules, s.count, humanBytes(len(s.data)), before)
		}
	}
	report.WriteString(details.String())
	if *reportPath != "" {
		return os.WriteFile(*reportPath, []byte(report.String()), 0o644)
	}
	fmt.Print(report.String())
	return nil
}

// builtSymbols is one source's file of symbols, encoded and not yet written.
type builtSymbols struct {
	source         string
	modules, count int
	data           []byte
	previous       int
}

// previousCount is how many symbols the source's previous file holds, or -1
// when there is none to compare with.
func previousCount(dir, source string) (int, error) {
	if dir == "" {
		return -1, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, mibindex.SymbolsAsset(source)))
	if errors.Is(err, os.ErrNotExist) {
		return -1, nil
	}
	if err != nil {
		return 0, err
	}
	old, err := mibindex.DecodeSymbols(bytes.NewReader(data))
	if err != nil {
		return 0, fmt.Errorf("the previous symbols of %s: %w", source, err)
	}
	return old.Count(), nil
}

// writeFailures lists what of a source did not make it, capped: a source can
// fail by the hundred, and the counts are in the table.
func writeFailures(b *strings.Builder, id string, tree mib.IndexedTree) {
	const limit = 25
	if len(tree.Failed) > 0 {
		fmt.Fprintf(b, "\n<details><summary>%s: %d modules the engine read nothing of</summary>\n\n", id, len(tree.Failed))
		for i, f := range tree.Failed {
			if i == limit {
				fmt.Fprintf(b, "- and %d more\n", len(tree.Failed)-limit)
				break
			}
			fmt.Fprintf(b, "- `%s` (%s): %s\n", f.Module, cell(f.Path), cell(f.Why))
		}
		b.WriteString("\n</details>\n")
	}
}

// cell keeps text from a source's files from becoming markup in a report.
func cell(s string) string {
	s = strings.NewReplacer("\\", "\\\\", "`", "'", "|", "\\|", "<", "&lt;", ">", "&gt;", "\n", " ", "\r", " ", "@", "@\u200b").Replace(s)
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

func headOf(root string) (string, error) {
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("no checkout at %s: %v", root, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// engineVersion is gomib as this binary was built with it.
func engineVersion() string {
	const path = "github.com/gosnmp/gomib"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			if d.Path == path {
				if d.Replace != nil {
					d = d.Replace
				}
				return path + " " + d.Version
			}
		}
	}
	return path + " (unknown)"
}

func humanBytes(n int) string {
	return fmt.Sprintf("%.2f MB", float64(n)/1e6)
}

func readIndex(path string) (*mibindex.Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ix, err := mibindex.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return ix, nil
}

func sign(args []string) error {
	if len(args) != 1 {
		return errors.New("sign takes the index to sign")
	}
	key := os.Getenv("MIB_INDEX_PRIVATE_KEY")
	if strings.TrimSpace(key) == "" {
		return errors.New("MIB_INDEX_PRIVATE_KEY is not set: nothing is signed, and nothing should be published")
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	if _, err := describe(data); err != nil {
		return fmt.Errorf("refusing to sign %s: %w", args[0], err)
	}
	sig, err := mibindex.Sign(data, key)
	if err != nil {
		return err
	}
	return os.WriteFile(args[0]+".sig", sig, 0o644)
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	key := fs.String("key", "", "a public key in hex, instead of the ones this tree embeds")
	if len(args) < 2 {
		return errors.New("verify takes the index and its signature")
	}
	fs.Parse(args[2:])
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	var keys []string
	if *key != "" {
		keys = []string{*key}
	}
	if err := mibindex.Verify(data, sig, keys...); err != nil {
		return err
	}
	what, err := describe(data)
	if err != nil {
		return err
	}
	fmt.Printf("%s: signed, %s\n", args[0], what)
	return nil
}

// describe decodes a file a release of the index carries — the index, or a
// source's symbols, told apart by their first line — and says what it holds.
func describe(data []byte) (string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("not a gzip stream: %w", err)
	}
	first, _ := bufio.NewReader(io.LimitReader(zr, 64)).ReadString('\n')
	zr.Close()
	if strings.HasPrefix(first, mibindex.SymbolsMagic+" ") {
		s, err := mibindex.DecodeSymbols(bytes.NewReader(data))
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("the symbols of %s built %s, %d in %d modules", s.Source.ID, s.Built.Format(time.RFC3339),
			s.Count(), len(s.Modules)), nil
	}
	ix, err := mibindex.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("built %s, %d modules from %d sources", ix.Built.Format(time.RFC3339), len(ix.Modules), len(ix.Sources)), nil
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	out := fs.String("out", "", "the file the private key is written to; it must not exist")
	fs.Parse(args)
	if *out == "" {
		return errors.New("keygen needs -out: the private key is never printed")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(hex.EncodeToString(priv) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("private key written to %s (mode 0600)\npublic key: %s\n", *out, hex.EncodeToString(pub))
	return nil
}

func pubkey() error {
	pub, err := mibindex.PublicOf(os.Getenv("MIB_INDEX_PRIVATE_KEY"))
	if err != nil {
		return err
	}
	fmt.Println(pub)
	return nil
}
