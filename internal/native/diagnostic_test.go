package native

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/vitals"
)

// fakeSelf is what SnmpLens reads of itself: one reading after the other, two seconds apart.
type fakeSelf struct {
	selfMu    sync.Mutex
	selfReads int
	// processes are what each has had of a processor in two seconds, and holds.
	processes []selfProcess
	diagnosis app.Diagnosis
}

type selfProcess struct {
	mode   string
	pid    int
	since  time.Duration
	cpu    time.Duration // in two seconds
	memory uint64        // in MiB
	silent bool
}

var selfBegan = time.Now()

func (f *fakeSelf) Vitals() vitals.Reading {
	f.selfMu.Lock()
	defer f.selfMu.Unlock()
	f.selfReads++
	at := selfBegan.Add(time.Duration(f.selfReads) * 2 * time.Second)
	n := time.Duration(f.selfReads)
	busy, total, memory, used := n*8160*time.Millisecond, n*24*time.Second, uint64(32856<<20), uint64(21811<<20)
	r := vitals.Reading{At: at, Machine: vitals.Machine{Cores: 12, Busy: &busy, Total: &total, Memory: &memory, Used: &used}}
	for _, p := range f.processes {
		is := vitals.Process{PID: p.pid, Mode: p.mode}
		if !p.silent {
			began, cpu, memory := selfBegan.Add(-p.since).UnixMilli(), time.Minute+n*p.cpu, p.memory<<20
			is.Started, is.CPU, is.Memory = &began, &cpu, &memory
		}
		r.Processes = append(r.Processes, is)
	}
	return r
}

func (f *fakeSelf) Diagnosis() app.Diagnosis {
	f.selfMu.Lock()
	defer f.selfMu.Unlock()
	return f.diagnosis
}

func (f *fakeSelf) selfAsked() int {
	f.selfMu.Lock()
	defer f.selfMu.Unlock()
	return f.selfReads
}

// workstation is a window beside a service, with three agents, as the mock-up had it.
func (f *fakeSelf) workstation() {
	free := uint64(76 << 30)
	f.processes = []selfProcess{
		{mode: vitals.Window, pid: os.Getpid(), since: 134 * time.Minute, cpu: 288 * time.Millisecond, memory: 212},
		{mode: vitals.Service, pid: 1190, since: 291 * time.Hour, cpu: 912 * time.Millisecond, memory: 164},
		{mode: vitals.Agent, pid: 11, since: 31 * time.Hour, memory: 9},
		{mode: vitals.Agent, pid: 12, since: 3 * time.Hour, memory: 9},
		{mode: vitals.Agent, pid: 13, since: time.Hour, memory: 9},
	}
	f.diagnosis = app.Diagnosis{
		Work: &engine.Work{Load: monitor.Load{Sessions: 30, Devices: 27, PerMinute: 11970}, Traps: 12, Listening: true},
		Kept: app.Kept{Dir: "/srv/lens", Bytes: 2150 << 20, Measures: vitals.Part{Bytes: 1809 << 20}, MIBs: vitals.Part{Bytes: 212 << 20}, Modules: 1459,
			Backups: vitals.Part{Bytes: 96 << 20}, Other: vitals.Part{Bytes: 33 << 20}, Free: &free, Days: 30},
	}
}

// diagnosed opens the section and waits for two readings.
func diagnosed(t *testing.T, s *shell) *diagnosticPage {
	t.Helper()
	s.u.openSection("diagnostic")
	p := &s.u.settings.diagnostic
	s.settle("the processes measured", func() bool { return p.is != nil && len(p.costs.Rows) > 0 && !p.costs.Rows[0].Soon })
	s.frame()
	return p
}

// lacks is the opposite of wants.
func (s *shell) lacks(texts ...string) {
	s.t.Helper()
	drawn := s.drawn()
	for _, not := range texts {
		if strings.Contains(drawn, not) {
			s.t.Errorf("%q is drawn in %s", not, drawn)
		}
	}
}

func TestWhatSnmpLensCosts(t *testing.T) {
	s := newShell(t, 1280)
	s.size.Y = 1400
	s.app.workstation()
	s.u.openSection("diagnostic")
	s.settle("a first reading", func() bool { return len(s.u.settings.diagnostic.costs.Rows) > 0 })
	s.frame()
	if s.u.settings.diagnostic.costs.Rows[0].Soon {
		s.wants("This window", "…", "212 MiB")
	}
	diagnosed(t, s)
	s.wants("This window", "PID "+strconv.Itoa(os.Getpid())+", for 2h 14m", "1.2 %", "212 MiB",
		"The service, which supervises", "PID 1190, for 12d 3h", "3.8 %", "164 MiB",
		"3 accesses of AI agents", "the oldest for 1d 7h", "0.0 %", "27 MiB",
		"SnmpLens in all", "5.0 %", "403 MiB", "0.6 of 12 cores",
		"The whole computer: 34.0 % of the processor, 21.3 GiB of 32.1 GiB of memory.",
		"27", "devices read", "11,970", "values a minute", "12", "traps in the last hour", "alerts to be sent",
		"2.1 GiB", "76 GiB free on this disk", "1.8 GiB", "Backups", "96 MiB", "33 MiB", "Readings are kept for 30 days.")
	s.lacks("unavailable", "do not keep up", "There is more")

	// Alone, the window supervises, and there is no total.
	s.u.settings.open = false
	s.frame()
	s.app.selfMu.Lock()
	s.app.processes = s.app.processes[:1]
	s.app.diagnosis.Work.Late = 2
	s.app.diagnosis.Kept.Partial, s.app.diagnosis.Kept.Files = true, 100000
	s.app.selfMu.Unlock()
	diagnosed(t, s)
	s.wants("This window, which supervises", "2 sessions do not keep up", "There is more: 100,000 files")
	s.lacks("SnmpLens in all", "The service")
}

func TestWhatCannotBeReadIsSaidSo(t *testing.T) {
	s := newShell(t, 1280)
	s.size.Y = 1400
	s.app.workstation()
	s.app.processes = append(s.app.processes[:1:1], selfProcess{mode: vitals.Service, silent: true})
	s.app.diagnosis = app.Diagnosis{Why: "the service went away", Kept: app.Kept{Dir: "/srv", Unread: true}}
	diagnosed(t, s)
	s.wants("The service, which supervises", "It runs, and does not let this window ask it", "unavailable", "What is supervised could not be read: the service went away", "Readings are kept for ever.")
	s.lacks("which supervises, ", "0 B", "devices read")
}

// Nothing is read but while the page is drawn, and it begins again when one comes back.
func TestThePageReadsOnlyWhileItIsSeen(t *testing.T) {
	s := newShell(t, 1280)
	s.app.workstation()
	s.frame()
	if n := s.app.selfAsked(); n != 0 {
		t.Fatalf("asked %d times before the page was opened", n)
	}
	p := diagnosed(t, s)
	quiet := func(what string) {
		t.Helper()
		time.Sleep(50 * time.Millisecond) // one may be on its way
		n := s.app.selfAsked()
		s.gtx.Now = s.gtx.Now.Add(time.Minute)
		for range 5 {
			s.frame()
		}
		time.Sleep(20 * time.Millisecond)
		if is := s.app.selfAsked(); is != n {
			t.Errorf("%s: asked %d times more", what, is-n)
		}
		if p.on || len(p.costs.Rows) != 0 || p.is != nil {
			t.Errorf("%s: what was read is kept", what)
		}
	}
	s.u.settings.choose("general")
	s.frame()
	quiet("another section")
	diagnosed(t, s)
	s.u.settings.open = false
	s.frame()
	s.u.openSettings()
	quiet("the settings closed, and opened elsewhere")
}

// The text is read before it is copied, and is the very one that is.
func TestTheDiagnosticIsReadThenCopied(t *testing.T) {
	s := newShell(t, 1280)
	s.size.Y = 1700
	s.app.workstation()
	p := diagnosed(t, s)
	s.push(&p.copy)
	s.frame()
	if !strings.Contains(p.text, "  service        12d3h") || !strings.Contains(p.text, "database 1.8 GiB") {
		t.Fatalf("the text is\n%s", p.text)
	}
	s.wants("Supervision      27 devices, 11970 values a minute, 0 of 30 sessions late")
	said := p.text
	s.push(&p.yes)
	if _, got, ok := s.r.WriteClipboard(); !ok || string(got) != said {
		t.Errorf("what was copied is %q", got)
	}
	if p.text != "" {
		t.Error("it is still shown")
	}
	s.push(&p.copy)
	s.push(&p.no)
	if p.text != "" {
		t.Error("Close does not put it away")
	}
	s.push(&p.change)
	s.frame()
	if s.u.sections()[s.u.settings.nav.Selected].id != "general" {
		t.Error("Change does not lead to the retention")
	}
}

// On a server, the page is of this computer, and says whose the supervision is.
func TestTheDiagnosticOfAWindowOnAServer(t *testing.T) {
	s := newShell(t, 1280)
	s.size.Y = 1400
	s.app.workstation()
	s.app.processes = s.app.processes[:1]
	s.app.diagnosis.Work, s.app.diagnosis.Elsewhere = nil, true
	s.as(accounts.Reader)
	diagnosed(t, s)
	s.wants("This window", "The server watches the devices, on another computer.", "Copy the diagnostic…")
	s.lacks("which supervises", "SNMP exchanges", "devices read")
}
