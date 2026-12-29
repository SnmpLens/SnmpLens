package library

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
)

// module is a MIB, said apart from another of the same name by what is said of it.
func module(name, said string) []byte {
	return []byte("-- " + said + "\n" + name + " DEFINITIONS ::= BEGIN\nEND\n")
}

func standard() map[string][]byte {
	return map[string][]byte{"SNMPv2-SMI": module("SNMPv2-SMI", "as it comes"), "SNMPv2-TC": module("SNMPv2-TC", "as it comes")}
}

const example = `{"formatVersion": 1, "name": "An example"}`

func opened(t *testing.T, db *database.DB) *Library {
	t.Helper()
	l, err := Open(db, standard())
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Supply(map[string][]byte{"example.json": []byte(example)}); err != nil {
		t.Fatal(err)
	}
	// Each change is a minute after the one before.
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	l.now = func() time.Time { at = at.Add(time.Minute); return at }
	return l
}

func (l *Library) holds(t *testing.T, kind Kind) string {
	t.Helper()
	list, err := l.List()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range list.Files {
		if f.Kind == kind {
			at := f.Name + " " + l.said(t, f.Sum)
			if f.By != "" {
				at += " by " + f.By
			}
			if f.Off {
				at += " off"
			}
			out = append(out, at)
		}
	}
	return strings.Join(out, ", ")
}

// said is the first line of a content.
func (l *Library) said(t *testing.T, sum string) string {
	t.Helper()
	list, err := l.Contents([]string{sum})
	if err != nil || len(list) != 1 {
		t.Fatalf("the content %s: %v %v", sum, list, err)
	}
	raw, err := list[0].Unpack(MIBs)
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	return strings.TrimPrefix(line, "-- ")
}

func (l *Library) does(t *testing.T, kind Kind, by string, list ...Change) []error {
	t.Helper()
	was, _ := l.Revision()
	out, err := l.Change(kind, by, list)
	if err != nil || len(out) != len(list) {
		t.Fatalf("%d changes: %v %v", len(list), out, err)
	}
	errs, any := make([]error, len(out)), false
	for i, o := range out {
		errs[i] = o.Err()
		any = any || errs[i] == nil
	}
	if is, _ := l.Revision(); any && is < was || !any && is != was {
		t.Errorf("the revision went from %d to %d", was, is)
	}
	return errs
}

func (l *Library) do(t *testing.T, kind Kind, by string, list ...Change) {
	t.Helper()
	for i, err := range l.does(t, kind, by, list...) {
		if err != nil {
			t.Fatalf("%+v: %v", list[i].Name, err)
		}
	}
}

func TestALibraryKeepsWhatATeamShares(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		if got := l.holds(t, MIBs); got != "SNMPv2-SMI as it comes, SNMPv2-TC as it comes" {
			t.Fatalf("a new library: %s", got)
		}
		one, two := module("ACME-MIB", "one"), module("ACME-MIB", "two")
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Body: Pack(one)})
		l.do(t, MIBs, "bob", Change{Name: "ACME-MIB", Was: Sum(one), Body: Pack(two)})
		if got := l.holds(t, MIBs); got != "ACME-MIB two by bob, SNMPv2-SMI as it comes, SNMPv2-TC as it comes" {
			t.Errorf("after two changes: %s", got)
		}
		list, _ := l.List()
		if f := list.Files[0]; f.Module != "ACME-MIB" || f.Size != int64(len(two)) || f.At.IsZero() {
			t.Errorf("the file: %+v", f)
		}

		// What it held is kept, with who wrote it.
		was, err := l.Versions(MIBs, "ACME-MIB")
		if err != nil || len(was) != 1 || was[0].By != "alice" || was[0].Size != int64(len(one)) || was[0].Gone {
			t.Fatalf("what it held: %+v %v", was, err)
		}
		h, err := l.Held(MIBs, was[0].ID)
		if raw, uerr := h.Unpack(MIBs); err != nil || uerr != nil || h.Name != "ACME-MIB" || !bytes.Equal(raw, one) {
			t.Errorf("the version before: %q %q %v %v", h.Name, raw, err, uerr)
		}
		if _, err := l.Held(Presets, was[0].ID); !errors.Is(err, engine.ErrGone) {
			t.Errorf("a version of another kind: %v", err)
		}

		// One taken away is one of those that went, and comes back.
		l.do(t, MIBs, "carol", Change{Name: "ACME-MIB", Was: Sum(two)})
		gone, err := l.Gone(MIBs)
		if err != nil || len(gone) != 1 || !gone[0].Gone || gone[0].Name != "ACME-MIB" || gone[0].By != "carol" || gone[0].Size != int64(len(two)) {
			t.Fatalf("those that went: %+v %v", gone, err)
		}
		if was, _ := l.Versions(MIBs, "ACME-MIB"); len(was) != 2 {
			t.Errorf("one that went has all it held: %+v", was)
		}
		h, err = l.Held(MIBs, gone[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Body: h.Body})
		if gone, _ := l.Gone(MIBs); len(gone) != 0 {
			t.Errorf("it is back: %+v", gone)
		}
		if got := l.holds(t, MIBs); !strings.HasPrefix(got, "ACME-MIB two by alice,") {
			t.Errorf("once back: %s", got)
		}
	})
}

func TestWhatSomebodyElseWroteIsNotWrittenOver(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		one, two, three := module("ACME-MIB", "one"), module("ACME-MIB", "two"), module("ACME-MIB", "three")
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Body: Pack(one)})
		l.do(t, MIBs, "bob", Change{Name: "ACME-MIB", Was: Sum(one), Body: Pack(two)})
		for _, c := range []struct {
			what string
			Change
			want error
		}{
			{"saved over", Change{Name: "ACME-MIB", Was: Sum(one), Body: Pack(three)}, engine.ErrOvertaken},
			{"taken away", Change{Name: "ACME-MIB", Was: Sum(one)}, engine.ErrOvertaken},
			{"renamed", Change{Name: "ACME-MIB", Was: Sum(one), To: "OTHER-MIB"}, engine.ErrOvertaken},
			{"added", Change{Name: "acme-mib", Body: Pack(three)}, ErrThere},
			{"one that is not there saved", Change{Name: "OTHER-MIB", Was: Sum(one), Body: Pack(three)}, engine.ErrGone},
			{"one that is not there taken away", Change{Name: "OTHER-MIB", Was: Sum(one)}, engine.ErrGone},
			{"a standard one taken away", Change{Name: "SNMPv2-SMI", Was: Sum(standard()["SNMPv2-SMI"])}, ErrStandard},
			{"a standard one renamed", Change{Name: "SNMPv2-SMI", Was: Sum(standard()["SNMPv2-SMI"]), To: "MINE"}, ErrStandard},
			{"renamed to one there is", Change{Name: "ACME-MIB", Was: Sum(two), To: "snmpv2-tc"}, ErrThere},
		} {
			if err := l.does(t, MIBs, "carol", c.Change)[0]; !errors.Is(err, c.want) {
				t.Errorf("%s: %v", c.what, err)
			}
		}
		if got := l.holds(t, MIBs); got != "ACME-MIB two by bob, SNMPv2-SMI as it comes, SNMPv2-TC as it comes" {
			t.Errorf("after that: %s", got)
		}
		// What is asked twice is done once.
		was, _ := l.Revision()
		l.do(t, MIBs, "carol", Change{Name: "ACME-MIB", Was: Sum(one), Body: Pack(two)})
		if is, _ := l.Revision(); is != was {
			t.Error("what was there already is a change")
		}
	})
}

func TestARenamedFileKeepsWhatItHeld(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		one, two := module("ACME-MIB", "one"), module("ACME-MIB", "two")
		// Another had the name before, and went.
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Body: Pack(module("ACME-MIB", "long ago"))})
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Was: Sum(module("ACME-MIB", "long ago"))})
		l.do(t, MIBs, "alice", Change{Name: "acme.txt", Body: Pack(one)})
		l.do(t, MIBs, "alice", Change{Name: "acme.txt", Was: Sum(one), Body: Pack(two)})
		if n, err := l.Switch([]string{"acme.txt", "nothing"}, true); n != 1 || err != nil {
			t.Fatalf("switched off: %d %v", n, err)
		}
		l.do(t, MIBs, "bob", Change{Name: "acme.txt", Was: Sum(two), To: "ACME-MIB"})
		if got := l.holds(t, MIBs); got != "ACME-MIB two by alice off, SNMPv2-SMI as it comes, SNMPv2-TC as it comes" {
			t.Errorf("renamed: %s", got)
		}
		was, err := l.Versions(MIBs, "ACME-MIB")
		if err != nil || len(was) != 2 || l.said(t, was[0].Sum) != "one" || l.said(t, was[1].Sum) != "long ago" {
			t.Errorf("what it held: %+v %v", was, err)
		}
		if gone, _ := l.Gone(MIBs); len(gone) != 0 {
			t.Errorf("nothing went: %+v", gone)
		}
		// A name of the same letters is the same file.
		l.do(t, MIBs, "bob", Change{Name: "ACME-MIB", Was: Sum(two), To: "Acme-MIB"})
		if got := l.holds(t, MIBs); !strings.HasPrefix(got, "Acme-MIB two") {
			t.Errorf("renamed in small letters: %s", got)
		}
	})
}

func TestAFileComesInsteadOfOthers(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		one, two := module("ACME-MIB", "one"), module("ACME-MIB", "two")
		l.do(t, MIBs, "alice", Change{Name: "acme.txt", Body: Pack(one)}, Change{Name: "acme-2.txt", Body: Pack(two)}, Change{Name: "ACME-MIB", Body: Pack(two)})
		l.do(t, MIBs, "bob", Change{Name: "ACME-MIB", Was: Sum(two), Body: Pack(two), Instead: []string{"acme.txt", "SNMPv2-SMI", "ACME-MIB", "nothing"}})
		if got := l.holds(t, MIBs); got != "ACME-MIB two by alice, SNMPv2-SMI as it comes, SNMPv2-TC as it comes, acme-2.txt two by alice" {
			t.Errorf("with one there: %s", got)
		}
		l.do(t, MIBs, "bob", Change{Name: "ACME-MIB", Was: Sum(two), Body: Pack(one), Instead: []string{"acme-2.txt"}})
		if got := l.holds(t, MIBs); got != "ACME-MIB one by bob, SNMPv2-SMI as it comes, SNMPv2-TC as it comes" {
			t.Errorf("with both: %s", got)
		}
	})
}

// drawn is a picture of n pixels a side.
func drawn(n int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, n, n)))
	return b.Bytes()
}

func TestALibraryTakesWhatItIsFor(t *testing.T) {
	db := dbtest.Open(t)
	l := opened(t, db)
	mib := module("ACME-MIB", "one")
	for _, c := range []struct {
		what string
		kind Kind
		name string
		raw  []byte
		ok   bool
	}{
		{"a MIB", MIBs, "ACME-MIB", mib, true},
		{"a MIB that does not parse", MIBs, "BAD-MIB", []byte("BAD-MIB DEFINITIONS ::= BEGIN\nnothing ::= {{\nEND\n"), true},
		{"a picture", Pictures, "site.png", drawn(8), true},
		{"a preset", Presets, "mine.json", []byte(example), true},
		{"a preset with mistakes", Presets, "wrong.json", []byte(`{"formatVersion": 1, "widgets": [{"kind": "nothing"}]}`), true},
		{"a key", MIBs, "key.pem", []byte("-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----\n"), false},
		{"a picture for a MIB", MIBs, "site.png", drawn(8), false},
		{"a MIB for a picture", Pictures, "acme.png", mib, false},
		{"a MIB for a preset", Presets, "acme.json", mib, false},
		{"JSON that is no preset", Presets, "package.json", []byte(`{"name": "x"}`), false},
		{"an empty file", MIBs, "EMPTY", nil, false},
		{"a path", MIBs, "../ACME-MIB", mib, false},
		{"a name Windows refuses", MIBs, "ACME?", mib, false},
		{"a device of Windows", MIBs, "con.mib", mib, false},
		{"a hidden file", MIBs, ".ACME", mib, false},
		{"a name that ends with a dot", MIBs, "ACME.", mib, false},
		{"no name", MIBs, "", mib, false},
		{"another device of Windows", MIBs, "COM¹", mib, false},
		{"one with a space before the dot", MIBs, "NUL .txt", mib, false},
		{"its console", MIBs, "conout$", mib, false},
		{"a name read from the other side", MIBs, "a\u202ebim.exe", mib, false},
		{"what is not seen", MIBs, "ACME\u200b-MIB", mib, false},
		{"a link", MIBs, "read me.URL", mib, false},
		{"what a folder is drawn by", MIBs, "desktop.ini", mib, false},
		{"COM and more", MIBs, "COMMON-MIB", module("COMMON-MIB", "one"), true},
		{"a preset by another name", Presets, "mine.exe", []byte(example), false},
		{"a picture by another name", Pictures, "site.lnk", drawn(8), false},
	} {
		if err := l.does(t, c.kind, "alice", Change{Name: c.name, Body: Pack(c.raw)})[0]; (err == nil) != c.ok {
			t.Errorf("%s: %v", c.what, err)
		}
	}
	if err := l.does(t, MIBs, "alice", Change{Name: "MINE", Body: []byte("not compressed")})[0]; err == nil {
		t.Error("what is not compressed was taken")
	}
	for _, name := range []string{"a/b", "acme.lnk"} {
		if err := l.does(t, MIBs, "alice", Change{Name: "ACME-MIB", Was: Sum(mib), To: name})[0]; err == nil {
			t.Errorf("renamed to %s", name)
		}
	}
	if _, err := l.Change(Presets, "alice", []Change{{Name: "mine.json", Was: Sum([]byte(example)), Body: Pack([]byte(example)), Instead: []string{"wrong.json"}}}); err == nil {
		t.Error("a preset takes others away")
	}
	if _, err := l.Change("key", "alice", []Change{{Name: "x", Body: Pack(mib)}}); err == nil {
		t.Error("a kind there is not")
	}
	if _, err := l.Change(MIBs, "alice", make([]Change, maxChanges+1)); err == nil {
		t.Error("too many at once")
	}
	// One that swells when it is opened is not held in memory.
	if err := l.does(t, Presets, "alice", Change{Name: "big.json", Body: Pack(bytes.Repeat([]byte(" "), 40<<20))})[0]; err == nil {
		t.Error("a file past what one may be")
	}
}

func TestWhatComesWithSnmpLensIsSuppliedAndKept(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		mine, sum := module("SNMPv2-TC", "changed by alice"), Sum(standard()["SNMPv2-TC"])
		l.do(t, MIBs, "alice", Change{Name: "SNMPv2-TC", Was: sum, Body: Pack(mine)})
		l.do(t, Presets, "alice", Change{Name: "example.json", Was: Sum([]byte(example))})
		at, _ := l.Revision()

		// The next version changed both, brings a third, and another example.
		later := map[string][]byte{"SNMPv2-SMI": module("SNMPv2-SMI", "a later one"), "SNMPv2-TC": module("SNMPv2-TC", "a later one"), "IF-MIB": module("IF-MIB", "new")}
		next, err := Open(db, later)
		if err != nil {
			t.Fatal(err)
		}
		examples := map[string][]byte{"example.json": []byte(example), "second.json": []byte(example)}
		if err := next.Supply(examples); err != nil {
			t.Fatal(err)
		}
		if got := next.holds(t, MIBs); got != "IF-MIB new, SNMPv2-SMI a later one, SNMPv2-TC changed by alice by alice" {
			t.Errorf("the MIBs: %s", got)
		}
		if got := next.holds(t, Presets); got != `second.json `+example {
			t.Errorf("the presets: %s", got)
		}
		is, _ := next.Revision()
		if is <= at {
			t.Errorf("a change, from %d to %d", at, is)
		}
		// And nothing more the time after.
		if err := next.Supply(examples); err != nil {
			t.Fatal(err)
		}
		if again, _ := next.Revision(); again != is {
			t.Errorf("a start with nothing new is a change: %d", again)
		}
		// An example changed since is brought up to date, unless somebody changed it here.
		l.do(t, Presets, "", Change{Name: "third.json", Body: Pack([]byte(example))})
		newer := []byte(strings.Replace(example, "{", "{ ", 1))
		if err := next.Supply(map[string][]byte{"example.json": newer, "second.json": newer}); err != nil {
			t.Fatal(err)
		}
		if got := next.holds(t, Presets); got != "second.json "+string(newer)+", third.json "+example {
			t.Errorf("the presets after the version that changed them: %s", got)
		}
	})
}

// A standard MIB somebody changed and put back as it was is SnmpLens's again, or it would stay
// that of an old version for good.
func TestAStandardMibPutBackFollowsSnmpLensAgain(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		mine := module("SNMPv2-TC", "changed")
		l.do(t, MIBs, "alice", Change{Name: "SNMPv2-TC", Was: Sum(standard()["SNMPv2-TC"]), Body: Pack(mine)})
		l.do(t, MIBs, "alice", Change{Name: "SNMPv2-TC", Was: Sum(mine), Body: Pack(standard()["SNMPv2-TC"])})
		later := standard()
		later["SNMPv2-TC"] = module("SNMPv2-TC", "a later one")
		next, err := Open(db, later)
		if err != nil {
			t.Fatal(err)
		}
		if err := next.Supply(nil); err != nil {
			t.Fatal(err)
		}
		if got := next.holds(t, MIBs); got != "SNMPv2-SMI as it comes, SNMPv2-TC a later one" {
			t.Errorf("the MIBs: %s", got)
		}
	})
}

func TestOldVersionsAreForgotten(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		was := ""
		for i := range keptVersions + 5 {
			raw := module("ACME-MIB", fmt.Sprint(i))
			l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Was: was, Body: Pack(raw)})
			was = Sum(raw)
		}
		list, err := l.Versions(MIBs, "ACME-MIB")
		if err != nil || len(list) != keptVersions-1 || l.said(t, list[len(list)-1].Sum) != "5" {
			t.Errorf("%d versions, %v", len(list), err)
		}
		var contents int
		if err := db.QueryRow(`SELECT COUNT(*) FROM library_contents`).Scan(&contents); err != nil || contents != keptVersions+len(standard())+1 {
			t.Errorf("%d contents, %v", contents, err)
		}
	})
}

func TestALibraryThatIsFullForgetsWhatFilesHeld(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		defer func(was limit) { limits[MIBs] = was }(limits[MIBs])
		l.do(t, Pictures, "alice", Change{Name: "site.png", Body: Pack(drawn(1))})
		l.do(t, Pictures, "alice", Change{Name: "site.png", Was: Sum(drawn(1)), Body: Pack(drawn(2))})
		var kept int64
		if err := db.QueryRow(`SELECT SUM(size) FROM library_contents WHERE sum IN (SELECT sum FROM library_files WHERE kind = ?)`, MIBs).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		long := func(name, said string) []byte {
			return append(module(name, said), bytes.Repeat([]byte("-- a line\n"), 100)...)
		}
		one := long("ACME-MIB", "one")
		limits[MIBs] = limit{1000, kept + 2*int64(len(one)) + 10}
		two, three := long("ACME-MIB", "two"), long("ACME-MIB", "six")
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Body: Pack(one)})
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Was: Sum(one), Body: Pack(two)})
		l.do(t, MIBs, "alice", Change{Name: "ACME-MIB", Was: Sum(two), Body: Pack(three)})
		if list, _ := l.Versions(MIBs, "ACME-MIB"); len(list) != 1 || list[0].Sum != Sum(two) {
			t.Errorf("the oldest is the one that was forgotten: %+v", list)
		}
		l.do(t, MIBs, "alice", Change{Name: "OTHER-MIB", Body: Pack(long("OTHER-MIB", "1"))})
		if err := l.does(t, MIBs, "alice", Change{Name: "THIRD-MIB", Body: Pack(long("THIRD-MIB", "1"))})[0]; !errors.Is(err, ErrFull) {
			t.Errorf("a third: %v", err)
		}
		if list, _ := l.Versions(Pictures, "site.png"); len(list) != 1 {
			t.Errorf("the MIBs had the pictures forget what they held: %+v", list)
		}
		var files int64
		if err := db.QueryRow(`SELECT COUNT(*) FROM library_files WHERE kind = ?`, MIBs).Scan(&files); err != nil {
			t.Fatal(err)
		}
		limits[MIBs] = limit{files, 1 << 30}
		if err := l.does(t, MIBs, "alice", Change{Name: "THIRD-MIB", Body: Pack(long("THIRD-MIB", "1"))})[0]; !errors.Is(err, ErrFull) {
			t.Errorf("one file too many: %v", err)
		}
		l.do(t, MIBs, "alice", Change{Name: "OTHER-MIB", Was: Sum(long("OTHER-MIB", "1")), Body: Pack(long("OTHER-MIB", "2"))})
	})
}

func TestContentsAreGivenAPartAtATime(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		l := opened(t, db)
		var sums []string
		for i := range 3 {
			// Comments that hardly compress: two of them are given together, and not three.
			raw := module(fmt.Sprintf("M%d-MIB", i), "")
			const any = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz!#$%&()*+,./:;<=>?@[]^_{|}~"
			for r := rand.New(rand.NewPCG(1, uint64(i))); len(raw) < 2<<20; raw = append(raw, '\n') {
				raw = append(raw, "-- "...)
				for range 100 {
					raw = append(raw, any[r.IntN(len(any))])
				}
			}
			l.do(t, MIBs, "alice", Change{Name: fmt.Sprintf("M%d-MIB", i), Body: Pack(raw)})
			sums = append(sums, Sum(raw))
		}
		rounds := 0
		for left := append([]string{"nothing has this sum"}, sums...); len(left) > 0; rounds++ {
			got, err := l.Contents(left)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 {
				break
			}
			for _, c := range got {
				if _, err := c.Unpack(MIBs); err != nil {
					t.Fatal(err)
				}
				left = slices.DeleteFunc(left, func(s string) bool { return s == c.Sum })
			}
		}
		if rounds < 2 {
			t.Errorf("given in %d rounds", rounds)
		}
	})
}

func TestAContentIsHeldToItsSum(t *testing.T) {
	raw := module("ACME-MIB", "one")
	if _, err := (Content{Sum: Sum(raw), Body: Pack([]byte("something else"))}).Unpack(MIBs); err == nil {
		t.Error("what came is something else")
	}
	if got, err := (Content{Sum: Sum(raw), Body: Pack(raw)}).Unpack(MIBs); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("%q %v", got, err)
	}
}

// An error crosses the network by its code.
func TestAnOutcomeIsTheErrorItWas(t *testing.T) {
	for _, err := range []error{engine.ErrGone, engine.ErrOvertaken, ErrThere, ErrStandard, ErrFull} {
		if got := outcomeOf(err).Err(); !errors.Is(got, err) || got.Error() != err.Error() {
			t.Errorf("%v came as %v", err, got)
		}
	}
	if outcomeOf(nil).Err() != nil || outcomeOf(errors.New("the disk is full")).Err() == nil {
		t.Error("an outcome that is none, or that is lost")
	}
	if errors.Is(outcomeOf(errors.New("one")).Err(), errors.New("one")) {
		t.Error("two errors with no code are not the same")
	}
}

// A library that is brought back to what it was does not come again to the numbers its windows
// have seen.
func TestANumberIsOfOneStateAlone(t *testing.T) {
	db := dbtest.Open(t)
	l := opened(t, db)
	l.now = time.Now
	was, err := l.Revision()
	if err != nil {
		t.Fatal(err)
	}
	l.do(t, MIBs, "alice", Change{Name: "ONE-MIB", Body: Pack(module("ONE-MIB", "one"))})
	seen, _ := l.Revision()
	if err := l.values.Set(revisionValue, fmt.Sprint(was)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	l.do(t, MIBs, "alice", Change{Name: "TWO-MIB", Body: Pack(module("TWO-MIB", "one"))})
	if is, _ := l.Revision(); is <= seen {
		t.Errorf("%d comes after %d", is, seen)
	}
	// Nor does a clock that goes back.
	l.now = func() time.Time { return time.Unix(1, 0) }
	before, _ := l.Revision()
	l.do(t, MIBs, "alice", Change{Name: "SIX-MIB", Body: Pack(module("SIX-MIB", "one"))})
	if is, _ := l.Revision(); is != before+1 {
		t.Errorf("%d comes after %d", is, before)
	}
}
