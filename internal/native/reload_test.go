package native

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// keptReadings is a supervision with sessions and three readings stored of each. It
// remembers which were asked for, and answers once hold is closed when there is one.
type keptReadings struct {
	sessions []storage.Session

	mu    sync.Mutex
	asked []string
	err   error
	hold  chan struct{}
}

func (k *keptReadings) MonitorLoadSessions() ([]storage.Session, error) {
	return slices.Clone(k.sessions), nil
}
func (k *keptReadings) MonitorRunning() []string { return nil }

func (k *keptReadings) Standing() ([]monitor.Standing, error) { return nil, nil }

func (k *keptReadings) Readings(_ context.Context, _ int, of []string, each func(team.SessionCurves)) error {
	k.mu.Lock()
	k.asked = append(k.asked, of...)
	err, hold := k.err, k.hold
	k.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if err != nil {
		return err
	}
	for _, id := range of {
		c := team.Curve{OID: "1.3.6.1.2.1.1.3.0", Target: "10.0.0.1"}
		for i := range 3 {
			v := float64(i)
			c.Add(team.Reading{AtMs: time.Now().UnixMilli() + int64(i-3)*1000, Value: &v})
		}
		each(team.SessionCurves{ID: id, Curves: []team.Curve{c}})
	}
	return nil
}

// were is what was asked for since it was last looked at.
func (k *keptReadings) were() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	asked := k.asked
	k.asked = nil
	return asked
}

func (k *keptReadings) answers(err error, hold chan struct{}) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.err, k.hold = err, hold
}

func withReadings(s *shell, n int) *keptReadings {
	k := &keptReadings{}
	for i := range n {
		k.sessions = append(k.sessions, storage.Session{ID: fmt.Sprint("s", i), Name: fmt.Sprint("session ", i), OID: "1.3.6.1.2.1.1.3.0",
			Targets: []string{"10.0.0.1"}, IntervalMs: 10000, SnmpVersion: "v2c", StartedAt: fmt.Sprintf("2026-12-26T00:%02d:00Z", i),
			Preset: &storage.SessionPreset{File: fmt.Sprint(i), Name: fmt.Sprint("board ", i), Widgets: []preset.Widget{{Kind: preset.KindValue, Title: "Up", OIDs: []string{"1.3.6.1.2.1.1.3.0"}}}}})
	}
	s.u.m.mu.Lock()
	s.u.m.src = k
	s.u.m.mu.Unlock()
	if err := s.u.m.reload(true); err != nil {
		s.t.Fatal(err)
	}
	s.frame()
	return k
}

func (s *shell) isRead(id string) func() bool {
	return func() bool {
		s.u.m.mu.Lock()
		read := s.u.m.stored[id] == curvesRead
		s.u.m.mu.Unlock()
		s.frame() // so that it is drawn, once it is there
		return read
	}
}

// What is stored of a session is read when it is about to be drawn: with forty of them,
// opening the window reads none, and the Dashboard those of the one on screen.
func TestAReadingIsReadWhenItIsDrawn(t *testing.T) {
	s := newShell(t, 1400)
	k := withReadings(s, 40)
	for range 5 {
		s.frame()
	}
	if got := k.were(); len(got) != 0 {
		t.Fatalf("read before anybody looks: %v", got)
	}

	answer := make(chan struct{})
	k.answers(nil, answer)
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	s.settle("asked for", func() bool { k.mu.Lock(); defer k.mu.Unlock(); return len(k.asked) > 0 })
	s.frame()
	close(answer)
	first := k.were()
	if len(first) != 1 {
		t.Fatalf("%d read for the dashboard on screen: %v", len(first), first)
	}
	s.settle("read", s.isRead(first[0]))
	for range 5 {
		s.frame()
	}
	if more := k.were(); len(more) != 0 {
		t.Errorf("read twice, or for nobody: %v", more)
	}
}

// Another supervision, or one that was away, has readings this window has not: what is
// on screen is read again, and stays there meanwhile. One that starts changes nothing.
func TestWhatIsOnScreenIsReadAgainAfterAnAbsence(t *testing.T) {
	s := newShell(t, 1400)
	s.u.tab.Selected = indexOf(tabDashboard)
	k := withReadings(s, 1)
	s.settle("read", s.isRead("s0"))
	k.were()
	if err := s.u.m.reload(false); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.frame()
	}
	if got := k.were(); len(got) != 0 {
		t.Errorf("read again for a session that started: %v", got)
	}
	answer := make(chan struct{})
	k.answers(nil, answer)
	if err := s.u.m.reload(true); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if f := s.u.snapshot(); !f.waits["s0"] || len(f.series["s0"]["1.3.6.1.2.1.1.3.0"]) != 3 {
		t.Errorf("while it is read: %v, %d readings", f.waits, len(f.series["s0"]["1.3.6.1.2.1.1.3.0"]))
	}
	close(answer)
	s.settle("read again", s.isRead("s0"))
	if got := k.were(); strings.Join(got, " ") != "s0" {
		t.Errorf("read %v", got)
	}
}

// What refuses once is not asked at every frame, and is asked again with the sessions.
func TestARefusedReadingIsNotAskedAtEveryFrame(t *testing.T) {
	s := newShell(t, 1400)
	k := withReadings(s, 1)
	k.answers(errors.New("the server is away"), nil)
	s.u.tab.Selected = indexOf(tabDashboard)
	s.settle("refused", func() bool {
		s.frame()
		s.u.m.mu.Lock()
		defer s.u.m.mu.Unlock()
		return s.u.m.stored["s0"] == curvesMissed
	})
	for range 10 {
		s.frame()
	}
	if got := k.were(); len(got) != 1 {
		t.Errorf("asked %d times", len(got))
	}
	k.answers(nil, nil)
	if err := s.u.m.reload(false); err != nil {
		t.Fatal(err)
	}
	s.settle("read", s.isRead("s0"))
}
