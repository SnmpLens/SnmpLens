package simulator

import (
	"fmt"
	"time"

	"github.com/gosnmp/gosnmp"
)

// UCD-SNMP-MIB is net-snmp's own: memory, disks, load averages and processor
// time as Linux counts them, which is what most tools read from a Linux host
// before HOST-RESOURCES-MIB. Every figure it gives twice agrees: the memory
// available is the total less what is in use, a disk's percentage is its used
// space over its size, and the idle processor time is what the rest leaves.
type ucdInfo struct {
	memKB, swapKB, cpus int
	// memory and swap are the kilobytes of each in use; busy the shares of the
	// processors that are the users', the system's and idle; ticks the same and the time
	// spent waiting for a disk, in hundredths of a second; and loads the three load
	// averages, written and in hundredths.
	memory, swap Reading
	busy         [3]Reading
	ticks        [4]Reading
	loads        [3][2]Reading
	disks        []ucdDisk
}

type ucdDisk struct {
	path, device string
	totalKB      float64
	used         Reading // the kilobytes in use
}

func addUCD(o *objects, seed uint64, u ucdInfo) {
	const ucd = "1.3.6.1.4.1.2021."
	swing := func(n uint64, period time.Duration) Swing { return Swing{Period: period, Seed: seed + 90000 + n} }
	widen := func(r Reading) Reading {
		return derived{typ: gosnmp.Counter64, f: func(c clock) any { return uint64(number(r, c)) }}
	}

	// memory, in kilobytes
	total, swap := float64(u.memKB), float64(u.swapKB)
	availReal := remainder(gosnmp.Integer, total, u.memory)
	availSwap := remainder(gosnmp.Integer, swap, u.swap)
	free := remainder(gosnmp.Integer, total+swap, u.memory, u.swap)
	mem := func(n int) string { return fmt.Sprintf(ucd+"4.%d.0", n) }
	o.add(mem(1), gosnmp.Integer, Const(0))
	o.add(mem(2), gosnmp.OctetString, Const("swap"))
	o.add(mem(3), gosnmp.Integer, Const(u.swapKB))
	o.addNamed("memAvailSwap", mem(4), gosnmp.Integer, availSwap)
	o.add(mem(5), gosnmp.Integer, Const(u.memKB))
	o.addNamed("memAvailReal", mem(6), gosnmp.Integer, availReal)
	o.addNamed("memTotalFree", mem(11), gosnmp.Integer, free)
	o.add(mem(12), gosnmp.Integer, Const(16000))
	o.add(mem(13), gosnmp.Integer, IntegerGauge(total*0.01, total*0.015, swing(2, 30*time.Minute)))
	o.add(mem(14), gosnmp.Integer, IntegerGauge(total*0.02, total*0.03, swing(3, 30*time.Minute)))
	o.add(mem(15), gosnmp.Integer, IntegerGauge(total*0.18, total*0.24, swing(4, 25*time.Minute)))
	o.add(mem(18), gosnmp.Counter64, Const(uint64(u.swapKB)))
	o.addNamed("memAvailSwapX", mem(19), gosnmp.Counter64, widen(availSwap))
	o.add(mem(20), gosnmp.Counter64, Const(uint64(u.memKB)))
	o.addNamed("memAvailRealX", mem(21), gosnmp.Counter64, widen(availReal))
	o.addNamed("memTotalFreeX", mem(22), gosnmp.Counter64, widen(free))
	o.add(mem(100), gosnmp.Integer, Const(0)) // no error
	o.add(mem(101), gosnmp.OctetString, Const(""))

	// dskTable: each file system, its size in kilobytes also as two 32-bit
	// halves, since an Integer32 stops at 2 TB.
	for i, d := range u.disks {
		n := i + 1
		col := func(c int) string { return fmt.Sprintf(ucd+"9.1.%d.%d", c, n) }
		availKB := remainder(gosnmp.Counter64, d.totalKB, d.used)
		totalKB := Const(uint64(d.totalKB))
		capped := func(r Reading) Reading {
			return derived{typ: gosnmp.Integer, f: func(c clock) any { return as(gosnmp.Integer, number(r, c)) }}
		}
		o.add(col(1), gosnmp.Integer, Const(n))
		o.add(col(2), gosnmp.OctetString, Const(d.path))
		o.add(col(3), gosnmp.OctetString, Const(d.device))
		o.add(col(4), gosnmp.Integer, Const(-1)) // a minimum in percent, not in kilobytes
		o.add(col(5), gosnmp.Integer, Const(10))
		o.add(col(6), gosnmp.Integer, capped(totalKB))
		o.addNamed("dskAvail", col(7), gosnmp.Integer, capped(availKB))
		o.addNamed("dskUsed", col(8), gosnmp.Integer, capped(d.used))
		o.addNamed("dskPercent", col(9), gosnmp.Integer, percentOf(gosnmp.Integer, d.used, d.totalKB))
		o.add(col(10), gosnmp.Integer, IntegerGauge(2, 6, swing(20+uint64(n), 6*time.Hour)))
		o.add(col(11), gosnmp.Gauge32, word(totalKB, false))
		o.add(col(12), gosnmp.Gauge32, word(totalKB, true))
		o.addNamed("dskAvailLow", col(13), gosnmp.Gauge32, word(availKB, false))
		o.addNamed("dskAvailHigh", col(14), gosnmp.Gauge32, word(availKB, true))
		o.addNamed("dskUsedLow", col(15), gosnmp.Gauge32, word(d.used, false))
		o.addNamed("dskUsedHigh", col(16), gosnmp.Gauge32, word(d.used, true))
		o.add(col(100), gosnmp.Integer, Const(0))
		o.add(col(101), gosnmp.OctetString, Const(""))
	}

	// laTable: the load averages, written out and in hundredths.
	for i, l := range [3][2]string{{"Load-1", "12.00"}, {"Load-5", "14.00"}, {"Load-15", "14.00"}} {
		n := i + 1
		col := func(c int) string { return fmt.Sprintf(ucd+"10.1.%d.%d", c, n) }
		o.add(col(1), gosnmp.Integer, Const(n))
		o.add(col(2), gosnmp.OctetString, Const(l[0]))
		o.addNamed("laLoad", col(3), gosnmp.OctetString, u.loads[i][0])
		o.add(col(4), gosnmp.OctetString, Const(l[1]))
		o.addNamed("laLoadInt", col(5), gosnmp.Integer, u.loads[i][1])
		o.add(col(100), gosnmp.Integer, Const(0))
		o.add(col(101), gosnmp.OctetString, Const(""))
	}

	// systemStats: the processor in percent, and its raw time in ticks of a
	// hundredth of a second per processor.
	ss := func(n int) string { return fmt.Sprintf(ucd+"11.%d.0", n) }
	o.add(ss(1), gosnmp.Integer, Const(1))
	o.add(ss(2), gosnmp.OctetString, Const("systemStats"))
	o.add(ss(3), gosnmp.Integer, Const(0))
	o.add(ss(4), gosnmp.Integer, Const(0))
	o.add(ss(5), gosnmp.Integer, IntegerGauge(20, 400, swing(42, 4*time.Minute)))
	o.add(ss(6), gosnmp.Integer, IntegerGauge(5, 90, swing(43, 5*time.Minute)))
	o.add(ss(7), gosnmp.Integer, IntegerGauge(400, 1400, swing(44, 3*time.Minute)))
	o.add(ss(8), gosnmp.Integer, IntegerGauge(900, 4000, swing(45, 3*time.Minute)))
	o.addNamed("ssCpuUser", ss(9), gosnmp.Integer, u.busy[0])
	o.addNamed("ssCpuSystem", ss(10), gosnmp.Integer, u.busy[1])
	o.addNamed("ssCpuIdle", ss(11), gosnmp.Integer, u.busy[2])
	ticks := float64(100 * u.cpus)
	raw := func(n uint64, share float64) Reading {
		return Counter(ticks*share, uint64(1e6+4e7*unit(seed+91000+n)), Swing{Depth: 0.5, Period: 5 * time.Minute, Seed: seed + 91000 + n})
	}
	o.add(ss(50), gosnmp.Counter32, u.ticks[0])
	o.add(ss(51), gosnmp.Counter32, raw(51, 0))
	o.add(ss(52), gosnmp.Counter32, u.ticks[1])
	o.add(ss(53), gosnmp.Counter32, u.ticks[2])
	o.add(ss(54), gosnmp.Counter32, u.ticks[3])
	o.add(ss(55), gosnmp.Counter32, u.ticks[1])
	o.add(ss(56), gosnmp.Counter32, raw(56, 0.001))
	o.add(ss(57), gosnmp.Counter32, raw(57, 1.6))
	o.add(ss(58), gosnmp.Counter32, raw(58, 0.4))
	o.add(ss(59), gosnmp.Counter32, raw(59, 9))
	o.add(ss(60), gosnmp.Counter32, raw(60, 24))
	o.add(ss(61), gosnmp.Counter32, raw(61, 0.003))
	for n := 62; n <= 66; n++ {
		o.add(ss(n), gosnmp.Counter32, Const(uint32(0)))
	}
	o.add(ss(67), gosnmp.Integer, Const(u.cpus))
}
