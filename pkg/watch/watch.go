// Package watch sorts what is monitored by what it is about, and says how it is: a
// port, a disk, a processor; normal, or in alert. It is pure. A person files nothing:
// the OIDs a value is made of say it.
package watch

import (
	"slices"
	"strconv"
	"strings"
)

// Family is a kind of thing that is watched.
type Family string

// The families, in the order they are listed in.
const (
	Processor Family = "processor"
	Memory    Family = "memory"
	Disk      Family = "disk"
	Port      Family = "port"
	Sensor    Family = "sensor"
	Power     Family = "power"
	Wireless  Family = "wireless"
	Routing   Family = "routing"
	Printer   Family = "printer"
	// System is the device itself: since when it runs, how many processes it has.
	System Family = "system"
	Other  Family = "other"
)

// Families are all of them.
var Families = []Family{Processor, Memory, Disk, Port, Sensor, Power, Wireless, Routing, Printer, System, Other}

// Quantity is what is read of it, "" for what has no words of its own.
type Quantity string

const (
	State      Quantity = "state"
	InUse      Quantity = "inUse"
	OutUse     Quantity = "outUse"
	InBits     Quantity = "inBits"
	OutBits    Quantity = "outBits"
	InErrors   Quantity = "inErrors"
	OutErrors  Quantity = "outErrors"
	InDropped  Quantity = "inDropped"
	OutDropped Quantity = "outDropped"
	// Used is the share of a disk or of a memory, and Left what there is still.
	Used Quantity = "used"
	Left Quantity = "left"
	// Load is a processor's, or a UPS's, in percent.
	Load        Quantity = "load"
	Uptime      Quantity = "uptime"
	Temperature Quantity = "temperature"
	// Charge is a battery's, and Runtime the minutes it lasts.
	Charge  Quantity = "charge"
	Runtime Quantity = "runtime"
)

// Fills says that the higher it is the worse, up to 100 %: what a device is told by
// when nothing is wrong with it.
func (q Quantity) Fills() bool { return slices.Contains([]Quantity{InUse, OutUse, Used, Load}, q) }

// Place is where a value is filed.
type Place struct {
	Family Family
	// Row tells the port, the disk or the sensor from the others of its family: the
	// instance its table has it under. "" is a value of the whole device.
	Row      string
	Quantity Quantity
}

// object is what is known of a subtree. A table's has its columns under it, and what
// follows the column is the row; a scalar's row is none.
type object struct {
	oid    string
	family Family
	table  bool
	// row begins the row's name, where two tables of one family count their rows apart.
	row string
	// quantities are the columns', or for a scalar's subtree what follows it, and
	// families those that are of another.
	quantities map[string]Quantity
	families   map[string]Family
}

const (
	ifEntry   = "1.3.6.1.2.1.2.2.1"
	ifXEntry  = "1.3.6.1.2.1.31.1.1.1"
	hrStorage = "1.3.6.1.2.1.25.2.3.1"
	private   = "1.3.6.1.4.1."
)

// objects are looked through for the longest that holds an OID.
var objects = []object{
	{oid: ifEntry, family: Port, table: true, quantities: map[string]Quantity{
		"8": State, "10": InBits, "16": OutBits, "13": InDropped, "19": OutDropped, "14": InErrors, "20": OutErrors}},
	{oid: ifXEntry, family: Port, table: true, quantities: map[string]Quantity{"6": InBits, "10": OutBits}},
	{oid: "1.3.6.1.2.1.10.7.2.1", family: Port, table: true}, // EtherLike-MIB

	{oid: hrStorage, family: Disk, table: true, row: "s"},
	{oid: "1.3.6.1.2.1.25.3.3.1", family: Processor, table: true, quantities: map[string]Quantity{"2": Load}},
	{oid: "1.3.6.1.2.1.25.1", family: System, quantities: map[string]Quantity{"1.0": Uptime}},
	{oid: "1.3.6.1.2.1.1", family: System, quantities: map[string]Quantity{"3.0": Uptime}},
	{oid: "1.3.6.1.2.1.25.4", family: System}, // its processes
	{oid: "1.3.6.1.2.1.2.1", family: System},
	{oid: "1.3.6.1.2.1.4", family: System}, // IP, TCP and UDP as a whole
	{oid: "1.3.6.1.2.1.5", family: System},
	{oid: "1.3.6.1.2.1.6", family: System},
	{oid: "1.3.6.1.2.1.7", family: System},
	{oid: "1.3.6.1.2.1.11", family: System},
	{oid: "1.3.6.1.2.1.31.1.5", family: System},
	{oid: "1.3.6.1.2.1.25.3.5", family: Printer},
	{oid: "1.3.6.1.2.1.43", family: Printer},

	// UCD-SNMP-MIB, which is net-snmp's.
	{oid: private + "2021.4", family: Memory},
	{oid: private + "2021.10", family: Processor},
	{oid: private + "2021.11", family: Processor},
	{oid: private + "2021.9.1", family: Disk, table: true, row: "d", quantities: map[string]Quantity{"9": Used}},
	{oid: private + "2021.13.16", family: Sensor},
	{oid: private + "2021.13.16.2.1", family: Sensor, table: true, row: "t"},
	{oid: private + "2021.13.16.3.1", family: Sensor, table: true, row: "f"},
	{oid: private + "2021.13.16.4.1", family: Sensor, table: true, row: "p"},

	{oid: "1.3.6.1.2.1.99.1.1.1", family: Sensor, table: true, row: "e", quantities: map[string]Quantity{"5": State}},
	{oid: "1.3.6.1.2.1.131.1.1.1", family: Sensor, table: true, row: "e", quantities: map[string]Quantity{"3": State}}, // ENTITY-STATE-MIB
	{oid: private + "9.9.91", family: Sensor}, // CISCO-ENTITY-SENSOR-MIB
	{oid: private + "9.9.13.1.3.1", family: Sensor, table: true, row: "t", quantities: map[string]Quantity{"3": Temperature, "6": State}},
	{oid: private + "9.9.13.1.4.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"3": State}},
	{oid: private + "9.9.13.1.5.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"3": State}},
	{oid: private + "674.10892", family: Sensor}, // Dell's servers
	{oid: private + "674.10892.5.2.1", family: System, quantities: map[string]Quantity{"0": State}},
	{oid: private + "674.10892.5.4.700.20.1", family: Sensor, table: true, row: "t", quantities: map[string]Quantity{"5": State, "6": Temperature}},
	{oid: private + "674.10892.5.4.700.12.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"5": State}},
	{oid: private + "674.10892.5.4.600.12.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"5": State}},
	{oid: private + "674.10892.5.5.1.20.130.4.1", family: Disk, table: true, row: "y", quantities: map[string]Quantity{"24": State}},
	{oid: private + "674.10892.5.5.1.20.140.1.1", family: Disk, table: true, row: "v", quantities: map[string]Quantity{"20": State}},
	{oid: private + "232", family: Sensor}, // HPE's

	{oid: private + "9.9.109.1.1.1.1", family: Processor, table: true, quantities: map[string]Quantity{
		"6": Load, "7": Load, "8": Load, "10": Load, "11": Load}, families: map[string]Family{"12": Memory, "13": Memory}},
	{oid: private + "9.2.1.56", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "9.2.1.57", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "9.2.1.58", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "9.9.48.1.1.1", family: Memory, table: true},
	{oid: private + "9.9.221.1.1.1.1", family: Memory, table: true, row: "e"},

	{oid: private + "11.2.14.11.5.1.9.6", family: Processor, quantities: map[string]Quantity{"1.0": Load}},
	{oid: private + "11.2.14.11.5.1.1.2.1.1.1", family: Memory, table: true},
	{oid: private + "11.2.14.11.1.2.6.1", family: Sensor, table: true, row: "h", quantities: map[string]Quantity{"4": State}},

	{oid: private + "2636.3.1.13.1", family: Sensor, table: true, quantities: map[string]Quantity{"7": Temperature, "8": Load, "11": Used}, // Juniper
		families: map[string]Family{"8": Processor, "11": Memory}},
	{oid: private + "2636.3.4.2", family: System, quantities: map[string]Quantity{"2.1.0": State, "3.1.0": State}}, // its alarms
	{oid: private + "9.9.500.1.1", family: System, quantities: map[string]Quantity{"3.0": State}},                  // a stack of Catalysts
	{oid: private + "9.9.500.1.2.1.1", family: System, table: true, row: "m", quantities: map[string]Quantity{"6": State}},
	{oid: private + "2011.5.25.31.1.1.10.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"7": State}},
	{oid: private + "2011.5.25.31.1.1.18.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"6": State}},
	{oid: private + "2011.5.25.31.1.1.1.1", family: Sensor, table: true, quantities: map[string]Quantity{"5": Load, "7": Used, "11": Temperature}, // Huawei
		families: map[string]Family{"5": Processor, "7": Memory}},
	{oid: private + "25506.2.6.1.1.1.1", family: Sensor, table: true, quantities: map[string]Quantity{"6": Load, "8": Used, "12": Temperature}, // H3C
		families: map[string]Family{"6": Processor, "8": Memory}},
	{oid: private + "1991.1.1.2.1.52", family: Processor, quantities: map[string]Quantity{"0": Load}}, // Ruckus, once Brocade
	{oid: private + "1991.1.1.2.1.53", family: Memory, quantities: map[string]Quantity{"0": Used}},
	{oid: private + "1991.1.1.2.13.1.1", family: Sensor, table: true, quantities: map[string]Quantity{"4": Temperature}},
	{oid: private + "1916.1.32.1.2", family: Processor, quantities: map[string]Quantity{"0": Load}}, // Extreme

	{oid: private + "47196.4.1.1.3.22.1.0.1.1", family: Processor, table: true, quantities: map[string]Quantity{"3": Load, "4": Used}, // Aruba's CX
		families: map[string]Family{"4": Memory}},
	{oid: private + "47196.4.1.1.3.11.2.1.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"11": State}},
	{oid: private + "47196.4.1.1.3.11.3.1.1", family: Sensor, table: true, row: "t", quantities: map[string]Quantity{"7": Temperature}},
	{oid: private + "47196.4.1.1.3.11.5.1.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"10": State}},
	{oid: private + "47196.4.1.1.3.8.1.1.1", family: Power, table: true, row: "p"},
	{oid: private + "11863.6.4.1.1.1.1", family: Processor, table: true, quantities: map[string]Quantity{"2": Load}}, // TP-Link
	{oid: private + "11863.6.4.1.2.1.1", family: Memory, table: true, quantities: map[string]Quantity{"2": Used}},
	{oid: private + "11863.6.56.1.1", family: Power},
	{oid: private + "11863.6.56.1.1.2.1.1", family: Power, table: true, row: "p", quantities: map[string]Quantity{"11": State}},
	{oid: private + "9.9.305.1.1.1", family: Processor, quantities: map[string]Quantity{"0": Load}}, // Cisco's Nexus
	{oid: private + "9.9.305.1.1.2", family: Memory, quantities: map[string]Quantity{"0": Used}},
	{oid: private + "9.9.91.1.1.1.1", family: Sensor, table: true, row: "e"},
	{oid: private + "9.9.117.1.1.2.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"2": State}},
	{oid: private + "9.9.117.1.4.1.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"1": State}},
	{oid: private + "9.9.807", family: System}, // the two of a pair, and their vPCs
	{oid: private + "9.9.807.1.4.2.1", family: Port, table: true, row: "v", quantities: map[string]Quantity{"4": State}},

	{oid: private + "1588.2.1.1.1.1.7", family: System, quantities: map[string]Quantity{"0": State}}, // Brocade's Fibre Channel
	{oid: private + "1588.2.1.1.1.1.22.1", family: Sensor, table: true, row: "e", quantities: map[string]Quantity{"3": State}},
	{oid: private + "1588.2.1.1.1.2.9.1", family: Port, table: true, row: "i", quantities: map[string]Quantity{"6": State}},
	{oid: private + "1588.2.1.1.1.6.2.1", family: Port, table: true, row: "f", quantities: map[string]Quantity{"4": State}},
	{oid: private + "1588.2.1.1.1.26.1", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "1588.2.1.1.1.26.6", family: Memory, quantities: map[string]Quantity{"0": Used}},

	{oid: private + "3375.2", family: System}, // F5: its pair, its connections, what it balances
	{oid: private + "3375.2.1.1.2.1.44", family: Memory},
	{oid: private + "3375.2.1.1.2.1.45", family: Memory},
	{oid: private + "3375.2.1.1.2.20.29", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "3375.2.1.3.2.1.2.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"2": State}},
	{oid: private + "3375.2.1.3.2.2.2.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"2": State}},
	{oid: private + "3375.2.1.3.2.3.2.1", family: Sensor, table: true, row: "t", quantities: map[string]Quantity{"2": Temperature}},
	{oid: private + "3375.2.2.5.5.2.1", family: System, table: true, row: "g", quantities: map[string]Quantity{"2": State}},
	{oid: private + "3375.2.2.5.6.2.1", family: System, table: true, row: "m", quantities: map[string]Quantity{"5": State}},
	{oid: private + "3375.2.2.10.2.3.1", family: System, table: true, row: "v"},
	{oid: private + "3375.2.2.10.13.2.1", family: System, table: true, row: "v", quantities: map[string]Quantity{"2": State}},

	{oid: private + "5597.30.0", family: System}, // Meinberg: a time server, its satellites and what it serves
	{oid: private + "5597.30.0.5.0.2.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"2": State}},
	{oid: private + "5597.30.0.5.1.2.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"3": State}},
	{oid: private + "5597.30.0.5.2", family: Sensor, quantities: map[string]Quantity{"1.0": Temperature}},
	{oid: private + "5597.30.0.7.1.1", family: Port, table: true},

	{oid: private + "368.4.1", family: Sensor}, // Axis's cameras
	{oid: private + "368.4.1.3.1", family: Sensor, table: true, row: "t", quantities: map[string]Quantity{"3": State, "4": Temperature}},
	{oid: private + "368.4.1.8.1", family: Disk, table: true, row: "c", quantities: map[string]Quantity{"3": State}},
	{oid: private + "368.4.1.100.1", family: Memory, quantities: map[string]Quantity{"1.0": Used}},
	{oid: private + "368.4.1.100.2", family: Disk, row: "b", quantities: map[string]Quantity{"1.0": Used}},
	{oid: private + "368.4.1.100.3", family: Processor, quantities: map[string]Quantity{"1.0": Load}},

	{oid: private + "12356.101.4.1.3", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "12356.101.4.1.4", family: Memory, quantities: map[string]Quantity{"0": Used}},
	{oid: private + "12356.101.4.1.5", family: Memory},
	{oid: private + "12356.101.4.1.6", family: Disk, row: "f"},
	{oid: private + "12356.101.4.1.7", family: Disk, row: "f"},
	{oid: private + "12356.101.4.1", family: System},
	{oid: private + "12356.101.4.4", family: Processor},
	{oid: private + "12356.101.12", family: Routing}, // its tunnels
	{oid: private + "12356.101.12.2.2.1", family: Routing, table: true, row: "t", quantities: map[string]Quantity{"20": State}},
	{oid: private + "25461.2.1.2", family: System},                                                    // Palo Alto
	{oid: private + "25461.2.1.2.5", family: Routing},                                                 // those who come in by its VPN
	{oid: private + "9.9.171", family: Routing},                                                       // Cisco's
	{oid: private + "12325.1.200.1", family: System, quantities: map[string]Quantity{"1.1.0": State}}, // pf, FreeBSD's filter
	{oid: private + "12325.1.200.1.8.2.1", family: Port, table: true, row: "f"},

	{oid: private + "14988.1.1.3", family: Sensor, quantities: map[string]Quantity{"10.0": Temperature}},
	{oid: private + "14988.1.1.3.100.1", family: Sensor, table: true, row: "g"},
	{oid: private + "14988.1.1.1", family: Wireless},

	{oid: "1.3.6.1.2.1.33", family: Power, quantities: map[string]Quantity{"1.2.1.0": State, "1.2.3.0": Runtime, "1.2.4.0": Charge, "1.2.7.0": Temperature, "1.4.1.0": State}},
	{oid: private + "534.1.6", family: Sensor, quantities: map[string]Quantity{"1.0": Temperature, "5.0": Temperature}},
	{oid: "1.3.6.1.2.1.33.1.4.4.1", family: Power, table: true, row: "o", quantities: map[string]Quantity{"5": Load}},
	{oid: private + "318.1.1", family: Power, quantities: map[string]Quantity{
		"1.2.1.1.0": State, "1.2.2.1.0": Charge, "1.2.2.2.0": Temperature, "1.2.2.3.0": Runtime, "1.4.1.1.0": State, "1.4.2.3.0": Load}},
	{oid: private + "318.1.1.12.2.3.1.1", family: Power, table: true, row: "l", quantities: map[string]Quantity{"3": State}},
	{oid: private + "534", family: Power}, // Eaton
	// What a switch gives its ports, by its group and its port: POWER-ETHERNET-MIB, and Cisco's beside it.
	{oid: "1.3.6.1.2.1.105.1.1.1", family: Power, table: true, row: "p", quantities: map[string]Quantity{"6": State}},
	{oid: "1.3.6.1.2.1.105.1.3.1.1", family: Power, table: true, row: "g"},
	{oid: private + "9.9.402.1.2.1", family: Power, table: true, row: "p"},

	{oid: private + "41112.1.6", family: Wireless}, // UniFi
	{oid: private + "41112.1.6.1.1.1", family: Wireless, table: true, row: "r"},
	{oid: private + "41112.1.6.1.2.1", family: Wireless, table: true, row: "v"},
	{oid: private + "14179", family: Wireless}, // Cisco's controllers
	{oid: private + "14179.1.1.5", family: Memory},
	{oid: private + "14179.1.1.5.1", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "14179.2.3.1", family: Sensor, quantities: map[string]Quantity{"13.0": Temperature}},
	{oid: private + "14179.2.5", family: System}, // the RADIUS servers it asks
	{oid: private + "14179.2.1.1.1", family: Wireless, table: true, row: "w"},
	{oid: private + "14179.2.2.1.1", family: Wireless, table: true, row: "a", quantities: map[string]Quantity{"6": State}},
	{oid: private + "14179.2.2.13.1", family: Wireless, table: true, row: "l"},
	{oid: private + "9.9.618", family: Wireless},
	{oid: private + "9.9.273", family: Wireless}, // Cisco's access points
	{oid: private + "14823", family: Wireless},   // Aruba
	{oid: "1.2.840.10036", family: Wireless},     // IEEE802dot11-MIB

	{oid: "1.3.6.1.2.1.15", family: Routing}, // BGP
	{oid: "1.3.6.1.2.1.15.3.1", family: Routing, table: true, row: "b", quantities: map[string]Quantity{"2": State}},
	{oid: "1.3.6.1.2.1.14", family: Routing}, // OSPF
	{oid: "1.3.6.1.2.1.14.10.1", family: Routing, table: true, row: "o", quantities: map[string]Quantity{"6": State}},
	{oid: "1.3.6.1.2.1.68", family: Routing}, // VRRP
	{oid: "1.3.6.1.2.1.207", family: Routing},
	{oid: private + "9.9.106", family: Routing}, // HSRP
	{oid: private + "9.9.449", family: Routing}, // EIGRP

	{oid: private + "6876", family: System}, // VMware
	{oid: private + "6876.3.5.2.1", family: Disk, table: true, row: "a", quantities: map[string]Quantity{"4": State}},
	{oid: private + "6876.4.20.3.1", family: Sensor, table: true, row: "h", quantities: map[string]Quantity{"3": State}},

	// Synology's disks and volumes.
	{oid: private + "6574.1", family: System, quantities: map[string]Quantity{"2.0": Temperature}},
	{oid: private + "6574.2.1.1", family: Disk, table: true, row: "y", quantities: map[string]Quantity{"5": State, "6": Temperature}},
	{oid: private + "6574.3.1.1", family: Disk, table: true, row: "v", quantities: map[string]Quantity{"3": State}},
	// TrueNAS's pools and disks, and what it reads from its memory.
	{oid: private + "50536.1", family: Memory},
	{oid: private + "50536.1.1.1.1", family: Disk, table: true, row: "o"},
	{oid: private + "50536.3.1", family: Disk, table: true, row: "y", quantities: map[string]Quantity{"3": Temperature}},
	// QNAP's: the system, its disks and volumes, then what its storage manager says.
	{oid: private + "24681.1", family: System},
	{oid: private + "24681.1.3.1", family: Processor, quantities: map[string]Quantity{"0": Load}},
	{oid: private + "24681.1.3.2", family: Memory},
	{oid: private + "24681.1.3.3", family: Memory},
	{oid: private + "24681.1.3.5", family: Sensor, quantities: map[string]Quantity{"0": Temperature}},
	{oid: private + "24681.1.3.6", family: Sensor, quantities: map[string]Quantity{"0": Temperature}},
	{oid: private + "24681.1.3.11.1", family: Disk, table: true, row: "y", quantities: map[string]Quantity{"3": Temperature, "4": State}},
	{oid: private + "24681.1.3.17.1", family: Disk, table: true, row: "v"},
	{oid: private + "24681.1.4.1.1.1.1.2.2.1", family: Sensor, table: true, row: "f", quantities: map[string]Quantity{"4": State}},
	{oid: private + "24681.1.4.1.1.1.1.3.2.1", family: Sensor, table: true, row: "p", quantities: map[string]Quantity{"4": State}},
	{oid: private + "24681.1.4.1.1.1.1.5.2.1", family: Disk, table: true, row: "y", quantities: map[string]Quantity{"5": State, "6": Temperature}},
	{oid: private + "24681.1.4.1.1.1.2.2.2.1", family: Disk, table: true, row: "o", quantities: map[string]Quantity{"5": State}},
}

// columnsOf the formulas are recognised by.
const (
	ifSpeed     = ifEntry + ".5."
	ifHighSpeed = ifXEntry + ".15."
	storageSize = hrStorage + ".5."
	storageUsed = hrStorage + ".6."
)

// Of is where a value is filed, by the OIDs it is made of, in the order it reads them:
// one for what is read as it is. unit is the one it is given in.
func Of(oids []string, unit string) Place {
	if len(oids) == 0 {
		return Place{Family: Other}
	}
	first := strings.TrimPrefix(oids[0], ".")
	p := ofOID(first)
	for _, o := range oids[1:] {
		if q := ofOID(strings.TrimPrefix(o, ".")); q.Family == p.Family && q.Row != p.Row {
			p.Row = "" // the mean of several
		}
	}
	if len(oids) == 1 && unit != "%" {
		return p
	}
	holds := func(column string) bool {
		return slices.ContainsFunc(oids, func(o string) bool { return strings.HasPrefix(strings.TrimPrefix(o, "."), column) })
	}
	switch {
	case p.Family == Port:
		// The octets over the speed; without it they are bits per second.
		if holds(ifSpeed) || holds(ifHighSpeed) {
			switch p.Quantity {
			case InBits:
				p.Quantity = InUse
			case OutBits:
				p.Quantity = OutUse
			}
		}
	case strings.HasPrefix(first, hrStorage+"."):
		switch {
		case unit == "%":
			p.Quantity = Used
		case strings.HasPrefix(first, storageSize) && holds(storageUsed):
			p.Quantity = Left
		}
	case unit != "%":
		p.Quantity = ""
	case p.Family == Processor:
		p.Quantity = Load
	case p.Family == Memory || p.Family == Disk:
		p.Quantity = Used
	}
	return p
}

func ofOID(oid string) Place {
	var found *object
	for i := range objects {
		if o := &objects[i]; (found == nil || len(o.oid) > len(found.oid)) && strings.HasPrefix(oid, o.oid+".") {
			found = o
		}
	}
	if found == nil {
		return Place{Family: Other}
	}
	rest := oid[len(found.oid)+1:]
	if !found.table {
		return Place{Family: found.family, Row: found.row, Quantity: found.quantities[rest]}
	}
	column, row, _ := strings.Cut(rest, ".")
	p := Place{Family: found.family, Row: found.row + row, Quantity: found.quantities[column]}
	if other, ok := found.families[column]; ok {
		p.Family = other
	}
	return p
}

// memories are how the storage of a device calls what is no disk (hrStorageDescr).
var memories = []string{"memory", "swap", "buffers", "mémoire", "speicher"}

// Called is the place once it is known what the device calls its row: HOST-RESOURCES-MIB
// lists the memory of a server among its disks.
func (p Place) Called(name string) Place {
	if p.Family != Disk || !strings.HasPrefix(p.Row, "s") {
		return p
	}
	name = strings.ToLower(name)
	if strings.HasPrefix(name, "/") || len(name) > 1 && name[1] == ':' {
		return p // a folder may be called memory
	}
	if slices.ContainsFunc(memories, func(word string) bool { return strings.Contains(name, word) }) {
		p.Family = Memory
	}
	return p
}

// Condition is how a value, or a device, is: the higher, the more it matters.
type Condition int

const (
	// Unread is what has not been read yet.
	Unread Condition = iota
	Paused
	Normal
	// Attention is a value past its first level, or past its limit and not yet for as
	// long as it takes.
	Attention
	Alert
	// Silent is a device that does not answer.
	Silent
)

// Limits are what a value is held to.
type Limits struct {
	Min, Max         *float64
	WarnMin, WarnMax *float64
	// Is are the states that are wrong, by the value read.
	Is map[string]string
}

func (l Limits) wrong(value *float64) bool {
	_, wrong := l.Is[strconv.FormatFloat(*value, 'f', -1, 64)]
	return wrong
}

// Judge is how a value is within its limits. raised says that the supervision has
// raised an alert about it: past its limit, it is one only then.
func Judge(value *float64, l Limits, raised bool) Condition {
	switch {
	case value == nil:
		return Unread
	case raised:
		return Alert
	case below(value, l.Min) || above(value, l.Max) || below(value, l.WarnMin) || above(value, l.WarnMax) || l.wrong(value):
		return Attention
	}
	return Normal
}

func below(v, bound *float64) bool { return bound != nil && *v < *bound }
func above(v, bound *float64) bool { return bound != nil && *v > *bound }

// Closeness is how near its limit a value is, 1 being on it, or how full it is of 100 %
// without one: what a device is told by is the nearest. ok is false for what neither can
// be said of.
func Closeness(value *float64, l Limits, q Quantity) (float64, bool) {
	switch {
	case value == nil:
		return 0, false
	case l.Max != nil && *l.Max > 0:
		return *value / *l.Max, true
	case l.Min != nil && *l.Min > 0 && *value > 0:
		return *l.Min / *value, true
	case q.Fills():
		return *value / 100, true
	}
	return 0, false
}

// String is what it is called where nobody chose a language.
func (c Condition) String() string {
	return [...]string{"not read yet", "paused", "normal", "attention", "in alert", "not answering"}[min(max(c, Unread), Silent)]
}
