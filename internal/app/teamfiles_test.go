package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
)

// The copy a window has of a team's files (teamfiles.go), over a library with no network
// between the two: internal/server's tests have one.

// aMib is a MIB, said apart from another of its name by a comment.
func aMib(module, said string) string {
	return "-- " + said + "\n" + module + " DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\nit OBJECT IDENTIFIER ::= { enterprises 99990 }\nEND\n"
}

var comesWith = fstest.MapFS{
	"mibs/SNMPv2-SMI":      {Data: []byte("-- as it comes\nSNMPv2-SMI DEFINITIONS ::= BEGIN\nEND\n")},
	"presets/example.json": {Data: []byte(`{"formatVersion": 1, "name": "An example", "widgets": []}`)},
}

func aLibrary(t *testing.T, db *database.DB) *library.Library {
	t.Helper()
	mibs, presets, err := Supplies(Options{MIBs: comesWith, Presets: comesWith})
	if err != nil {
		t.Fatal(err)
	}
	l, err := library.Open(db, mibs)
	if err == nil {
		err = l.Supply(presets)
	}
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// asked is an owner that counts what it is asked, and that a test may put something between.
type asked struct {
	filesOwner
	mu       sync.Mutex
	contents []string
	files    func(library.List) library.List
	before   func()
	change   func(library.Kind, []library.Change) ([]library.Outcome, error)
}

func (o *asked) Change(ctx context.Context, kind library.Kind, list []library.Change) ([]library.Outcome, error) {
	if o.change != nil {
		return o.change(kind, list)
	}
	return o.filesOwner.Change(ctx, kind, list)
}

func (o *asked) Files(ctx context.Context, have int64) (library.List, error) {
	list, err := o.filesOwner.Files(ctx, have)
	if o.files != nil && list.Files != nil {
		list = o.files(list)
	}
	return list, err
}

func (o *asked) Contents(ctx context.Context, sums []string) ([]library.Content, error) {
	if before := o.before; before != nil {
		o.before = nil
		before()
	}
	got, err := o.filesOwner.Contents(ctx, sums)
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range got {
		o.contents = append(o.contents, c.Sum)
	}
	return got, err
}

// copyOf is a window's copy of a library, for somebody.
type copyOf struct {
	*App
	t     *testing.T
	owner *asked
	news  []library.Kind
}

func newCopy(t *testing.T, l *library.Library, by, dir string) *copyOf {
	t.Helper()
	c := &copyOf{App: NewApp(comesWith, comesWith), t: t, owner: &asked{filesOwner: ownLibrary{l, by}}}
	c.dataDir = t.TempDir()
	c.teamFiles = newTeamFiles(dir, c.owner, func(kinds []library.Kind) { c.news = append(c.news, kinds...) })
	t.Cleanup(c.teamFiles.close)
	return c
}

func (c *copyOf) follow() {
	c.t.Helper()
	if err := c.teamFiles.follow(); err != nil {
		c.t.Fatal(err)
	}
}

// on is what is on the disk, but what comes with SnmpLens: each file with what is said of it.
func (c *copyOf) on() string {
	c.t.Helper()
	entries, err := os.ReadDir(c.mibDir())
	if err != nil {
		c.t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(c.mibDir(), e.Name()))
		if err != nil {
			c.t.Fatal(err)
		}
		said, _, _ := strings.Cut(strings.TrimPrefix(string(raw), "-- "), "\n")
		if said != "as it comes" {
			out = append(out, e.Name()+" "+said)
		}
	}
	return strings.Join(out, ", ")
}

func (c *copyOf) save(name, said string) {
	c.t.Helper()
	if _, err := c.putFile(library.MIBs, name, []byte(aMib("ACME-MIB", said))); err != nil {
		c.t.Fatal(err)
	}
}

func TestACopyFollowsALibrary(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := aLibrary(t, db)
		alice, bob := newCopy(t, l, "alice", t.TempDir()), newCopy(t, l, "bob", t.TempDir())
		if !bob.teamFiles.none() {
			t.Error("a new copy says that it has something")
		}
		alice.follow()
		bob.follow()
		if bob.teamFiles.none() || !slices.Equal(bob.news, []library.Kind{library.MIBs, library.Presets}) {
			t.Errorf("a first time: %v", bob.news)
		}
		if raw, err := os.ReadFile(filepath.Join(bob.mibDir(), "SNMPv2-SMI")); err != nil || !strings.HasPrefix(string(raw), "-- as it comes") {
			t.Errorf("a standard MIB: %q %v", raw, err)
		}
		bob.news, bob.owner.contents = nil, nil

		// Nothing new is nothing to do.
		bob.follow()
		if bob.news != nil || bob.owner.contents != nil {
			t.Errorf("nothing changed: %v %v", bob.news, bob.owner.contents)
		}

		alice.save("one", "1")
		alice.save("two", "2")
		if alice.on() != "one 1, two 2" {
			t.Errorf("her own copy waits: %s", alice.on())
		}
		alice.owner.contents = nil
		if alice.follow(); alice.owner.contents != nil || len(alice.news) != 2 {
			t.Errorf("what she wrote comes back to her: %v %v", alice.owner.contents, alice.news)
		}
		if bob.follow(); bob.on() != "one 1, two 2" || !slices.Equal(bob.news, []library.Kind{library.MIBs}) || len(bob.owner.contents) != 2 {
			t.Errorf("bob: %s, %v, %v", bob.on(), bob.news, bob.owner.contents)
		}

		// A renamed file is not sent again, nor one that takes the content of another.
		bob.owner.contents = nil
		if err := alice.file(library.MIBs, &filed{name: "one", was: library.Sum([]byte(aMib("ACME-MIB", "1"))), to: "ONE"}); err != nil {
			t.Fatal(err)
		}
		alice.save("three", "2")
		if bob.follow(); bob.on() != "ONE 1, three 2, two 2" || bob.owner.contents != nil {
			t.Errorf("bob: %s, sent again: %v", bob.on(), bob.owner.contents)
		}

		// Off, for both.
		if err := alice.teamFiles.turnMibs([]string{"two"}, true); err != nil {
			t.Fatal(err)
		}
		bob.news = nil
		if bob.follow(); !bob.mibFilesOff()["two"] || !alice.mibFilesOff()["two"] || !slices.Equal(bob.news, []library.Kind{library.MIBs}) {
			t.Errorf("off: %v %v", bob.mibFilesOff(), bob.news)
		}
		if files := bob.keptMibPathsFiles(); slices.Contains(files, "two") || !slices.Contains(files, "three") {
			t.Errorf("what bob loads: %v", files)
		}

		// Another start of the same window looks at every file, and mends one that was altered.
		if err := os.WriteFile(filepath.Join(bob.mibDir(), "two"), []byte("-- altered\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		again := newCopy(t, l, "bob", bob.teamFiles.dir)
		if again.teamFiles.none() || !again.mibFilesOff()["two"] {
			t.Error("what it knew is not kept")
		}
		if again.follow(); again.on() != "ONE 1, three 2, two 2" || !slices.Equal(again.news, []library.Kind{library.MIBs}) {
			t.Errorf("the start after: %s, %v", again.on(), again.news)
		}
	})
}

// keptMibPathsFiles is what a load is given.
func (c *copyOf) keptMibPathsFiles() []string {
	p, err := c.keptMibPaths()
	if err != nil {
		c.t.Fatal(err)
	}
	return enabledMibFiles(p, c.mibDir(), map[string][]string{c.mibDir(): listFolder(c.mibDir())})
}

// What a person put in the copy's folder themselves is theirs, until they save it: it is not
// taken away, and it goes to nobody.
func TestACopyLeavesAloneWhatIsNotTheTeams(t *testing.T) {
	db := dbtest.Open(t)
	l := aLibrary(t, db)
	c := newCopy(t, l, "alice", t.TempDir())
	c.follow()
	for _, name := range []string{"mine", "other"} {
		if err := os.WriteFile(filepath.Join(c.mibDir(), name), []byte(aMib("ACME-MIB", name)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c.save("shared", "1")
	if c.follow(); c.on() != "mine mine, other other, shared 1" {
		t.Errorf("after the copy followed: %s", c.on())
	}
	if gone, err := c.MibEditorDeleteFiles([]string{"other"}); err != nil || len(gone) != 1 || c.on() != "mine mine, shared 1" {
		t.Errorf("%v %v: %s", gone, err, c.on())
	}
	c.save("mine", "given")
	// One the team has of the same name comes, and what was there is kept beside.
	if out, err := l.Change(library.MIBs, "bob", []library.Change{{Name: "theirs", Body: library.Pack([]byte(aMib("ACME-MIB", "2")))}}); err != nil || out[0].Err() != nil {
		t.Fatal(out, err)
	}
	if err := os.WriteFile(filepath.Join(c.mibDir(), "theirs"), []byte("by hand"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c.follow(); c.on() != "mine given, shared 1, theirs 2" {
		t.Errorf("once the team has one: %s", c.on())
	}
	kept, _ := filepath.Glob(filepath.Join(c.teamFiles.dir, asideDir, "*-theirs"))
	if len(kept) != 1 {
		t.Fatalf("what was there is gone: %v", kept)
	}
	if raw, err := os.ReadFile(kept[0]); string(raw) != "by hand" {
		t.Errorf("what was there: %q %v", raw, err)
	}
	list, err := l.List()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range list.Files {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"SNMPv2-SMI", "mine", "shared", "theirs", "example.json"}) {
		t.Errorf("the team has %v", names)
	}
}

func TestTwoWindowsChangeOneFile(t *testing.T) {
	db := dbtest.Open(t)
	l := aLibrary(t, db)
	alice, bob := newCopy(t, l, "alice", t.TempDir()), newCopy(t, l, "bob", t.TempDir())
	alice.follow()
	alice.save("one", "1")
	bob.follow()
	was := library.Sum([]byte(aMib("ACME-MIB", "1")))
	alice.save("one", "hers")

	// Bob has not seen it yet, and is told so by the editor's own question.
	for _, change := range []*filed{
		{name: "one", was: was, body: []byte(aMib("ACME-MIB", "his"))}, {name: "one", was: was}, {name: "one", was: was, to: "two"},
	} {
		if err := bob.file(library.MIBs, change); !errors.Is(err, engine.ErrOvertaken) {
			t.Errorf("written over what she did: %v", err)
		}
	}
	if err := bob.file(library.MIBs, &filed{name: "one", body: []byte(aMib("ACME-MIB", "his"))}); !errors.Is(err, library.ErrThere) {
		t.Errorf("a new file over another: %v", err)
	}
	bob.teamFiles.working.Wait()
	if bob.on() != "one hers" {
		t.Errorf("he is shown %s", bob.on())
	}
	bob.save("one", "his")
	if alice.follow(); alice.on() != "one his" {
		t.Errorf("once he has seen hers: %s", alice.on())
	}
}

// A change made while the files come is not undone by what they were.
func TestAChangeMadeWhileTheFilesCome(t *testing.T) {
	db := dbtest.Open(t)
	l := aLibrary(t, db)
	alice, bob := newCopy(t, l, "alice", t.TempDir()), newCopy(t, l, "bob", t.TempDir())
	alice.follow()
	alice.save("one", "1")
	bob.follow()
	alice.save("two", "2")
	bob.owner.before = func() { bob.save("one", "his") }
	if bob.follow(); bob.on() != "one his, two 2" {
		t.Errorf("bob: %s", bob.on())
	}
	if alice.follow(); alice.on() != "one his, two 2" {
		t.Errorf("alice: %s", alice.on())
	}
}

// A copy that is stopped half way is finished the next time, and what came is not asked again.
func TestACopyThatWasStoppedGoesOn(t *testing.T) {
	db := dbtest.Open(t)
	l := aLibrary(t, db)
	alice := newCopy(t, l, "alice", t.TempDir())
	alice.follow()
	alice.save("gone", "0")
	bob := newCopy(t, l, "bob", t.TempDir())
	bob.follow()
	if err := alice.takeFile(library.MIBs, "gone"); err != nil {
		t.Fatal(err)
	}
	alice.save("one", "1")
	alice.save("two", "2")

	list, err := l.List()
	if err != nil {
		t.Fatal(err)
	}
	if whole, err := bob.teamFiles.fetch(copiedOf(list)); !whole || err != nil {
		t.Fatal(whole, err)
	}
	// A folder where a file is to be: it cannot be written.
	if err := os.Mkdir(filepath.Join(bob.mibDir(), "two"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.teamFiles.become(copiedOf(list)); err == nil {
		t.Fatal("it is written all the same")
	}
	if err := os.Remove(filepath.Join(bob.mibDir(), "two")); err != nil {
		t.Fatal(err)
	}
	again := newCopy(t, l, "bob", bob.teamFiles.dir)
	if again.follow(); again.on() != "one 1, two 2" || again.owner.contents != nil {
		t.Errorf("once it can be: %s, asked again: %v", again.on(), again.owner.contents)
	}
	if _, err := os.Stat(filepath.Join(bob.teamFiles.dir, comingDir)); !os.IsNotExist(err) {
		t.Errorf("what came is still beside it: %v", err)
	}
}

// A server is not believed when it says where a file goes.
func TestAFileIsWrittenInItsFolderAlone(t *testing.T) {
	db := dbtest.Open(t)
	l := aLibrary(t, db)
	body := []byte(aMib("ACME-MIB", "1"))
	if out, err := l.Change(library.MIBs, "alice", []library.Change{{Name: "good", Body: library.Pack(body)}}); err != nil || out[0].Err() != nil {
		t.Fatal(out, err)
	}
	c := newCopy(t, l, "bob", filepath.Join(t.TempDir(), "servers", "x"))
	sum := library.Sum(body)
	c.owner.files = func(list library.List) library.List {
		list.Files = append(list.Files, []library.File{
			{Kind: library.MIBs, Name: "../../stolen", Sum: sum}, {Kind: library.MIBs, Name: `..\stolen`, Sum: sum}, {Kind: library.MIBs, Name: "", Sum: sum},
			{Kind: "other", Name: "stolen", Sum: sum}, {Kind: library.MIBs, Name: "nowhere", Sum: "../../stolen"}, {Kind: library.MIBs, Name: "short", Sum: "ab"},
		}...)
		return list
	}
	if c.follow(); c.on() != "good 1" {
		t.Errorf("the MIBs: %s", c.on())
	}
	var all []string
	root := filepath.Dir(filepath.Dir(c.teamFiles.dir))
	if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			all = append(all, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"servers/x/library.json", "servers/x/mibs/SNMPv2-SMI", "servers/x/mibs/good", "servers/x/presets/example.json"}; !slices.Equal(all, want) {
		t.Errorf("what is written: %v", all)
	}
}

// giving is an owner that gives what a server of ours would not.
func (c *copyOf) giving(kind library.Kind, name string, body []byte) library.File {
	sum := library.Sum(body)
	was := c.owner.filesOwner
	c.owner.filesOwner = givingOwner{was, sum, library.Pack(body)}
	return library.File{Kind: kind, Name: name, Sum: sum, Size: int64(len(body))}
}

type givingOwner struct {
	filesOwner
	sum  string
	body []byte
}

func (o givingOwner) Contents(ctx context.Context, sums []string) ([]library.Content, error) {
	if slices.Contains(sums, o.sum) {
		return []library.Content{{Sum: o.sum, Body: o.body}}, nil
	}
	return o.filesOwner.Contents(ctx, sums)
}

// A file that could not be written comes by itself once it can, though nobody changes anything:
// on Windows, one that is being read is enough to keep it out.
func TestACopyTriesAgainByItself(t *testing.T) {
	t.Parallel()
	l := aLibrary(t, dbtest.Open(t))
	c := newCopy(t, l, "bob", t.TempDir())
	c.follow()
	if out, err := l.Change(library.MIBs, "alice", []library.Change{{Name: "one", Body: library.Pack([]byte(aMib("ACME-MIB", "1")))}}); err != nil || out[0].Err() != nil {
		t.Fatal(out, err)
	}
	inTheWay := filepath.Join(c.mibDir(), "one")
	if err := os.MkdirAll(filepath.Join(inTheWay, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	is := func(what string, ok func(FilesState) bool) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !ok(c.teamFiles.stateNow()); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("never: %s: %+v", what, c.teamFiles.stateNow())
			}
		}
	}
	c.teamFiles.wake()
	is("it says why", func(s FilesState) bool { return s.Failed != nil && !s.Following })
	if err := os.RemoveAll(inTheWay); err != nil {
		t.Fatal(err)
	}
	is("it has the file", func(s FilesState) bool { return s.Failed == nil && !s.Following })
	if c.on() != "one 1" {
		t.Errorf("it has %s", c.on())
	}
}

// What a server gives is held to what a server takes, and one file that cannot be had keeps out
// none of the others.
func TestWhatAServerGivesIsLookedAt(t *testing.T) {
	db := dbtest.Open(t)
	l := aLibrary(t, db)
	if out, err := l.Change(library.MIBs, "alice", []library.Change{{Name: "good", Body: library.Pack([]byte(aMib("ACME-MIB", "1")))}, {Name: "blocked", Body: library.Pack([]byte(aMib("B-MIB", "1")))}}); err != nil || out[0].Err() != nil {
		t.Fatal(out, err)
	}
	c := newCopy(t, l, "bob", t.TempDir())
	deep := []byte("X-MIB DEFINITIONS ::= BEGIN\nx OBJECT-TYPE SYNTAX " + strings.Repeat("[1] ", 5000) + "INTEGER\nEND\n")
	more := []library.File{
		c.giving(library.MIBs, "deep", deep), c.giving(library.Pictures, "site.png", []byte("no picture")), c.giving(library.Presets, "x.json", []byte("[]")),
		{Kind: library.MIBs, Name: "read me.url", Sum: library.Sum([]byte(aMib("ACME-MIB", "1")))},
	}
	c.owner.files = func(list library.List) library.List {
		list.Files = append(list.Files, more...)
		return list
	}
	// A folder where a file is to be.
	if err := os.MkdirAll(filepath.Join(c.mibDir(), "blocked", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := c.teamFiles.follow(); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Errorf("of the one that cannot be written: %v", err)
	}
	held := func() (names []string) {
		for _, d := range []library.Kind{library.MIBs, library.Pictures, library.Presets} {
			entries, _ := os.ReadDir(c.folderOf(d).dir())
			for _, e := range entries {
				if !e.IsDir() {
					names = append(names, e.Name())
				}
			}
		}
		return names
	}
	if got := held(); !slices.Equal(got, []string{"SNMPv2-SMI", "good", "example.json"}) {
		t.Errorf("it has %v", got)
	}
	// It comes as soon as it can.
	if err := os.RemoveAll(filepath.Join(c.mibDir(), "blocked")); err != nil {
		t.Fatal(err)
	}
	if c.follow(); !slices.Contains(held(), "blocked") {
		t.Errorf("then it has %v", held())
	}
	c.owner.files = func(list library.List) library.List {
		list.Files, list.Revision = append(list.Files, library.File{Kind: library.MIBs, Name: "huge", Sum: library.Sum(nil), Size: 1 << 40}), list.Revision+1
		return list
	}
	c.teamFiles.looked = false
	if err := c.teamFiles.follow(); err == nil {
		t.Error("a terabyte is on its way")
	}
}

// An import into a team's MIBs says what one into this computer's says, file for file, and
// leaves the same files.
func TestAnImportIsTheSameForATeam(t *testing.T) {
	from := t.TempDir()
	put := func(name, text string) {
		path := filepath.Join(from, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	put("1.0/box.mib", aMib("BOX-MIB", "old"))
	put("1.1/box.mib", aMib("BOX-MIB", "new"))
	put("1.1/copy.txt", aMib("BOX-MIB", "new"))
	put("tool.mib", aMib("TOOL-MIB", "tool"))
	put("smi", "-- another\nSNMPv2-SMI DEFINITIONS ::= BEGIN\nEND\n")
	put("notes.txt", "Nothing of a MIB.")
	archive := filepath.Join(t.TempDir(), "pack.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("in/packed.mib")
	if err == nil {
		_, err = w.Write([]byte(aMib("PACKED-MIB", "packed")))
	}
	if err := errors.Join(err, z.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}

	alone := NewApp(comesWith, comesWith)
	alone.dataDir = t.TempDir()
	if err := os.MkdirAll(alone.mibDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	alone.ensureStandardMibs()
	c := newCopy(t, aLibrary(t, dbtest.Open(t)), "alice", t.TempDir())
	c.follow()
	for round, said := range []string{"imported", "again"} {
		// One kept under another name, which the import comes instead of.
		if round == 0 {
			old := []byte(aMib("TOOL-MIB", "before"))
			if err := errors.Join(alone.file(library.MIBs, &filed{name: "tool.txt", body: old}), c.file(library.MIBs, &filed{name: "tool.txt", body: old})); err != nil {
				t.Fatal(err)
			}
		}
		a, b := alone.ImportMibFiles([]string{from, archive}), c.ImportMibFiles([]string{from, archive})
		if !slices.Equal(a, b) || len(a) != 7 {
			t.Errorf("%s:\n%+v\n%+v", said, a, b)
		}
	}
	mine := &copyOf{App: alone, t: t}
	if c.on() != mine.on() || c.on() != "BOX-MIB.txt new, PACKED-MIB.mib packed, TOOL-MIB.mib tool" {
		t.Errorf("the team has %s, one alone %s", c.on(), mine.on())
	}
	other := newCopy(t, c.owner.filesOwner.(ownLibrary).Library, "bob", t.TempDir())
	if other.follow(); other.on() != c.on() {
		t.Errorf("a colleague has %s", other.on())
	}
	was, err := c.MibEditorDeletedFiles()
	if err != nil || len(was) != 1 || was[0].Name != "tool.txt" || was[0].By != "alice" {
		t.Errorf("what went: %+v %v", was, err)
	}
}

// Many files are asked and changed a part at a time.
func TestManyFilesGoAPartAtATime(t *testing.T) {
	l := aLibrary(t, dbtest.Open(t))
	c := newCopy(t, l, "alice", t.TempDir())
	c.follow()
	var list []*filed
	const n = filesAtOnce*2 + 7
	for i := range n {
		list = append(list, &filed{name: "f" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + strings.Repeat("y", i/26), body: []byte(aMib("ACME-MIB", "file"))})
	}
	c.shelf(library.MIBs).change(list)
	bad := 0
	for _, f := range list {
		if f.err != nil {
			bad++
		}
	}
	all, err := l.List()
	if err != nil {
		t.Fatal(err)
	}
	other := newCopy(t, l, "bob", t.TempDir())
	other.follow()
	if got := len(listFolder(other.mibDir())); got != len(all.Files)-1 || got != n-bad+1 {
		t.Errorf("%d files of %d, %d refused", got, n, bad)
	}
}

func TestAFolderOfATeamIsNotOnesOwn(t *testing.T) {
	c := newCopy(t, aLibrary(t, dbtest.Open(t)), "alice", t.TempDir())
	c.follow()
	if err := c.addMibFolder(t.TempDir()); !errors.Is(err, team.NotHere) {
		t.Errorf("a folder added: %v", err)
	}
	list, err := c.mibFolders()
	if err != nil || len(list) != 1 || !list[0].Default || list[0].Files != 1 || list[0].Path != c.mibDir() {
		t.Errorf("the folders: %+v %v", list, err)
	}
	c.save("one", "1")
	if err := c.switchMibFolder(c.mibDir(), false); err != nil || !c.mibFilesOff()["one"] || !c.mibFilesOff()["SNMPv2-SMI"] {
		t.Errorf("all of them off: %v %v", c.mibFilesOff(), err)
	}
}

// The MIBs somebody loads when they work alone are theirs, and those the team has not are offered
// to it: one a module, and neither what is switched off, nor what comes with SnmpLens.
func TestTheMibsOfThisComputerThatTheTeamLacks(t *testing.T) {
	l := aLibrary(t, dbtest.Open(t))
	c := newCopy(t, l, "alice", t.TempDir())
	c.save("theirs", "the team's")
	if list, err := c.mibsOfThisComputer(); err != nil || len(list) != 0 {
		t.Errorf("a computer with none: %q, %v", list, err)
	}
	own, added := filepath.Join(c.dataDir, "mibs"), t.TempDir()
	for path, text := range map[string]string{
		filepath.Join(own, "SNMPv2-SMI"):              string(comesWith["mibs/SNMPv2-SMI"].Data),
		filepath.Join(own, "acme.mib"):                aMib("ACME-MIB", "mine"),
		filepath.Join(own, "one"):                     aMib("ONE-MIB", "1"),
		filepath.Join(own, "off"):                     aMib("OFF-MIB", "1"),
		filepath.Join(own, "words"):                   "Nothing of a MIB.",
		filepath.Join(added, "one-again.mib"):         aMib("ONE-MIB", "2"),
		filepath.Join(added, "vendor", "2", "far.my"): aMib("FAR-MIB", "1"),
	} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := json.Marshal(mibPaths{CustomPaths: []string{added}, EnabledMibs: map[string]map[string]any{own: {"one": true, "off": false}}})
	if err == nil {
		err = c.StateSave(mibPathsKey, string(paths))
	}
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(own, "one"), filepath.Join(added, "vendor", "2", "far.my")}
	list, err := c.mibsOfThisComputer()
	if err != nil || !slices.Equal(list, want) {
		t.Fatalf("offered %q, not %q: %v", list, want, err)
	}
	for _, r := range c.ImportMibFiles(list) {
		if r.Outcome != ImportOutcomeImported {
			t.Errorf("%+v", r)
		}
	}
	if got := c.on(); got != "FAR-MIB.my 1, ONE-MIB 1, theirs the team's" {
		t.Errorf("the team has %s", got)
	}
	if list, err := c.mibsOfThisComputer(); err != nil || len(list) != 0 {
		t.Errorf("once given: %q, %v", list, err)
	}
	c.follow()
	if f, ok := c.teamFiles.file(library.MIBs, "ONE-MIB"); !ok || f.By != "alice" || f.Module != "ONE-MIB" {
		t.Errorf("it is %+v", f)
	}
	alone := NewApp(comesWith, comesWith)
	alone.dataDir = c.dataDir
	if list, err := alone.mibsOfThisComputer(); err != nil || len(list) != 0 {
		t.Errorf("a window that works alone: %q, %v", list, err)
	}
}

// What a server refuses is known by its name wherever a window reads it: of one file of an
// import, a preset, a picture, or of files that are deleted.
func TestARefusalKeepsItsName(t *testing.T) {
	c := newCopy(t, aLibrary(t, dbtest.Open(t)), "bob", t.TempDir())
	c.save("acme", "1")
	c.owner.change = func(library.Kind, []library.Change) ([]library.Outcome, error) { return nil, team.NotYours }
	from := t.TempDir()
	put := func(name string, body []byte) string {
		path := filepath.Join(from, name)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	want := team.NotYours.Code
	if r := c.ImportMibFiles([]string{put("box", []byte(aMib("BOX-MIB", "1")))}); len(r) != 1 || r[0].Code != want || r[0].Success {
		t.Errorf("a MIB: %+v", r)
	}
	if r := c.ImportPresetFiles([]string{put("p.json", []byte(`{"formatVersion": 1, "name": "P", "widgets": []}`))}); len(r) != 1 || r[0].Code != want || r[0].Success {
		t.Errorf("a preset: %+v", r)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if r := c.ImportMapAssets([]string{put("p.png", picture.Bytes())}); len(r) != 1 || r[0].Code != want || r[0].Success {
		t.Errorf("a picture: %+v", r)
	}
	if _, err := c.MibEditorDeleteFiles([]string{"acme"}); engine.CodeOf(err) != want {
		t.Errorf("deleted: %v", err)
	}
	if c.on() != "acme 1" {
		t.Errorf("there is %s", c.on())
	}
}

// A picture under a map somebody begins to see changed for nobody: it is looked for when it is
// asked and is not there.
func TestAPictureThatIsNotThereIsLookedFor(t *testing.T) {
	c := newCopy(t, aLibrary(t, dbtest.Open(t)), "bob", t.TempDir())
	c.follow()
	l := &Lifecycle{a: c.App}
	var asked atomic.Int32
	c.owner.files = func(list library.List) library.List { asked.Add(1); return list }
	c.teamFiles.looked = false // as for whoever is held to some groups, who is given all of it
	if _, err := l.MapPicture("site.png"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("it is there: %v", err)
	}
	for end := time.Now().Add(30 * time.Second); asked.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nobody asked for it")
		}
	}
	if _, err := l.MapPicture("../site.png"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a path: %v", err)
	}
}
