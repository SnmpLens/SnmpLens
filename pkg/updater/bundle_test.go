package updater_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/updater"
	"SnmpLens/pkg/updater/updatertest"
)

var files = map[string][]byte{
	updater.NotesFile:                    []byte("## What's new\n"),
	"SnmpLens-linux-amd64.deb":           []byte("a package"),
	"SnmpLens-linux-amd64-server.tar.gz": bytes.Repeat([]byte("server"), 100_000),
	"SnmpLens-windows-amd64-setup.exe":   []byte("an installer"),
	"SnmpLens-linux-amd64.tar.gz":        []byte("twice"),
}

// The one file of a release holds its packages but for those that are there twice, and gives
// each of them as it was.
func TestAReleaseIsCarriedInOneFile(t *testing.T) {
	path := updatertest.Bundle(t, "v2.0.0", files)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := updater.ReadBundle(f)
	if err != nil || b.Version != "v2.0.0" {
		t.Fatalf("%v, %v", b, err)
	}
	dir := t.TempDir()
	var names []string
	if err := b.Each(t.Context(), func(name string, size int64, from io.Reader) error {
		if name == "SnmpLens-linux-amd64.deb" {
			return nil // which leaves it for the next one
		}
		names = append(names, name)
		if err := updater.WriteWhole(filepath.Join(dir, name), from); err != nil {
			return err
		}
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, files[name]) || size != int64(len(got)) {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{updater.NotesFile, "SnmpLens-linux-amd64-server.tar.gz", "SnmpLens-windows-amd64-setup.exe"}; !slices.Equal(names, want) {
		t.Errorf("%v", names)
	}

	r, err := updater.Carried(path).Latest(t.Context())
	if err != nil || r.Version != "v2.0.0" || r.Notes != string(files[updater.NotesFile]) || slices.Contains(r.Files, "SnmpLens-linux-amd64.tar.gz") || !slices.Contains(r.Files, "SnmpLens-linux-amd64.deb") {
		t.Errorf("%+v, %v", r, err)
	}
	for _, name := range []string{updater.ListFile, updater.SignatureFile, "SnmpLens-linux-amd64.deb"} {
		from, size, err := updater.Carried(path).Open(t.Context(), name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		raw, err := io.ReadAll(from)
		if from.Close(); err != nil || int64(len(raw)) != size || files[name] != nil && !bytes.Equal(raw, files[name]) {
			t.Errorf("%s: %d bytes of %d, %v", name, len(raw), size, err)
		}
	}
	if _, _, err := updater.Carried(path).Open(t.Context(), "SnmpLens-other"); err == nil || !strings.Contains(err.Error(), "has no") {
		t.Errorf("a file it has not: %v", err)
	}
}

// packed is a file with these in it, one after the other.
func packed(t *testing.T, names []string, content map[string][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	all := tar.NewWriter(zipped)
	for _, name := range names {
		if err := all.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content[name]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := all.Write(content[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(all.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Nothing that was not signed is written, whatever it is called, nor anything that was not
// copied to its end.
func TestNothingElseIsTakenOfIt(t *testing.T) {
	dir := updatertest.Release(t, "v2.0.0", files)
	whole := map[string][]byte{"../SnmpLens-evil": []byte("x"), "SnmpLens-evil": []byte("x")}
	for _, name := range append([]string{updater.ListFile, updater.SignatureFile}, "SnmpLens-linux-amd64.deb", "SnmpLens-linux-amd64-server.tar.gz") {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		whole[name] = raw
	}
	with := func(name string, content []byte) map[string][]byte {
		other := map[string][]byte{}
		for n, c := range whole {
			other[n] = c
		}
		other[name] = content
		return other
	}
	head := []string{updater.ListFile, updater.SignatureFile}
	list := string(whole[updater.ListFile])
	good := packed(t, append(head, "SnmpLens-linux-amd64.deb", "SnmpLens-linux-amd64-server.tar.gz"), whole)
	for _, c := range []struct {
		name string
		raw  []byte
		says string
		left []string
	}{
		{"another file", []byte("MZ this is a program"), "this is not", nil},
		{"an archive of something else", packed(t, []string{"SnmpLens-evil"}, whole), "this is not", nil},
		{"no signature", packed(t, []string{updater.ListFile, "SnmpLens-linux-amd64.deb"}, whole), "this is not", nil},
		{"a list that was changed", packed(t, head, with(updater.ListFile, []byte(strings.Replace(list, "v2.0.0", "v3.0.0", 1)))), "signature verification failed", nil},
		{"a package that was changed", packed(t, append(head, "SnmpLens-linux-amd64.deb"), with("SnmpLens-linux-amd64.deb", []byte("a pickage"))), "is damaged", nil},
		{"a package that is not signed", packed(t, append(head, "SnmpLens-linux-amd64.deb", "SnmpLens-evil"), whole), "does not have", []string{"SnmpLens-linux-amd64.deb"}},
		{"a path", packed(t, append(head, "../SnmpLens-evil"), whole), "does not have", nil},
		{"half of it", good[:len(good)/2], "was not copied to its end", nil},
	} {
		to := t.TempDir()
		b, err := updater.ReadBundle(bytes.NewReader(c.raw))
		if err == nil {
			err = b.Each(t.Context(), func(name string, _ int64, from io.Reader) error {
				return updater.WriteWhole(filepath.Join(to, name), from)
			})
		}
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", c.name, err, c.says)
		}
		var left []string
		there, _ := os.ReadDir(to)
		for _, f := range there {
			left = append(left, f.Name())
		}
		if c.left != nil && !slices.Equal(left, c.left) || strings.Contains(strings.Join(left, " "), "evil") || strings.Contains(strings.Join(left, " "), ".snmplens") {
			t.Errorf("%s leaves %v", c.name, left)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	b, err := updater.ReadBundle(bytes.NewReader(good))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Whole(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}
