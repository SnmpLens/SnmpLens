// Package snmpdiag says why a device does not answer SNMP, or what is wrong with how it
// does (design/advanced-tools.md): the way there, the SNMPv3 engine, each version with the
// identifiers given, what those open, and how large an answer comes back.
//
// Each question is asked apart, so that one that fails says nothing of the others, and none
// is asked with anything but the identifiers given: a guess is an attack on the device of
// somebody else, and a wrong one is written in its log. Nothing is ever written to a device.
package snmpdiag

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/snmp"
)

// Port is where an agent answers when nothing else is said.
const Port = 161

// Request is a device, and whom to ask it as.
type Request struct {
	Target string // an address or a name, and the port it names wins
	Port   int
	// Wait is how long SnmpLens waits for this device, and Walk how many values it asks for
	// in one request of a walk.
	Wait time.Duration
	Walk int
	// Whose and Name say whose the identifiers are, for the report alone.
	Whose, Name string
	// Version is the one the identifiers are for: a community for v1 and v2c, a user for v3.
	Version   string
	Community string
	V3        snmp.V3Params
	// Disabled are the versions that are off: none is asked, not even who the SNMPv3
	// engine is, which takes no identifiers.
	Disabled snmp.Versions
}

// ways are the versions a device can be asked in with these identifiers, and off those
// that are not because they are switched off.
func (q Request) ways() (ways, off []string) {
	all := []string{"v1", "v2c"}
	if q.Version == "v3" {
		all = []string{"v3"}
	}
	for _, v := range all {
		if q.Disabled.Has(v) {
			off = append(off, v)
		} else {
			ways = append(ways, v)
		}
	}
	return ways, off
}

// The bounds of what is waited for. Three times the longest is how late an answer may come
// and still be seen, which is what tells a slow device from a silent one.
const (
	usualWait = 2 * time.Second
	leastWait = 100 * time.Millisecond
	mostWait  = 3 * time.Second
	timings   = 10
)

// echo sends a few echoes: a test has its own, since not every computer may send one.
var echo = func(ctx context.Context, address string, wait time.Duration) Echo {
	var e Echo
	var sum float64
	_, err := network.PingLive(ctx, network.PingOptions{Target: address, Count: 3, Interval: network.MinPingInterval, Timeout: max(wait, time.Second), Size: network.DefaultPingSize}, func(r network.PingReply) {
		if r.Status == network.PingFailed {
			e.Err = r.Err
			return
		}
		if e.Sent++; r.Answered() {
			e.Back++
			sum += r.RttMs
		}
	})
	if e.Back > 0 {
		e.AvgMs = sum / float64(e.Back)
	}
	if e.Sent > 0 {
		e.Err = ""
	} else if err != nil {
		e.Err = err.Error()
	}
	return e
}

// ErrBrowser is what the browser demo answers of a device that is not in the page: the
// simulated ones are, on the network Go makes up there.
var ErrBrowser = errors.New("a device is asked over the network of the computer it runs on, which a web page has no access to: download SnmpLens to ask yours, or ask a simulated one")

// diagnosis is one under way.
type diagnosis struct {
	Request
	to   netip.AddrPort
	wait time.Duration
	left atomic.Int32

	mu     sync.Mutex
	report Report
	said   func(Report)

	level  gosnmp.SnmpV3MsgFlags
	user   *gosnmp.UsmSecurityParameters
	engine clock
}

// Diagnose asks a device all there is to ask. said is given the report each time there is
// more in it. One that is stopped ends with what it has and no error.
func Diagnose(ctx context.Context, q Request, said func(Report)) (Report, error) {
	host, port := netaddr.SplitTarget(q.Target, q.Port)
	if port == 0 {
		port = Port
	}
	if err := netaddr.ValidTarget(host); err != nil {
		return Report{}, err
	}
	ways, off := q.ways()
	if len(ways) == 0 {
		return Report{}, snmp.VersionDisabled{Version: q.Version}
	}
	if q.Version != "v3" && q.Disabled.Has("v3") {
		off = append(off, "v3")
	}
	if port < 1 || port > 65535 {
		return Report{}, fmt.Errorf("%d is not a port", port)
	}
	if a, err := netip.ParseAddr(host); runtime.GOOS == "js" && (err != nil || !a.IsLoopback()) {
		return Report{}, ErrBrowser
	}
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return Report{}, err
	}
	if len(found) == 0 {
		return Report{}, fmt.Errorf("%s has no address", host)
	}
	d := &diagnosis{Request: q, to: netip.AddrPortFrom(found[0].Unmap(), uint16(port)), said: said, wait: q.Wait}
	if d.wait == 0 {
		d.wait = usualWait
	}
	d.report = Report{Target: q.Target, Address: d.to.Addr().String(), Port: port, At: time.Now(), WaitMs: ms(d.wait), Walk: q.Walk,
		As: As{Whose: q.Whose, Name: q.Name, Version: q.Version}, Off: off}
	for _, a := range found {
		if s := a.Unmap().String(); !slices.Contains(d.report.Addresses, s) {
			d.report.Addresses = append(d.report.Addresses, s)
		}
	}
	d.wait = min(max(d.wait, leastWait), mostWait)
	d.left.Store(MaxAsked)
	if err := d.whom(); err != nil {
		return Report{}, err
	}
	if c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(d.to)); err == nil {
		d.report.From = c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap().WithZone("").String()
		_ = c.Close()
	}
	d.run(ctx)
	d.add(func(r *Report) { r.Done = ctx.Err() == nil })
	return d.report, nil
}

// whom reads the identifiers. What is missing of a user is said in the report, where the
// rest is worth having all the same.
func (d *diagnosis) whom() error {
	as := &d.report.As
	switch d.Version {
	case "v1", "v2c":
		if d.Community == "" {
			d.report.Unusable = "community"
		}
		return nil
	case "v3":
	default:
		return fmt.Errorf("%q is not a version of SNMP", d.Version)
	}
	var err error
	if d.user, d.level, err = snmp.SecurityOf(d.V3); err != nil {
		return err
	}
	as.Level = d.V3.SecLevel
	if d.level&gosnmp.AuthNoPriv != 0 {
		as.Auth = d.V3.AuthProto
	}
	if d.level == gosnmp.AuthPriv {
		as.Priv = d.V3.PrivProto
	}
	switch {
	case d.V3.User == "":
		d.report.Unusable = "user"
	case d.level&gosnmp.AuthNoPriv != 0 && d.user.AuthenticationProtocol <= gosnmp.NoAuth, d.level == gosnmp.AuthPriv && d.user.PrivacyProtocol <= gosnmp.NoPriv:
		d.report.Unusable = "protocol"
	case d.level&gosnmp.AuthNoPriv != 0 && d.V3.AuthPass == "":
		d.report.Unusable = "authPass"
	case d.level == gosnmp.AuthPriv && d.V3.PrivPass == "":
		d.report.Unusable = "privPass"
	}
	return nil
}

// add puts something in the report and gives it out. What is given out is left alone from
// then on: a list is only ever added to at its end, and the rest is put there whole.
func (d *diagnosis) add(put func(*Report)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	put(&d.report)
	d.report.Asked = MaxAsked - int(max(d.left.Load(), 0))
	d.report.Findings = d.report.judge()
	if d.said != nil {
		d.said(d.report)
	}
}

func (d *diagnosis) run(ctx context.Context) {
	var all sync.WaitGroup
	both := func(do func()) {
		all.Add(1)
		go func() { defer all.Done(); do() }()
	}
	both(func() {
		if e := echo(ctx, d.to.Addr().String(), d.wait); ctx.Err() == nil {
			d.add(func(r *Report) { r.Echo = &e })
		}
	})
	if !d.Disabled.Has("v3") {
		both(func() { d.discover(ctx) })
	}
	communities := map[string]*voice{}
	if d.Version != "v3" && d.report.Unusable == "" {
		ways, _ := d.ways()
		for _, version := range ways {
			v := &voice{version: map[string]gosnmp.SnmpVersion{"v1": gosnmp.Version1, "v2c": gosnmp.Version2c}[version], community: d.Community}
			communities[version] = v
			both(func() {
				t, _ := d.try(ctx, v, how{tries: 3, wait: d.wait})
				t.Version = version
				d.tried(ctx, func(r *Report) *[]Try { return &r.Versions }, t)
			})
		}
	}
	all.Wait()
	if ctx.Err() != nil {
		return
	}
	var v *voice
	if d.Version == "v3" {
		v = d.asUser(ctx)
	} else if spoken := d.report.Spoken(); spoken != nil {
		v = communities[spoken.Version]
	}
	if v == nil || ctx.Err() != nil {
		return
	}
	d.with(ctx, v)
}

// tried adds what came of a way to ask, kept in the order of the versions whichever
// answered first.
func (d *diagnosis) tried(ctx context.Context, list func(*Report) *[]Try, t Try) {
	if ctx.Err() != nil || t.State == Stopped {
		return
	}
	d.add(func(r *Report) {
		l := list(r)
		*l = append(slices.Clone(*l), t)
		slices.SortStableFunc(*l, func(a, b Try) int { return strings.Compare(a.Version, b.Version) })
	})
}

// ask opens a line for one question.
func (d *diagnosis) ask(ctx context.Context, h how, write func() (uint32, []byte, error)) reply {
	l, err := newLine(d.to, &d.left)
	if err != nil {
		if noWay(err) {
			return reply{state: Unreachable, err: err.Error()}
		}
		return reply{state: Failed, err: err.Error()}
	}
	defer l.close()
	return l.ask(ctx, h, write)
}

// elsewhere is where an answer came from, "" when it is from where it was asked.
func (d *diagnosis) elsewhere(r reply) string {
	switch from := netip.AddrPortFrom(r.from.Addr().WithZone(""), r.from.Port()); {
	case r.state != Answered || from == netip.AddrPortFrom(d.to.Addr().WithZone(""), d.to.Port()):
		return ""
	case from.Addr() == d.to.Addr().WithZone(""):
		return from.String() // the same, by another port
	default:
		return from.Addr().String()
	}
}

// discover asks the SNMPv3 engine who it is, which takes no identifiers.
func (d *diagnosis) discover(ctx context.Context) {
	got := d.ask(ctx, how{tries: 3, wait: d.wait}, discovery)
	if got.state == Stopped {
		return
	}
	e := Engine{State: got.state, Err: got.err}
	if got.state == Answered {
		h := got.head
		if h.engine == "" {
			// What came is an answer, of something that is no engine.
			e.State, e.Err = Denied, errMalformed.Error()
		} else {
			d.engine = clock{id: h.engine, boots: uint32(h.boots), secs: uint32(h.secs), at: time.Now()}
		}
		e.TookMs, e.From = ms(got.took), d.elsewhere(got)
		e.Boots, e.UpSec, e.Takes = h.boots, h.secs, h.maxSize
		e.ID, e.Vendor, e.Holds = engineID([]byte(h.engine))
	}
	d.add(func(r *Report) { r.Engine = &e })
}

// engineID reads an engine's (RFC 3411, SnmpEngineID): in hexadecimal, whose number it
// starts with, and what the rest was made from.
func engineID(id []byte) (text, vendor, holds string) {
	id = id[:min(len(id), 32)]
	text = hex.EncodeToString(id)
	if len(id) < 5 {
		return text, "", ""
	}
	n := uint32(id[0])<<24 | uint32(id[1])<<16 | uint32(id[2])<<8 | uint32(id[3])
	vendor = enterprise.Name(n &^ (1 << 31))
	if n&(1<<31) == 0 {
		return text, vendor, ""
	}
	switch rest := id[5:]; {
	case id[4] == 1 && len(rest) == 4, id[4] == 2 && len(rest) == 16:
		a, _ := netip.AddrFromSlice(rest)
		holds = a.String()
	case id[4] == 3 && len(rest) == 6:
		holds = net.HardwareAddr(rest).String()
	case id[4] == 4:
		holds = plain(string(rest), 32)
	}
	return text, vendor, holds
}

// plain is a text a device wrote, on one line and without what would move the rest.
func plain(s string, most int) string {
	s = strings.ToValidUTF8(s, "?")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > most {
		s = string([]rune(s)[:most]) + "…"
	}
	return s
}

// upTime is what is asked to know whether a device takes who is asking: every agent has it,
// and it is small.
const upTime = ".1.3.6.1.2.1.1.3.0"

// try asks one small question a way, and says what came of it.
func (d *diagnosis) try(ctx context.Context, v *voice, h how) (Try, reply) {
	got, p := d.put(ctx, v, get(upTime), h)
	t := Try{State: got.state, Err: got.err, TookMs: ms(got.took), From: d.elsewhere(got)}
	if got.state != Answered {
		return t, got
	}
	if why := refusal(got.head, p); why != "" {
		t.State, t.Why = Denied, why
		if why != WhyOdd {
			t.Err = "" // a Report is not signed, which is what gosnmp has to say of it
		}
	} else if p == nil {
		t.State, t.Why = Denied, WhyOdd
		if v.version == gosnmp.Version3 && v.level&gosnmp.AuthNoPriv != 0 {
			t.Why = WhyForged
		}
	} else {
		t.Empty = len(p.Variables) == 0 || none(p.Variables[0])
	}
	return t, got
}

// put asks a question and opens what came: nil when it cannot be.
func (d *diagnosis) put(ctx context.Context, v *voice, q question, h how) (reply, *gosnmp.SnmpPacket) {
	got := d.ask(ctx, h, func() (uint32, []byte, error) { return v.message(q) })
	if got.state != Answered {
		return got, nil
	}
	p, err := v.open(got.msg)
	if err != nil {
		got.err = err.Error()
		return got, nil
	}
	return got, p
}

// reports is what each object a Report has counts (RFC 3414, 3412 and 3413).
var reports = map[string]string{
	"1.3.6.1.6.3.15.1.1.1.0": WhyLevel,
	"1.3.6.1.6.3.15.1.1.2.0": WhyWindow,
	"1.3.6.1.6.3.15.1.1.3.0": WhyUser,
	"1.3.6.1.6.3.15.1.1.4.0": WhyEngine,
	"1.3.6.1.6.3.15.1.1.5.0": WhyDigest,
	"1.3.6.1.6.3.15.1.1.6.0": WhyCrypt,
	"1.3.6.1.6.3.11.2.1.3.0": WhyContext, // no application for that engine's context
	"1.3.6.1.6.3.12.1.4.0":   WhyContext,
	"1.3.6.1.6.3.12.1.5.0":   WhyContext,
}

// refusal is why the device refuses, "" when it does not.
func refusal(h header, p *gosnmp.SnmpPacket) string {
	first := h.first
	switch {
	case h.pdu == pduReport:
	case p != nil && p.PDUType == gosnmp.Report && len(p.Variables) > 0:
		first = strings.TrimPrefix(p.Variables[0].Name, ".")
	case p != nil && (p.Error == gosnmp.AuthorizationError || p.Error == gosnmp.NoAccess):
		return WhyAccess
	default:
		return ""
	}
	if why := reports[first]; why != "" {
		return why
	}
	return WhyOdd
}
