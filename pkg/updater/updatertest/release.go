// Package updatertest makes releases signed by a key that the test trusts.
package updatertest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"SnmpLens/pkg/updater"
	"SnmpLens/pkg/updater/internal/trusted"
)

// Release writes a release in a folder of its own, signed by a key that is trusted until the
// test ends.
func Release(t testing.TB, version string, files map[string][]byte) (dir string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	was := trusted.InTest
	trusted.InTest = append(slices.Clone(was), base64.StdEncoding.EncodeToString(pub))
	t.Cleanup(func() { trusted.InTest = was })

	dir = t.TempDir()
	list := "version " + version + "\n"
	for _, name := range slices.Sorted(maps.Keys(files)) {
		write(t, filepath.Join(dir, name), files[name])
		list += fmt.Sprintf("%x  %s\n", sha256.Sum256(files[name]), name)
	}
	write(t, filepath.Join(dir, updater.ListFile), []byte(list))
	write(t, filepath.Join(dir, updater.SignatureFile), []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(list)))))
	return dir
}

// Bundle is the one file of a release, for a test.
func Bundle(t testing.TB, version string, files map[string][]byte) (path string) {
	t.Helper()
	var all bytes.Buffer
	if err := updater.WriteBundle(&all, Release(t, version, files)); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), updater.BundleFile)
	write(t, path, all.Bytes())
	return path
}

func write(t testing.TB, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}
