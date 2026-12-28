package simulator

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The block of a machine: its disks, its processors, what runs on it and what is
// installed. Written once in a model file, it is answered in HOST-RESOURCES-MIB and,
// for a device whose agent is net-snmp's or has its tables, in UCD-SNMP-MIB.

type customHost struct {
	Users amount `json:"users"`
	// Running is how many processes a machine has that does not list them.
	Running        amount                 `json:"running"`
	MemoryKB       int                    `json:"memoryKB"`
	BootDevice     int                    `json:"bootDevice"`
	BootParameters string                 `json:"bootParameters"`
	Processors     []customHostProcessor  `json:"processors"`
	Storage        []customHostStorage    `json:"storage"`
	FileSystems    []customHostFileSystem `json:"fileSystems"`
	Devices        []customHostDevice     `json:"devices"`
	Processes      []customHostProcess    `json:"processes"`
	Software       []customHostSoftware   `json:"software"`
}

type customHostProcessor struct {
	Index instance `json:"index"`
	Each  string   `json:"each"`
	Descr string   `json:"descr"`
	// Load is a share of it, in percent.
	Load   amount `json:"load"`
	Status amount `json:"status"`
}

type customHostStorage struct {
	Index instance `json:"index"`
	Each  string   `json:"each"`
	Kind  string   `json:"kind"`
	Descr string   `json:"descr"`
	// Unit is how many octets a unit has, and Size how many units there are, or a
	// list the rows take in turn.
	Unit int               `json:"unit"`
	Size oneOrMany[amount] `json:"size"`
	// Used is the share of it that is in use, in percent.
	Used  amount `json:"used"`
	While string `json:"while"`
}

type customHostFileSystem struct {
	Mount string `json:"mount"`
	Kind  string `json:"kind"`
	// Storage is the index of the area it is on.
	Storage  int  `json:"storage"`
	Bootable bool `json:"bootable"`
}

type customHostDevice struct {
	Index  instance `json:"index"`
	Each   string   `json:"each"`
	Kind   string   `json:"kind"`
	Descr  string   `json:"descr"`
	Status amount   `json:"status"`
	// Interface is the index of the one a network device is, and SizeKB a disk's.
	Interface instance `json:"interface"`
	SizeKB    int      `json:"sizeKB"`
	Removable bool     `json:"removable"`
	// Printer is what a printer is doing, and what is wrong with it.
	Printer *customHostPrinter `json:"printer"`
	While   string             `json:"while"`
}

type customHostPrinter struct {
	// Status is hrPrinterStatus, idle(3) unless the file says otherwise.
	Status amount `json:"status"`
	// Errors are what it complains of, by the names HOST-RESOURCES-MIB has for them,
	// each for as long as its formula is not 0.
	Errors map[string]amount `json:"errors"`
}

type customHostProcess struct {
	PID  instance `json:"pid"`
	Each string   `json:"each"`
	Name string   `json:"name"`
	Path string   `json:"path"`
	Args string   `json:"args"`
	Kind string   `json:"kind"`
	// CPU is the share of one processor it takes, in percent.
	CPU      amount `json:"cpu"`
	MemoryKB amount `json:"memoryKB"`
	While    string `json:"while"`
}

type customHostSoftware struct {
	Name      string `json:"name"`
	Installed string `json:"installed"`
}

// The kinds a file names, by what HOST-RESOURCES-TYPES numbers them.
var (
	storageKinds = map[string]int{"other": 1, "ram": 2, "virtualMemory": 3, "fixedDisk": 4, "removableDisk": 5, "floppyDisk": 6,
		"compactDisc": 7, "ramDisk": 8, "flashMemory": 9, "networkDisk": 10}
	deviceKinds = map[string]int{"other": 1, "unknown": 2, "processor": 3, "network": 4, "printer": 5, "disk": 6, "video": 10,
		"audio": 11, "coprocessor": 12, "keyboard": 13, "modem": 14, "parallelPort": 15, "pointing": 16, "serialPort": 17, "tape": 18,
		"clock": 19, "volatileMemory": 20, "nonVolatileMemory": 21}
	fileSystemKinds = map[string]int{"other": 1, "unknown": 2, "ufs": 3, "fat": 5, "ntfs": 9, "journaled": 11, "nfs": 14, "fat32": 22, "ext2": 23}
	processKinds    = map[string]int{"unknown": 1, "operatingSystem": 2, "deviceDriver": 3, "application": 4}
)

// printerErrors are the bits of hrPrinterDetectedErrorState, the first being the highest
// of its first octet.
var printerErrors = []string{"lowPaper", "noPaper", "lowToner", "noToner", "doorOpen", "jammed", "offline", "serviceRequested",
	"inputTrayMissing", "outputTrayMissing", "markerSupplyMissing", "outputNearFull", "outputFull", "inputTrayEmpty", "overduePreventMaint"}

const (
	storageTypes    = ".1.3.6.1.2.1.25.2.1."
	deviceTypes     = ".1.3.6.1.2.1.25.3.1."
	fileSystemTypes = ".1.3.6.1.2.1.25.3.9."
)

// follow is a number of a block, fixed or worked out by a formula for a row.
type follow struct {
	is float64
	f  *formula
}

func (m *liveModel) followOf(at string, a amount, each int, most float64) (follow, error) {
	if a.formula != "" {
		f, err := m.rateFormula(a.formula, each) // the time a processor took is counted by it
		if err != nil {
			return follow{}, fmt.Errorf("%s: %w", at, err)
		}
		return follow{f: f}, nil
	}
	if !(a.is >= 0 && a.is <= most) {
		return follow{}, fmt.Errorf("%s is 0 to %g", at, most)
	}
	return follow{is: a.is}, nil
}

// reads is what a value of type t reads for a row: times what it follows, and no more
// than most when most is given.
func (w follow) reads(of *liveShape, row int, t gosnmp.Asn1BER, times, most float64) Reading {
	if w.f == nil {
		return Const(as(t, math.Round(w.is*times)))
	}
	return &formulaReading{of: of, f: w.f, row: row, typ: t, times: times, most: most}
}

// fixed is a number that stays the same for as long as the device runs: one that is
// given, or worked out from the parameters, as a volume over however many disks there are.
type fixed struct {
	is, most float64
	f        *formula
}

// fixedOf reads what the rows of each take in turn, whole numbers from 1 to most.
func (m *liveModel) fixedOf(at string, list []amount, each int, most float64) ([]fixed, error) {
	if len(list) == 0 {
		return nil, fmt.Errorf("%s is missing", at)
	}
	out := make([]fixed, len(list))
	for i, a := range list {
		out[i] = fixed{is: a.is, most: most}
		if a.formula == "" {
			if !(a.is >= 1 && a.is <= most) || a.is != math.Trunc(a.is) {
				return nil, fmt.Errorf("%s is 1 to %.0f", at, most)
			}
			continue
		}
		f, err := m.rateFormula(a.formula, each)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if len(f.controls) > 0 {
			return nil, fmt.Errorf("%s: it does not change while the device runs, so it is worked out from the parameters alone", at)
		}
		out[i].f = f
	}
	return out, nil
}

func (x fixed) of(of *liveShape, row int) float64 {
	if x.f == nil {
		return x.is
	}
	starts := of.first(of.starts(nil), time.Time{}).view(time.Time{})
	return min(max(math.Round(x.f.at(starts, row)), 1), x.most)
}

// host is the block, checked.
type host struct {
	users      follow
	running    follow
	memoryKB   int
	boot       int
	bootParams string
	processors []hostRow
	storage    []hostRow
	fs         []hrFS
	devices    []hostRow
	processes  []hostRow
	software   []software
}

// hostRow is a line of one of its tables, or one for every row of a parameter.
type hostRow struct {
	each               int
	index, descr, port template
	kind               string
	unit               int
	sizes              []fixed
	diskKB             int
	removable          bool
	uses, holds, state follow
	path, args         template
	while              *formula
	// prints and wrong are a printer's: what it is doing, and the bits of what is
	// wrong with it, in that many octets.
	prints, wrong follow
	octets        int
}

func (m *liveModel) compileHost(in *customHost) (*host, error) {
	if in == nil {
		return nil, nil
	}
	h := &host{memoryKB: in.MemoryKB, boot: in.BootDevice, bootParams: in.BootParameters}
	var err error
	if h.users, err = m.followOf("host: \"users\"", in.Users, -1, 1e6); err != nil {
		return nil, err
	}
	if h.running, err = m.followOf("host: \"running\"", in.Running, -1, 1e6); err != nil {
		return nil, err
	}
	if in.Running != (amount{}) && len(in.Processes) > 0 {
		return nil, errors.New("host: \"running\" is of a machine that does not list its \"processes\"")
	}
	if in.MemoryKB < 0 || in.MemoryKB > math.MaxInt32 || in.BootDevice < 0 || len(in.BootParameters) > 128 {
		return nil, fmt.Errorf("host: \"memoryKB\" is 0 to %d, and \"bootParameters\" at most 128 octets", math.MaxInt32)
	}
	count := 0
	row := func(at string, index instance, each, descr, while string) (r hostRow, err error) {
		fail := func(err error) (hostRow, error) { return r, fmt.Errorf("%s: %w", at, err) }
		if r.each, err = m.eachOf("\"each\"", each); err != nil {
			return fail(err)
		}
		if count += m.most(r.each); count > MaxCustomInstances {
			return fail(fmt.Errorf("a machine has at most %d of all these together", MaxCustomInstances))
		}
		if len(descr) > 255 {
			return fail(errors.New("a text is at most 255 octets"))
		}
		if r.index, err = m.readTemplate(string(index), r.each); err != nil {
			return fail(err)
		}
		if r.descr, err = m.readText(descr, r.each); err != nil {
			return fail(err)
		}
		for _, s := range m.all(r.each) {
			if n, err := strconv.Atoi(r.index.fill(s)); err != nil || n < 1 || n > math.MaxInt32 {
				return fail(fmt.Errorf("\"index\" is 1 to %d", math.MaxInt32))
			}
		}
		if while != "" {
			if r.while, err = m.presence(while, r.each); err != nil {
				return fail(err)
			}
		}
		return r, nil
	}
	kindOf := func(at, given, most string, kinds map[string]int, under string) (string, error) {
		n, ok := kinds[cmp.Or(given, most)]
		if !ok {
			return "", fmt.Errorf("%s: a \"kind\" is one of %s, not %q", at, strings.Join(sortedKeys(kinds), ", "), given)
		}
		return under + strconv.Itoa(n), nil
	}
	for i, c := range in.Processors {
		at := fmt.Sprintf("host: processors[%d]", i)
		r, err := row(at, c.Index, c.Each, c.Descr, "")
		if err != nil {
			return nil, err
		}
		if r.uses, err = m.followOf(at+": \"load\"", c.Load, r.each, 100); err != nil {
			return nil, err
		}
		if r.state, err = m.statusOf(at, c.Status, r.each); err != nil {
			return nil, err
		}
		h.processors = append(h.processors, r)
	}
	areas := map[int]bool{}
	for i, c := range in.Storage {
		at := fmt.Sprintf("host: storage[%d]", i)
		r, err := row(at, c.Index, c.Each, c.Descr, c.While)
		if err != nil {
			return nil, err
		}
		if r.kind, err = kindOf(at, c.Kind, "fixedDisk", storageKinds, storageTypes); err != nil {
			return nil, err
		}
		if r.unit = cmp.Or(c.Unit, 1024); r.unit < 1 {
			return nil, fmt.Errorf("%s: \"unit\" is a number of octets", at)
		}
		if r.sizes, err = m.fixedOf(at+": \"size\"", c.Size, r.each, math.MaxInt32); err != nil {
			return nil, err
		}
		if r.uses, err = m.followOf(at+": \"used\"", c.Used, r.each, 100); err != nil {
			return nil, err
		}
		for _, s := range m.all(r.each) {
			n, _ := strconv.Atoi(r.index.fill(s))
			areas[n] = true
		}
		h.storage = append(h.storage, r)
	}
	for i, c := range in.FileSystems {
		at := fmt.Sprintf("host: fileSystems[%d]", i)
		kind, err := kindOf(at, c.Kind, "ext2", fileSystemKinds, fileSystemTypes)
		if err != nil {
			return nil, err
		}
		if !areas[c.Storage] || len(c.Mount) > 128 {
			return nil, fmt.Errorf("%s: \"storage\" is the index of one of the areas, and \"mount\" at most 128 octets", at)
		}
		h.fs = append(h.fs, hrFS{mount: c.Mount, kind: kind, storage: c.Storage, bootable: c.Bootable})
	}
	for i, c := range in.Devices {
		at := fmt.Sprintf("host: devices[%d]", i)
		r, err := row(at, c.Index, c.Each, c.Descr, c.While)
		if err != nil {
			return nil, err
		}
		if r.kind, err = kindOf(at, c.Kind, "other", deviceKinds, deviceTypes); err != nil {
			return nil, err
		}
		if r.port, err = m.readTemplate(string(cmp.Or(c.Interface, "0")), r.each); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if r.state, err = m.statusOf(at, c.Status, r.each); err != nil {
			return nil, err
		}
		if c.SizeKB < 0 {
			return nil, fmt.Errorf("%s: \"sizeKB\" is a number of kilobytes", at)
		}
		r.diskKB, r.removable = c.SizeKB, c.Removable
		if c.Printer != nil {
			if r.kind != hrDevicePrinter {
				return nil, fmt.Errorf("%s: \"printer\" is for a device of the kind printer", at)
			}
			if err := m.compilePrinter(&r, c.Printer); err != nil {
				return nil, fmt.Errorf("%s: \"printer\": %w", at, err)
			}
		}
		h.devices = append(h.devices, r)
	}
	for i, c := range in.Processes {
		at := fmt.Sprintf("host: processes[%d]", i)
		r, err := row(at, c.PID, c.Each, c.Name, c.While)
		if err != nil {
			return nil, err
		}
		if len(c.Name) == 0 || len(c.Name) > 64 || len(c.Path) > 128 || len(c.Args) > 128 {
			return nil, fmt.Errorf("%s: a \"name\" is 1 to 64 octets, a \"path\" and \"args\" at most 128", at)
		}
		n, ok := processKinds[cmp.Or(c.Kind, "application")]
		if !ok {
			return nil, fmt.Errorf("%s: a \"kind\" is one of %s, not %q", at, strings.Join(sortedKeys(processKinds), ", "), c.Kind)
		}
		r.unit = n
		if r.path, err = m.readTemplate(c.Path, r.each); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if r.args, err = m.readText(c.Args, r.each); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if r.uses, err = m.followOf(at+": \"cpu\"", c.CPU, r.each, 6400); err != nil {
			return nil, err
		}
		if r.holds, err = m.followOf(at+": \"memoryKB\"", c.MemoryKB, r.each, math.MaxInt32); err != nil {
			return nil, err
		}
		h.processes = append(h.processes, r)
	}
	if len(in.Software) > MaxCustomInstances {
		return nil, fmt.Errorf("host: at most %d pieces of software", MaxCustomInstances)
	}
	for i, c := range in.Software {
		day, err := time.Parse(time.DateOnly, cmp.Or(c.Installed, "2024-01-15"))
		if err != nil || c.Name == "" || len(c.Name) > 64 {
			return nil, fmt.Errorf("host: software[%d]: a \"name\" is 1 to 64 octets, and \"installed\" a day, 2024-01-15", i)
		}
		h.software = append(h.software, software{name: c.Name, installed: day.Add(9 * time.Hour)})
	}
	return h, nil
}

func (m *liveModel) compilePrinter(r *hostRow, c *customHostPrinter) (err error) {
	if c.Status.formula == "" && c.Status.is == 0 {
		c.Status.is = 3
	}
	if r.prints, err = m.followOf("\"status\"", c.Status, r.each, 5); err != nil {
		return err
	}
	r.octets = 1
	// One formula for them all, each one's bit counted once whatever it gives.
	bits := []string{"0"}
	for _, name := range sortedKeys(c.Errors) {
		i := slices.Index(printerErrors, name)
		if i < 0 {
			return fmt.Errorf("one of the \"errors\" is %s, not %q", strings.Join(printerErrors, ", "), name)
		}
		if i >= 8 {
			r.octets = 2
		}
		when := c.Errors[name]
		if when.formula == "" {
			when.formula = strconv.FormatFloat(when.is, 'f', -1, 64)
		}
		if _, err := m.parseFormula(when.formula, r.each); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		bits = append(bits, fmt.Sprintf("if(%s, %d, 0)", when.formula, 1<<(15-i)))
	}
	all := strings.Join(bits, " + ")
	if r.octets == 1 {
		all = "(" + all + ") / 256"
	}
	r.wrong, err = m.followOf("\"errors\"", amount{formula: all}, r.each, 0)
	return err
}

// statusOf is hrDeviceStatus, running unless the file says otherwise.
func (m *liveModel) statusOf(at string, a amount, each int) (follow, error) {
	if a.formula == "" && a.is == 0 {
		a.is = 2
	}
	return m.followOf(at+": \"status\"", a, each, 5)
}

// rowsOf are the rows of each a device of the shape has, those that are not there
// just now included.
func rowsOf(of *liveShape, each int, do func(row int, at spot)) {
	if each < 0 {
		do(1, of.at(-1, 0))
		return
	}
	for row := 1; row <= of.counts[each]; row++ {
		do(row, of.at(each, row))
	}
}

// add adds what the machine answers, as at says it is set.
func (h *host) add(o *objects, seed uint64, of *liveShape, at *liveView) {
	hr := hostResources{memoryKiB: h.memoryKB, boot: h.boot, bootParams: h.bootParams, fs: h.fs, software: h.software,
		users: h.users.reads(of, 1, gosnmp.Gauge32, 1, 0), running: h.running.reads(of, 1, gosnmp.Gauge32, 1, 0)}
	number := func(t template, s spot) int { n, _ := strconv.Atoi(t.fill(s)); return n }
	for _, r := range h.processors {
		rowsOf(of, r.each, func(row int, s spot) {
			hr.devices = append(hr.devices, hrDevice{index: number(r.index, s), kind: hrDeviceProcessor, descr: r.descr.fill(s),
				status: r.state.reads(of, row, gosnmp.Integer, 1, 0), load: r.uses.reads(of, row, gosnmp.Integer, 1, 100)})
		})
	}
	for _, r := range h.storage {
		rowsOf(of, r.each, func(row int, s spot) {
			size := int(r.sizes[(row-1)%len(r.sizes)].of(of, row))
			hr.storage = append(hr.storage, storageArea{index: number(r.index, s), kind: r.kind, descr: r.descr.fill(s), unit: r.unit, size: size,
				used: r.uses.reads(of, row, gosnmp.Integer, float64(size)/100, float64(size)), gone: r.gone(at, row)})
		})
	}
	for _, r := range h.devices {
		rowsOf(of, r.each, func(row int, s spot) {
			hr.devices = append(hr.devices, hrDevice{index: number(r.index, s), kind: r.kind, descr: r.descr.fill(s), ifIndex: number(r.port, s),
				diskKB: r.diskKB, removable: r.removable, status: r.state.reads(of, row, gosnmp.Integer, 1, 0), gone: r.gone(at, row)})
			if r.wrong.f != nil {
				d := &hr.devices[len(hr.devices)-1]
				d.prints = r.prints.reads(of, row, gosnmp.Integer, 1, 0)
				d.wrong = &formulaReading{of: of, f: r.wrong.f, row: row, typ: gosnmp.OctetString, octets: r.octets}
			}
		})
	}
	for _, r := range h.processes {
		rowsOf(of, r.each, func(row int, s spot) {
			n := 300 + uint64(len(hr.procs))
			p := process{pid: number(r.index, s), name: r.descr.fill(s), path: r.path.fill(s), args: r.args.fill(s), kind: r.unit, gone: r.gone(at, row)}
			if cpu := r.uses.is / 100; r.uses.f != nil {
				p.busy = true
				p.used = newRate(rateReading{of: of, sum: []formulaAt{{r.uses.f, row}}, scale: 1, start: uint64(4e5 * unit(seed+n)), whole: true})
			} else {
				p.busy = cpu >= 0.05
				p.used = IntegerCounter(cpu*100, uint64(100+4e5*cpu*unit(seed+n)), Swing{Depth: 0.8, Period: 3 * time.Minute, Seed: seed + n})
			}
			if r.holds.f != nil {
				p.held = r.holds.reads(of, row, gosnmp.Integer, 1, 0)
			} else {
				p.held = IntegerGauge(r.holds.is*0.97, r.holds.is*1.03, Swing{Period: 10 * time.Minute, Seed: seed + 1<<16 + n})
			}
			hr.procs = append(hr.procs, p)
		})
	}
	addHostResources(o, hr)
}

func (r *hostRow) gone(at *liveView, row int) bool { return r.while != nil && r.while.at(at, row) == 0 }

// customUCD is what net-snmp's own MIB says of a machine.
type customUCD struct {
	MemoryKB int `json:"memoryKB"`
	SwapKB   int `json:"swapKB"`
	// MemoryUsed and SwapUsed are shares, in percent.
	MemoryUsed amount `json:"memoryUsed"`
	SwapUsed   amount `json:"swapUsed"`
	Processors amount `json:"processors"`
	// User, System and Wait are shares of the processors, in percent.
	User   amount `json:"user"`
	System amount `json:"system"`
	Wait   amount `json:"wait"`
	// Load is the load average, over 1, 5 and 15 minutes when it is given for each.
	Load  oneOrMany[amount] `json:"load"`
	Disks []customUCDDisk   `json:"disks"`
}

type customUCDDisk struct {
	Each   string            `json:"each"`
	Path   string            `json:"path"`
	Device string            `json:"device"`
	SizeKB oneOrMany[amount] `json:"sizeKB"`
	Used   amount            `json:"used"`
}

type ucd struct {
	customUCD
	cpus               fixed
	memory, swap       follow
	user, system, wait follow
	idle               follow
	load               [3]follow
	disks              []ucdRow
}

type ucdRow struct {
	each         int
	path, device template
	sizes        []fixed
	used         follow
}

func (m *liveModel) compileUCD(in *customUCD) (*ucd, error) {
	if in == nil {
		return nil, nil
	}
	u := &ucd{customUCD: *in}
	if in.MemoryKB < 1 || in.MemoryKB > math.MaxInt32 || in.SwapKB < 0 || in.SwapKB > math.MaxInt32 {
		return nil, fmt.Errorf("ucd: \"memoryKB\" is 1 to %d, and \"swapKB\" 0 to as many", math.MaxInt32)
	}
	cpus, err := m.fixedOf("ucd: \"processors\"", []amount{in.Processors}, -1, 1024)
	if err != nil {
		return nil, err
	}
	u.cpus = cpus[0]
	for _, x := range []struct {
		to *follow
		is amount
		as string
	}{{&u.memory, in.MemoryUsed, "memoryUsed"}, {&u.swap, in.SwapUsed, "swapUsed"}, {&u.user, in.User, "user"}, {&u.system, in.System, "system"},
		{&u.wait, in.Wait, "wait"}} {
		if *x.to, err = m.followOf("ucd: \""+x.as+"\"", x.is, -1, 100); err != nil {
			return nil, err
		}
	}
	if u.idle, err = m.followOf("ucd: the time left idle", amount{formula: "max(100 - (" + in.User.written() + ") - (" + in.System.written() +
		") - (" + in.Wait.written() + "), 0)"}, -1, 100); err != nil {
		return nil, err
	}
	if n := len(in.Load); n != 1 && n != 3 {
		return nil, errors.New("ucd: \"load\" is a load average, or the three over 1, 5 and 15 minutes")
	}
	for i := range u.load {
		if u.load[i], err = m.followOf("ucd: \"load\"", in.Load[min(i, len(in.Load)-1)], -1, 1e4); err != nil {
			return nil, err
		}
	}
	count := 0
	for i, c := range in.Disks {
		at := fmt.Sprintf("ucd: disks[%d]", i)
		var r ucdRow
		if r.each, err = m.eachOf(at, c.Each); err != nil {
			return nil, err
		}
		if count += m.most(r.each); count > 256 {
			return nil, errors.New("ucd: at most 256 disks")
		}
		if r.path, err = m.readTemplate(c.Path, r.each); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if r.device, err = m.readTemplate(c.Device, r.each); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if len(c.Path) == 0 || len(c.Path) > 200 || len(c.Device) > 200 {
			return nil, fmt.Errorf("%s: a disk has a \"path\" and a \"sizeKB\"", at)
		}
		if r.sizes, err = m.fixedOf(at+": \"sizeKB\"", c.SizeKB, r.each, 1<<50); err != nil {
			return nil, err
		}
		if r.used, err = m.followOf(at+": \"used\"", c.Used, r.each, 100); err != nil {
			return nil, err
		}
		u.disks = append(u.disks, r)
	}
	return u, nil
}

// written is a as a formula says it.
func (a amount) written() string {
	if a.formula != "" {
		return a.formula
	}
	return strconv.FormatFloat(a.is, 'f', -1, 64)
}

func (u *ucd) add(o *objects, seed uint64, of *liveShape) {
	share := func(w follow, times float64) Reading { return w.reads(of, 1, gosnmp.Integer, times, 0) }
	cpus := int(u.cpus.of(of, 1))
	info := ucdInfo{memKB: u.MemoryKB, swapKB: u.SwapKB, cpus: cpus,
		memory: u.memory.reads(of, 1, gosnmp.Integer, float64(u.MemoryKB)/100, float64(u.MemoryKB)),
		swap:   u.swap.reads(of, 1, gosnmp.Integer, float64(u.SwapKB)/100, float64(u.SwapKB)),
		busy:   [3]Reading{share(u.user, 1), share(u.system, 1), share(u.idle, 1)},
	}
	ticks := float64(cpus) // a hundredth of a second for each percent
	for i, w := range []follow{u.user, u.system, u.idle, u.wait} {
		start := uint64(1e6 + 4e7*unit(seed+91000+uint64(i)))
		if w.f == nil {
			info.ticks[i] = Counter(ticks*w.is, start, Swing{})
			continue
		}
		info.ticks[i] = newRate(rateReading{of: of, sum: []formulaAt{{w.f, 1}}, scale: ticks, start: start})
	}
	for i, w := range u.load {
		var said Reading = Const(strconv.FormatFloat(w.is, 'f', 2, 64))
		if w.f != nil {
			said = &formulaReading{of: of, f: w.f, row: 1, typ: gosnmp.OctetString, decimals: 2}
		}
		info.loads[i] = [2]Reading{said, w.reads(of, 1, gosnmp.Integer, 100, 0)}
	}
	for _, r := range u.disks {
		rowsOf(of, r.each, func(row int, s spot) {
			size := r.sizes[(row-1)%len(r.sizes)].of(of, row)
			info.disks = append(info.disks, ucdDisk{path: r.path.fill(s), device: r.device.fill(s), totalKB: size,
				used: r.used.reads(of, row, gosnmp.Counter64, size/100, size)})
		})
	}
	addUCD(o, seed, info)
}
