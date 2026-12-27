package native

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/syslog"
)

// The syslog test (design/advanced-tools.md): lines sent to a collector, and what devices
// send heard here.

// syslogWays are the ways to a collector, as they are offered.
var syslogWays = []string{syslog.UDP, syslog.TCP, syslog.TLS}

// maxHeard is how many lines are kept, the newest.
const maxHeard = 2000

type syslogTool struct {
	init            bool
	to              widget.Editor
	offer, way, how kit.Select
	facility, level kit.Select
	lines, octets   widget.Editor
	host, name, ca  widget.Editor
	other           widget.Bool
	more            toolMore
	run             toolRun[syslog.TryReport]
	collectors      []string // the destinations of the alerts, once they were read

	// What is heard here.
	hearing    bool
	openHear   widget.Clickable
	port       widget.Editor
	hear, mute widget.Clickable
	clear      widget.Clickable
	stop       context.CancelFunc
	on         int // the port listened on, 0 for none
	gen        int
	heard      []syslogHeard
	next       int
	lost       int
	wrongOnly  widget.Bool

	table   kit.Table
	version int
	made    syslogMade
	rows    []syslogHeard
	wrong   int
	open    int
	at      int
	close   widget.Clickable
	pane    widget.List
	side    edged
}

// syslogHeard is a line heard, by a number of its own: two may be the same in all.
type syslogHeard struct {
	n int
	syslog.Heard
}

type syslogMade struct {
	version int
	wrong   bool
}

func (t *syslogTool) ensure(u *ui) {
	if t.init {
		return
	}
	t.init = true
	for _, ed := range []*widget.Editor{&t.to, &t.lines, &t.octets, &t.host, &t.name, &t.port} {
		ed.SingleLine, ed.Submit = true, true
	}
	t.facility.Selected, t.level.Selected = syslog.Local0, 6
	t.lines.SetText("1")
	t.port.SetText(strconv.Itoa(syslogPort))
	t.table.Follow(true)
	src := u.app
	go func() {
		// Without them the form is only a little less handy.
		sinks, err := src.NotifyListSinks()
		if err != nil {
			return
		}
		list := sinkCollectors(sinks)
		u.m.post(func() { t.collectors = list })
	}()
}

// sinkCollectors are the collectors the alerts go to.
func sinkCollectors(sinks []notify.SinkConfig) []string {
	var out []string
	for _, s := range sinks {
		if s.Kind != notify.SinkSyslog || s.Syslog.Address == "" {
			continue
		}
		c := syslog.Collector{Protocol: cmpOr(s.Syslog.Protocol, syslog.UDP), Address: s.Syslog.Address}
		if at := c.String(); !slices.Contains(out, at) {
			out = append(out, at)
		}
	}
	return out
}

func (t *syslogTool) running() bool { return t.run.cancel != nil || t.on != 0 }

func (t *syslogTool) take(u *ui, typed string) {
	t.ensure(u)
	t.to.SetText(typed)
}

func (t *syslogTool) update(u *ui, gtx C) {
	t.ensure(u)
	t.more.update(gtx)
	for _, s := range []struct {
		pick *kit.Select
		n    int
	}{{&t.way, len(syslogWays)}, {&t.how, 2}, {&t.facility, len(syslog.Facilities)}, {&t.level, len(syslog.Severities)}} {
		s.pick.Update(gtx, s.n)
	}
	offeredUpdate(gtx, &t.offer, &t.to, t.collectors)
	// An address that says which way it goes chooses it.
	if c, err := syslog.Parse(t.to.Text()); err == nil {
		t.way.Selected = slices.Index(syslogWays, c.Protocol)
		t.to.SetText(c.Address)
	}
	if t.run.wants(gtx, &t.to, &t.lines, &t.octets, &t.host, &t.name) {
		t.send(u)
	}
	toolExports(u, gtx, &t.run, t.sections(u), "syslog")

	if t.openHear.Clicked(gtx) {
		t.hearing = !t.hearing
	}
	if t.hear.Clicked(gtx) || submitted(gtx, &t.port) && t.on == 0 {
		t.listen(u)
	}
	if t.mute.Clicked(gtx) && t.stop != nil {
		t.stop()
	}
	if t.clear.Clicked(gtx) {
		t.heard, t.lost, t.open = nil, 0, 0
		t.version++
	}
	t.wrongOnly.Update(gtx)
	if t.close.Clicked(gtx) {
		t.open = 0
		t.table.Select()
	}
	t.table.Update(gtx)
	if c := t.table.Cursor(); c >= 0 && c < len(t.rows) && t.rows[c].n != t.at {
		t.at = t.rows[c].n
		t.open = t.at
	} else if c < 0 {
		t.at = 0
	}
	if now := (syslogMade{t.version, t.wrongOnly.Value}); now != t.made {
		t.made = now
		t.rows, t.wrong = nil, 0
		for _, h := range t.heard {
			bad := worst(h.Findings) >= finding.Warn
			if bad {
				t.wrong++
			}
			if bad || !t.wrongOnly.Value {
				t.rows = append(t.rows, h)
			}
		}
	}
}

func worst(list []finding.Finding) finding.Grade {
	w := finding.Good
	for _, f := range list {
		w = max(w, f.Grade)
	}
	return w
}

func (t *syslogTool) send(u *ui) {
	at := strings.TrimSpace(t.to.Text())
	if at == "" {
		u.m.tell(message{key: "native.syslog.missing"}, kit.StateBad)
		return
	}
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	lines, ok := u.numberTyped(&t.lines, 1, 1, syslog.MaxLines)
	if !ok {
		return
	}
	octets, ok := u.numberTyped(&t.octets, 0, 1, syslog.MaxOctets)
	if !ok {
		return
	}
	q := syslog.Try{To: syslog.Collector{Protocol: syslogWays[t.way.Selected], Address: at}.String(), Old: t.how.Selected == 1,
		Facility: t.facility.Selected, Severity: t.level.Selected, Host: strings.TrimSpace(t.host.Text()), Lines: lines, Octets: octets}
	if q.To = strings.TrimSpace(q.To); t.way.Selected == 2 {
		q.Name = strings.TrimSpace(t.name.Text())
		if t.other.Value {
			q.Authorities = strings.TrimSpace(t.ca.Text())
		}
	}
	begin(u, &t.run, func(ctx context.Context, tools app.NetTools, said func(syslog.TryReport)) (syslog.TryReport, error) {
		return tools.TrySyslog(ctx, q, said)
	})
}

// listen hears what is sent to a port of this computer, until it is stopped.
func (t *syslogTool) listen(u *ui) {
	port, ok := u.numberTyped(&t.port, syslogPort, 1, 65535)
	if !ok || t.on != 0 {
		return
	}
	l, err := syslog.Listen(port)
	if err != nil {
		u.m.tell(t.notOpened(port, err), kit.StateBad)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.gen++
	gen := t.gen
	t.stop, t.on, t.hearing = cancel, l.Port(), true
	go func() {
		l.Run(ctx, func(heard []syslog.Heard, lost int) {
			u.m.post(func() {
				if t.gen == gen {
					t.hears(heard, lost)
				}
			})
		})
		u.m.post(func() {
			if t.gen == gen {
				t.stop, t.on = nil, 0
			}
		})
	}()
}

func (t *syslogTool) hears(heard []syslog.Heard, lost int) {
	for _, h := range heard {
		t.next++
		t.heard = append(t.heard, syslogHeard{t.next, h})
	}
	t.lost += lost
	if more := len(t.heard) - maxHeard; more > 0 {
		t.heard = slices.Clone(t.heard[more:])
	}
	t.version++
}

func (t *syslogTool) notOpened(port int, err error) message {
	args := []any{"port", port}
	switch netaddr.BindCause(port, err) {
	case netaddr.BindTaken:
		return message{key: "native.syslog.taken", args: args}
	case netaddr.BindPrivileged:
		return message{key: "native.syslog.privileged", args: args}
	case netaddr.BindReserved:
		return message{key: "native.syslog.reserved", args: args}
	}
	return message{text: err.Error()}
}

// said is what an agent is told: a line is what a device wrote, so its findings are given
// and one line at most, the one chosen.
func (t *syslogTool) said(u *ui, s *screenSaid, about func(string), whole bool) {
	if r := t.run.report; r != nil {
		about(r.Collector)
		if whole {
			some(s, r.Findings, u.syslogText)
		}
	}
	if len(t.heard) == 0 {
		return
	}
	s.say("%d syslog lines heard on port %d of this computer, %d of them with something wrong", len(t.heard), t.on, t.wrong)
	if h := t.opened(); h != nil && whole {
		s.say("the line chosen, from %s: %s", h.From.Addr(), h.Text)
		some(s, h.Findings, u.syslogText)
	}
}

func (t *syslogTool) opened() *syslogHeard {
	for i := range t.rows {
		if t.rows[i].n == t.open {
			return &t.rows[i]
		}
	}
	return nil
}

// heardAt is when a line was received, to the hundredth.
func heardAt(t time.Time) string { return t.Local().Format("15:04:05.00") }
