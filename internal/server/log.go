package server

import (
	"crypto/x509"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strconv"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
)

// What the server says of itself (pkg/logs): that it starts and what of, who comes and goes,
// what is done on it (Record.write), what it finds of the devices, and that it stops.

// began says what this server is made of, which is what anybody who looks for what is wrong
// with one asks first.
func (s *Server) began(a *app.App, o Options, took time.Duration, sealed string) {
	people, _ := s.book.List()
	sessions, _ := a.MonitorLoadSessions()
	about := []string{
		"version", o.Version, "pid", strconv.Itoa(os.Getpid()), "system", runtime.GOOS + "/" + runtime.GOARCH,
		"directory", o.Dir, "database", s.db.String(), "identifiers", sealed,
		"accounts", strconv.Itoa(len(people)), "sessions", strconv.Itoa(len(sessions)),
	}
	if d, err := s.book.Directory(); err == nil && d.On {
		about = append(about, "accounts_from", "directory")
	}
	if p, err := s.book.Provider(); err == nil && p.On {
		about = append(about, "sign_in_at", p.Issuer)
	}
	if s.forward != nil {
		about = append(about, "syslog", s.forward.State().To)
	}
	logs.Say(slog.LevelInfo, "server: started in "+took.Round(time.Millisecond).String(), about...)
	logs.Say(slog.LevelInfo, "server: windows connect to "+s.Addr().String(), "fingerprint", s.Fingerprint(), "certificate_until", s.shown.until().UTC().Format(time.DateOnly))
	s.certificateEnds(time.Now())
}

// runs says once an hour that the server is there: one that nobody uses and that finds nothing
// wrong says nothing else, and whoever collects its log could not tell it from one that is down.
func (s *Server) runs() {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	logs.Say(slog.LevelInfo, "server: running", "connected", strconv.Itoa(len(s.here())),
		"after", time.Since(s.started).Round(time.Second).String(), "memory", fmt.Sprintf("%d MB", (m.Sys-m.HeapReleased)>>20))
}

// soonOver is how long before its end a certificate is spoken of every day. One that is
// renewed by itself is long before that.
const soonOver = 14 * 24 * time.Hour

// certificateEnds says, once a day, that nobody will come in before long.
func (s *Server) certificateEnds(now time.Time) {
	until := s.shown.until()
	left := until.Sub(now)
	switch {
	case left > soonOver:
	case left <= 0:
		logs.Errorf("server: the certificate has been over since %s, and a window that checks it does not come in", until.UTC().Format(time.DateTime))
	default:
		logs.Warnf("server: the certificate is over on %s: put the next one in its place, and it is read again without a restart", until.UTC().Format(time.DateTime))
	}
}

// until is when the certificate that is shown ends.
func (c *certificate) until() time.Time {
	k, _ := c.get(nil)
	x, err := x509.ParseCertificate(k.Certificate[0])
	if err != nil {
		return time.Time{}
	}
	return x.NotAfter
}

// came and went are the windows and the agents that connect. Who they are is in the record
// when they sign in: here is each time one is there, and for how long it was.
func (v *visit) came() { v.says("connected") }
func (v *visit) went() {
	v.says("gone", "after", time.Since(v.since).Round(time.Second).String())
}

func (v *visit) says(what string, about ...string) {
	kind := "window"
	if v.agent {
		kind = "agent"
	}
	v.mu.Lock()
	about = append([]string{"who", v.account.Name, "from", v.from, "computer", v.token.From}, about...)
	v.mu.Unlock()
	logs.Say(slog.LevelInfo, "server: "+kind+" "+what, about...)
}

// tells is told what the supervision says to the windows: an event it made itself is worth a
// line. The notifications the devices send are in the journal and are the devices' to say,
// thousands at a time.
func (s *Server) tells(name string, data ...any) {
	if name == "event:new" && len(data) == 1 {
		if e, ok := data[0].(events.Event); ok {
			level := slog.LevelInfo
			switch severity := events.ParseSeverity(e.Severity); {
			case e.Category == events.CategoryTrap:
				level = slog.LevelDebug
			case e.State != events.StateResolved && severity >= events.SevMajor:
				level = slog.LevelWarn
			}
			logs.Say(level, "event: "+e.Kind, "severity", e.Severity, "device", e.Source, "session", e.SessionName, "summary", e.Summary, "event", e.ID)
		}
	}
	s.windows.Emit(name, data...)
}

// Log is what this server said of itself, the newest first, for an administrator who cannot
// read it where it is written.
func (g *guest) Log(q logs.Question) (team.LogNow, error) {
	s := g.v.s
	if s.log == nil {
		return team.LogNow{}, team.NotHere
	}
	q.Most = min(max(q.Most, 1), maxAsked)
	now := team.LogNow{Lines: s.log.Newest(q), Level: s.log.Level(), Kept: s.log.Kept(), Started: s.started}
	if s.forward != nil {
		state := s.forward.State()
		now.Forward = &state
	}
	return now, nil
}

// Stopping says why the server stops, before it does.
func (s *Server) Stopping(why string) {
	logs.Say(slog.LevelInfo, "server: stopping, "+why, "connected", strconv.Itoa(len(s.here())), "after", fmt.Sprint(time.Since(s.started).Round(time.Second)))
}
