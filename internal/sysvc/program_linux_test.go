//go:build linux

package sysvc

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTheServersProgram(t *testing.T) {
	for _, exe := range []string{"/usr/local/bin/snmplens", "/opt/Snmp Lens/snmplens"} {
		if got := programOf(serverUnitFile(exe, ":7161")); got != exe {
			t.Errorf("%s is read as %s", exe, got)
		}
	}
	if got := programOf(""); got != "" {
		t.Errorf("no unit, and it runs %q", got)
	}
}

// A program that no package manager knows is replaced by the one of a release, whichever way
// that one comes.
func TestAProgramIsReplaced(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "snmplens")
	var archive bytes.Buffer
	zipped := gzip.NewWriter(&archive)
	all := tar.NewWriter(zipped)
	if err := all.WriteHeader(&tar.Header{Name: "snmplens", Typeflag: tar.TypeReg, Mode: 0o755, Size: 9}); err != nil {
		t.Fatal(err)
	}
	if _, err := all.Write([]byte("a program")); err != nil {
		t.Fatal(err)
	}
	all.Close()
	zipped.Close()
	for name, holds := range map[string][]byte{"SnmpLens-linux-amd64": []byte("a program"), "SnmpLens-linux-arm64-server.tar.gz": archive.Bytes()} {
		file := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(file, holds, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, []byte("the one before"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := PutProgram(exe, Owner{}, file); err != nil {
			t.Fatal(name, err)
		}
		got, err := os.ReadFile(exe)
		if fi, serr := os.Stat(exe); err != nil || serr != nil || string(got) != "a program" || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %q, %v, %v", name, got, fi, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("%v is left beside it", left)
	}
	if ServerAlone(exe) {
		t.Error("a file that is no program is the server alone")
	}
}

// A server is installed where a disk of its own is mounted as where nothing is, and never
// over what is there or in what is somebody else's.
func TestWhatIsANewDirectory(t *testing.T) {
	at := t.TempDir()
	is := func(dir string, want bool) {
		t.Helper()
		if fresh, err := newDir(dir); fresh != want || err != nil {
			t.Errorf("%s: new %v, %v", dir, fresh, err)
		}
	}
	dir := filepath.Join(at, "server")
	is(dir, true)
	is(dir, true) // and empty
	if err := errors.Join(os.Chmod(dir, 0o777), os.Mkdir(filepath.Join(dir, "lost+found"), 0o700)); err != nil {
		t.Fatal(err)
	}
	is(dir, true)
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("open to others: %v, %v", fi, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "snmplens.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	is(dir, false)
	link := filepath.Join(at, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	is(link, false)
	if err := emptied(dir); err != nil {
		t.Fatal(err)
	}
	if in, err := os.ReadDir(dir); err != nil || len(in) != 1 {
		t.Errorf("left %v, %v", in, err)
	}
}
