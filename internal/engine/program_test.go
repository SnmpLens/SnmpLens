//go:build !js

// A page runs no program (program.Supported), and has no executable of its own
// to stand for one.

package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
)

// programDir says where the program these tests run writes what it was given.
const programDir = "ENGINE_TEST_PROGRAM_DIR"

// TestHelperProgram is that program, run by a destination and not by go test:
// this very binary, the same on every platform.
func TestHelperProgram(t *testing.T) {
	dir := os.Getenv(programDir)
	if dir == "" || !slices.Contains(os.Args, "as-a-program") {
		t.Skip("not run as a program")
	}
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(9)
	}
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "SNMPLENS_") {
			env = append(env, kv)
		}
	}
	b, _ := json.Marshal(ranAs{Stdin: string(in), Env: env})
	name := fmt.Sprintf("%d-%d.json", time.Now().UnixNano(), os.Getpid())
	// Written whole before it has its name, so that nobody reads half of it.
	os.WriteFile(filepath.Join(dir, name+".part"), b, 0o600)
	os.Rename(filepath.Join(dir, name+".part"), filepath.Join(dir, name))
	fmt.Println("ticket 42 opened")
	if slices.Contains(os.Args, "and-fails") {
		os.Exit(4)
	}
	os.Exit(0)
}

type ranAs struct {
	Stdin string
	Env   []string
}

func (r ranAs) input(t *testing.T) (in notify.ProgramInput) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.Stdin), &in); err != nil {
		t.Fatalf("%v in %s", err, r.Stdin)
	}
	return in
}

func (r ranAs) env(name string) string {
	for _, kv := range r.Env {
		if v, ok := strings.CutPrefix(kv, "SNMPLENS_"+name+"="); ok {
			return v
		}
	}
	return ""
}

// helperProgram is a destination that runs it, and what it was given each time.
func helperProgram(t *testing.T, extra ...string) (notify.SinkConfig, func() []ranAs) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(programDir, dir)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := notify.SinkConfig{Name: "Ticket", Kind: notify.SinkProgram, Enabled: true, Program: notify.ProgramConfig{
		Path: exe, Args: append([]string{"-test.run=^TestHelperProgram$", "as-a-program"}, extra...), TimeoutSec: 60}}
	return cfg, func() (runs []ranAs) {
		names, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		for _, n := range names {
			b, err := os.ReadFile(n)
			if err != nil {
				t.Fatal(err)
			}
			var r ranAs
			if err := json.Unmarshal(b, &r); err != nil {
				t.Fatal(err)
			}
			runs = append(runs, r)
		}
		return runs
	}
}

func TestAReceivedTrapRunsAProgram(t *testing.T) {
	cfg, runs := helperProgram(t)
	eng, port := listeningEngine(t)
	saved, err := eng.NotifySaveProgram(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.NotifySaveRoute(notify.Route{Name: "traps", Enabled: true, SinkIDs: []string{saved.ID},
		Match: notify.RouteMatch{Categories: []string{events.CategoryTrap}}}); err != nil {
		t.Fatal(err)
	}
	if err := snmp.NewClient().SendTrap("127.0.0.1", port, "public", "v2c", portDown, portDownVars); err != nil {
		t.Fatal(err)
	}
	e := journalled(t, eng, events.CategoryTrap, 1)[0]
	d := deliveries(t, eng, 1)[0]
	if d.State != "sent" || !strings.HasPrefix(d.Output, "ticket 42 opened") {
		t.Errorf("%s, %q, %s", d.State, d.Output, d.LastError)
	}
	ran := runs()
	if len(ran) != 1 {
		t.Fatalf("run %d times", len(ran))
	}
	in := ran[0].input(t)
	oid := strings.Trim(portDown, ".")
	if in.Event.ID != e.ID || in.Event.Source != "127.0.0.1" || in.Event.OID != oid || in.Subject == "" || in.Test {
		t.Errorf("given %+v", in)
	}
	i := slices.IndexFunc(in.Varbinds, func(v snmp.Varbind) bool { return v.OID == "1.3.6.1.2.1.2.2.1.2.7" })
	if i < 0 || in.Varbinds[i].Value != "Gi0/7" {
		t.Errorf("the interface's name is not in %+v", in.Varbinds)
	}
	for name, want := range map[string]string{"SOURCE": "127.0.0.1", "OID": oid, "IF_INDEX": "7", "ID": e.ID,
		"DESTINATION": "Ticket", "CATEGORY": "trap", "COUNT": "1", "TEST": ""} {
		if got := ran[0].env(name); got != want {
			t.Errorf("SNMPLENS_%s is %q, not %q", name, got, want)
		}
	}
}

// Several alerts gathered in one message are one run, with each of them.
func TestAGatheredMessageRunsAProgramOnce(t *testing.T) {
	cfg, runs := helperProgram(t)
	p := newPaced(t, notify.Pace{EverySec: 600, By: notify.ByAll}, notify.RouteMatch{})
	saved, err := p.eng.NotifySaveProgram(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p.sink, p.rule.SinkIDs = saved, []string{saved.ID}
	if p.rule, err = p.eng.NotifySaveRoute(p.rule); err != nil {
		t.Fatal(err)
	}
	p.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.3", 3)
	p.trap("10.0.0.2", "1.3.6.1.6.3.1.1.5.3", 4)
	p.after(11 * time.Minute)
	message := p.want("pending", 1)[0]
	sink, ok := p.eng.buildSink(saved, "")
	if !ok {
		t.Fatal("no destination")
	}
	if err := sink.Send(message.Event, message.Subject, message.Body); err != nil {
		t.Fatal(err)
	}
	ran := runs()
	if len(ran) != 1 {
		t.Fatalf("run %d times", len(ran))
	}
	in := ran[0].input(t)
	var from []string
	for _, e := range in.Alerts {
		from = append(from, e.Source)
	}
	slices.Sort(from)
	if !slices.Equal(from, []string{"10.0.0.1", "10.0.0.2"}) || in.Event.Kind != notify.KindDigest || ran[0].env("COUNT") != "2" {
		t.Errorf("%v, a %s of %s", from, in.Event.Kind, ran[0].env("COUNT"))
	}
}

func TestATestRunsTheProgramAsWritten(t *testing.T) {
	cfg, runs := helperProgram(t, "and-fails")
	eng := newTestApp(t)
	run, err := eng.NotifyTestProgram(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(run.Output, "ticket 42 opened") || !strings.Contains(run.Error, "code 4") {
		t.Errorf("%+v", run)
	}
	ran := runs()
	if len(ran) != 1 {
		t.Fatalf("run %d times", len(ran))
	}
	in := ran[0].input(t)
	if !in.Test || ran[0].env("TEST") != "1" || ran[0].env("IF_INDEX") == "" || len(in.Varbinds) == 0 ||
		strings.HasPrefix(in.Event.OID, ".") {
		t.Errorf("given %s and %q", ran[0].Stdin, ran[0].Env)
	}
}

// The renderer draws what devices sent, so nothing it calls may choose what is
// run on this computer.
func TestTheRendererChoosesNoProgram(t *testing.T) {
	cfg, runs := helperProgram(t)
	eng := newTestApp(t)
	if _, err := eng.NotifySaveSink(cfg); !errors.Is(err, errProgramElsewhere) {
		t.Errorf("saved: %v", err)
	}
	if err := eng.NotifyTestSink(cfg); !errors.Is(err, errProgramElsewhere) {
		t.Errorf("a program nobody saved: %v", err)
	}
	cfg.Enabled = false
	saved, err := eng.NotifySaveProgram(cfg)
	if err != nil {
		t.Fatal(err)
	}
	asked := saved
	asked.Enabled = true
	if err := eng.NotifyTestSink(asked); !errors.Is(err, errProgramElsewhere) {
		t.Errorf("one that is off: %v", err)
	}
	if n := len(runs()); n != 0 {
		t.Fatalf("run %d times", n)
	}

	saved.Enabled = true
	if saved, err = eng.NotifySaveProgram(saved); err != nil {
		t.Fatal(err)
	}
	asked = saved
	asked.Program = notify.ProgramConfig{Path: filepath.Join(t.TempDir(), "another")}
	if err := eng.NotifyTestSink(asked); err != nil {
		t.Errorf("the one that is kept: %v", err)
	}
	if n := len(runs()); n != 1 {
		t.Errorf("the one that is kept was run %d times", n)
	}
}

func TestAProgramThatCannotRunIsRefusedWhenSwitchedOn(t *testing.T) {
	eng := newTestApp(t)
	cfg := notify.SinkConfig{Name: "Gone", Kind: notify.SinkProgram, Enabled: true,
		Program: notify.ProgramConfig{Path: filepath.Join(t.TempDir(), "gone.exe")}}
	if _, err := eng.NotifySaveProgram(cfg); err == nil {
		t.Error("switched on with no file")
	}
	cfg.Enabled = false
	if _, err := eng.NotifySaveProgram(cfg); err != nil {
		t.Errorf("switched off: %v", err)
	}
	cfg.Program.Path = "gone.exe"
	if _, err := eng.NotifySaveProgram(cfg); err == nil {
		t.Error("a path from nowhere")
	}
}

// The system service has a rule of its own, asked again each time: the file may
// have changed since the destination was saved.
func TestTheHostSaysWhatMayRun(t *testing.T) {
	cfg, runs := helperProgram(t)
	eng := newTestApp(t)
	saved, err := eng.NotifySaveProgram(cfg)
	if err != nil {
		t.Fatal(err)
	}
	no := errors.New("not in the folder")
	eng.programs = Programs{Folder: "/somewhere", Check: func(string) error { return no }}
	if _, err := eng.NotifySaveProgram(saved); !errors.Is(err, no) {
		t.Errorf("saved: %v", err)
	}
	if run, err := eng.NotifyTestProgram(saved); err != nil || run.Error != no.Error() {
		t.Errorf("tested: %+v, %v", run, err)
	}
	sink, _ := eng.buildSink(saved, "")
	err = sink.Send(events.Event{ID: "1"}, "", "{}")
	var never interface{ Permanent() bool }
	if !errors.Is(err, no) || !errors.As(err, &never) || !never.Permanent() {
		t.Errorf("sent: %v", err)
	}
	if n := len(runs()); n != 0 {
		t.Errorf("run %d times", n)
	}
	list, err := eng.NotifyListSinks()
	if err != nil || len(list) != 1 || list[0].Refused != no.Error() {
		t.Errorf("listed as %+v, %v", list, err)
	}
	if rules := eng.NotifyProgramRules(); rules.Folder != "/somewhere" || !rules.Supported {
		t.Errorf("%+v", rules)
	}
}

func TestABackupSwitchesNoProgramOn(t *testing.T) {
	cfg, _ := helperProgram(t)
	eng := newTestApp(t)
	cfg.ID = "from-the-file"
	if off, err := eng.NotifyRestoreProgram(cfg); err != nil || !off {
		t.Fatalf("a new one: off %v, %v", off, err)
	}
	stored, _ := eng.storedSink(cfg.ID)
	if stored.Enabled {
		t.Fatal("it is on")
	}
	if _, err := eng.NotifySaveProgram(cfg); err != nil { // the person read it
		t.Fatal(err)
	}
	if off, err := eng.NotifyRestoreProgram(cfg); err != nil || off {
		t.Errorf("the very one that is on: off %v, %v", off, err)
	}
	cfg.Program.Args = append(cfg.Program.Args, "something else")
	if off, err := eng.NotifyRestoreProgram(cfg); err != nil || !off {
		t.Errorf("another under its name: off %v, %v", off, err)
	}
}
