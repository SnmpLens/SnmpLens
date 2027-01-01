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
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/ntp"
)

// The Network tab's Time: what time the devices chosen say it is, how far that is
// from this computer's clock, and who each has it from (design/clocks.md). Read
// when asked, and kept nowhere. This window's alone.

type clocksPage struct {
	reads[clocks.Clock]

	// most is how far a clock may be before it is said to be off, by clockLimits.
	kinds kit.Choice
	most  kit.Select
	// against is what they are compared with: the computer that reads them, or one of the
	// time servers the settings refer to.
	against   kit.Select
	reference clockReference

	table   kit.Table
	made    clocksMade
	found   clocksFound
	version int

	// open is the device whose details are beside the table, "" for none, and at the
	// one the table's cursor was last seen on.
	open  string
	at    string
	close widget.Clickable
	// watchSet leads to where the time servers are set to be watched.
	watchSet widget.Clickable
	pane     widget.List
	side     edged
	// asks lead from the servers of the clock open to the analysis of each.
	asks []widget.Clickable
}

// What the page lists, in the order of its choice.
const (
	clocksAll = iota
	clocksOff
	clocksAdrift
	clocksSilent
	clocksKinds
)

// clockLimits are the differences to choose from: five seconds is what tells one
// line of a log from the next, five minutes what Kerberos allows.
var clockLimits = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}

// clocksMade is what the rows shown were found from.
type clocksMade struct {
	changed int
	only    string
	kind    int
	most    int
	against int
}

// clockReference is a time server the devices are compared with, as the computer that reads
// them found it.
type clockReference struct {
	server string
	at     time.Time
	asking bool
	failed string
	best   *ntp.Exchange
	// asked numbers the times it was, for the rows to be made again.
	asked int
}

// referenceEvery is how old what a server said may be while devices are read.
const referenceEvery = time.Minute

// clocksFound is what the page shows.
type clocksFound struct {
	rows   []*readOf[clocks.Clock]
	counts [clocksKinds]int
	// This computer is by behind of the devices, when it is the one that is wrong.
	mine bool
	by   time.Duration
	of   int
}

func (p *clocksPage) limit() time.Duration { return clockLimits[p.most.Selected] }

func (p *clocksPage) prepare() {
	if p.ensure() {
		p.most.Selected = 1
	}
}

// readClock is ReadClock as the devices are read: there are no rows to count.
func (u *ui) readClock(ctx context.Context, device string, _ func(int)) (*clocks.Clock, error) {
	return u.app.ReadClock(ctx, device)
}

// clockRows is how much a device said of its clock, 0 for nothing.
func clockRows(c *clocks.Clock) int {
	if c.Date == nil && !c.Told {
		return 0
	}
	return 1
}

func (u *ui) clocksUpdate(gtx C, book *app.TargetBook) {
	p := &u.network.clocks
	p.prepare()
	p.update(gtx, u, book, u.readClock, clockRows)
	if p.watchSet.Clicked(gtx) {
		u.openSection("general")
		u.settings.toward = towardReferences
	}
	p.kinds.Update(gtx)
	p.most.Update(gtx, len(clockLimits))
	u.referenceUpdate(gtx)
	if p.close.Clicked(gtx) {
		p.open = ""
		p.table.Select()
	}
	p.table.Update(gtx)
	// The details follow the row pressed or reached with the arrows.
	if c := p.table.Cursor(); c >= 0 && c < len(p.found.rows) && p.found.rows[c].device != p.at {
		p.at = p.found.rows[c].device
		p.open = p.at
	} else if c < 0 {
		p.at = ""
	}
	p.look()
	if d := p.opened(); d != nil {
		for i := range min(len(p.asks), len(d.table.Servers)) {
			if p.asks[i].Clicked(gtx) {
				u.analyseTime(d.table.Servers[i].Server.String())
			}
		}
	}
	if p.csv.Clicked(gtx) {
		u.saveClocks()
	}
}

// look finds the rows to show, when what they come from changed.
func (p *clocksPage) look() {
	now := clocksMade{changed: p.changed, only: p.only, kind: p.kinds.Selected, most: p.most.Selected, against: p.reference.asked}
	if now == p.made {
		return
	}
	p.made = now
	var f clocksFound
	for _, d := range p.shown() {
		d = p.compared(d)
		for k := range f.counts {
			if ofClocks(d, k, p.limit()) {
				f.counts[k]++
			}
		}
		if ofClocks(d, now.kind, p.limit()) {
			f.rows = append(f.rows, d)
		}
	}
	// Whose clock is wrong is told from all that were read, not from those shown.
	if p.reference.best != nil {
		p.found = f // it is said against the reference instead
		p.version++
		return
	}
	all := make([]*clocks.Clock, len(p.devices))
	for i, d := range p.devices {
		all[i] = d.table
	}
	f.by, f.of, f.mine = clocks.ItIsYou(all, p.limit())
	p.found = f
	p.version++
}

// ofClocks says whether a device is among those of a choice.
func ofClocks(d *readOf[clocks.Clock], kind int, most time.Duration) bool {
	switch c := d.table; kind {
	case clocksOff:
		return c != nil && c.Date.Off(most)
	case clocksAdrift:
		return c != nil && c.State == layers.ClockAdrift
	case clocksSilent:
		return !d.reading && (c == nil || c.Date == nil)
	}
	return true
}

// opened is the device whose details are shown, nil when it was read of nothing.
func (p *clocksPage) opened() *readOf[clocks.Clock] {
	for _, d := range p.devices {
		if d.device == p.open && d.table != nil {
			return p.compared(d)
		}
	}
	return nil
}

// compared is a device against the reference there is, itself without one.
func (p *clocksPage) compared(d *readOf[clocks.Clock]) *readOf[clocks.Clock] {
	r := p.reference.best
	if r == nil || d.table == nil {
		return d
	}
	out := *d
	out.table = d.table.Against(r.Offset, r.Delay/2)
	return &out
}

// referenceUpdate asks the server chosen the time, from the computer that reads the
// devices, since it is that one's clock they were compared with: when it is chosen, and
// again when devices are read a while after.
func (u *ui) referenceUpdate(gtx C) {
	p := &u.network.clocks
	refs, r := u.network.refs.TimeServers(), &p.reference
	p.against.Update(gtx, len(refs)+1)
	server := ""
	if p.against.Selected > 0 && p.against.Selected <= len(refs) {
		server = refs[p.against.Selected-1]
	}
	if server == r.server && (server == "" || r.asking || p.left == 0 || gtx.Now.Sub(r.at) < referenceEvery) {
		return
	}
	*r = clockReference{server: server, at: gtx.Now, asking: server != "", asked: r.asked + 1}
	if server == "" {
		return
	}
	tools, asked := u.app.NetTools(false), r.asked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rep, err := tools.AskTime(ctx, ntp.Request{Server: server, Readings: 4, Quick: true}, func(ntp.Report) {})
		u.m.post(func() {
			if r.asked != asked {
				return
			}
			r.asking = false
			r.asked++
			switch best := rep.Best(); {
			case err != nil:
				r.failed = u.reason(err)
			case best == nil || !best.Answer.Set():
				r.failed = u.tr.T("native.clocks.referenceSilent")
			default:
				r.best = best
			}
		})
	}()
}

// deviceTime is a time as the device gave it, in its own zone and never in this
// computer's.
func deviceTime(d *clocks.Date) string {
	if !d.Zone {
		return d.At.Format("2006-01-02 15:04:05")
	}
	return d.At.Format("2006-01-02 15:04:05 -07:00")
}

// apartText is how far a clock is, or that it is no further than can be told.
func apartText(d *clocks.Date) string {
	if !d.Off(0) {
		return "< " + strconv.Itoa(int((d.Within+time.Second-1)/time.Second)) + "s"
	}
	sign := "+"
	if d.Apart < 0 {
		sign = "-"
	}
	return sign + duration(float64(d.Apart.Round(time.Second))/float64(10*time.Millisecond))
}

// offsetText is what a device measures of its server, in a unit that shows it.
func offsetText(d time.Duration) string {
	sign, d := "+", d
	if d < 0 {
		sign, d = "-", -d
	}
	switch {
	case d >= time.Second:
		return sign + strconv.FormatFloat(d.Seconds(), 'f', 3, 64) + " s"
	case d >= time.Millisecond:
		return sign + strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 1, 64) + " ms"
	}
	return sign + strconv.FormatInt(d.Microseconds(), 10) + " µs"
}

var clockStateNames = map[layers.Clock]string{layers.ClockSet: "set", layers.ClockAdrift: "adrift"}

// saveClocks writes the rows shown as CSV, in the order they are shown, with
// nothing where the device says nothing.
func (u *ui) saveClocks() {
	p := &u.network.clocks
	seconds := func(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', 3, 64) }
	lines := []string{"device,label,deviceTime,timeZone,object,difference(s),within(s),clock,follows,stratum,servers,readAt,error"}
	for _, i := range p.table.Rows() {
		if i >= len(p.found.rows) {
			continue
		}
		d := p.found.rows[i]
		cells := make([]string, 13)
		cells[0], cells[1], cells[12] = d.device, p.labels[d.device], d.failed
		if c := d.table; c != nil {
			cells[11] = d.at.Format(time.RFC3339)
			if c.Date != nil {
				cells[4] = c.Date.From.String()
				if cells[2], cells[3] = c.Date.At.Format("2006-01-02T15:04:05"), "unknown"; c.Date.Zone {
					cells[2], cells[3] = c.Date.At.Format("2006-01-02T15:04:05-07:00"), "given"
					cells[5], cells[6] = seconds(c.Date.Apart), seconds(c.Date.Within)
				}
			}
			cells[7] = clockStateNames[c.State]
			if s := c.Follows(); s != nil {
				cells[8] = s.Server.String()
			}
			if c.Stratum > 0 {
				cells[9] = strconv.Itoa(c.Stratum)
			}
			servers := make([]string, len(c.Servers))
			for j, s := range c.Servers {
				servers[j] = s.Server.String()
			}
			cells[10] = strings.Join(servers, " ")
		}
		lines = append(lines, csvRow(cells...))
	}
	u.saveExport(export{name: "clocks-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

// clocksWithout are the devices read that gave no time, and those that gave one
// with no zone.
func (p *clocksPage) without() (none, nowhere []string) {
	for _, d := range p.shown() {
		switch {
		case d.table == nil || d.reading:
		case d.table.Date == nil:
			none = append(none, d.device)
		case !d.table.Date.Zone:
			nowhere = append(nowhere, d.device)
		}
	}
	return slices.Clip(none), slices.Clip(nowhere)
}
