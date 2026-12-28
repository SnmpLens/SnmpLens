package mib

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Each of these overflowed the stack of gomib's parser or kept it for minutes. The first kind
// ends the process, and the test with it.
func TestAFileNoMibIsWrittenLikeIsNotRead(t *testing.T) {
	head := "DEEP-MIB DEFINITIONS ::= BEGIN\n"
	// As many as end the process, once; an eighth of it is refused for the same reason, by the
	// same words, and a Mac with the race detector takes twenty seconds over the whole.
	const enough, many = 400_000, 50_000
	for _, c := range []struct{ what, body, why string }{
		{"tags", "Deep ::= " + strings.Repeat("[]", enough) + " INTEGER", "tags"},
		{"tags with their numbers", "Deep ::= " + strings.Repeat("[APPLICATION 1] IMPLICIT ", many) + " INTEGER", "tags"},
		{"tags between comments", "Deep ::= " + strings.Repeat("[] -- a\n", many) + " INTEGER", "tags"},
		{"a SEQUENCE in a SEQUENCE", "Deep ::= " + strings.Repeat("SEQUENCE {a ", many) + "INTEGER" + strings.Repeat("}", many), "brackets"},
		{"a CHOICE in a CHOICE", "Deep ::= " + strings.Repeat("CHOICE {a ", many) + "INTEGER" + strings.Repeat("}", many), "brackets"},
		{"tags in each", "Deep ::= " + strings.Repeat("SEQUENCE {a [][][]", many) + "INTEGER", "brackets"},
		{"the syntax of an object", "deep OBJECT-TYPE SYNTAX " + strings.Repeat("[]", many) + " INTEGER MAX-ACCESS read-only STATUS current DESCRIPTION \"\" ::= { iso 9 }", "tags"},
		{"an object identifier of many numbers", "deep OBJECT IDENTIFIER ::= { iso " + strings.Repeat("1 ", many) + "}", "numbers"},
		{"of many names", "deep OBJECT IDENTIFIER ::= { iso " + strings.Repeat("a(1) ", many) + "}", "numbers"},
		{"in the second module", "END\nB-MIB DEFINITIONS ::= BEGIN Deep ::= " + strings.Repeat("[]", many) + " INTEGER", "tags"},
	} {
		text := head + c.body + "\nEND\n"
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "DEEP-MIB"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		s, at := NewService(dir), time.Now()
		r := s.LoadWithDiagnostics([]string{"DEEP-MIB"}).Diagnostics[0]
		if r.Success || !strings.Contains(r.Error, c.why) || !strings.HasPrefix(r.Error, "line ") {
			t.Errorf("%s: loaded %v, saying %q", c.what, r.Success, r.Error)
		}
		if took := time.Since(at); took > 20*time.Second {
			t.Errorf("%s: %v to say so", c.what, took)
		}
		// The editor, which parses as a person types, and what gives the file away before
		// it is in the folder.
		if a := AnalyseAll(text, Symbols()); len(a.Diagnostics) == 0 || !strings.Contains(fmt.Sprint(a.Diagnostics[0]), c.why) {
			t.Errorf("%s: the editor says %.200v", c.what, a.Diagnostics)
		}
		if err := Unreadable([]byte(text)); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: the import says %v", c.what, err)
		}
	}
}

// The bounds are nowhere near a MIB as MIBs are written.
func TestWhatIsWrittenLikeAMibIsRead(t *testing.T) {
	var arcs strings.Builder
	for i := 2; i <= mostArcs; i++ {
		fmt.Fprintf(&arcs, " %d", i)
	}
	text := "GOOD-MIB DEFINITIONS ::= BEGIN\n" +
		"-- " + strings.Repeat("[]{(", 5000) + "\n" +
		"long OBJECT IDENTIFIER ::= { iso" + arcs.String() + " }\n" +
		"Tagged ::= [APPLICATION 1] IMPLICIT [2] INTEGER\n" +
		"Many ::= INTEGER { a(1)" + strings.Repeat(", b(2)", 5000) + " }\n" +
		"said OBJECT-IDENTITY STATUS current DESCRIPTION \"" + strings.Repeat("[]{(", 5000) + "\" ::= { long 1 }\nEND\n"
	if err := Unreadable([]byte(text)); err != nil {
		t.Error(err)
	}
	if err := unreadText(strings.Replace(text, "{ iso 2", "{ iso 2 2", 1)); err == nil {
		t.Error("one number more is read")
	}
}

// What is repaired costs what the file is long, a file of one line included: the place of each
// repair was counted again from the first character, and their order put right one by one. One
// long file takes as long as sixteen of a sixteenth, or a dozen times as long when it is counted
// again: they are the same work, so what slows the machine down slows both.
func TestRepairsCostWhatTheFileIsLong(t *testing.T) {
	head := "SLOW-MIB DEFINITIONS ::= BEGIN "
	for what, one := range map[string]string{
		"dates": `REVISION"111111"`, "quotes": `"\"" `, "names": `a FROM RFC1213 `,
	} {
		file := func(long int) string {
			return head + "IMPORTS " + strings.Repeat(one, long/len(one)) + "; END"
		}
		const whole, parts = 1 << 18, 16
		text, part := file(whole), file(whole/parts)
		var r repaired
		took := func(text string, times int) time.Duration {
			at := time.Now()
			for range times {
				r = repairSource(text)
			}
			return time.Since(at)
		}
		// The shortest of each: a machine that stops for a moment makes one longer, never shorter.
		short, long := took(part, parts), took(text, 1)
		for tries := 1; tries < 5 && long > 5*short; tries++ {
			short, long = min(short, took(part, parts)), min(long, took(text, 1))
		}
		if long > 5*short {
			t.Errorf("%s: %v, and %v in one file", what, short, long)
		}
		if len(r.Fixes) < 15_000 {
			t.Fatalf("%s: %d repairs", what, len(r.Fixes))
		}
		// A column of what is read is brought back to the one in the file.
		last := r.Fixes[len(r.Fixes)-1]
		if got := []rune(text)[last.Column-1]; last.Line != 1 || !strings.ContainsRune(`"\R`, got) {
			t.Errorf("%s: the last is said at column %d, a %q", what, last.Column, got)
		}
		end := len([]rune(r.Text))
		if got := r.original(1, end); got != len([]rune(text)) {
			t.Errorf("%s: the last character is brought back to column %d of %d", what, got, len([]rune(text)))
		}
	}
}
