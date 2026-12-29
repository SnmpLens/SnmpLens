package simulator

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The kinds of device HOST-RESOURCES-MIB has a table for each of.
const (
	hrDeviceProcessor   = ".1.3.6.1.2.1.25.3.1.3"
	hrDeviceNetwork     = ".1.3.6.1.2.1.25.3.1.4"
	hrDevicePrinter     = ".1.3.6.1.2.1.25.3.1.5"
	hrDeviceDiskStorage = ".1.3.6.1.2.1.25.3.1.6"
)

// hostResources is what HOST-RESOURCES-MIB (RFC 2790) says of a machine.
type hostResources struct {
	memoryKiB int
	// users is hrSystemNumUsers, and running hrSystemProcesses for a machine that does
	// not list its processes: one that does counts them.
	users, running Reading
	storage        []storageArea
	// boot is hrSystemInitialLoadDevice, and bootParams what it started with.
	boot       int
	bootParams string
	devices    []hrDevice
	fs         []hrFS
	procs      []process
	software   []software
}

type storageArea struct {
	index       int
	kind, descr string
	unit, size  int     // the allocation unit in bytes, and the size in units
	used        Reading // hrStorageUsed
	// gone says that the area is not there just now.
	gone bool
}

// hrDevice is a device of hrDeviceTable: a processor, a disk, a network card.
type hrDevice struct {
	index int
	kind  string // an hrDeviceType
	descr string
	// ifIndex is a network device's interface (hrNetworkTable).
	ifIndex int
	// diskKB is a disk's capacity (hrDiskStorageTable), media its
	// hrDiskStorageMedia: hardDisk(3), ramDisk(8).
	diskKB, media int
	removable     bool
	// status is hrDeviceStatus, and load a processor's share in use.
	status, load Reading
	// prints and wrong are hrPrinterStatus and hrPrinterDetectedErrorState of a
	// printer: idle, with nothing wrong, when they are nil.
	prints, wrong Reading
	gone          bool
}

// hrFS is a file system of hrFSTable, on the storage area storage.
type hrFS struct {
	mount, kind string
	storage     int
	bootable    bool
}

// process is a row of hrSWRunTable, and what it uses (hrSWRunPerfTable).
type process struct {
	pid              int
	name, path, args string
	// kind is hrSWRunType: operatingSystem(2), deviceDriver(3), application(4).
	kind int
	// busy says that it uses the processor, used is for how long it has, in hundredths
	// of a second, and held its memory in kilobytes.
	busy       bool
	used, held Reading
	gone       bool
}

// software is a row of hrSWInstalledTable.
type software struct {
	name      string
	installed time.Time
}

// noDate is the DateAndTime a file system that was never backed up reports.
var noDate = []byte{0, 0, 1, 1, 0, 0, 0, 0}

// addHostResources adds HOST-RESOURCES-MIB: the system scalars, the storage
// table, the devices — the processors among them — the file systems, and what
// is running and installed.
func addHostResources(o *objects, hr hostResources) {
	processes := hr.running
	if len(hr.procs) > 0 {
		running := 0
		for _, p := range hr.procs {
			if !p.gone {
				running++
			}
		}
		processes = Const(uint32(running))
	}
	o.add("1.3.6.1.2.1.25.1.1.0", gosnmp.TimeTicks, Uptime())
	o.add("1.3.6.1.2.1.25.1.2.0", gosnmp.OctetString, DateAndTime())
	o.add("1.3.6.1.2.1.25.1.3.0", gosnmp.Integer, Const(cmp.Or(hr.boot, 1536)))
	o.add("1.3.6.1.2.1.25.1.4.0", gosnmp.OctetString, Const(hr.bootParams))
	o.add("1.3.6.1.2.1.25.1.5.0", gosnmp.Gauge32, hr.users)
	o.add("1.3.6.1.2.1.25.1.6.0", gosnmp.Gauge32, processes)
	o.add("1.3.6.1.2.1.25.1.7.0", gosnmp.Integer, Const(0)) // no fixed limit
	o.add("1.3.6.1.2.1.25.2.2.0", gosnmp.Integer, Const(hr.memoryKiB))

	for _, st := range hr.storage {
		col := func(n int) string { return fmt.Sprintf("1.3.6.1.2.1.25.2.3.1.%d.%d", n, st.index) }
		from := len(*o)
		o.add(col(1), gosnmp.Integer, Const(st.index))
		o.add(col(2), gosnmp.ObjectIdentifier, Const(st.kind))
		o.add(col(3), gosnmp.OctetString, Const(st.descr))
		o.add(col(4), gosnmp.Integer, Const(st.unit))
		o.add(col(5), gosnmp.Integer, Const(st.size))
		o.addNamed("hrStorageUsed", col(6), gosnmp.Integer, st.used)
		o.add(col(7), gosnmp.Counter32, Const(uint32(0)))
		o.leave(from, st.gone)
	}

	for _, d := range hr.devices {
		from := len(*o)
		col := func(n int) string { return fmt.Sprintf("1.3.6.1.2.1.25.3.2.1.%d.%d", n, d.index) }
		o.add(col(1), gosnmp.Integer, Const(d.index))
		o.add(col(2), gosnmp.ObjectIdentifier, Const(d.kind))
		o.add(col(3), gosnmp.OctetString, Const(d.descr))
		o.add(col(4), gosnmp.ObjectIdentifier, Const(".0.0"))
		o.addNamed("hrDeviceStatus", col(5), gosnmp.Integer, d.status)
		o.add(col(6), gosnmp.Counter32, Const(uint32(0)))
		switch d.kind {
		case hrDeviceProcessor:
			o.add(fmt.Sprintf("1.3.6.1.2.1.25.3.3.1.1.%d", d.index), gosnmp.ObjectIdentifier, Const(".0.0"))
			o.addNamed("hrProcessorLoad", fmt.Sprintf("1.3.6.1.2.1.25.3.3.1.2.%d", d.index), gosnmp.Integer, d.load)
		case hrDeviceNetwork:
			o.add(fmt.Sprintf("1.3.6.1.2.1.25.3.4.1.1.%d", d.index), gosnmp.Integer, Const(d.ifIndex))
		case hrDevicePrinter:
			prints, wrong := d.prints, d.wrong
			if prints == nil {
				prints, wrong = Const(3), Const([]byte{0x00}) // idle
			}
			o.addNamed("hrPrinterStatus", fmt.Sprintf("1.3.6.1.2.1.25.3.5.1.1.%d", d.index), gosnmp.Integer, prints)
			o.addNamed("hrPrinterDetectedErrorState", fmt.Sprintf("1.3.6.1.2.1.25.3.5.1.2.%d", d.index), gosnmp.OctetString, wrong)
		case hrDeviceDiskStorage:
			removable := 2
			if d.removable {
				removable = 1
			}
			col := func(n int) string { return fmt.Sprintf("1.3.6.1.2.1.25.3.6.1.%d.%d", n, d.index) }
			o.add(col(1), gosnmp.Integer, Const(1)) // readWrite
			o.add(col(2), gosnmp.Integer, Const(cmp.Or(d.media, 3)))
			o.add(col(3), gosnmp.Integer, Const(removable))
			// KBytes is an Integer32: a disk past 2 TB reports the ceiling, as
			// real agents do.
			o.add(col(4), gosnmp.Integer, Const(min(d.diskKB, math.MaxInt32)))
		}
		o.leave(from, d.gone)
	}

	for i, fs := range hr.fs {
		n, from := i+1, len(*o)
		col := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.25.3.8.1.%d.%d", c, n) }
		bootable := 2
		if fs.bootable {
			bootable = 1
		}
		o.add(col(1), gosnmp.Integer, Const(n))
		o.add(col(2), gosnmp.OctetString, Const(fs.mount))
		o.add(col(3), gosnmp.OctetString, Const(""))
		o.add(col(4), gosnmp.ObjectIdentifier, Const(fs.kind))
		o.add(col(5), gosnmp.Integer, Const(1)) // readWrite
		o.add(col(6), gosnmp.Integer, Const(bootable))
		o.add(col(7), gosnmp.Integer, Const(fs.storage))
		o.add(col(8), gosnmp.OctetString, Const(noDate))
		o.add(col(9), gosnmp.OctetString, Const(noDate))
		// What it is on is gone, and it with it.
		o.leave(from, slices.ContainsFunc(hr.storage, func(st storageArea) bool { return st.gone && st.index == fs.storage }))
	}

	// hrSWRunTable and hrSWRunPerfTable, indexed by the process ID. A process
	// that uses the processor at all is running, the rest wait (runnable), as
	// net-snmp reads a sleeping process.
	if len(hr.procs) > 0 {
		os := hr.procs[0].pid
		for _, p := range hr.procs {
			if p.kind == 2 {
				os = p.pid
				break
			}
		}
		o.add("1.3.6.1.2.1.25.4.1.0", gosnmp.Integer, Const(os))
	}
	for _, p := range hr.procs {
		col := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.25.4.2.1.%d.%d", c, p.pid) }
		perf := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.25.5.1.1.%d.%d", c, p.pid) }
		status := 2
		if p.busy {
			status = 1
		}
		from := len(*o)
		o.addNamed("hrSWRunIndex", col(1), gosnmp.Integer, Const(p.pid))
		o.addNamed("hrSWRunName", col(2), gosnmp.OctetString, Const(p.name))
		o.add(col(3), gosnmp.ObjectIdentifier, Const(".0.0"))
		o.add(col(4), gosnmp.OctetString, Const(p.path))
		o.add(col(5), gosnmp.OctetString, Const(p.args))
		o.add(col(6), gosnmp.Integer, Const(cmp.Or(p.kind, 4)))
		o.add(col(7), gosnmp.Integer, Const(status))
		o.add(perf(1), gosnmp.Integer, p.used)
		o.addNamed("hrSWRunPerfMem", perf(2), gosnmp.Integer, p.held)
		o.leave(from, p.gone)
	}

	if len(hr.software) > 0 {
		o.add("1.3.6.1.2.1.25.6.1.0", gosnmp.TimeTicks, Const(uint32(0)))
		o.add("1.3.6.1.2.1.25.6.2.0", gosnmp.TimeTicks, Const(uint32(0)))
	}
	for i, s := range hr.software {
		n := i + 1
		col := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.25.6.3.1.%d.%d", c, n) }
		o.add(col(1), gosnmp.Integer, Const(n))
		o.add(col(2), gosnmp.OctetString, Const(s.name))
		o.add(col(3), gosnmp.ObjectIdentifier, Const(".0.0"))
		o.add(col(4), gosnmp.Integer, Const(4)) // application
		o.add(col(5), gosnmp.OctetString, Const(dateAndTimeOf(s.installed)))
	}
}
