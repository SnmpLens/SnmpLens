package server

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/syslog"
	"SnmpLens/pkg/syslog/syslogtest"
)

func newLog() *logs.Log {
	return logs.New(logs.Options{Out: io.Discard, Level: slog.LevelDebug, Keep: 100})
}

// forwards sends l to a collector, tried again at once when it is away.
func forwards(t *testing.T, to string, l *logs.Log) *Forwarder {
	t.Helper()
	at, err := syslog.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	f := Forward(at, l)
	f.first = 10 * time.Millisecond
	return f
}

// texts are the lines of a collector without what says when and where: what begins at the
// name of the program.
func texts(c *syslogtest.Collector) (of []string) {
	for _, line := range c.Lines() {
		_, after, _ := strings.Cut(line, itsName+" ")
		_, after, _ = strings.Cut(after, " ") // the process
		of = append(of, line[:strings.Index(line, ">")+1]+strings.ReplaceAll(after, "\ufeff", ""))
	}
	return of
}

func TestTheLogAndTheRecordAreSentToACollector(t *testing.T) {
	c, l, r := syslogtest.New(t, "tcp"), newLog(), newRecord(t)
	r.Add(Done{Who: "alice", What: "before", About: "there was a collector"})
	time.Sleep(2 * time.Millisecond) // a time is kept to the millisecond
	f := forwards(t, c.Address, l)
	slog.New(l).Warn("the database is slow", "after", "3s")
	r.Add(Done{Who: "root", From: team.CommandLine, What: "account.add", About: "admin: admin"}) // of a new server
	if err := f.follows(r); err != nil {
		t.Fatal(err)
	}
	r.Add(Done{Who: "alice", From: "10.0.0.1", What: "session.stop", About: `the "core"`})
	r.TurnedAway(Done{Who: "mallory", From: "10.0.0.9", What: didSignIn, Error: "no", Code: "refused"})
	// What is in the record is not sent as a line of the log too.
	slog.New(l).Info("session.stop", "record", "2")
	want := []string{
		`<28>log - the database is slow after=3s`,
		`<85>account.add [snmplens@0 record="2" who="root" from="command line" did="account.add" about="admin: admin"] root: account.add (admin: admin), from command line`,
		`<85>session.stop [snmplens@0 record="3" who="alice" from="10.0.0.1" did="session.stop" about="the \"core\""] alice: session.stop (the "core"), from 10.0.0.1`,
		`<84>signIn [snmplens@0 record="4" who="mallory" from="10.0.0.9" did="signIn" error="no" code="refused"] mallory: signIn, from 10.0.0.9: no`,
	}
	eventually(t, "all is there", func() bool { return len(c.Lines()) >= len(want) && f.State().Waiting == 0 })
	if got := texts(c); !slices.Equal(got, want) {
		t.Errorf("it was sent\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if s := f.State(); s.To != c.Address || s.Error != "" || s.Last.IsZero() {
		t.Errorf("%+v", s)
	}
	f.Close()

	// What a command writes while nothing is sent goes with the next start, and once.
	r.wrote = nil
	r.Add(Done{Who: "root", From: team.CommandLine, What: "account.add", About: "bob"})
	f = forwards(t, c.Address, newLog())
	if err := f.follows(r); err != nil {
		t.Fatal(err)
	}
	f.leaves()
	f.Close()
	if got := texts(c); len(got) != 5 || !strings.Contains(got[4], `record="5"`) {
		t.Errorf("after another start: %q", got[len(want):])
	}
}

// A collector that is away loses nothing of the record, and is spoken of once.
func TestACollectorThatIsAwayIsWaitedFor(t *testing.T) {
	c, l, r := syslogtest.New(t, "tcp"), newLog(), newRecord(t)
	was := slog.Default()
	slog.SetDefault(slog.New(l))
	t.Cleanup(func() { slog.SetDefault(was) })
	away := c.Address
	c.Close()
	f := forwards(t, away, l)
	if err := f.follows(r); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		r.Add(Done{Who: "alice", What: "change", About: fmt.Sprint("n", i)})
	}
	eventually(t, "it is said to be away", func() bool { s := f.State(); return s.Error != "" && s.Waiting == 3 && !s.Since.IsZero() })
	time.Sleep(100 * time.Millisecond) // it is tried again meanwhile
	said := func(text string) int { return len(l.Newest(logs.Question{Text: text, Most: 50})) }
	if n := said("cannot be sent to"); n != 1 {
		t.Errorf("it is said %d times that nothing can be sent", n)
	}
	began := time.Now()
	f.leaves()
	f.Close()
	if took := time.Since(began); took > 3*lastWords {
		t.Errorf("a server that stops waited %s for it", took)
	}
	if n, err := r.waiting(); n != 3 || err != nil {
		t.Errorf("%d wait, %v", n, err)
	}
}

func TestTheOldestLinesGoWhenTooManyWait(t *testing.T) {
	f := &Forwarder{wake: make(chan struct{}, 1)}
	for i := range maxWaiting + 1 {
		f.take(logs.Line{Seq: int64(i + 1)})
	}
	if f.lost != goAtOnce || len(f.lines) != maxWaiting-goAtOnce+1 || f.lines[0].Seq != goAtOnce+1 || f.lines[len(f.lines)-1].Seq != maxWaiting+1 {
		t.Errorf("%d are lost, %d wait from %d", f.lost, len(f.lines), f.lines[0].Seq)
	}
}

// A server says what it is made of, who comes and goes, what is done and refused, and shows it
// to its administrators only.
func TestAServerSaysWhatItDoes(t *testing.T) {
	l := newLog()
	was := slog.Default()
	slog.SetDefault(slog.New(l))
	t.Cleanup(func() { slog.SetDefault(was) })
	c := syslogtest.New(t, "tcp")
	f := forwards(t, c.Address, l)
	options = func(o *Options) { o.Log, o.Forward = l, f }
	t.Cleanup(func() { options = func(*Options) {} })
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}, "bob": {Role: reader}})
	alice, bob := r.window("alice", nil), r.window("bob", nil)
	if err := alice.AccountAdd("carol", password, accounts.Rights{Role: reader}); err != nil {
		t.Fatal(err)
	}
	if err := r.refused(r.as("mallory", "no such words")); err == nil {
		t.Fatal("mallory comes in")
	}
	r.tells("event:new", events.Event{Category: events.CategoryReachability, Kind: "reachability.down", Severity: "critical", State: events.StateOpen, Source: "10.0.0.1", Summary: "it is gone"})
	if _, err := bob.ServerLog(logs.Question{}); err == nil {
		t.Error("a reader reads the log")
	}
	now, err := alice.ServerLog(logs.Question{Most: 100, Level: slog.LevelInfo})
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, line := range now.Lines {
		all = append(all, line.Level.String()+" "+line.String())
	}
	for _, want := range []string{
		"INFO server: started in ", " version=v2.0.0 ", "INFO server: windows connect to 127.0.0.1:", " fingerprint=" + r.Fingerprint(),
		"INFO server: window connected who=alice from=127.0.0.1", "INFO server: window connected who=bob",
		"INFO account.add record=", `about="carol`, "WARN signIn record=", "who=mallory from=127.0.0.1",
		"WARN event: reachability.down severity=critical device=10.0.0.1",
	} {
		if !strings.Contains(strings.Join(all, "\n"), want) {
			t.Errorf("the log does not say %q:\n%s", want, strings.Join(all, "\n"))
		}
	}
	if now.Kept != 100 || now.Level != slog.LevelDebug || now.Started.IsZero() || now.Forward == nil || now.Forward.To != c.Address {
		t.Errorf("%+v", now)
	}
	for _, line := range all {
		if strings.Contains(line, password) || strings.Contains(line, "no such words") {
			t.Errorf("a password is in the log: %s", line)
		}
	}
	r.Stopping("as it was asked to")
	r.stop()
	f.Close()
	if got := texts(c); len(got) == 0 || !strings.HasSuffix(got[len(got)-1], "server: stopped") || !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "server: window gone who=alice") }) {
		t.Errorf("the collector's last words: %q", got[max(0, len(got)-6):])
	}
}

func TestAServerThatIsLeftAloneSaysThatItRuns(t *testing.T) {
	l := newLog()
	was := slog.Default()
	slog.SetDefault(slog.New(l))
	t.Cleanup(func() { slog.SetDefault(was) })
	(&Server{started: time.Now().Add(-2 * time.Hour)}).runs()
	list := l.Newest(logs.Question{Most: 10})
	if len(list) != 1 || list[0].Level != slog.LevelInfo || list[0].Text != "server: running" || !strings.HasPrefix(list[0].With, "connected=0 after=2h0m0s memory=") {
		t.Errorf("%v", list)
	}
}

func TestACertificateThatEndsIsSpokenOf(t *testing.T) {
	l := newLog()
	was := slog.Default()
	slog.SetDefault(slog.New(l))
	t.Cleanup(func() { slog.SetDefault(was) })
	shown, err := Place{Dir: t.TempDir()}.openCertificate()
	if err != nil {
		t.Fatal(err)
	}
	s, end := &Server{shown: shown}, shown.until()
	for _, before := range []time.Duration{soonOver + time.Hour, time.Hour, -time.Hour} {
		s.certificateEnds(end.Add(-before))
	}
	list := l.Newest(logs.Question{Most: 10, Level: slog.LevelWarn})
	if len(list) != 2 || list[0].Level != slog.LevelError || list[1].Level != slog.LevelWarn {
		t.Errorf("%v", list)
	}
}
