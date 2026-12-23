package app

import (
	"archive/zip"
	"bytes"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/mib"
)

// mibZipEntry is a file of an archive a test writes; raw, when set, writes its
// header as it stands: what an archive may claim.
type mibZipEntry struct {
	name, content string
	raw           *zip.FileHeader
}

func writeMibZip(t *testing.T, path string, entries ...mibZipEntry) string {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		if e.raw != nil {
			e.raw.Name = e.name
			e.raw.CompressedSize64 = uint64(len(e.content))
			e.raw.CRC32 = crc32.ChecksumIEEE([]byte(e.content))
			w, err := zw.CreateRaw(e.raw)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(e.content))
			continue
		}
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// An archive is imported as the folder it would be once extracted: a module
// kept once, whatever the releases it holds, and the others set aside with
// the reason. It used to be refused, asking to extract it.
func TestAnArchiveIsImportedAsTheFolderItHolds(t *testing.T) {
	a, mibDir := newImportApp(t)
	newest, older := boxMib("202304010000Z", ""), boxMib("201901010000Z", "")
	pack := writeMibZip(t, filepath.Join(t.TempDir(), "vendor.zip"),
		mibZipEntry{name: "vendor/"},
		mibZipEntry{name: "vendor/1.0/box.mib", content: older},
		mibZipEntry{name: "vendor/2.0/box.mib", content: newest},
		mibZipEntry{name: "vendor/readme.txt", content: "How to install these files."},
		mibZipEntry{name: "vendor/more.zip", content: "PK\x03\x04 another archive"},
		mibZipEntry{name: "vendor/.DS_Store", content: "\x00\x00"},
		mibZipEntry{name: "__MACOSX/vendor/._box.mib", content: "\x00\x05"},
	)

	results := a.ImportMibFiles([]string{pack})
	r := resultsByName(results)
	if len(results) != 4 {
		t.Fatalf("%d results: %+v", len(results), results)
	}
	kept := r["vendor.zip/vendor/2.0/box.mib"]
	if kept.Outcome != ImportOutcomeImported || kept.StoredAs != "EXAMPLE-BOX-MIB.mib" || kept.Date != "2023-04-01" {
		t.Errorf("the newest: %+v", kept)
	}
	aside := r["vendor.zip/vendor/1.0/box.mib"]
	if aside.Outcome != ImportOutcomeSetAside || aside.Reason != mib.LostOlder || aside.KeptFrom != "vendor.zip/vendor/2.0/box.mib" {
		t.Errorf("the older: %+v", aside)
	}
	if x := r["vendor.zip/vendor/readme.txt"]; x.Outcome != ImportOutcomeIgnored || x.Reason != mib.NonMibNoDefinitions {
		t.Errorf("the text file: %+v", x)
	}
	if x := r["vendor.zip/vendor/more.zip"]; x.Outcome != ImportOutcomeIgnored || x.Reason != mib.NonMibArchive {
		t.Errorf("an archive in the archive: %+v", x)
	}
	stored := filepath.Join(mibDir, "EXAMPLE-BOX-MIB.mib")
	if got, _ := os.ReadFile(stored); string(got) != newest {
		t.Error("the newest is not what was stored")
	}

	// "Use this version" asks by the path the result gave.
	if aside.Source != filepath.Join(pack, "vendor", "1.0", "box.mib") {
		t.Fatalf("the older one's path: %q", aside.Source)
	}
	chosen := a.ImportMibFiles([]string{aside.Source})
	if len(chosen) != 1 || chosen[0].Outcome != ImportOutcomeReplaced || chosen[0].FileName != aside.FileName || chosen[0].Source != aside.Source {
		t.Fatalf("choosing it: %+v", chosen)
	}
	if got, _ := os.ReadFile(stored); string(got) != older {
		t.Error("the version chosen is not what is stored")
	}

	// A path in the archive to nothing, and one through a file that is no
	// archive, are files that are not there.
	plain := filepath.Join(filepath.Dir(pack), "plain.mib")
	if err := os.WriteFile(plain, []byte(newest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(pack, "vendor", "3.0", "box.mib"), filepath.Join(plain, "box.mib")} {
		if x := a.ImportMibFiles([]string{p}); len(x) != 1 || x[0].Outcome != ImportOutcomeError || x[0].Reason != ImportErrorUnreadable {
			t.Errorf("%s: %+v", p, x)
		}
	}
}

// An entry's name decides nothing of where it is written: one that climbs out
// of the archive, or was written with Windows' separator, is stored in the
// MIB folder under its module, or its own last name when it declares none.
func TestAnArchiveWritesNothingOutsideTheMibFolder(t *testing.T) {
	a, mibDir := newImportApp(t)
	module := func(name string) string {
		return name + " DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\nroot OBJECT IDENTIFIER ::= { enterprises 99989 }\nEND\n"
	}
	pack := writeMibZip(t, filepath.Join(t.TempDir(), "pack.zip"),
		mibZipEntry{name: "../../../climbs.mib", content: module("EXAMPLE-CLIMBS-MIB")},
		mibZipEntry{name: `v2\win\deep.my`, content: module("EXAMPLE-DEEP-MIB")},
		mibZipEntry{name: "/etc/rooted.mib", content: module("EXAMPLE-ROOTED-MIB")},
		mibZipEntry{name: "../../unnamed.mib", content: "-- no module: DEFINITIONS\n"},
		mibZipEntry{name: "caf\xe9/box.mib", content: boxMib("202304010000Z", "")},
	)
	results := a.ImportMibFiles([]string{pack})
	var names []string
	for _, r := range results {
		names = append(names, r.FileName)
		if !r.Success {
			t.Errorf("%s: %+v", r.FileName, r)
		}
		if again := a.ImportMibFiles([]string{r.Source}); len(again) != 1 || again[0].Outcome != ImportOutcomePresent {
			t.Errorf("%s asked for again by %q: %+v", r.FileName, r.Source, again)
		}
	}
	if want := []string{"pack.zip/climbs.mib", "pack.zip/v2/win/deep.my", "pack.zip/etc/rooted.mib", "pack.zip/unnamed.mib", "pack.zip/caf\uFFFD/box.mib"}; !slices.Equal(names, want) {
		t.Errorf("the files are called %q", names)
	}
	stored, _ := mib.ListMibFiles(mibDir)
	slices.Sort(stored)
	if want := []string{"EXAMPLE-BOX-MIB.mib", "EXAMPLE-CLIMBS-MIB.mib", "EXAMPLE-DEEP-MIB.my", "EXAMPLE-ROOTED-MIB.mib", "unnamed.mib"}; !slices.Equal(stored, want) {
		t.Errorf("the MIB folder holds %q", stored)
	}
	// Beside the MIB folder there is nothing an entry wrote.
	filepath.WalkDir(filepath.Dir(mibDir), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(p, mibDir) && !strings.Contains(p, "mib-backups") {
			t.Errorf("%s was written", p)
		}
		return nil
	})
}

// An archive that cannot be read is one line saying why, and nothing of it is
// imported; a file of one that is too large costs that file alone.
func TestAnArchiveThatCannotBeReadSaysWhy(t *testing.T) {
	a, mibDir := newImportApp(t)
	dir := t.TempDir()
	good := mibZipEntry{name: "box.mib", content: boxMib("202304010000Z", "")}
	damaged := writeMibZip(t, filepath.Join(dir, "damaged.zip"), good)
	if raw, err := os.ReadFile(damaged); err != nil || os.WriteFile(damaged, raw[:len(raw)/2], 0o644) != nil {
		t.Fatal("could not damage it")
	}
	for _, c := range []struct {
		path            string
		outcome, reason string
	}{
		{damaged, ImportOutcomeError, ImportErrorArchive},
		{writeMibZip(t, filepath.Join(dir, "locked.zip"), good, mibZipEntry{name: "secret.mib", content: "xxxx", raw: &zip.FileHeader{Flags: 0x1, UncompressedSize64: 4}}),
			ImportOutcomeError, ImportErrorEncrypted},
		{writeMibZip(t, filepath.Join(dir, "bomb.zip"), good, mibZipEntry{name: "a", content: "x", raw: &zip.FileHeader{UncompressedSize64: maxMibArchiveUnpacked}}),
			ImportOutcomeError, ImportErrorArchiveSize},
		{writeMibZip(t, filepath.Join(dir, "wraps.zip"), good, mibZipEntry{name: "a", content: "x", raw: &zip.FileHeader{UncompressedSize64: 1<<64 - 8}}),
			ImportOutcomeError, ImportErrorArchiveSize},
		{writeMibZip(t, filepath.Join(dir, "empty.zip")), ImportOutcomeIgnored, mib.NonMibEmpty},
		// A Word document is a ZIP, and is one file that is not a MIB.
		{writeMibZip(t, filepath.Join(dir, "guide.docx"), mibZipEntry{name: "[Content_Types].xml", content: "<Types/>"}, mibZipEntry{name: "word/document.xml", content: "<w/>"}),
			ImportOutcomeIgnored, mib.NonMibArchive},
	} {
		r := a.ImportMibFiles([]string{c.path})
		if len(r) != 1 || r[0].Outcome != c.outcome || r[0].Reason != c.reason || r[0].FileName != filepath.Base(c.path) || r[0].Error == "" {
			t.Errorf("%s: %+v", filepath.Base(c.path), r)
		}
	}
	if names, _ := mib.ListMibFiles(mibDir); len(names) != 0 {
		t.Errorf("something of them was imported: %q", names)
	}

	big := writeMibZip(t, filepath.Join(dir, "big.zip"), good, mibZipEntry{name: "big.mib", content: "x", raw: &zip.FileHeader{UncompressedSize64: maxImportBytes + 1}},
		// Unpacks to more than it says, which is all that is read of it.
		mibZipEntry{name: "liar.mib", content: strings.Repeat("DEFINITIONS ", 64), raw: &zip.FileHeader{UncompressedSize64: 5}})
	r := resultsByName(a.ImportMibFiles([]string{big}))
	if x := r["big.zip/big.mib"]; x.Reason != ImportErrorTooLarge {
		t.Errorf("the large one: %+v", x)
	}
	if x := r["big.zip/liar.mib"]; x.Success {
		t.Errorf("the one that lies: %+v", x)
	}
	if x := r["big.zip/box.mib"]; x.Outcome != ImportOutcomeImported {
		t.Errorf("the MIB beside them: %+v", x)
	}
}
