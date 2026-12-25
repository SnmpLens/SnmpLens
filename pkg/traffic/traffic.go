// Package traffic works out what goes through each port of a device, between
// two readings of its interface tables (IF-MIB, RFC 2863): bits per second, the
// share of the port's speed that is, and the share of its packets in error.
//
// It is pure: Columns says what to read, Read makes a Reading of the rows, and
// Between compares two. The reading is internal/app's.
//
// In and out are never added up: a port in full duplex has its speed both ways.
// What is not known is nil and never 0: a port whose speed the device does not
// give has a rate and no share of a speed, and a first reading has neither.
package traffic

import (
	"fmt"
	"slices"
	"time"

	"SnmpLens/pkg/monitor"
)

const (
	ifEntry  = "1.3.6.1.2.1.2.2.1."
	ifXEntry = "1.3.6.1.2.1.31.1.1.1."

	ifDescr       = ifEntry + "2"
	ifSpeed       = ifEntry + "5"
	ifAdminStatus = ifEntry + "7"
	ifOperStatus  = ifEntry + "8"
	ifInDiscards  = ifEntry + "13"
	ifInErrors    = ifEntry + "14"
	ifOutDiscards = ifEntry + "19"
	ifOutErrors   = ifEntry + "20"
	ifName        = ifXEntry + "1"
	ifHighSpeed   = ifXEntry + "15"
	ifAlias       = ifXEntry + "18"
)

// counters are the columns of one direction: the octets, and the packets
// delivered, whose sum with the errors is every packet.
type counters struct {
	octets  string
	packets []string
}

// The counters of 64 bits, and those of 32 for a device without them. ifTable
// counts what is not unicast in one column, which RFC 2863 deprecates and which
// is all an old device has.
var (
	wideIn    = counters{ifXEntry + "6", []string{ifXEntry + "7", ifXEntry + "8", ifXEntry + "9"}}
	wideOut   = counters{ifXEntry + "10", []string{ifXEntry + "11", ifXEntry + "12", ifXEntry + "13"}}
	narrowIn  = counters{ifEntry + "10", []string{ifEntry + "11", ifEntry + "12"}}
	narrowOut = counters{ifEntry + "16", []string{ifEntry + "17", ifEntry + "18"}}
)

func (c counters) columns() []string { return append([]string{c.octets}, c.packets...) }

// noSpeed is what ifSpeed holds when the speed does not fit it: ifHighSpeed is
// where it is then.
const noSpeed = 1<<32 - 1

// Cell is one value of a row: a number when Num is not nil, or text.
type Cell struct {
	Num  *float64
	Text string
}

// Row is one interface as it was read: its ifIndex, and a cell by column.
type Row struct {
	Index int
	Cells map[string]Cell
}

func (r Row) num(column string) (float64, bool) {
	if c := r.Cells[column]; c.Num != nil {
		return *c.Num, true
	}
	return 0, false
}

// Port is an interface at one instant.
type Port struct {
	Index       int
	Name, Alias string
	// Enabled is how it is configured (ifAdminStatus), Up whether it carries
	// anything (ifOperStatus).
	Enabled, Up bool
	// Speed is in bits per second, 0 when the device does not say; HighSpeed
	// says it came from ifHighSpeed, which a formula reads then.
	Speed     float64
	HighSpeed bool
	// Wide says its octets are counted on 64 bits.
	Wide bool

	in, out direction
}

// direction is the counters of one, nil where the device has none. counted are
// the columns packets is the sum of: a device need not have them all.
type direction struct {
	octets, errors, packets *float64
	counted                 []string
	// dropped are the packets thrown away though nothing was wrong with them:
	// there was no room left to keep them until their turn.
	dropped *float64
}

// Reading is every port of a device at one instant.
type Reading struct {
	At    time.Time
	Ports []Port
	// More says the device has more ports than were read.
	More bool
	// again says the next reading has to read every column: a port appeared,
	// or its number is another port's since the device restarted.
	again bool
}

// Columns are the columns to read after before, nil for the first time. What
// does not change, or that no port has, is read once.
func Columns(before *Reading) []string {
	wide := append(wideIn.columns(), wideOut.columns()...)
	narrow := append(narrowIn.columns(), narrowOut.columns()...)
	always := []string{ifAdminStatus, ifOperStatus, ifInErrors, ifOutErrors, ifHighSpeed, ifSpeed}
	if before == nil || before.again {
		return slices.Concat([]string{ifName, ifDescr, ifAlias}, always, wide, narrow)
	}
	// The name every time: it is how a port that took another's number is seen.
	out := append([]string{ifName, ifDescr}, always...)
	if slices.ContainsFunc(before.Ports, func(p Port) bool { return p.Wide }) {
		out = append(out, wide...)
	}
	if slices.ContainsFunc(before.Ports, func(p Port) bool { return !p.Wide }) {
		out = append(out, narrow...)
	}
	return out
}

// OctetColumns are the columns that say how much goes through a port and how
// much it throws away, for whoever asks many devices for a port or two: those
// Columns gives, without the packets, the errors and the states.
func OctetColumns(before *Reading) []string {
	wide, narrow := []string{wideIn.octets, wideOut.octets}, []string{narrowIn.octets, narrowOut.octets}
	always := []string{ifName, ifHighSpeed, ifSpeed, ifInDiscards, ifOutDiscards}
	if before == nil || before.again {
		return slices.Concat(always, wide, narrow)
	}
	if slices.ContainsFunc(before.Ports, func(p Port) bool { return p.Wide }) {
		always = append(always, wide...)
	}
	if slices.ContainsFunc(before.Ports, func(p Port) bool { return !p.Wide }) {
		always = append(always, narrow...)
	}
	return always
}

// Counted says that a port's octets were read, one way at least.
func (p Port) Counted() bool { return p.in.octets != nil || p.out.octets != nil }

// Read makes a reading of the rows read at at, the columns being those
// Columns(before) gave.
func Read(rows []Row, at time.Time, before *Reading) *Reading {
	r := &Reading{At: at}
	whole := before == nil || before.again
	for _, row := range rows {
		p := Port{Index: row.Index, Name: row.Cells[ifName].Text, Alias: row.Cells[ifAlias].Text}
		if p.Name == "" {
			p.Name = row.Cells[ifDescr].Text
		}
		if p.Name == "" {
			p.Name = fmt.Sprint(row.Index)
		}
		if !whole {
			if old, ok := before.port(p); ok {
				p.Alias = old.Alias
			} else {
				r.again = true
			}
		}
		admin, known := row.num(ifAdminStatus)
		p.Enabled = !known || admin == 1
		oper, _ := row.num(ifOperStatus)
		p.Up = oper == 1
		if mbps, _ := row.num(ifHighSpeed); mbps > 0 {
			p.Speed, p.HighSpeed = mbps*1e6, true
		} else if bps, _ := row.num(ifSpeed); bps > 0 && bps < noSpeed {
			p.Speed = bps
		}
		in, out := narrowIn, narrowOut
		if _, p.Wide = row.num(wideIn.octets); p.Wide {
			in, out = wideIn, wideOut
		}
		p.in, p.out = row.direction(in, ifInErrors, ifInDiscards), row.direction(out, ifOutErrors, ifOutDiscards)
		r.Ports = append(r.Ports, p)
	}
	slices.SortStableFunc(r.Ports, func(a, b Port) int { return a.Index - b.Index })
	return r
}

func (r Row) direction(c counters, errors, discards string) direction {
	var d direction
	if v, ok := r.num(c.octets); ok {
		d.octets = &v
	}
	if v, ok := r.num(errors); ok {
		d.errors = &v
	}
	if v, ok := r.num(discards); ok {
		d.dropped = &v
	}
	total := 0.0
	for _, col := range c.packets {
		if v, ok := r.num(col); ok {
			total += v
			d.counted = append(d.counted, col)
		}
	}
	if len(d.counted) > 0 {
		d.packets = &total
	}
	return d
}

// port is the same port in r: its number, and its name, since a device that
// restarts may give a number to another.
func (r *Reading) port(p Port) (Port, bool) {
	i, ok := slices.BinarySearchFunc(r.Ports, p.Index, func(q Port, index int) int { return q.Index - index })
	if !ok || r.Ports[i].Name != p.Name {
		return Port{}, false
	}
	return r.Ports[i], true
}

// Flow is what goes one way through a port. Nil is not known.
type Flow struct {
	// Bits are per second; Use is their share of the port's speed and Errors
	// the share of the packets in error, both in percent.
	Bits, Use, Errors *float64
	// Dropped are the packets thrown away per second for want of room: a link
	// drops them while its average is far from its speed, when it is full for
	// an instant.
	Dropped *float64
}

// Rate is a port and what went through it between two readings.
type Rate struct {
	Port
	In, Out Flow
	// TooFast says its 32-bit counters may have gone round more than once
	// between the two, so that nothing can be said of what they counted.
	TooFast bool
}

// Between is what went through each port of now since before, nil when there is
// none yet.
func Between(before, now *Reading) []Rate {
	if now == nil {
		return nil
	}
	rates := make([]Rate, len(now.Ports))
	for i, p := range now.Ports {
		rates[i].Port = p
		if before == nil {
			continue
		}
		old, ok := before.port(p)
		dt, elapsed := monitor.ElapsedSeconds(before.At, now.At)
		if !ok || !elapsed || old.Wide != p.Wide {
			continue
		}
		if rates[i].TooFast = !p.Follows(time.Duration(dt * float64(time.Second) / 2)); rates[i].TooFast {
			continue
		}
		rates[i].In, rates[i].Out = p.flow(old.in, p.in, dt), p.flow(old.out, p.out, dt)
	}
	return rates
}

func (p Port) flow(old, now direction, dt float64) Flow {
	var f Flow
	kind := "Counter32"
	if p.Wide {
		kind = "Counter64"
	}
	if d := since(old.octets, now.octets, kind); d != nil {
		bits := *d * 8 / dt
		f.Bits = &bits
		if p.Speed > 0 {
			use := bits / p.Speed * 100
			f.Use = &use
		}
	}
	if d := since(old.dropped, now.dropped, "Counter32"); d != nil {
		per := *d / dt
		f.Dropped = &per
	}
	// The errors are counted on 32 bits whatever the port. The packets are the
	// sum of several counters, of which one going round is a gap.
	errors, packets := since(old.errors, now.errors, "Counter32"), since(old.packets, now.packets, "Counter64")
	if errors != nil && packets != nil {
		share := 0.0
		if *errors > 0 {
			share = *errors / (*errors + *packets) * 100
		}
		f.Errors = &share
	}
	return f
}

// since is what a counter counted between two readings, read as everywhere else
// in SnmpLens: once round is put right, and a restart is no figure.
func since(old, now *float64, kind string) *float64 {
	if old == nil || now == nil {
		return nil
	}
	d, ok := monitor.CorrectedDelta(*old, *now, kind)
	if !ok {
		return nil
	}
	return &d
}

// Follows says the port's counters can be read every interval at its full
// speed: 32 bits of octets go round in 34 s at 1 Gbit/s, and a counter is only
// known to have gone round once when it was read twice on the way.
func (p Port) Follows(interval time.Duration) bool {
	return p.Wide || p.Speed <= 0 || p.Speed/8*interval.Seconds() < monitor.Counter32Max/2
}

// The formulas (pkg/calc) that go on computing what the view shows, for a
// session: the same figures, from the same counters.

// UseFormula is the share of its speed the port uses one way, "" when its speed
// is not known.
func (p Port) UseFormula(out bool) string {
	switch {
	case p.Speed <= 0:
		return ""
	case p.HighSpeed:
		return fmt.Sprintf("%s / (%s.%d * 1000000) * 100", p.BitsFormula(out), ifHighSpeed, p.Index)
	}
	return fmt.Sprintf("%s / %s.%d * 100", p.BitsFormula(out), ifSpeed, p.Index)
}

// BitsFormula is its bits per second one way.
func (p Port) BitsFormula(out bool) string {
	return fmt.Sprintf("rate(%s.%d) * 8", p.columns(out).octets, p.Index)
}

// DroppedFormula is the packets it throws away per second one way, "" when it
// does not count them.
func (p Port) DroppedFormula(out bool) string {
	d, column := p.in, ifInDiscards
	if out {
		d, column = p.out, ifOutDiscards
	}
	if d.dropped == nil {
		return ""
	}
	return fmt.Sprintf("rate(%s.%d)", column, p.Index)
}

// ErrorsFormula is the share of its packets in error one way, "" when it does
// not count both.
func (p Port) ErrorsFormula(out bool) string {
	d, errors := p.in, ifInErrors
	if out {
		d, errors = p.out, ifOutErrors
	}
	if d.errors == nil || d.packets == nil {
		return ""
	}
	bad := fmt.Sprintf("delta(%s.%d)", errors, p.Index)
	all := bad
	for _, col := range d.counted {
		all += fmt.Sprintf(" + delta(%s.%d)", col, p.Index)
	}
	return fmt.Sprintf("%s / max(%s, 1) * 100", bad, all)
}

func (p Port) columns(out bool) counters {
	switch {
	case p.Wide && out:
		return wideOut
	case p.Wide:
		return wideIn
	case out:
		return narrowOut
	}
	return narrowIn
}
