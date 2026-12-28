package simulator

import (
	"fmt"
	"math"
	"net"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The IANAifType values the models use.
const (
	ifTypeOther            = 1
	ifTypeEthernet         = 6
	ifTypePPP              = 23
	ifTypeSoftwareLoopback = 24
	ifTypePropVirtual      = 53
	ifTypeIEEE80211        = 71
	ifTypeTunnel           = 131
	ifTypeLAG              = 161
	ifTypeBridge           = 209
)

// iface is one interface of a model: what IF-MIB says of it, and how busy it is.
type iface struct {
	index int
	// descr is ifDescr and name ifName: the long and the short form a Cisco
	// gives, "FastEthernet0/1" and "Fa0/1". A name not given is the descr.
	descr, name, alias string
	ifType, mtu        int
	speed              uint64 // bits per second
	mac                net.HardwareAddr
	adminDown, up      bool
	inRate, outRate    float64 // octets per second, while up
	errorRate          float64 // input errors per second, while up
	// cage is a port a module goes into, and either one that has a copper socket
	// beside it. fibre is what the cable in it is.
	cage, either, fibre bool
	// half is a link in half duplex.
	half bool
	// under are the interfaces an aggregate is made of, and into the aggregate one
	// is of, by ifIndex.
	under []int
	into  int
	// held is one whose file says when it is up: a cable plugged into it changes
	// nothing to that. plugged is one that has something in it, up or not.
	held, plugged bool
	// by are formulas its traffic follows, beside its rates: in, out and in error.
	// of is the device they are read from.
	by [3][]formulaAt
	of *liveShape
	// admin is the control that shuts it down (2) or opens it again (1), when its
	// file has one.
	admin func(motions [][]motion, to int) (key [2]int, v float64, ok bool)
}

// What an interface counts.
const (
	countIn = iota
	countOut
	countErrors
)

// counter is a count of the interface's traffic: share of what goes in or out of
// it, or of its errors, a second. One that is down adds nothing to it.
func (f iface) counter(what int, share float64, start uint64, s Swing, wide bool) Reading {
	up := f.up && !f.adminDown
	if up && len(f.by[what]) > 0 {
		return newRate(rateReading{of: f.of, sum: f.by[what], scale: share, fixed: f.rate(what), start: start, swing: s, wide: wide})
	}
	rate := 0.0
	if up {
		rate = f.rate(what) * share
	}
	if wide {
		return Counter64(rate, start, s)
	}
	return Counter(rate, start, s)
}

func (f iface) rate(what int) float64 { return [...]float64{f.inRate, f.outRate, f.errorRate}[what] }

// silent says that nothing is heard on it: its file has it down.
func (f iface) silent() bool { return f.held && (!f.up || f.adminDown) }

// counts says that something of the kind is counted on it.
func (f iface) counts(what int) bool { return f.rate(what) > 0 || len(f.by[what]) > 0 }

// adminStatus is ifAdminStatus of an interface whose file says how it is shut
// down: written to, it is (set.go).
type adminStatus struct {
	constant
	admin func(motions [][]motion, to int) (key [2]int, v float64, ok bool)
}

// ifName is the interface's short name: its description when it has none of
// its own.
func (f iface) ifName() string {
	if f.name != "" {
		return f.name
	}
	return f.descr
}

// addInterfaces adds IF-MIB whole: ifNumber, every column of ifTable and of
// ifXTable, ifStackTable and the last-change scalars. An interface that is down
// keeps the counts it made while it was up, and adds nothing to them.
//
// A 32-bit counter and its 64-bit twin are built from the same arguments, so
// they agree — ifInUcastPkts is ifHCInUcastPkts modulo 2^32 — and the packets
// follow the octets: about 900 octets a packet in, 700 out, a few in a hundred
// multicast or broadcast.
func addInterfaces(o *objects, seed uint64, ifs []iface) {
	swing := func(n uint64, depth float64, period time.Duration) Swing {
		return Swing{Depth: depth, Period: period, Seed: seed + n}
	}
	// A starting count drawn from the seed, so two devices' counters differ
	// and a busy 32-bit one wraps within minutes of the device starting.
	start := func(n uint64, base, spread float64) uint64 {
		return uint64(base + spread*unit(seed+1000+n))
	}
	zero := Const(uint32(0))
	o.add("1.3.6.1.2.1.2.1.0", gosnmp.Integer, Const(len(ifs)))
	for _, f := range ifs {
		col := func(n int) string { return fmt.Sprintf("1.3.6.1.2.1.2.2.1.%d.%d", n, f.index) }
		ext := func(n int) string { return fmt.Sprintf("1.3.6.1.2.1.31.1.1.1.%d.%d", n, f.index) }
		n := uint64(f.index) * 16
		admin, oper := 1, 2
		if f.adminDown {
			admin = 2
		}
		if f.up && !f.adminDown {
			oper = 1
		}
		// What is counted of the octets that go in or out, or of the errors: the same
		// arguments make a counter and its 64-bit twin.
		type counts struct {
			what  int
			share float64
			start uint64
			swing Swing
		}
		narrow := func(c counts) Reading { return f.counter(c.what, c.share, c.start, c.swing, false) }
		wide := func(c counts) Reading { return f.counter(c.what, c.share, c.start, c.swing, true) }
		inwards, outwards := swing(n, 0.6, 5*time.Minute), swing(n+1, 0.5, 7*time.Minute)
		wrong := swing(n+3, 0.9, 11*time.Minute)
		const inPkts, outPkts = 1.0 / 900, 1.0 / 700
		inOctets := counts{countIn, 1, start(n, 3.0e9, 1.0e9), inwards}
		outOctets := counts{countOut, 1, start(n+1, 1.0e9, 2.0e9), outwards}
		inUcast := counts{countIn, inPkts, start(n+2, 1e6, 1e7), inwards}
		outUcast := counts{countOut, outPkts, start(n+4, 1e6, 1e7), outwards}
		inMcast := counts{countIn, inPkts * 0.02, start(n+5, 1e4, 1e5), inwards}
		inBcast := counts{countIn, inPkts * 0.01, start(n+6, 1e4, 1e5), inwards}
		outMcast := counts{countOut, outPkts * 0.005, start(n+7, 1e4, 1e5), outwards}
		outBcast := counts{countOut, outPkts * 0.002, start(n+8, 1e4, 1e5), outwards}
		physical := f.ifType == ifTypeEthernet || f.ifType == ifTypeIEEE80211

		o.add(col(1), gosnmp.Integer, Const(f.index))
		o.add(col(2), gosnmp.OctetString, Const(f.descr))
		o.add(col(3), gosnmp.Integer, Const(f.ifType))
		o.add(col(4), gosnmp.Integer, Const(f.mtu))
		// ifSpeed stops at 2^32 - 1, which is why ifHighSpeed exists.
		o.add(col(5), gosnmp.Gauge32, Const(uint32(min(f.speed, math.MaxUint32))))
		o.add(col(6), gosnmp.OctetString, Const([]byte(f.mac)))
		if f.admin != nil {
			o.add(col(7), gosnmp.Integer, adminStatus{constant{admin}, f.admin})
		} else {
			o.add(col(7), gosnmp.Integer, Const(admin))
		}
		o.add(col(8), gosnmp.Integer, Const(oper))
		o.add(col(9), gosnmp.TimeTicks, zero)
		o.add(col(10), gosnmp.Counter32, narrow(inOctets))
		o.add(col(11), gosnmp.Counter32, narrow(inUcast))
		o.add(col(12), gosnmp.Counter32, narrow(counts{countIn, inPkts * 0.03, start(n+9, 2e4, 2e5), inwards}))
		o.add(col(13), gosnmp.Counter32, zero)
		o.add(col(14), gosnmp.Counter32, narrow(counts{countErrors, 1, start(n+3, 0, 40), wrong}))
		o.add(col(15), gosnmp.Counter32, narrow(counts{countIn, inPkts * 5e-4, start(n+10, 0, 1000), wrong}))
		o.add(col(16), gosnmp.Counter32, narrow(outOctets))
		o.add(col(17), gosnmp.Counter32, narrow(outUcast))
		o.add(col(18), gosnmp.Counter32, narrow(counts{countOut, outPkts * 0.007, start(n+11, 2e4, 2e5), outwards}))
		o.add(col(19), gosnmp.Counter32, zero)
		o.add(col(20), gosnmp.Counter32, zero)
		o.add(col(21), gosnmp.Gauge32, zero)
		o.add(col(22), gosnmp.ObjectIdentifier, Const(".0.0"))

		connector := 2
		if physical {
			connector = 1
		}
		o.add(ext(1), gosnmp.OctetString, Const(f.ifName()))
		o.add(ext(2), gosnmp.Counter32, narrow(inMcast))
		o.add(ext(3), gosnmp.Counter32, narrow(inBcast))
		o.add(ext(4), gosnmp.Counter32, narrow(outMcast))
		o.add(ext(5), gosnmp.Counter32, narrow(outBcast))
		o.add(ext(6), gosnmp.Counter64, wide(inOctets))
		o.add(ext(7), gosnmp.Counter64, wide(inUcast))
		o.add(ext(8), gosnmp.Counter64, wide(inMcast))
		o.add(ext(9), gosnmp.Counter64, wide(inBcast))
		o.add(ext(10), gosnmp.Counter64, wide(outOctets))
		o.add(ext(11), gosnmp.Counter64, wide(outUcast))
		o.add(ext(12), gosnmp.Counter64, wide(outMcast))
		o.add(ext(13), gosnmp.Counter64, wide(outBcast))
		o.add(ext(14), gosnmp.Integer, Const(1)) // linkUp and linkDown enabled
		o.add(ext(15), gosnmp.Gauge32, Const(uint32(min(f.speed/1_000_000, math.MaxUint32))))
		o.add(ext(16), gosnmp.Integer, Const(2)) // not promiscuous
		o.add(ext(17), gosnmp.Integer, Const(connector))
		o.add(ext(18), gosnmp.OctetString, Const(f.alias))
		o.add(ext(19), gosnmp.TimeTicks, zero)

		// ifStackTable: every interface directly on the wire, with nothing
		// stacked on it but an aggregate on its own.
		if f.into == 0 {
			o.add(fmt.Sprintf("1.3.6.1.2.1.31.1.2.1.3.0.%d", f.index), gosnmp.Integer, Const(1))
		}
		if len(f.under) == 0 {
			o.add(fmt.Sprintf("1.3.6.1.2.1.31.1.2.1.3.%d.0", f.index), gosnmp.Integer, Const(1))
		}
		for _, i := range f.under {
			o.add(fmt.Sprintf("1.3.6.1.2.1.31.1.2.1.3.%d.%d", f.index, i), gosnmp.Integer, Const(1))
		}
	}
	o.add("1.3.6.1.2.1.31.1.5.0", gosnmp.TimeTicks, zero) // ifTableLastChange
	o.add("1.3.6.1.2.1.31.1.6.0", gosnmp.TimeTicks, zero) // ifStackLastChange
}

// deviceMAC is a MAC address for a device's n-th port, drawn from its seed:
// locally administered and unicast (02:…), so it can never be a vendor's.
func deviceMAC(seed uint64, n uint64) net.HardwareAddr {
	h := mix(seed ^ (n * 0x100000001B3))
	return net.HardwareAddr{0x02, byte(h >> 32), byte(h >> 24), byte(h >> 16), byte(h >> 8), byte(h)}
}

// stationMakers begin the addresses of the computers a switch has learnt: Dell, HP,
// Lenovo, Intel and Apple make most of them, a printer or a camera is among them,
// and a telephone or a virtual machine makes its own up.
var stationMakers = [][3]byte{
	{0x00, 0x06, 0x5b}, {0x00, 0x68, 0xeb}, {0x10, 0xc5, 0x95}, {0x00, 0x12, 0xf0}, {0x00, 0x03, 0x93},
	{0x00, 0x06, 0x5b}, {0x10, 0xc5, 0x95}, {0x00, 0x12, 0xf0}, {0x00, 0x40, 0x8c}, {0x02, 0x00, 0x00},
}

// stationMAC is the address of the n-th machine around a device: of a maker, for
// what reads them to have something to say, but none that SnmpLens talks to.
func stationMAC(seed uint64, n uint64) net.HardwareAddr {
	h := mix(seed ^ 0x5eedc0ffee ^ (n * 0x100000001B3))
	maker := stationMakers[(h>>40)%uint64(len(stationMakers))]
	mac := net.HardwareAddr{maker[0], maker[1], maker[2], byte(h >> 16), byte(h >> 8), byte(h)}
	if maker[0] == 0x02 {
		mac[1], mac[2] = byte(h>>32), byte(h>>24)
	}
	return mac
}
