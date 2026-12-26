package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The MIBs a server gives to every window are listed, added and taken away from its own
// computer, whatever window is open: those that come with SnmpLens stay, and the record says
// who did what.
func TestTheMibsFromTheCommandLine(t *testing.T) {
	dir, from := withAlice(t), t.TempDir()
	put := func(name, module, said string) {
		t.Helper()
		path, text := filepath.Join(from, name), said
		if module != "" {
			text = "-- " + said + "\n" + module + " DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\nEND\n"
		}
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	do := func(wanted int, args ...string) string {
		t.Helper()
		code, out, errs := command("", false, append(args, "--data-dir", dir)...)
		if code != wanted {
			t.Fatalf("%q: %d, %q, %q", args, code, out, errs)
		}
		return out + errs
	}
	loaded := func() (names []string) {
		for _, line := range strings.Split(strings.TrimSpace(do(0, "mib", "list")), "\n")[1:] {
			if !strings.Contains(line, "with SnmpLens") {
				names = append(names, strings.Join(strings.Fields(line)[:3], " ")+" "+strings.Fields(line)[4])
			}
		}
		return names
	}
	if out := do(0, "mib", "list"); !strings.Contains(out, "SNMPv2-SMI") || len(loaded()) != 0 {
		t.Errorf("a new server has\n%s", out)
	}

	put("vendor/1.0/box.mib", "BOX-MIB", "old")
	put("vendor/1.10/box.mib", "BOX-MIB", "new")
	put("vendor/SNMPv2-SMI.txt", "SNMPv2-SMI", "another")
	put("vendor/readme.txt", "", "Nothing of a MIB.")
	put("tool.my", "TOOL-MIB", "tool")
	out := do(0, "mib", "add", filepath.Join(from, "vendor"), filepath.Join(from, "tool.my"))
	for _, want := range []string{"SNMPv2-SMI ships with SnmpLens", "2 MIBs are new, 1 file is another version of one of them, 1 file is no MIB."} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is not said: %q", want, out)
		}
	}
	by := whoRuns()
	if got, want := loaded(), []string{"BOX-MIB.mib BOX-MIB true " + by, "TOOL-MIB.my TOOL-MIB true " + by}; !slices.Equal(got, want) {
		t.Errorf("listed %q, not %q", got, want)
	}
	put("tool.my", "TOOL-MIB", "tool, again")
	if out := do(1, "mib", "add", filepath.Join(from, "vendor", "1.10"), filepath.Join(from, "tool.my"), filepath.Join(from, "nowhere")); !strings.Contains(out, "1 takes the place of another version, 1 was there already.") ||
		!strings.Contains(out, "nowhere: stat error") || !strings.Contains(out, "1 of the files could not be added") {
		t.Errorf("said %q", out)
	}

	if out := do(0, "mib", "remove", "BOX-MIB"); out != "BOX-MIB.mib is taken away.\n" {
		t.Errorf("said %q", out)
	}
	do(0, "mib", "remove", "TOOL-MIB.my")
	if out := do(1, "mib", "remove", "TOOL-MIB"); !strings.Contains(out, "there is no MIB TOOL-MIB") {
		t.Errorf("said %q", out)
	}
	if out := do(1, "mib", "remove", "SNMPv2-SMI"); !strings.Contains(out, "comes with SnmpLens") {
		t.Errorf("a standard MIB: %q", out)
	}
	if got := loaded(); len(got) != 0 {
		t.Errorf("%q are left", got)
	}
	do(2, "mib", "add")
	do(2, "mib", "remove", "A", "B")
	if got, want := did(t, bookOf(t, dir))[1:], []string{"mib.change BOX-MIB.mib, TOOL-MIB.my", "mib.change TOOL-MIB.my", "mib.change − BOX-MIB.mib", "mib.change − TOOL-MIB.my"}; !slices.Equal(got, want) {
		t.Errorf("the record says %q, not %q", got, want)
	}
	if left, err := filepath.Glob(filepath.Join(dir, ".snmplens-*")); len(left) > 0 || err != nil {
		t.Errorf("%q are left, %v", left, err)
	}
}
