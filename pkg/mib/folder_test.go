package mib

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// moduleAt is a module defining one node under enterprises.
func moduleAt(module, node string, arc int) string {
	return fmt.Sprintf("%s DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\n%s OBJECT IDENTIFIER ::= { enterprises %d }\nEND\n",
		module, node, arc)
}

// tree writes files, by their path below dir.
func tree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func link(t *testing.T, to, from string) {
	t.Helper()
	if err := os.Symlink(to, from); err != nil {
		t.Skipf("no links here: %v", err) // Windows, without developer mode
	}
}

func namesIn(t *testing.T, dir, mibDir string, added ...string) []string {
	t.Helper()
	files, whole, err := ReadFolder(dir, mibDir, added)
	if err != nil {
		t.Fatal(err)
	}
	if !whole {
		t.Fatalf("%s was not read whole", dir)
	}
	out := []string{}
	for _, f := range files {
		if want := filepath.Join(dir, filepath.FromSlash(f.Name)); f.Path != want {
			t.Errorf("%s is said to be at %s, want %s", f.Name, f.Path, want)
		}
		out = append(out, f.Name)
	}
	return out
}

// The MIBs of the folders under an added one are listed too, those at the top
// first, and only they: what is not a MIB is not.
func TestAFolderIsReadWithThoseUnderIt(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "vendors")
	tree(t, dir, map[string]string{
		"TOP-MIB":                  moduleAt("TOP-MIB", "top", 1),
		"cisco/CISCO-ONE-MIB.my":   moduleAt("CISCO-ONE-MIB", "one", 2),
		"cisco/ios/15/DEEP-MIB":    moduleAt("DEEP-MIB", "deep", 3),
		"acme/product.txt":         moduleAt("ACME-MIB", "acme", 4),
		"acme/product.txt.bak":     moduleAt("ACME-MIB", "acme", 4),
		".git/HIDDEN-MIB":          moduleAt("HIDDEN-MIB", "hidden", 5),
		"acme/manual.pdf":          "%PDF-1.7\n%binary",
		"acme/notes.txt":           "The definitions are in product.txt.\n",
		"acme/keys/id_ed25519":     "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----\n",
		"acme/pictures/online.jpg": moduleAt("NOT-OPENED-MIB", "picture", 6),
	})
	want := []string{"TOP-MIB", "acme/product.txt", "cisco/CISCO-ONE-MIB.my", "cisco/ios/15/DEEP-MIB"}
	if got := namesIn(t, dir, filepath.Join(root, "mibs"), dir); !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
	if _, _, err := ReadFolder(filepath.Join(root, "gone"), filepath.Join(root, "mibs"), nil); err == nil {
		t.Error("a folder that is not there was read")
	}
}

// Two files of one name in two folders are two modules, each loaded, switched
// and diagnosed by its own path: netdisco-mibs has two PriL3mgmt.mib.
func TestFilesAreNamedByTheirPlaceInTheFolder(t *testing.T) {
	primary, added := libraryDirs(t)
	tree(t, added, map[string]string{
		"d-link/PriL3mgmt.mib": moduleAt("DLINK-L3-MIB", "dlinkL3", 99961),
		"nortel/PriL3mgmt.mib": moduleAt("NORTEL-L3-MIB", "nortelL3", 99962),
	})
	s := NewService(primary)
	s.SetDirectories([]string{added})
	load := func(files ...string) {
		t.Helper()
		for _, r := range s.LoadWithDiagnostics(append([]string{"SNMPv2-SMI"}, files...)).Diagnostics {
			if !r.Success {
				t.Errorf("%s: %s", r.FileName, r.Error)
			}
		}
	}
	named := func(oid string) string { return s.ResolveOid(oid).Name }

	load("d-link/PriL3mgmt.mib", "nortel/PriL3mgmt.mib")
	if a, b := named("1.3.6.1.4.1.99961"), named("1.3.6.1.4.1.99962"); a != "dlinkL3" || b != "nortelL3" {
		t.Errorf("named %q and %q", a, b)
	}
	if d := s.Diagnose("nortel/PriL3mgmt.mib"); !d.Loaded || d.ModuleName != "NORTEL-L3-MIB" {
		t.Errorf("diagnosed as another file: %+v", d)
	}
	load("nortel/PriL3mgmt.mib")
	if got := named("1.3.6.1.4.1.99961"); got == "dlinkL3" {
		t.Error("the file left out is loaded")
	}

	var got []LibraryFile
	for _, f := range s.Files() {
		if f.Folder != filepath.Clean(primary) {
			f.place = 0
			got = append(got, f)
		}
	}
	want := []LibraryFile{
		{Name: "d-link/PriL3mgmt.mib", Path: filepath.Join(added, "d-link", "PriL3mgmt.mib"), Folder: added, Module: "DLINK-L3-MIB"},
		{Name: "nortel/PriL3mgmt.mib", Path: filepath.Join(added, "nortel", "PriL3mgmt.mib"), Folder: added, Module: "NORTEL-L3-MIB"},
	}
	for i := range want {
		want[i].Imports = []string{"SNMPv2-SMI"}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the library lists %+v, want %+v", got, want)
	}
	if path, ok := s.FilePath("../secrets"); ok {
		t.Errorf("a path outside the folders is one of the library: %s", path)
	}
}

// A folder added on its own is not read a second time through the one above
// it, nor is the MIB folder, nor what SnmpLens keeps beside it: the MIBs
// deleted in the editor are there.
func TestAFolderIsReadOnce(t *testing.T) {
	home := t.TempDir()
	tree(t, home, map[string]string{
		"mibs/OWN-MIB":                       moduleAt("OWN-MIB", "own", 1),
		"mib-backups/OLD-MIB.173.deleted":    moduleAt("OLD-MIB", "old", 2),
		"vendors/TOP-MIB":                    moduleAt("TOP-MIB", "top", 3),
		"vendors/cisco/CISCO-ONE-MIB":        moduleAt("CISCO-ONE-MIB", "one", 4),
		"vendors/mib-files/SOMEBODY-MIB":     moduleAt("SOMEBODY-MIB", "somebody", 5),
		"vendors/cisco/more/CISCO-MORE-MIB":  moduleAt("CISCO-MORE-MIB", "more", 6),
		"vendors/juniper/JUNIPER-ONE-MIB.my": moduleAt("JUNIPER-ONE-MIB", "juniperOne", 7),
	})
	mibs, vendors, cisco := filepath.Join(home, "mibs"), filepath.Join(home, "vendors"), filepath.Join(home, "vendors", "cisco")
	added := []string{vendors, cisco}
	if got, want := namesIn(t, vendors, mibs, added...), []string{"TOP-MIB", "juniper/JUNIPER-ONE-MIB.my", "mib-files/SOMEBODY-MIB"}; !slices.Equal(got, want) {
		t.Errorf("the folder above lists %v, want %v", got, want)
	}
	if got, want := namesIn(t, cisco, mibs, added...), []string{"CISCO-ONE-MIB", "more/CISCO-MORE-MIB"}; !slices.Equal(got, want) {
		t.Errorf("the folder inside lists %v, want %v", got, want)
	}
	if got, want := namesIn(t, home, mibs, home, vendors), []string{}; !slices.Equal(got, want) {
		t.Errorf("SnmpLens's own folder lists %v", got)
	}
}

// A link to a folder is followed — Debian's snmp-mibs-downloader puts two in
// /usr/share/snmp/mibs — once, and one that leads back up ends there.
func TestLinksAreFollowedOnce(t *testing.T) {
	root := t.TempDir()
	dir, elsewhere := filepath.Join(root, "vendors"), filepath.Join(root, "elsewhere")
	tree(t, root, map[string]string{
		"vendors/z-real/REAL-MIB":  moduleAt("REAL-MIB", "real", 1),
		"elsewhere/sub/FAR-MIB":    moduleAt("FAR-MIB", "far", 2),
		"elsewhere/LINKED-MIB.txt": moduleAt("LINKED-MIB", "linked", 3),
	})
	link(t, filepath.Join(dir, "z-real"), filepath.Join(dir, "a-latest"))
	link(t, elsewhere, filepath.Join(dir, "ietf"))
	link(t, elsewhere, filepath.Join(dir, "ietf-again"))
	link(t, root, filepath.Join(elsewhere, "up"))
	link(t, filepath.Join(elsewhere, "LINKED-MIB.txt"), filepath.Join(dir, "BY-NAME-MIB"))
	link(t, filepath.Join(root, "nowhere"), filepath.Join(dir, "broken"))
	want := []string{"BY-NAME-MIB", "z-real/REAL-MIB", "ietf/LINKED-MIB.txt", "ietf/sub/FAR-MIB"}
	if got := namesIn(t, dir, filepath.Join(root, "mibs"), dir); !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

// A folder with more in it than is looked at is read from the top, and says
// it was not read whole.
func TestAFolderWithTooMuchInItIsReadFromTheTop(t *testing.T) {
	defer func(n int) { maxFolderEntries = n }(maxFolderEntries)
	dir := t.TempDir()
	files := map[string]string{"A-MIB": moduleAt("A-MIB", "a", 1)}
	for i := range 6 {
		files[fmt.Sprintf("sub/deep/N%d-MIB", i)] = moduleAt(fmt.Sprintf("N%d-MIB", i), fmt.Sprintf("n%d", i), 10+i)
	}
	tree(t, dir, files)
	mibs := filepath.Join(t.TempDir(), "mibs")
	for limit, want := range map[int]int{1: 0, 2: 1, 3: 1, 5: 3, 8: 6, 9: 7} {
		maxFolderEntries = limit
		got, whole, err := ReadFolder(dir, mibs, nil)
		if err != nil {
			t.Fatal(err)
		}
		// A-MIB and sub, then deep, then the six.
		if whole != (limit >= 9) || limit >= 2 && len(got) != want {
			t.Errorf("looking at %d: %d MIBs, whole %v", limit, len(got), whole)
		}
	}
}

// The header of a module may stand under a long licence.
func TestALongLicenceHidesNoModule(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		above int
		found bool
	}{{0, true}, {7 << 10, true}, {47 << 10, true}, {70 << 10, true}, {250 << 10, true}, {300 << 10, false}} {
		licence := strings.Repeat("-- Permission is granted to nobody in particular.\n", c.above/50)
		path := filepath.Join(dir, fmt.Sprintf("LICENSED-%d", c.above))
		if err := os.WriteFile(path, []byte(licence+moduleAt("LICENSED-MIB", "licensed", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		h := headOf(path)
		if (h.module == "LICENSED-MIB") != c.found || h.mib != c.found || c.found && !slices.Equal(h.imports, []string{"SNMPv2-SMI"}) {
			t.Errorf("under %d bytes of licence: %+v", c.above, h)
		}
	}
}

// Of several files declaring one module, the newest; nothing saying which
// that is, the earlier folder's, which is the MIB folder's before any other:
// what is edited in SnmpLens is saved there. Then the one named after the
// module, the one nearer the top, the later release.
func TestWhichOfSeveralFilesIsTheModule(t *testing.T) {
	version := func(date, note string) string {
		return `EXAMPLE-VERSIONED-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, enterprises FROM SNMPv2-SMI;
-- ` + note + `
exampleVersioned MODULE-IDENTITY
    LAST-UPDATED "` + date + `"
    ORGANIZATION "Example" CONTACT-INFO "Example" DESCRIPTION "An example."
    ::= { enterprises 99963 }
END
`
	}
	const older, newer = "202001010000Z", "202101010000Z"
	for _, c := range []struct {
		name         string
		primary      map[string]string
		first, other map[string]string // the two folders added
		want         string
	}{
		{"the newest, wherever it is", map[string]string{"EXAMPLE-VERSIONED-MIB": version(older, "a")},
			map[string]string{"x/y/some.txt": version(newer, "b")}, nil, "x/y/some.txt"},
		{"the MIB folder's", map[string]string{"edited.mib": version(older, "a")},
			map[string]string{"EXAMPLE-VERSIONED-MIB.my": version(older, "b")}, nil, "edited.mib"},
		{"the folder's added first", nil,
			map[string]string{"x/some.txt": version(older, "a")},
			map[string]string{"EXAMPLE-VERSIONED-MIB": version(older, "b")}, "x/some.txt"},
		{"the one named after it", nil,
			map[string]string{"some.txt": version(older, "a"), "x/EXAMPLE-VERSIONED-MIB.my": version(older, "b")}, nil, "x/EXAMPLE-VERSIONED-MIB.my"},
		{"the one nearer the top", nil,
			map[string]string{"z/z/EXAMPLE-VERSIONED-MIB": version(older, "a"), "b/EXAMPLE-VERSIONED-MIB": version(older, "b")}, nil, "b/EXAMPLE-VERSIONED-MIB"},
		{"the later release", nil,
			map[string]string{"1.9/EXAMPLE-VERSIONED-MIB": version(older, "a"), "1.10/EXAMPLE-VERSIONED-MIB": version(older, "b")}, nil, "1.10/EXAMPLE-VERSIONED-MIB"},
	} {
		t.Run(c.name, func(t *testing.T) {
			primary, first := libraryDirs(t)
			other := filepath.Join(filepath.Dir(first), "other")
			tree(t, primary, c.primary)
			tree(t, first, c.first)
			if err := os.MkdirAll(other, 0o755); err != nil {
				t.Fatal(err)
			}
			tree(t, other, c.other)
			s := NewService(primary)
			s.SetDirectories([]string{first, other})
			var asked []string
			for _, f := range s.Files() {
				if f.Module == "EXAMPLE-VERSIONED-MIB" || f.Module == "SNMPv2-SMI" {
					asked = append(asked, f.Name)
				}
			}
			for _, r := range s.LoadWithDiagnostics(asked).Diagnostics {
				if r.ModuleName == "EXAMPLE-VERSIONED-MIB" && r.Success != (r.FileName == c.want) {
					t.Errorf("%s: loaded %v (%s)", r.FileName, r.Success, r.Error)
				}
			}
		})
	}
}

// What could not be read is not remembered as a file with nothing in it.
func TestAFailedReadIsNotRemembered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "A-MIB")
	if err := os.WriteFile(path, []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}
	var c fileCache[string]
	fail := func(string) (string, error) { return "half", os.ErrPermission }
	if got := c.read(path, fail); got != "" {
		t.Errorf("a read that failed answered %q", got)
	}
	works := func(string) (string, error) { return "whole", nil }
	if got := c.read(path, works); got != "whole" {
		t.Errorf("then %q", got)
	}
	if got := c.read(path, fail); got != "whole" {
		t.Errorf("read again though nothing changed: %q", got)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if got := c.read(path, fail); got != "" {
		t.Errorf("remembered past a change: %q", got)
	}
}

// The names a loaded world's catalogue comes with are the ones read from it.
func TestTheCatalogueComesWithItsNames(t *testing.T) {
	cat := loadedCatalogue(t)
	if cat.names == nil {
		t.Fatal("the names are read again for every file analysed")
	}
	if fresh := (Catalogue{Modules: cat.Modules, Symbols: cat.Symbols}).lookup(); !reflect.DeepEqual(cat.names, fresh) {
		t.Error("the names kept are not the catalogue's")
	}
}
