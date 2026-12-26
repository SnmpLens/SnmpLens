package logs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
)

func said(t *testing.T, o Options, say func(*slog.Logger)) (string, *Log) {
	t.Helper()
	var out bytes.Buffer
	o.Out = &out
	l := New(o)
	say(slog.New(l))
	return out.String(), l
}

func TestWhatJournaldIsTold(t *testing.T) {
	out, _ := said(t, Options{Format: Journald}, func(l *slog.Logger) {
		l.Info("signed in", "who", "jane")
		l.Warn("not let in", "who", "a name\nwith <3>another line")
		l.Error("lost\n<6>another")
		l.Debug("too much")
	})
	want := []string{
		`<6>signed in who=jane`,
		`<4>not let in who="a name\nwith <3>another line"`,
		`<3>lost\n<6>another`, ""}
	if got := strings.Split(out, "\n"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
}

func TestLinesAProgramReads(t *testing.T) {
	out, _ := said(t, Options{Format: JSON, Level: slog.LevelDebug}, func(l *slog.Logger) { l.With("of", "x").Debug("one\ntwo", "n", 3) })
	var line map[string]any
	if err := json.Unmarshal([]byte(out), &line); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("%q: %v", out, err)
	}
	if line["msg"] != "one\ntwo" || line["n"] != 3.0 || line["of"] != "x" || line["level"] != "DEBUG" || line["time"] == nil {
		t.Errorf("%v", line)
	}
}

func TestLinesAPersonReads(t *testing.T) {
	out, _ := said(t, Options{}, func(l *slog.Logger) { l.Info("signed in", "who", "jane"); l.Error("lost") })
	if ok, _ := regexp.MatchString(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}(Z|[+-]\d\d:\d\d) INFO  signed in who=jane\n\S+ ERROR lost\n$`, out); !ok {
		t.Errorf("%q", out)
	}
	for name, want := range map[string]slog.Level{"": 0, "Debug": -4, "warning": 4, "error": 8} {
		if got, err := LevelOf(name); got != want || err != nil {
			t.Errorf("%q: %v, %v", name, got, err)
		}
	}
	if _, err := LevelOf("loud"); err == nil {
		t.Error("loud is a level")
	}
}

func TestTheNewestAreKept(t *testing.T) {
	_, l := said(t, Options{Keep: 5}, func(l *slog.Logger) {
		for i := range 12 {
			if i%2 == 0 {
				l.Warn(fmt.Sprint("line ", i), "who", "Jane Doe")
			} else {
				l.With("n", i).Info(fmt.Sprint("line ", i))
			}
		}
	})
	texts := func(q Question) (s string) {
		for _, x := range l.Newest(q) {
			s += fmt.Sprintf("%d:%s(%s) ", x.Seq, x.Text, x.With)
		}
		return strings.TrimSpace(s)
	}
	for _, c := range []struct {
		q    Question
		want string
	}{
		{Question{}, `12:line 11(n=11) 11:line 10(who="Jane Doe") 10:line 9(n=9) 9:line 8(who="Jane Doe") 8:line 7(n=7)`},
		{Question{Level: slog.LevelWarn, Most: 1}, `11:line 10(who="Jane Doe")`},
		{Question{Before: 11, Most: 2}, `10:line 9(n=9) 9:line 8(who="Jane Doe")`},
		{Question{Text: " jane"}, `11:line 10(who="Jane Doe") 9:line 8(who="Jane Doe")`},
	} {
		if got := texts(c.q); got != c.want {
			t.Errorf("%+v: %s", c.q, got)
		}
	}
	if _, none := said(t, Options{}, func(l *slog.Logger) { l.Info("x") }); none.Newest(Question{}) != nil {
		t.Error("one that keeps nothing kept a line")
	}
}

// What is said by the log package is said as the rest is, once the log is slog's.
func TestTheLogPackageIsHeard(t *testing.T) {
	was, out, flags := slog.Default(), log.Writer(), log.Flags()
	defer func() { slog.SetDefault(was); log.SetOutput(out); log.SetFlags(flags) }()
	var given []Line
	got, _ := said(t, Options{Format: Journald}, func(l *slog.Logger) {
		l.Handler().(*Log).Also(func(x Line) { given = append(given, x) })
		slog.SetDefault(l)
		log.Printf("of a library: %d", 1)
		Warnf("ours: %s", "two\r\n<3>and")
		Debugf("not %s", "said")
		Say(slog.LevelInfo, "done", "who", "Jane\nDoe", "from", "")
	})
	if got != "<6>of a library: 1\n<4>ours: two | <3>and\n<6>done who=\"Jane | Doe\"\n" {
		t.Errorf("%q", got)
	}
	if len(given) != 3 || given[1].Text != "ours: two | <3>and" || Severity(given[1].Level) != 4 {
		t.Errorf("%+v", given)
	}
}

func TestWhetherJournaldReads(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	t.Setenv("JOURNAL_STREAM", "8:12345") // as a terminal of a desktop has it
	if IsJournald(f) {
		t.Error("a file is taken for the journal")
	}
}
