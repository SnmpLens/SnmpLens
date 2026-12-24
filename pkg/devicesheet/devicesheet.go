// Package devicesheet makes one page about a device of what its agent answers:
// what it is, its processors, memory and disks, its interfaces, what runs on it
// and what is installed (design/network-tools.md, step 5).
//
// It is pure: Asks says what to read for a section and Read makes the section of
// the answer. The reading is internal/app's. What a device does not say is left
// out and never 0: a section with nothing in it is one the device has not.
package devicesheet

import (
	"cmp"
	"fmt"
	"math"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/traffic"

	"github.com/gosnmp/gosnmp"
)

// Section is one part of the sheet, read by itself: a device takes seconds to
// list its processes, and what is read before them is shown meanwhile.
type Section int

const (
	System Section = iota
	Hardware
	Interfaces
	Processes
	Software
)

// Sections are all of them, in the order they are read.
var Sections = []Section{System, Hardware, Interfaces, Processes, Software}

// The tables read, by their entries.
const (
	hrStorage   = "1.3.6.1.2.1.25.2.3.1."
	hrDevice    = "1.3.6.1.2.1.25.3.2.1."
	hrProcessor = "1.3.6.1.2.1.25.3.3.1."
	hrRun       = "1.3.6.1.2.1.25.4.2.1."
	hrPerf      = "1.3.6.1.2.1.25.5.1.1."
	hrInstalled = "1.3.6.1.2.1.25.6.3.1."
	entity      = "1.3.6.1.2.1.47.1.1.1.1."
	ifEntry     = "1.3.6.1.2.1.2.2.1."
	ipAddr      = "1.3.6.1.2.1.4.20.1." // ipAddrTable, IPv4 alone
	ipAddress   = "1.3.6.1.2.1.4.34.1." // ipAddressTable, which replaces it
	ciscoCPU    = "1.3.6.1.4.1.9.9.109.1.1.1.1."
	ciscoPool   = "1.3.6.1.4.1.9.9.48.1.1.1."
	ucd         = "1.3.6.1.4.1.2021."
	fortinet    = "1.3.6.1.4.1.12356.101.4.1."
)

const (
	sysDescr    = "1.3.6.1.2.1.1.1.0"
	sysObjectID = "1.3.6.1.2.1.1.2.0"
	sysUpTime   = "1.3.6.1.2.1.1.3.0"
	sysContact  = "1.3.6.1.2.1.1.4.0"
	sysName     = "1.3.6.1.2.1.1.5.0"
	sysLocation = "1.3.6.1.2.1.1.6.0"
	hostUptime  = "1.3.6.1.2.1.25.1.1.0"
	hostUsers   = "1.3.6.1.2.1.25.1.5.0"
	hostProcess = "1.3.6.1.2.1.25.1.6.0"
	bridgePorts = "1.3.6.1.2.1.17.1.2.0"
)

// makers are where the agents without ENTITY-MIB say the model, the serial
// number and the version of what they run on. "" is one the vendor's MIB has
// nowhere.
var makers = []struct{ model, serial, version string }{
	{"1.3.6.1.4.1.6574.1.5.1.0", "1.3.6.1.4.1.6574.1.5.2.0", "1.3.6.1.4.1.6574.1.5.3.0"},                       // Synology
	{"1.3.6.1.4.1.674.10892.5.1.3.12.0", "1.3.6.1.4.1.674.10892.5.1.3.2.0", "1.3.6.1.4.1.674.10892.5.1.1.8.0"}, // iDRAC
	{"1.3.6.1.4.1.318.1.1.1.1.1.1.0", "1.3.6.1.4.1.318.1.1.1.1.2.3.0", "1.3.6.1.4.1.318.1.1.1.1.2.1.0"},        // APC, a UPS
	{"1.3.6.1.4.1.318.1.1.12.1.5.0", "1.3.6.1.4.1.318.1.1.12.1.6.0", "1.3.6.1.4.1.318.1.1.12.1.3.0"},           // APC, a rack PDU
	{"", "1.3.6.1.4.1.12356.100.1.1.1.0", fortinet + "1.0"},                                                    // Fortinet
	{"", "1.3.6.1.4.1.14988.1.1.7.3.0", "1.3.6.1.4.1.14988.1.1.4.4.0"},                                         // MikroTik
	{"1.3.6.1.2.1.43.5.1.1.16.1", "1.3.6.1.2.1.43.5.1.1.17.1", ""},                                             // Printer-MIB
}

// Table is one question about rows: the columns of one index, and the most rows
// to read of it.
type Table struct {
	Columns []string
	Max     int
}

// Question is what a section asks: objects, then tables.
type Question struct {
	Objects []string
	Tables  []Table
}

func columns(entry string, arcs ...int) []string {
	out := make([]string, len(arcs))
	for i, a := range arcs {
		out[i] = entry + strconv.Itoa(a)
	}
	return out
}

// Asks is what to read for a section.
func Asks(s Section) Question {
	switch s {
	case System:
		q := Question{Objects: []string{sysDescr, sysObjectID, sysUpTime, sysContact, sysName, sysLocation, hostUptime, hostUsers, hostProcess, bridgePorts},
			Tables: []Table{
				// The chassis comes first, or among the first of a stack's.
				{columns(entity, 2, 5, 10, 11, 12, 13), 300},
				// Whether there is a list to open, for the price of its first
				// row.
				{columns(hrRun, 2), 1},
				{columns(hrInstalled, 2), 1},
			}}
		for _, m := range makers {
			for _, oid := range []string{m.model, m.serial, m.version} {
				if oid != "" {
					q.Objects = append(q.Objects, oid)
				}
			}
		}
		return q
	case Hardware:
		return Question{
			Objects: []string{ucd + "4.5.0", ucd + "4.6.0", ucd + "4.14.0", ucd + "4.15.0",
				ucd + "10.1.3.1", ucd + "10.1.3.2", ucd + "10.1.3.3",
				fortinet + "3.0", fortinet + "4.0", fortinet + "5.0", fortinet + "6.0", fortinet + "7.0"},
			Tables: []Table{
				{columns(hrStorage, 2, 3, 4, 5, 6), 1000},
				{append(columns(hrProcessor, 2), columns(hrDevice, 3)...), 1500},
				{columns(ciscoCPU, 4, 7, 12, 13), 200},
				{columns(ciscoPool, 2, 5, 6), 100},
			}}
	case Interfaces:
		return Question{Tables: []Table{
			{append(traffic.Columns(nil), columns(ifEntry, 4, 6)...), 2000},
			{columns(ipAddr, 2, 3), 4000},
			{columns(ipAddress, 3, 4, 5), 4000},
		}}
	case Processes:
		return Question{Tables: []Table{{append(columns(hrRun, 2, 4, 5, 6, 7), columns(hrPerf, 1, 2)...), 5000}}}
	case Software:
		return Question{Tables: []Table{{columns(hrInstalled, 2, 4, 5), 10000}}}
	}
	return Question{}
}

// Row is one row as it was read: the arcs after its columns, and its cells by
// column.
type Row struct {
	Instance string
	Cells    map[string]gosnmp.SnmpPDU
}

// Answer is what a device answered to a section's question, its tables in the
// order they were asked.
type Answer struct {
	At      time.Time
	Objects map[string]gosnmp.SnmpPDU
	Tables  [][]Row
	// More says that the section's list, its first table, has more rows than
	// were read.
	More bool
}

func (a Answer) table(i int) []Row {
	if i < len(a.Tables) {
		return a.Tables[i]
	}
	return nil
}

// Sheet is the page, or the one section of it that Read made.
type Sheet struct {
	System     *Facts
	Hardware   *Resources
	Interfaces *Ports
	Processes  []Process
	Software   []Package
	// More are the sections longer than what was read of them.
	More map[Section]bool
}

// Has says whether the device answered anything of a section.
func (s Sheet) Has(section Section) bool {
	switch section {
	case System:
		return s.System != nil
	case Hardware:
		h := s.Hardware
		return h != nil && (len(h.Processors) > 0 || h.Average != nil || len(h.Memory) > 0 || len(h.Disks) > 0)
	case Interfaces:
		return s.Interfaces != nil && len(s.Interfaces.Reading.Ports) > 0
	case Processes:
		return len(s.Processes) > 0
	case Software:
		return len(s.Software) > 0
	}
	return false
}

// Take puts a section of part in the sheet, in the place of what it had of it.
func (s *Sheet) Take(section Section, part Sheet) {
	switch section {
	case System:
		s.System = part.System
	case Hardware:
		s.Hardware = part.Hardware
	case Interfaces:
		s.Interfaces = part.Interfaces
	case Processes:
		s.Processes = part.Processes
	case Software:
		s.Software = part.Software
	}
	if s.More == nil {
		s.More = map[Section]bool{}
	}
	s.More[section] = part.More[section]
}

// Read makes a section of what the device answered.
func Read(section Section, a Answer) Sheet {
	s := Sheet{More: map[Section]bool{section: a.More}}
	switch section {
	case System:
		s.System = readFacts(a)
	case Hardware:
		s.Hardware = readResources(a)
	case Interfaces:
		s.Interfaces = readPorts(a)
	case Processes:
		s.Processes = readProcesses(a.table(0))
	case Software:
		s.Software = readSoftware(a.table(0))
	}
	return s
}

// Facts are what a device says it is.
type Facts struct {
	Name, Description, Location, Contact string
	ObjectID, Vendor                     string
	Model, Serial, Version               string
	// Units are the chassis past the first: the other members of a stack.
	Units []Unit
	// Up is how long the machine has been up, and Agent how long its agent has,
	// which is all most devices say: Up is the same then.
	Up, Agent time.Duration
	// Users and Running are nil on a device that does not count them.
	Users, Running *int
	// ListsProcesses and ListsSoftware say there is something to open there.
	ListsProcesses, ListsSoftware bool
	// Bridges says it is a switch: it can say what is behind each port.
	Bridges bool
}

// Unit is one chassis.
type Unit struct{ Model, Serial, Version string }

func readFacts(a Answer) *Facts {
	text := func(oid string) string { return textOf(a.Objects[oid]) }
	f := &Facts{Name: text(sysName), Description: text(sysDescr), Location: text(sysLocation), Contact: text(sysContact),
		ObjectID: text(sysObjectID), ListsProcesses: len(a.table(1)) > 0, ListsSoftware: len(a.table(2)) > 0}
	f.Vendor = enterprise.Vendor(f.ObjectID)
	if v, ok := numberOf(a.Objects[sysUpTime]); ok {
		f.Agent = ticks(v)
		f.Up = f.Agent
	}
	if v, ok := numberOf(a.Objects[hostUptime]); ok && v > 0 {
		f.Up = ticks(v)
	}
	for oid, to := range map[string]**int{hostUsers: &f.Users, hostProcess: &f.Running} {
		if v, ok := numberOf(a.Objects[oid]); ok {
			n := int(v)
			*to = &n
		}
	}
	ports, _ := numberOf(a.Objects[bridgePorts])
	f.Bridges = ports > 0
	maker := ""
	for _, r := range a.table(0) {
		if class, _ := r.num(entity + "5"); class != 3 { // chassis
			continue
		}
		u := Unit{Model: r.text(entity + "13"), Serial: r.text(entity + "11"), Version: r.text(entity + "10")}
		if u.Model == "" {
			u.Model = r.text(entity + "2")
		}
		if u.Model == "" && u.Serial == "" {
			continue
		}
		f.Units = append(f.Units, u)
		maker = cmp.Or(maker, r.text(entity+"12"))
	}
	if len(f.Units) > 0 {
		f.Model, f.Serial, f.Version = f.Units[0].Model, f.Units[0].Serial, f.Units[0].Version
		f.Units = f.Units[1:]
	}
	for _, m := range makers {
		model, serial, version := text(m.model), text(m.serial), text(m.version)
		if serial == "" || f.Serial != "" {
			continue
		}
		f.Model, f.Serial, f.Version = cmp.Or(model, f.Model), serial, cmp.Or(version, f.Version)
	}
	f.Vendor = cmp.Or(f.Vendor, maker)
	return f
}

// Resources are what a device runs on.
//
// The Formula of each, where it has one, is what a session computes to follow
// it, in percent (pkg/calc): what is on the page is what an alert is then on.
type Resources struct {
	Processors []Processor
	// Formula is the mean of the processors.
	Formula string
	// Average is the load average over 1, 5 and 15 minutes, which a Unix counts
	// in processes and not in percent; nil on others.
	Average *[3]float64
	Memory  []Store
	Disks   []Store
}

// Processor is one processor and how busy it was over the last minute, in
// percent.
type Processor struct {
	Name string
	Load float64
}

// Store is a memory or a disk, in bytes.
type Store struct {
	Name       string
	Size, Used float64
	// Cache is the part of Used the system gives back when something asks for
	// it: Linux keeps what it read of its disks in the memory nothing uses, and
	// its agent counts that as used.
	Cache   float64
	Formula string
}

// Use is the share of it that is used, in percent, the cache left out, and
// false when its size is not known: a drive with nothing in it.
func (s Store) Use() (float64, bool) {
	if s.Size <= 0 {
		return 0, false
	}
	return (s.Used - s.Cache) / s.Size * 100, true
}

// The kinds of hrStorageType, the last arc of 1.3.6.1.2.1.25.2.1.
const (
	storageRAM       = "2"
	storageVirtual   = "3"
	storageFirstDisk = 4  // fixedDisk, then removable, floppy, compact disc, RAM disk, flash
	storageLastDisk  = 10 // networkDisk
)

func readResources(a Answer) *Resources {
	h := &Resources{}
	cache, caches := 0.0, ""
	for _, r := range a.table(0) {
		unit, _ := r.num(hrStorage + "4")
		// Integer32, which a disk past 2^31 units goes round: an agent then
		// sends the count's low 32 bits, negative.
		round := false
		count := func(col string) float64 {
			v, _ := r.num(hrStorage + col)
			if v < 0 {
				v += 1 << 32
				round = true
			}
			return v * unit
		}
		s := Store{Name: storeName(r.text(hrStorage + "3")), Size: count("5"), Used: count("6")}
		if s.Size > 0 && !round {
			// A formula reads the count as it is sent.
			s.Formula = share(hrStorage+"6."+r.Instance, hrStorage+"5."+r.Instance)
		}
		kind := r.text(hrStorage + "2")
		kind = kind[strings.LastIndexByte(kind, '.')+1:]
		switch n, _ := strconv.Atoi(kind); {
		case kind == storageRAM || kind == storageVirtual:
			h.Memory = append(h.Memory, s)
		case n >= storageFirstDisk && n <= storageLastDisk:
			h.Disks = append(h.Disks, s)
		case s.Name == "Memory buffers" || s.Name == "Cached memory": // net-snmp's own words
			cache += s.Used
			caches += " - " + hrStorage + "6." + r.Instance
		}
	}
	// Taken off only where it is counted, and in the same units: net-snmp gives
	// all of these in kilobytes.
	if i := slices.IndexFunc(h.Memory, func(s Store) bool { return s.Name == "Physical memory" }); i >= 0 && cache > 0 && cache <= h.Memory[i].Used {
		m := &h.Memory[i]
		m.Cache = cache
		if used, size, ok := strings.Cut(strings.TrimSuffix(m.Formula, " * 100"), " / "); ok {
			m.Formula = share("("+used+caches+")", size)
		}
	}

	var loads []string
	processor := func(oid, name string, load float64) {
		h.Processors = append(h.Processors, Processor{name, load})
		loads = append(loads, oid)
	}
	for _, r := range a.table(1) {
		if v, ok := r.num(hrProcessor + "2"); ok {
			processor(hrProcessor+"2."+r.Instance, r.text(hrDevice+"3"), v)
		}
	}
	kb := func(oid string) (float64, bool) {
		v, ok := numberOf(a.Objects[oid])
		return v * 1024, ok
	}
	for _, r := range a.table(2) {
		for _, col := range []string{"7", "4"} { // and the column it replaces
			if v, ok := r.num(ciscoCPU + col); ok {
				processor(ciscoCPU+col+"."+r.Instance, "", v)
				break
			}
		}
		used, ok := r.num(ciscoCPU + "12")
		free, both := r.num(ciscoCPU + "13")
		if ok && both && used+free > 0 {
			h.Memory = append(h.Memory, Store{Size: (used + free) * 1024, Used: used * 1024,
				Formula: ofBoth(ciscoCPU+"12."+r.Instance, ciscoCPU+"13."+r.Instance)})
		}
	}
	if len(h.Memory) == 0 {
		for _, r := range a.table(3) {
			used, ok := r.num(ciscoPool + "5")
			free, both := r.num(ciscoPool + "6")
			if ok && both && used+free > 0 {
				h.Memory = append(h.Memory, Store{Name: r.text(ciscoPool + "2"), Size: used + free, Used: used,
					Formula: ofBoth(ciscoPool+"5."+r.Instance, ciscoPool+"6."+r.Instance)})
			}
		}
	}
	if total, ok := kb(ucd + "4.5.0"); ok && len(h.Memory) == 0 && total > 0 {
		m := Store{Size: total, Formula: "(" + ucd + "4.5.0"}
		for _, oid := range []string{ucd + "4.6.0", ucd + "4.14.0", ucd + "4.15.0"} { // free, buffers, cached
			v, ok := kb(oid)
			if !ok {
				continue
			}
			if m.Formula += " - " + oid; oid == ucd+"4.6.0" {
				m.Used = total - v
			} else {
				m.Cache += v
			}
		}
		if m.Used > 0 && m.Cache <= m.Used {
			m.Formula = share(m.Formula+")", ucd+"4.5.0")
			h.Memory = []Store{m}
		}
	}
	if use, ok := numberOf(a.Objects[fortinet+"4.0"]); ok && len(h.Memory) == 0 {
		total, _ := kb(fortinet + "5.0")
		h.Memory = []Store{{Size: total, Used: total * use / 100, Formula: fortinet + "4.0"}}
	}
	if v, ok := numberOf(a.Objects[fortinet+"3.0"]); ok && len(h.Processors) == 0 {
		processor(fortinet+"3.0", "", v)
	}
	if size, ok := kb(fortinet + "7.0"); ok && size > 0 && len(h.Disks) == 0 { // in megabytes, 0 on a model without one
		used, _ := kb(fortinet + "6.0")
		h.Disks = []Store{{Size: size * 1024, Used: used * 1024, Formula: share(fortinet+"6.0", fortinet+"7.0")}}
	}
	if n := len(loads); n > 0 && n <= calc.MaxOIDs {
		if h.Formula = strings.Join(loads, " + "); n > 1 {
			h.Formula = "(" + h.Formula + ") / " + strconv.Itoa(n)
		}
	}

	var average [3]float64
	known := true
	for i := range average {
		// laLoad is the number in text: SMI has no decimals.
		v, err := strconv.ParseFloat(strings.TrimSpace(textOf(a.Objects[fmt.Sprintf(ucd+"10.1.3.%d", i+1)])), 64)
		average[i], known = v, known && err == nil && !math.IsNaN(v)
	}
	if known {
		h.Average = &average
	}
	return h
}

// share is a formula in percent, and ofBoth the share of the used in what is
// used and free together.
func share(used, size string) string  { return used + " / " + size + " * 100" }
func ofBoth(used, free string) string { return share(used, "("+used+" + "+free+")") }

// storeName is a store's name without the serial number Windows puts in it:
// "C:\ Label:System  Serial Number 7c2f9a10".
func storeName(s string) string {
	s, _, _ = strings.Cut(s, "  Serial Number")
	drive, label, labelled := strings.Cut(s, " Label:")
	if !labelled {
		return s
	}
	return strings.TrimSpace(drive + " " + label)
}

// Ports are the interfaces as pkg/traffic reads them, and what else is said of
// each, by ifIndex. Two of them give what goes through each.
type Ports struct {
	Reading *traffic.Reading
	Also    map[int]PortAlso
}

type PortAlso struct {
	MAC string
	MTU int
	// Addresses are its IP addresses, with the length of their prefix.
	Addresses []string
}

func readPorts(a Answer) *Ports {
	p := &Ports{Also: map[int]PortAlso{}}
	var rows []traffic.Row
	for _, r := range a.table(0) {
		index, err := strconv.Atoi(r.Instance)
		if err != nil {
			continue
		}
		cells := map[string]traffic.Cell{}
		for col, v := range r.Cells {
			c := traffic.Cell{}
			if n, ok := numberOf(v); ok {
				c.Num = &n
			} else {
				c.Text = textOf(v)
			}
			cells[col] = c
		}
		rows = append(rows, traffic.Row{Index: index, Cells: cells})
		mtu, _ := r.num(ifEntry + "4")
		p.Also[index] = PortAlso{MAC: macOf(r.Cells[ifEntry+"6"]), MTU: int(mtu)}
	}
	p.Reading = traffic.Read(rows, a.At, nil)
	p.Reading.More = a.More

	add := func(index int, addr netip.Addr, bits int) {
		also, known := p.Also[index]
		if !known || !addr.IsValid() {
			return
		}
		said := addr.String()
		if bits >= 0 && bits <= addr.BitLen() {
			said += "/" + strconv.Itoa(bits)
		}
		// Both tables list an IPv4 address: the first to give its prefix does.
		if i := slices.IndexFunc(also.Addresses, func(s string) bool { return s == addr.String() || strings.HasPrefix(s, addr.String()+"/") }); i >= 0 {
			if !strings.Contains(also.Addresses[i], "/") {
				also.Addresses[i] = said
			}
		} else {
			also.Addresses = append(also.Addresses, said)
		}
		p.Also[index] = also
	}
	for _, r := range a.table(1) {
		addr, err := netip.ParseAddr(r.Instance)
		index, ok := r.num(ipAddr + "2")
		if err == nil && ok {
			add(int(index), addr, maskBits(r.text(ipAddr+"3")))
		}
	}
	for _, r := range a.table(2) {
		if kind, ok := r.num(ipAddress + "4"); ok && kind != 1 { // unicast
			continue
		}
		index, ok := r.num(ipAddress + "3")
		if !ok {
			continue
		}
		// ipAddressPrefix points at the prefix's row, whose index ends with its
		// length; at zeroDotZero when there is none.
		bits := -1
		if prefix := strings.TrimPrefix(r.text(ipAddress+"5"), "."); prefix != "" && prefix != "0.0" {
			bits, _ = strconv.Atoi(prefix[strings.LastIndexByte(prefix, '.')+1:])
		}
		add(int(index), addressOf(r.Instance), bits)
	}
	return p
}

// addressOf reads the index of ipAddressTable: the kind, the length, then the
// octets, a zone after an address of one interface.
func addressOf(instance string) netip.Addr {
	arcs := strings.Split(instance, ".")
	if len(arcs) < 2 {
		return netip.Addr{}
	}
	n, err := strconv.Atoi(arcs[1])
	want := map[string]int{"1": 4, "2": 16, "3": 4, "4": 16}[arcs[0]]
	if err != nil || want == 0 || n < want || len(arcs) != 2+n {
		return netip.Addr{}
	}
	b := make([]byte, want)
	for i := range b {
		v, err := strconv.ParseUint(arcs[2+i], 10, 8)
		if err != nil {
			return netip.Addr{}
		}
		b[i] = byte(v)
	}
	addr, _ := netip.AddrFromSlice(b)
	return addr
}

// maskBits is the length of a mask's prefix, or -1 for what is none.
func maskBits(mask string) int {
	m, err := netip.ParseAddr(mask)
	if err != nil || !m.Is4() {
		return -1
	}
	bits, ended := 0, false
	for _, b := range m.As4() {
		for i := 7; i >= 0; i-- {
			switch set := b>>i&1 == 1; {
			case set && ended:
				return -1
			case set:
				bits++
			default:
				ended = true
			}
		}
	}
	return bits
}

// Process is one that runs on the device.
type Process struct {
	PID              int
	Name, Path, Args string
	// Running is hrSWRunStatus's running: it has the processor, and does not
	// wait for something.
	Running bool
	// CPU is the processor time it has had since it started, and Memory what it
	// holds, in bytes; nil on an agent that does not say.
	CPU    *time.Duration
	Memory *float64
}

func readProcesses(rows []Row) []Process {
	var out []Process
	for _, r := range rows {
		pid, err := strconv.Atoi(r.Instance)
		if err != nil {
			continue
		}
		p := Process{PID: pid, Name: r.text(hrRun + "2"), Path: r.text(hrRun + "4"), Args: r.text(hrRun + "5")}
		status, _ := r.num(hrRun + "7")
		p.Running = status == 1
		if v, ok := r.num(hrPerf + "1"); ok {
			d := ticks(v)
			p.CPU = &d
		}
		if v, ok := r.num(hrPerf + "2"); ok {
			v *= 1024
			p.Memory = &v
		}
		if p.Name == "" && p.Path == "" {
			continue // one that ended while the table was read
		}
		out = append(out, p)
	}
	return out
}

// Package is a program installed.
type Package struct {
	Name string
	// Installed is when, the zero time when the agent does not know.
	Installed time.Time
}

func readSoftware(rows []Row) []Package {
	var out []Package
	for _, r := range rows {
		p := Package{Name: r.text(hrInstalled + "2"), Installed: dateOf(r.Cells[hrInstalled+"5"])}
		if p.Name != "" {
			out = append(out, p)
		}
	}
	return out
}

func (r Row) num(column string) (float64, bool) { return numberOf(r.Cells[column]) }
func (r Row) text(column string) string         { return textOf(r.Cells[column]) }

// ticks is a duration in hundredths of a second.
func ticks(v float64) time.Duration { return time.Duration(v) * 10 * time.Millisecond }

func numberOf(p gosnmp.SnmpPDU) (float64, bool) {
	switch p.Type {
	case gosnmp.Integer, gosnmp.Counter32, gosnmp.Gauge32, gosnmp.TimeTicks, gosnmp.Counter64, gosnmp.Uinteger32:
		f, _ := new(big.Float).SetInt(gosnmp.ToBigInt(p.Value)).Float64()
		return f, true
	}
	return 0, false
}

// textOf is a string as the device means it: its octets without the zeros
// Windows ends them with, and read as Latin-1 when they are not UTF-8.
func textOf(p gosnmp.SnmpPDU) string {
	switch v := p.Value.(type) {
	case []byte:
		s := strings.TrimRight(string(v), "\x00")
		if !utf8.ValidString(s) {
			runes := make([]rune, len(s))
			for i := range len(s) {
				runes[i] = rune(s[i])
			}
			s = string(runes)
		}
		return strings.TrimSpace(s)
	case string:
		return v
	}
	return ""
}

func macOf(p gosnmp.SnmpPDU) string {
	b, ok := p.Value.([]byte)
	if !ok || len(b) != 6 || slices.Equal(b, make([]byte, 6)) {
		return ""
	}
	return net.HardwareAddr(b).String()
}

// dateOf reads a DateAndTime (RFC 2579), of 8 octets or, with a time zone, 11.
func dateOf(p gosnmp.SnmpPDU) time.Time {
	b, ok := p.Value.([]byte)
	if !ok || len(b) != 8 && len(b) != 11 {
		return time.Time{}
	}
	year := int(b[0])<<8 | int(b[1])
	if year < 1970 || b[2] < 1 || b[2] > 12 || b[3] < 1 || b[3] > 31 {
		return time.Time{} // 0000-01-01 is how an agent says it does not know
	}
	zone := time.Local
	if len(b) == 11 {
		offset := (int(b[9])*60 + int(b[10])) * 60
		if b[8] == '-' {
			offset = -offset
		}
		zone = time.FixedZone("", offset)
	}
	return time.Date(year, time.Month(b[2]), int(b[3]), int(b[4]), int(b[5]), int(b[6]), 0, zone)
}
