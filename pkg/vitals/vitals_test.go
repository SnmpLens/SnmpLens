package vitals

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWhatAProcessIsFor(t *testing.T) {
	for line, want := range map[string]string{
		"": Window, "ui": Window, "webview": Window, "--after-update 4120": Window, "--data-dir /srv/lens": Window,
		"--headless": Headless, "--headless --data-dir /srv/lens": Headless, "--data-dir /srv/lens --headless": Headless,
		"service run": Service, "service install --operator-self": Command, "service": Command,
		"mcp": Agent, "server": Server, "server --demo": Server, "server --listen :9443": Server, "server --data-dir=/srv --demo": Server,
		"server backup": Command, "server --data-dir /srv user add ada": Command, "--help": Window, "something": Command,
	} {
		if got := ModeOf(strings.Fields(line)); got != want {
			t.Errorf("%q is for %q, not %q", line, got, want)
		}
	}
	for path, want := range map[string]bool{
		"/opt/snmplens/snmplens": true, "/home/ada/SnmpLens-linux-amd64": true, `C:\Program Files\SnmpLens\SnmpLens.exe`: true,
		"/opt/snmplens/snmplens (deleted)": true, "/usr/bin/snmpwalk": false, "/home/ada/SnmpLens/editor": false, "": false,
	} {
		if ours(path) != want {
			t.Errorf("%q is one of SnmpLens's: %v", path, !want)
		}
	}
	line := append(binary.LittleEndian.AppendUint32(nil, 3), "/Applications/SnmpLens.app/Contents/MacOS/SnmpLens\x00\x00\x00\x00SnmpLens\x00service\x00run\x00HOME=/Users/ada\x00"...)
	if got := argumentsIn(line); len(got) != 3 || ModeOf(got[1:]) != Service {
		t.Errorf("macOS's command line is read as %q", got)
	}
	if argumentsIn([]byte{1}) != nil || len(argumentsIn([]byte{9, 0, 0, 0, 'a'})) != 0 {
		t.Error("one that is cut is read")
	}
}

// This process, as this system says it.
func TestThisProcess(t *testing.T) {
	if (Self() == Process{PID: os.Getpid(), Mode: Self().Mode}) {
		t.Skip("nothing is said of processes here")
	}
	var r Reader
	first := r.Read()
	until, work := time.Now().Add(300*time.Millisecond), 0
	held := bytes.Repeat([]byte{1}, 64<<20) // and it has some memory
	for time.Now().Before(until) {
		work++
	}
	second := r.Read()
	runtime.KeepAlive(held)
	find := func(r Reading) Process {
		for _, p := range r.Processes {
			if p.PID == os.Getpid() {
				return p
			}
		}
		t.Fatal("this process is not among those found")
		return Process{}
	}
	a, b := find(first), find(second)
	if a.CPU == nil || b.CPU == nil || *b.CPU-*a.CPU < 20*time.Millisecond || *b.CPU-*a.CPU > 20*second.At.Sub(first.At)*time.Duration(second.Machine.Cores) {
		t.Errorf("working for 300 ms took from %v to %v", a.CPU, b.CPU)
	}
	if b.Memory == nil || *b.Memory < 64<<20 || *b.Memory > 1<<40 {
		t.Errorf("it holds %v bytes", b.Memory)
	}
	if b.Started == nil || !same(a.Started, b.Started) || time.Since(time.UnixMilli(*b.Started)) < 0 || time.Since(time.UnixMilli(*b.Started)) > 24*time.Hour {
		t.Errorf("it began at %v", b.Started)
	}
	m := second.Machine
	if m.Cores < 1 || m.Memory == nil || m.Used == nil || *m.Used > *m.Memory || *m.Used < *b.Memory/2 {
		t.Errorf("the computer: %+v", m)
	}
	if m.Busy == nil || m.Total == nil || *m.Busy > *m.Total || *m.Total < *first.Machine.Total || *m.Busy < *first.Machine.Busy {
		t.Errorf("its processors: %v of %v", m.Busy, m.Total)
	}
	if free, ok := Free(t.TempDir()); !ok || free == 0 {
		t.Errorf("%d bytes are free, %v", free, ok)
	}
	if _, ok := Free(filepath.Join(t.TempDir(), "nothing")); ok {
		t.Error("there is room in a directory that is not there")
	}
}

// A copy of SnmpLens that runs beside this one is found, with what it was started for.
func TestACopyBesideThisOne(t *testing.T) {
	if os.Getenv("SNMPLENS_VITALS_COPY") != "" {
		time.Sleep(time.Minute)
		return
	}
	if Self().CPU == nil {
		t.Skip("nothing is said of processes here")
	}
	me, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "SnmpLens-copy.exe")
	if err := os.WriteFile(copied, me, 0o755); err != nil {
		t.Fatal(err)
	}
	// What follows the mode is for the test binary, which would refuse to start with it.
	cmd := exec.Command(copied, "-test.run=^TestACopyBesideThisOne$", "mcp")
	cmd.Env = append(os.Environ(), "SNMPLENS_VITALS_COPY=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var r Reader
	got := Process{}
	for range 300 {
		r.looked = time.Time{}
		for _, p := range r.Read().Processes {
			if p.PID == cmd.Process.Pid {
				got = p
			}
		}
		if got.PID != 0 && got.Mode == Agent {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got.Mode != Agent || got.CPU == nil || got.Memory == nil || got.Started == nil {
		t.Fatalf("it is read as %+v", got)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	for _, p := range r.Read().Processes {
		if p.PID == cmd.Process.Pid {
			t.Errorf("it has ended, and is still read: %+v", p)
		}
	}
}

func TestWhatADirectoryWeighs(t *testing.T) {
	dir := t.TempDir()
	write := func(path string, size int) {
		t.Helper()
		path = filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("monitoring.db", 1000)
	write("mibs/IF-MIB", 200)
	write("mibs/more/IP-MIB", 30)
	of := func(path string) string {
		if strings.HasPrefix(path, "mibs") {
			return "mibs"
		}
		return "other"
	}
	w, err := Weigh(dir, of)
	if err != nil || w.Bytes != 1230 || w.Files != 3 || w.Partial || w.Parts["mibs"] != (Part{Bytes: 230, Files: 2}) || w.Parts["other"].Bytes != 1000 {
		t.Errorf("%+v, %v", w, err)
	}
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "film"), make([]byte, 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(elsewhere, filepath.Join(dir, "mibs", "linked")) == nil {
		if w, _ := Weigh(dir, of); w.Bytes != 1230 {
			t.Errorf("with a link it weighs %d", w.Bytes)
		}
		through := filepath.Join(t.TempDir(), "lens")
		if err := os.Symlink(dir, through); err != nil {
			t.Fatal(err)
		}
		if w, err := Weigh(through, of); err != nil || w.Bytes != 1230 {
			t.Errorf("reached by a link it weighs %d, %v", w.Bytes, err)
		}
	}
	if w, _ := weigh(dir, of, 3, time.Now().Add(time.Hour)); !w.Partial || w.Files == 0 || w.Files >= 3 {
		t.Errorf("stopped after three: %+v", w)
	}
	for i := range 300 {
		write("many/"+strconv.Itoa(i), 1)
	}
	if w, _ := weigh(dir, of, MostFiles, time.Now().Add(-time.Second)); !w.Partial {
		t.Errorf("out of time, it is said to be whole: %+v", w)
	}
	if _, err := Weigh(filepath.Join(dir, "nothing"), of); err == nil {
		t.Error("a directory that is not there is weighed")
	}
	if os.Getuid() > 0 && runtime.GOOS != "windows" {
		shut := filepath.Join(dir, "mibs", "more")
		if err := os.Chmod(shut, 0); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(shut, 0o755) }()
		if w, err := Weigh(dir, of); err != nil || !w.Parts["mibs"].Unread || w.Parts["other"].Unread || w.Parts["mibs"].Bytes != 200 {
			t.Errorf("with a directory that is shut: %+v, %v", w, err)
		}
	}
}
