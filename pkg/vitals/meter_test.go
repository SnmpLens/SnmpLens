package vitals

import (
	"math"
	"testing"
	"time"
)

var began = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func at(after time.Duration, cores int, processes ...Process) Reading {
	return Reading{At: began.Add(after), Machine: Machine{Cores: cores}, Processes: processes}
}

func process(pid int, mode string, cpu time.Duration, mib uint64) Process {
	return Process{PID: pid, Mode: mode, Started: known(began.Add(-time.Hour).UnixMilli() + int64(pid)), CPU: &cpu, Memory: known(mib << 20)}
}

func is(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6 {
		if got != nil {
			t.Errorf("%s: %v, not %v", what, *got, want)
			return
		}
		t.Errorf("%s is not known, and is %v", what, want)
	}
}

func TestAShareOfTheComputer(t *testing.T) {
	var m Meter
	m.Add(at(0, 4, process(1, Window, 36*time.Second, 100)))
	r := m.Rows()
	if len(r) != 1 || r[0].Share != nil || !r[0].Soon || r[0].Peak != nil || m.Total() != nil {
		t.Fatalf("after one reading: %+v", r)
	}
	is(t, "since it was started", r[0].Average, 100*36/3600.0/4)
	// Five seconds of processor in ten are half of one core, and an eighth of four.
	m.Add(at(10*time.Second, 4, process(1, Window, 41*time.Second, 90)))
	r = m.Rows()
	is(t, "the share", r[0].Share, 12.5)
	is(t, "the most", r[0].Peak, 12.5)
	if got := Cores(*r[0].Share, 4); got != 0.5 {
		t.Errorf("that is %v cores", got)
	}
	m.Add(at(20*time.Second, 4, process(1, Window, 42*time.Second, 120)))
	r = m.Rows()
	is(t, "the share", r[0].Share, 2.5)
	is(t, "the most", r[0].Peak, 12.5)
	if *r[0].Memory != 120<<20 || *r[0].PeakMemory != 120<<20 || len(r[0].Points) != 3 || r[0].Points[0].Share != nil {
		t.Errorf("%+v", r[0])
	}
}

func TestTheAgentsAreOneLine(t *testing.T) {
	var m Meter
	m.Add(at(0, 2, process(9, Agent, 0, 10), process(1, Window, 0, 100), process(7, Agent, 0, 11), process(4, Service, 0, 50)))
	m.Add(at(2*time.Second, 2, process(9, Agent, 400*time.Millisecond, 10), process(1, Window, 0, 100), process(7, Agent, 0, 11), process(4, Service, 0, 50)))
	m.Add(at(4*time.Second, 2, process(9, Agent, 400*time.Millisecond, 10), process(1, Window, 0, 100), process(7, Agent, 400*time.Millisecond, 11), process(4, Service, 0, 50)))
	r := m.Rows()
	if len(r) != 3 || r[0].Mode != Window || r[1].Mode != Service || r[2].Mode != Agent || len(r[2].PIDs) != 2 || r[2].PIDs[0] != 7 {
		t.Fatalf("%+v", r)
	}
	is(t, "the agents", r[2].Share, 10)
	// One then the other: together they never had more than that.
	is(t, "the most of the agents", r[2].Peak, 10)
	if *r[2].Memory != 21<<20 || len(r[2].Points) != 3 {
		t.Errorf("%+v", r[2])
	}
	all := m.Total()
	is(t, "all of it", all.Share, 10)
	if *all.Memory != 171<<20 || len(all.PIDs) != 4 {
		t.Errorf("%+v", all)
	}
	// One more, begun since: the line before it stays what it was.
	m.Add(at(6*time.Second, 2, process(9, Agent, 400*time.Millisecond, 10), process(12, Agent, time.Second, 10)))
	r = m.Rows()
	if len(r) != 1 || len(r[0].PIDs) != 2 || len(r[0].Points) != 4 || r[0].Share != nil {
		t.Fatalf("%+v", r)
	}
	is(t, "the line before", r[0].Points[1].Share, 10)
}

func TestWhatIsNotSaidIsNotZero(t *testing.T) {
	var m Meter
	blank := Process{PID: 4, Mode: Service}
	m.Add(at(0, 2, process(1, Window, 0, 100), blank))
	m.Add(at(2*time.Second, 2, process(1, Window, time.Second, 100), blank))
	r := m.Rows()
	if r[1].Soon || r[1].Share != nil || r[1].Average != nil || r[1].Memory != nil || r[1].Started != nil || r[1].Peak != nil {
		t.Errorf("%+v", r[1])
	}
	if all := m.Total(); all.Share != nil || all.Memory != nil {
		t.Errorf("the whole leaves it out: %+v", all)
	}
	if m.Busy != nil {
		t.Error("the computer's is said")
	}
	m.Add(Reading{At: began.Add(4 * time.Second), Machine: Machine{Cores: 2, Busy: known(10 * time.Second), Total: known(100 * time.Second)}})
	m.Add(Reading{At: began.Add(6 * time.Second), Machine: Machine{Cores: 2, Busy: known(11 * time.Second), Total: known(104 * time.Second)}})
	is(t, "the computer", m.Busy, 25)
}

// The page may be left open for a day.
func TestTheMeterKeepsAQuarterOfAnHour(t *testing.T) {
	var m Meter
	const more = 150
	for i := range kept + more {
		m.Add(at(time.Duration(i)*Every, 1, process(1, Window, time.Duration(i)*Every/time.Duration(1+i%2), 1)))
	}
	p := m.Rows()[0].Points
	if len(p) != kept || !p[len(p)-1].At.Equal(began.Add(time.Duration(kept+more-1)*Every)) || !p[0].At.Equal(began.Add(more*Every)) {
		t.Errorf("%d are kept, from %v to %v", len(p), p[0].At, p[len(p)-1].At)
	}
	if cap(p) > 4*kept {
		t.Errorf("there is room for %d", cap(p))
	}
	// The system gives its number to another process.
	other := process(1, Window, 0, 1)
	other.Started = known(began.Add(time.Hour).UnixMilli())
	m.Add(at(2*time.Hour, 1, other))
	if r := m.Rows()[0]; r.Share != nil || len(r.Points) != 1 {
		t.Errorf("another process goes on with the line of the first: %+v", r)
	}
}

func TestASizeAsItIsRead(t *testing.T) {
	for n, want := range map[uint64]string{0: "0 B", 900: "900 B", 2048: "2 KiB", 212<<20 + 1000: "212 MiB", 1932735283: "1.8 GiB", 76 << 30: "76 GiB", 1023 << 30: "1023 GiB", 3 << 40: "3 TiB"} {
		if got := Size(n); got != want {
			t.Errorf("%d bytes are %q, not %q", n, got, want)
		}
	}
}
