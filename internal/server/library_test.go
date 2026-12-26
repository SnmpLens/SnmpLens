package server

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/library"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/mib"
)

// mibOf is a small MIB, which defines one object under an enterprise of its own.
func mibOf(module, object, number string) []byte {
	return []byte(module + ` DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, OBJECT-TYPE, enterprises, Integer32 FROM SNMPv2-SMI;
its` + object + ` MODULE-IDENTITY
    LAST-UPDATED "202601010000Z" ORGANIZATION "A test" CONTACT-INFO "none" DESCRIPTION "A test."
    ::= { enterprises ` + number + ` }
` + object + ` OBJECT-TYPE
    SYNTAX Integer32 MAX-ACCESS read-only STATUS current DESCRIPTION "A thing."
    ::= { its` + object + ` 1 }
END
`)
}

func picture(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// mibs are the files of a window's MIB folder that do not come with SnmpLens, with what they
// hold.
func (w *window) mibs(t *testing.T) string {
	t.Helper()
	list, err := w.MibEditorList()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	off := w.MibFilesOff()
	for _, f := range list {
		if f.Bundled {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(w.GetPersistentMibDirectory(), f.Name))
		if err != nil {
			return err.Error() // it has just gone
		}
		text := f.Name + " " + library.Sum(raw)[:6]
		if off[f.Name] {
			text += " off"
		}
		out = append(out, text)
	}
	return strings.Join(out, ", ")
}

func brief(name string, raw []byte) string { return name + " " + library.Sum(raw)[:6] }

// The MIBs, the pictures and the presets of a team are its server's: what one window changes,
// the others have, without its person doing anything, and each keeps them all when the server
// is away.
func TestATeamSharesItsFiles(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Mibs: true}, "bob": {Role: reader}})
	var news atomic.Int32
	alice := r.window("alice", nil)
	bob := r.window("bob", func(event string, data ...any) {
		if event == "team:library" && slices.Contains(data[0].([]library.Kind), library.MIBs) {
			news.Add(1)
		}
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	bobHas := func(what, is string) {
		t.Helper()
		eventually(t, what, func() bool { return bob.mibs(t) == is })
	}

	// The standard MIBs and the example presets are there from the start, in a copy that is
	// not the person's own library.
	eventually(t, "the examples come", func() bool { return len(alice.ListPresets()) > 5 && len(bob.ListPresets()) == len(alice.ListPresets()) })
	if own := filepath.Join(alice.dir, "mibs"); alice.GetPersistentMibDirectory() == own || !strings.HasPrefix(alice.GetPersistentMibDirectory(), alice.dir) {
		t.Errorf("the team's MIBs are in %s", alice.GetPersistentMibDirectory())
	}
	for _, name := range []string{"IF-MIB", "SNMPv2-SMI"} {
		if src, err := bob.MibEditorRead(name); err != nil || !src.Bundled {
			t.Errorf("%s: %+v %v", name, src.Name, err)
		}
	}

	// A MIB alice writes in the editor is in bob's window, and names what it defines there.
	one, two := mibOf("ACME-MIB", "acmeThing", "99991"), mibOf("ACME-MIB", "acmeOther", "99991")
	saved, err := alice.MibEditorSave("ACME-MIB", string(one), "", false)
	if err != nil || !saved.Saved || saved.Conflict || saved.BackupPath != "" {
		t.Fatalf("%+v %v", saved, err)
	}
	if alice.mibs(t) != brief("ACME-MIB", one) {
		t.Errorf("alice's copy: %s", alice.mibs(t))
	}
	bobHas("bob has the MIB", brief("ACME-MIB", one))
	eventually(t, "bob's window is told", func() bool { return news.Load() > 0 })
	bob.LoadMibs()
	if name := bob.ResolveOids([]string{"1.3.6.1.4.1.99991.1.0"})["1.3.6.1.4.1.99991.1.0"]; !strings.Contains(name.Name, "acmeThing") {
		t.Errorf("bob's names: %+v", name)
	}

	// Bob may not change it, and his copy stays what the team has.
	if _, err := bob.MibEditorSave("ACME-MIB", string(two), "", true); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader changes a MIB: %v", err)
	}
	if _, err := bob.SwitchMibFiles([]app.MibSwitch{{Folder: bob.GetPersistentMibDirectory(), File: "ACME-MIB"}}); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader switches a MIB off: %v", err)
	}
	if bob.mibs(t) != brief("ACME-MIB", one) {
		t.Errorf("bob's copy: %s", bob.mibs(t))
	}

	// What it held is kept, with who wrote it.
	src, err := alice.MibEditorRead("ACME-MIB")
	must(err)
	if saved, err = alice.MibEditorSave("ACME-MIB", string(two), src.Sha256, false); err != nil || !saved.Saved {
		t.Fatalf("%+v %v", saved, err)
	}
	bobHas("bob has what it holds now", brief("ACME-MIB", two))
	was, err := bob.MibEditorBackups("ACME-MIB")
	if err != nil || len(was) != 1 || was[0].By != "alice" || was[0].Deleted {
		t.Fatalf("what it held: %+v %v", was, err)
	}
	if text, err := bob.MibEditorReadBackup(was[0].ID); err != nil || text != string(one) {
		t.Errorf("the version before: %q %v", text, err)
	}

	// Off is for everybody, and so is a new name, which keeps it off.
	refused, err := alice.SwitchMibFiles([]app.MibSwitch{{Folder: alice.GetPersistentMibDirectory(), File: "ACME-MIB"}, {Folder: "/elsewhere", File: "OTHER-MIB"}})
	if err != nil || !slices.Equal(refused, []string{"OTHER-MIB"}) {
		t.Errorf("switched off: %v %v", refused, err)
	}
	bobHas("it is off for bob", brief("ACME-MIB", two)+" off")
	must(alice.RenameMibFile("ACME-MIB", "acme.mib"))
	bobHas("it has another name for bob", brief("acme.mib", two)+" off")

	// One deleted goes everywhere, and comes back from any window that may.
	gone, err := alice.MibEditorDeleteFiles([]string{"acme.mib", "IF-MIB"})
	if err == nil || !slices.Equal(gone, []string{"acme.mib"}) {
		t.Errorf("deleted: %v %v", gone, err)
	}
	bobHas("it is gone for bob", "")
	list, err := bob.MibEditorDeletedFiles()
	if err != nil || len(list) != 1 || list[0].Name != "acme.mib" || !list[0].Deleted || list[0].By != "alice" {
		t.Fatalf("those that went: %+v %v", list, err)
	}
	if _, err := alice.MibEditorRestoreDeleted(list[0].ID); err != nil {
		t.Error(err)
	}
	bobHas("it is back for bob", brief("acme.mib", two))

	// The pictures and the presets, the same way.
	from := t.TempDir()
	must(os.WriteFile(filepath.Join(from, "floor.png"), picture(t, 8), 0o600))
	must(os.WriteFile(filepath.Join(from, "mine.json"), []byte(`{"formatVersion":1,"name":"Mine","widgets":[]}`), 0o600))
	if res := alice.ImportMapAssets([]string{filepath.Join(from, "floor.png")}); !res[0].Success {
		t.Errorf("a picture: %+v", res)
	}
	if res := alice.ImportPresetFiles([]string{filepath.Join(from, "mine.json")}); !res[0].Success {
		t.Errorf("a preset: %+v", res)
	}
	eventually(t, "bob has both", func() bool {
		p, err := bob.ReadPreset("mine.json")
		raw, also := bob.MapPicture("floor.png")
		return err == nil && also == nil && p.Preset.Name == "Mine" && bytes.Equal(raw, picture(t, 8))
	})
	if res := bob.ImportMapAssets([]string{filepath.Join(from, "floor.png")}); !res[0].Success {
		t.Errorf("one that is there already: %+v", res)
	}
	if err := bob.DeletePreset("mine.json"); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader deletes a preset: %v", err)
	}

	// The command line is another program on the same database.
	other, err := OpenLibrary(r.beside, files)
	must(err)
	cli := mibOf("CLI-MIB", "cliThing", "99992")
	if out, err := other.Change(library.MIBs, "root", []library.Change{{Name: "CLI-MIB", Body: library.Pack(cli)}}); err != nil || out[0].Err() != nil {
		t.Fatalf("%+v %v", out, err)
	}
	bobHas("what the command line adds comes to the windows", brief("CLI-MIB", cli)+", "+brief("acme.mib", two))

	// With the server away, all of it is still there; what is changed waits for nobody and is
	// refused.
	r.stop()
	eventually(t, "bob's window is alone", func() bool { return !bob.Team().Connected && !alice.Team().Connected })
	if bob.mibs(t) != brief("CLI-MIB", cli)+", "+brief("acme.mib", two) || len(bob.ListPresets()) < 6 {
		t.Errorf("without the server: %s", bob.mibs(t))
	}
	if _, err := alice.MibEditorSave("CLI-MIB", string(one), "", true); !errors.Is(err, team.Away) {
		t.Errorf("a MIB saved while the server is away: %v", err)
	}
	bob.end()
	again := open(t, bob.dir, nil)
	defer again.end()
	if again.mibs(t) != brief("CLI-MIB", cli)+", "+brief("acme.mib", two) {
		t.Errorf("a window started while the server is away: %s", again.mibs(t))
	}

	var did []string
	db := opened(t, r.place)
	rec, err := OpenRecord(db)
	must(err)
	for _, d := range written(t, rec, func(d Done) bool {
		return strings.HasPrefix(d.What, "mib.") || strings.HasPrefix(d.What, "picture.") || strings.HasPrefix(d.What, "preset.")
	}) {
		line := d.Who + " " + d.What + " " + d.About
		if d.Error != "" {
			line += " refused"
		}
		did = append(did, line)
	}
	slices.Reverse(did)
	if want := []string{
		"alice mib.change ACME-MIB", "bob mib.change ACME-MIB refused", "bob mib.off ACME-MIB refused", "alice mib.change ACME-MIB",
		"alice mib.off ACME-MIB", "alice mib.change ACME-MIB → acme.mib", "alice mib.change − acme.mib", "alice mib.change acme.mib",
		"alice picture.change floor.png", "alice preset.change mine.json", "bob preset.change − mine.json refused",
	}; !slices.Equal(did, want) {
		t.Errorf("what is written of it:\n%s\nwant\n%s", strings.Join(did, "\n"), strings.Join(want, "\n"))
	}
}

// A window has what the team has now before it reads the MIBs of its copy: one that was taken
// away while it was closed is not loaded once more.
func TestAWindowOpensOnWhatTheTeamHasNow(t *testing.T) {
	t.Parallel()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Mibs: true}, "bob": {Role: reader}})
	alice := r.come("alice")
	change := func(c library.Change) {
		t.Helper()
		var out []library.Outcome
		if err := alice.ask("TeamChangeMibs", []any{[]library.Change{c}}, &out); err != nil || out[0].Err() != nil {
			t.Fatal(out, err)
		}
	}
	loads := func(w *window) bool {
		return slices.ContainsFunc(w.LoadMibs().Diagnostics, func(d mib.MibLoadResult) bool { return d.FileName == "ACME-MIB" })
	}
	acme := mibOf("ACME-MIB", "acmeThing", "99991")
	change(library.Change{Name: "ACME-MIB", Body: library.Pack(acme)})
	bob := r.window("bob", nil)
	if !loads(bob) {
		t.Fatal("the team's MIB is not loaded as the window opens for the first time")
	}
	bob.end()
	change(library.Change{Name: "ACME-MIB", Was: library.Sum(acme)})
	keep := app.ServerLogin{Address: r.Addr().String(), User: "bob", Password: password, Keep: true, Trust: r.shown.kept.Certificate[0]}
	if bob = open(t, bob.dir, nil); bob.JoinServer(t.Context(), keep, nil) != nil {
		t.Fatal("bob does not stay signed in")
	}
	bob.end()
	bob = open(t, bob.dir, nil)
	t.Cleanup(func() { bob.end() })
	if loads(bob) {
		t.Error("one the team no longer has is loaded as the window opens")
	}
	// The server is not there: what the copy holds is loaded without waiting for it.
	bob.end()
	r.stop()
	bob = open(t, bob.dir, nil)
	at := time.Now()
	if n := len(bob.LoadMibs().Diagnostics); n == 0 || time.Since(at) > 8*time.Second {
		t.Errorf("without a server, %d files after %v", n, time.Since(at))
	}
}

// Whatever goes as another file comes is written down with it.
func TestWhatGoesInsteadIsWrittenDown(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"dora": {Role: reader, Mibs: true}})
	dora := r.come("dora")
	one, two := mibOf("ONE-MIB", "oneThing", "99991"), mibOf("TWO-MIB", "twoThing", "99992")
	for _, list := range [][]library.Change{{{Name: "ONE-MIB", Body: library.Pack(one)}}, {{Name: "TWO-MIB", Body: library.Pack(two), Instead: []string{"ONE-MIB"}}}} {
		var out []library.Outcome
		if err := dora.ask("TeamChangeMibs", []any{list}, &out); err != nil || out[0].Error != "" {
			t.Fatal(out, err)
		}
	}
	if list := written(t, r.record, func(d Done) bool { return d.What == "mib.change" }); len(list) != 2 || list[0].About != "TWO-MIB, − ONE-MIB" {
		t.Errorf("it is said that %+v", list)
	}
}
