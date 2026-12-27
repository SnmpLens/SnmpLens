package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/internal/server"
	"SnmpLens/pkg/updater"
	"SnmpLens/pkg/updater/updatertest"
)

// runsAs has this program be of a version.
func runsAs(t *testing.T, version string) {
	was := updater.Version
	t.Cleanup(func() { updater.Version = was })
	updater.Version = version
}

// A server nobody installed as a service, as one in a container, is given the packages of the
// windows, and is told how its program is updated.
func TestAServerIsGivenAnUpdate(t *testing.T) {
	runsAs(t, "v2.0.0")
	dir := t.TempDir()
	files := map[string][]byte{
		"SnmpLens-windows-amd64-setup.exe": []byte("an installer"), "SnmpLens-linux-amd64.deb": []byte("a package"),
		"SnmpLens-linux-amd64-server.tar.gz": []byte("a server"), "SnmpLens-compose.yaml": []byte("services:"),
	}
	keeps := func(version string) []string {
		u, err := server.Place{Dir: dir}.Packages(t.Context(), version)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, f := range u.Files {
			names = append(names, f.Name)
		}
		return names
	}

	next := updatertest.Bundle(t, "v2.1.0", files)
	if code, out, errs := command("", false, "update", next, "--check", "--data-dir", dir); code != 0 || !strings.Contains(out, "SnmpLens v2.1.0, signed by us") ||
		!strings.Contains(out, "SnmpLens-linux-amd64-server.tar.gz") || !strings.Contains(out, "This is v2.0.0") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	if got := keeps("v2.1.0"); len(got) != 0 {
		t.Errorf("--check changed something: %v", got)
	}
	if code, out, errs := command("", false, "update", next, "--data-dir", dir); code != 0 || !strings.Contains(out, "once it runs v2.1.0") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	if got := strings.Join(keeps("v2.1.0"), " "); got != "SnmpLens-linux-amd64.deb SnmpLens-windows-amd64-setup.exe" {
		t.Errorf("it keeps %s", got)
	}

	// By the standard input, as into a container.
	raw, err := os.ReadFile(updatertest.Bundle(t, "v2.0.0", files))
	if err != nil {
		t.Fatal(err)
	}
	if code, out, errs := command(string(raw), false, "update", "-", "--data-dir", dir); code != 0 || !strings.Contains(out, "The server runs this version already") {
		t.Errorf("%d, %q, %q", code, out, errs)
	}
	if len(keeps("v2.0.0")) != 2 || len(keeps("v2.1.0")) != 0 {
		t.Errorf("it keeps %v and %v", keeps("v2.0.0"), keeps("v2.1.0"))
	}

	for what, args := range map[string][]string{
		"which is later":           {updatertest.Bundle(t, "v1.9.0", files)},
		"where there is one alone": {"--back"},
		"takes no file":            {next, "--back"},
		"damaged":                  {cut(t, updatertest.Bundle(t, "v2.1.0", files))},
		"not":                      {written(t, "something else")},
	} {
		code, out, errs := command("", false, append([]string{"update", "--data-dir", dir}, args...)...)
		if code == 0 || what != "where there is one alone" && !strings.Contains(errs, what) {
			t.Errorf("%s: %d, %q, %q", what, code, out, errs)
		}
		if len(keeps("v2.0.0")) != 2 || len(keeps("v2.1.0")) != 0 || len(keeps("v1.9.0")) != 0 {
			t.Errorf("%s: what it keeps is changed", what)
		}
	}
	if left, err := os.ReadDir(filepath.Join(dir, server.UpdatesDir)); err != nil || len(left) != 1 {
		t.Errorf("%v is left behind, %v", left, err)
	}
}

func written(t *testing.T, what string) string {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte(what), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// cut is a file that was not copied to its end.
func cut(t *testing.T, path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return written(t, string(raw[:len(raw)*3/4]))
}

// What a server kept before its tables changed comes back by the command that has a backup back.
func TestTheCopyComesBack(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	if code, _, errs := command("", false, "user", "add", "alice", "--role", "admin", "--data-dir", from); code != 0 {
		t.Fatal(errs)
	}
	book := bookOf(t, from)
	path := filepath.Join(t.TempDir(), server.BeforeFile)
	if err := book.db.CopyTo(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := command("", false, "restore", path, "--data-dir", to); code != 0 {
		t.Fatalf("%q, %q", out, errs)
	}
	if _, err := bookOf(t, to).Get("alice"); err != nil {
		t.Error(err)
	}
	if code, _, errs := command("", false, "restore", path, "--data-dir", to); code == 0 || !strings.Contains(errs, "holds a server already") {
		t.Errorf("over one that is there: %d, %q", code, errs)
	}
}
