package simulator

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The blocks of a model file: what no list of objects could say of a device
// that has ports — which of them bridge, in which VLANs, who is heard on them,
// what they are screwed into — written once and answered in every standard MIB
// that says any of it (stack.go).

// amount is a number, or the formula it follows.
type amount struct {
	is      float64
	formula string
}

func (a *amount) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &a.formula) == nil {
		return nil
	}
	if json.Unmarshal(b, &a.is) != nil {
		return fmt.Errorf("%s is neither a number nor a formula", clipped(b))
	}
	return nil
}

// whether is true or false, or the formula that says so: anything but 0 is true.
type whether struct {
	is      bool
	formula string
}

func (w *whether) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &w.formula) == nil {
		return nil
	}
	if json.Unmarshal(b, &w.is) != nil {
		return fmt.Errorf("%s is neither true, false nor a formula", clipped(b))
	}
	return nil
}

type customInterface struct {
	// Index is a number, or a template of one for the rows of Each.
	Index           instance       `json:"index"`
	Each            string         `json:"each"`
	Descr           string         `json:"descr"`
	Name            string         `json:"name"`
	Alias           string         `json:"alias"`
	Type            int            `json:"type"`
	MTU             int            `json:"mtu"`
	SpeedMbps       *float64       `json:"speedMbps"`
	Up              whether        `json:"up"`
	AdminDown       whether        `json:"adminDown"`
	InOctetsPerSec  amount         `json:"inOctetsPerSec"`
	OutOctetsPerSec amount         `json:"outOctetsPerSec"`
	ErrorsPerSec    amount         `json:"errorsPerSec"`
	VLAN            oneOrMany[int] `json:"vlan"`
	// Trunk carries every VLAN, Routed is a port of a switch that does not
	// bridge: the one it is managed by.
	Trunk  bool `json:"trunk"`
	Routed bool `json:"routed"`
	// Cage is a port a module goes into, and Fibre one that has fibre in it.
	Cage  bool `json:"cage"`
	Fibre bool `json:"fibre"`
	// Combo is a cage beside a copper port, one of the two being used at a time.
	Combo bool `json:"combo"`
	// Behind is how many machines it bridges for, as a phone does for the computer
	// plugged into it: the switch it is cabled to learns them with it.
	Behind int `json:"behind"`
}

// newer is the first thing of the interface that the first version of the format
// does not have, or empty.
func (c customInterface) newer() string {
	switch {
	case c.Each != "" || bracesPattern.MatchString(string(c.Index)):
		return "each"
	case c.Up.formula+c.AdminDown.formula+c.InOctetsPerSec.formula+c.OutOctetsPerSec.formula+c.ErrorsPerSec.formula != "":
		return "a formula of an interface"
	case len(c.VLAN) > 0 || c.Trunk || c.Routed || c.Cage || c.Fibre || c.Combo || c.Behind != 0:
		return "vlan, trunk, routed, cage, fibre, combo and behind"
	}
	return ""
}

// customSwitching makes a switch of the device: its Ethernet interfaces are the
// bridge's ports, in the order they are written.
type customSwitching struct {
	VLANs []customVLAN `json:"vlans"`
	// Uplink is the port towards the rest of the network, by name.
	Uplink string `json:"uplink"`
	// Stations is how many machines each port that is up has learnt, and
	// UplinkStations how many are behind the uplink.
	Stations       int `json:"stations"`
	UplinkStations int `json:"uplinkStations"`
	Priority       int `json:"priority"`
	// MIB is how it answers what it has learnt.
	MIB string `json:"mib"`
	// Domain is a Cisco's VTP domain.
	Domain string `json:"domain"`
}

type customVLAN struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// The ways a switch says what it has learnt.
const (
	learntBridge = "bridge"   // BRIDGE-MIB, which knows no VLAN
	learntVLAN   = "q-bridge" // Q-BRIDGE-MIB beside it
	learntCisco  = "cisco"    // BRIDGE-MIB one VLAN at a time, and Cisco's own MIBs
)

// customNeighbour is a device heard on a port nothing of the bench is cabled to.
type customNeighbour struct {
	On        string            `json:"on"`
	Name      string            `json:"name"`
	Descr     string            `json:"descr"`
	Port      string            `json:"port"`
	PortDescr string            `json:"portDescr"`
	Platform  string            `json:"platform"`
	Kind      oneOrMany[string] `json:"kind"`
	// Address is what it says it is managed at: a machine of the device's network.
	Address machine `json:"address"`
	// Behind is how many machines it bridges for, learnt on the port with it: the
	// computer plugged into a desk phone.
	Behind int `json:"behind"`
}

var neighbourKinds = map[string]byte{"switch": capBridge, "router": capRouter, "accessPoint": capWLAN, "phone": capTelephone, "host": capStation}

// customPart is a part of the hardware, as ENTITY-MIB lists it.
type customPart struct {
	Index    instance `json:"index"`
	Each     string   `json:"each"`
	In       instance `json:"in"`
	Position instance `json:"position"`
	Class    string   `json:"class"`
	Descr    string   `json:"descr"`
	Name     string   `json:"name"`
	Model    string   `json:"model"`
	Serial   string   `json:"serial"`
	Hardware string   `json:"hardware"`
	Firmware string   `json:"firmware"`
	Software string   `json:"software"`
	Maker    string   `json:"maker"`
	Type     string   `json:"type"`
	// Replaceable is one that is replaced on its own.
	Replaceable bool `json:"replaceable"`
	// Interface is the index of the one a port is.
	Interface instance `json:"interface"`
}

var partClasses = map[string]int{"other": classOther, "chassis": classChassis, "backplane": 4, "container": classContainer,
	"powerSupply": classPowerSupply, "fan": classFan, "sensor": classSensor, "module": classModule, "port": classPort,
	"stack": 11, "cpu": classCPU}

// box is what the blocks of a model file say of its devices, checked.
type box struct {
	sys        systemGroup
	ifs        []boxInterface
	network    *customNetwork
	switching  *customSwitching
	neighbours []boxNeighbour
	parts      []boxPart
	host       *host
	ucd        *ucd
	bgp        *bgp
	tunnels    *tunnels
}

// boxInterface is one interface, or one for every row of a parameter.
type boxInterface struct {
	each                      int
	index, descr, name, alias template
	// f is what is the same for all of them.
	f             iface
	up, adminDown *formula
	rates         [3]*formula // in, out and in error
	vlans         []int
	trunk, routed bool
	behind        int
}

type boxNeighbour struct {
	customNeighbour
	caps byte
}

type boxPart struct {
	each                          int
	index, in, position, port     template
	descr, name, model, serial    template
	class                         int
	hw, fw, sw, maker, vendorType string
	fru                           bool
}

func (m *liveModel) compileBox(f customFile, sys systemGroup) (*box, error) {
	b := &box{sys: sys, network: f.Network, switching: f.Switching}
	var err error
	if b.host, err = m.compileHost(f.Host); err != nil {
		return nil, err
	}
	if b.ucd, err = m.compileUCD(f.UCD); err != nil {
		return nil, err
	}
	if err := m.compileInterfaces(b, f.Interfaces); err != nil {
		return nil, err
	}
	if err := f.Network.check(b, m); err != nil {
		return nil, err
	}
	if b.network == nil && (b.switching != nil || len(f.Neighbours) > 0 || len(f.Hardware) > 0) {
		return nil, errors.New("\"switching\", \"neighbours\" and \"hardware\" are of a device that has a \"network\"")
	}
	if err := b.checkSwitching(m); err != nil {
		return nil, err
	}
	if len(f.Neighbours) > maxCustomPorts {
		return nil, fmt.Errorf("a model hears at most %d neighbours", maxCustomPorts)
	}
	for i, n := range f.Neighbours {
		at := fmt.Sprintf("neighbours[%d]", i)
		if !b.hasPort(m, n.On) {
			return nil, fmt.Errorf("%s: \"on\" is the name of an Ethernet interface, not %q", at, n.On)
		}
		for _, s := range []string{n.Name, n.Descr, n.Port, n.PortDescr, n.Platform} {
			if len(s) > 255 {
				return nil, fmt.Errorf("%s: a text is at most 255 octets", at)
			}
		}
		if n.Behind < 0 || n.Behind > maxCustomPorts {
			return nil, fmt.Errorf("%s: \"behind\" is 0 to %d", at, maxCustomPorts)
		}
		if n.Name == "" || n.Port == "" || len(n.Kind) == 0 {
			return nil, fmt.Errorf("%s: a neighbour has a \"name\", a \"port\" and a \"kind\"", at)
		}
		out := boxNeighbour{customNeighbour: n}
		out.PortDescr = cmp.Or(n.PortDescr, n.Port)
		for _, k := range n.Kind {
			c, ok := neighbourKinds[k]
			if !ok {
				return nil, fmt.Errorf("%s: a \"kind\" is one of %s, not %q", at, strings.Join(sortedKeys(neighbourKinds), ", "), k)
			}
			out.caps |= c
		}
		b.neighbours = append(b.neighbours, out)
	}
	if b.bgp, err = m.compileBGP(f.BGP, f.Network); err != nil {
		return nil, err
	}
	if b.tunnels, err = m.compileTunnels(f.Tunnels, f.Network); err != nil {
		return nil, err
	}
	return b, m.compileParts(b, f.Hardware)
}

// interfaceOf reads one interface.
func (m *liveModel) interfaceOf(i int, c customInterface) (boxInterface, error) {
	var out boxInterface
	fail := func(format string, args ...any) (boxInterface, error) { return out, fmt.Errorf(format, args...) }
	var err error
	if out.each, err = m.eachOf("\"each\"", c.Each); err != nil {
		return out, err
	}
	index := string(c.Index)
	if (index == "" || index == "0") && out.each < 0 {
		index = strconv.Itoa(i + 1)
	}
	descr, name := strings.TrimSpace(c.Descr), strings.TrimSpace(c.Name)
	if descr == "" || len(descr) > 255 {
		return fail("\"descr\" is 1 to 255 octets")
	}
	if len(name) > 64 || len(c.Alias) > 64 {
		return fail("\"name\" and \"alias\" are at most 64 octets")
	}
	for _, t := range []struct {
		to *template
		s  string
	}{{&out.index, index}, {&out.descr, descr}, {&out.name, cmp.Or(name, descr)}} {
		if *t.to, err = m.readTemplate(t.s, out.each); err != nil {
			return out, err
		}
	}
	if out.alias, err = m.readText(c.Alias, out.each); err != nil {
		return out, err
	}
	if out.each >= 0 && !(out.index.varies() && out.name.varies()) {
		return fail("the \"index\" and the \"name\" of each say which row it is, by {#}")
	}
	out.f = iface{ifType: cmp.Or(c.Type, ifTypeEthernet), mtu: cmp.Or(c.MTU, 1500), up: c.Up.is, adminDown: c.AdminDown.is,
		cage: c.Cage || c.Combo, fibre: c.Fibre, either: c.Combo}
	if out.f.ifType < 1 || out.f.ifType > math.MaxInt32 {
		return fail("\"type\" is an IANAifType number")
	}
	if out.f.mtu < 0 || out.f.mtu > math.MaxInt32 {
		return fail("\"mtu\" is 0 to %d", math.MaxInt32)
	}
	speed := 1000.0
	if c.SpeedMbps != nil {
		speed = *c.SpeedMbps
	}
	if !(speed >= 0 && speed <= 1e7) {
		return fail("\"speedMbps\" is 0 to 10000000")
	}
	out.f.speed = uint64(math.Round(speed * 1e6))
	for k, r := range []amount{c.InOctetsPerSec, c.OutOctetsPerSec, c.ErrorsPerSec} {
		if r.formula != "" {
			if out.rates[k], err = m.rateFormula(r.formula, out.each); err != nil {
				return out, err
			}
			continue
		}
		if !(r.is >= 0 && r.is <= maxCustomRate) {
			return fail("a rate is 0 to %g per second", maxCustomRate)
		}
		*[]*float64{&out.f.inRate, &out.f.outRate, &out.f.errorRate}[k] = r.is
	}
	for _, w := range []struct {
		to **formula
		s  string
	}{{&out.up, c.Up.formula}, {&out.adminDown, c.AdminDown.formula}} {
		if w.s == "" {
			continue
		}
		if *w.to, err = m.parseFormula(w.s, out.each); err != nil {
			return out, err
		}
	}
	for _, v := range c.VLAN {
		if v < 1 || v > 4094 {
			return fail("a \"vlan\" is 1 to 4094")
		}
	}
	if c.Trunk && len(c.VLAN) > 0 {
		return fail("a \"trunk\" carries every VLAN, and \"vlan\" is the one of a port that carries one")
	}
	if c.Behind < 0 || c.Behind > maxCustomPorts {
		return fail("\"behind\" is 0 to %d", maxCustomPorts)
	}
	out.vlans, out.trunk, out.routed, out.behind = c.VLAN, c.Trunk, c.Routed, c.Behind
	return out, nil
}

func (m *liveModel) compileInterfaces(b *box, in []customInterface) error {
	count := 0
	for i, c := range in {
		one, err := m.interfaceOf(i, c)
		if err != nil {
			return fmt.Errorf("interfaces[%d]: %w", i, err)
		}
		if count += m.most(one.each); count > MaxCustomInterfaces {
			return fmt.Errorf("a model has at most %d interfaces", MaxCustomInterfaces)
		}
		b.ifs = append(b.ifs, one)
	}
	seen, named := map[string]bool{}, map[string]bool{}
	for i := range b.ifs {
		for _, at := range m.all(b.ifs[i].each) {
			index := b.ifs[i].index.fill(at)
			if n, err := strconv.Atoi(index); err != nil || n < 1 || n > math.MaxInt32 {
				return fmt.Errorf("interfaces[%d]: \"index\" is 1 to %d, not %s", i, math.MaxInt32, index)
			}
			if seen[index] {
				return fmt.Errorf("interfaces[%d]: index %s is given twice", i, index)
			}
			seen[index] = true
			name := b.ifs[i].name.fill(at)
			if named[name] && m.format > 1 {
				return fmt.Errorf("interfaces[%d]: two interfaces are named %q", i, name)
			}
			named[name] = true
		}
	}
	return nil
}

// all are the rows of each a device has at most.
func (m *liveModel) all(each int) []spot {
	if each < 0 {
		return []spot{{}}
	}
	group := 0
	if m.rows[each].per >= 0 {
		group = m.params[each].Max
	}
	out := make([]spot, m.rows[each].most)
	for i := range out {
		out[i] = rowSpot(m.spot(each, i+1, group))
	}
	return out
}

// always are the rows of each a device has however few it is given.
func (m *liveModel) always(each int) []spot {
	rows := m.all(each)
	if each < 0 {
		return rows
	}
	return rows[:m.rows[each].fewest]
}

// hasPort says that a device may have an Ethernet interface of that name.
func (b *box) hasPort(m *liveModel, name string) bool {
	return slices.ContainsFunc(b.ifs, func(c boxInterface) bool {
		return c.f.ifType == ifTypeEthernet && slices.ContainsFunc(m.all(c.each), func(at spot) bool { return c.name.fill(at) == name })
	})
}

// macs are what has a MAC address a file may name: the interfaces every device of the
// model has, by index, and the neighbours.
func (b *box) macs(m *liveModel) map[string]bool {
	out := map[string]bool{}
	for _, c := range b.ifs {
		if !slices.Contains(unaddressed, c.f.ifType) {
			for _, at := range m.all(c.each) {
				out[c.index.fill(at)] = true
			}
		}
	}
	for _, n := range b.neighbours {
		out[n.Name] = true
	}
	return out
}

func (b *box) checkSwitching(m *liveModel) error {
	s := b.switching
	if s == nil {
		if slices.ContainsFunc(b.ifs, func(c boxInterface) bool { return len(c.vlans) > 0 || c.trunk || c.routed }) {
			return errors.New("\"vlan\", \"trunk\" and \"routed\" are of a device that has \"switching\"")
		}
		return nil
	}
	if len(s.VLANs) == 0 || len(s.VLANs) > maxCustomPorts {
		return fmt.Errorf("switching: a switch has 1 to %d VLANs", maxCustomPorts)
	}
	for i, v := range s.VLANs {
		if v.ID < 1 || v.ID > 4094 || v.Name == "" || len(v.Name) > 32 {
			return errors.New("switching: a VLAN has an \"id\", 1 to 4094, and a \"name\" of 1 to 32 octets")
		}
		if slices.ContainsFunc(s.VLANs[:i], func(o customVLAN) bool { return o.ID == v.ID }) {
			return fmt.Errorf("switching: VLAN %d is given twice", v.ID)
		}
	}
	for i, c := range b.ifs {
		for _, v := range c.vlans {
			if !slices.ContainsFunc(s.VLANs, func(o customVLAN) bool { return o.ID == v }) {
				return fmt.Errorf("interfaces[%d]: VLAN %d is none of the switch's", i, v)
			}
		}
	}
	if s.Uplink != "" && !b.hasPort(m, s.Uplink) {
		return fmt.Errorf("switching: \"uplink\" is the name of an Ethernet interface, not %q", s.Uplink)
	}
	if s.Stations < 0 || s.Stations > 64 || s.UplinkStations < 0 || s.UplinkStations > 1000 {
		return errors.New("switching: \"stations\" is 0 to 64, and \"uplinkStations\" 0 to 1000")
	}
	if len(s.Domain) > 32 || s.Domain != "" && s.MIB != learntCisco {
		return fmt.Errorf("switching: \"domain\" is the VTP domain of a \"mib\": %q, 32 octets at most", learntCisco)
	}
	if s.Priority < 0 || s.Priority > 61440 || s.Priority%4096 != 0 {
		return errors.New("switching: \"priority\" is a multiple of 4096, 61440 at most")
	}
	if !slices.Contains([]string{"", learntBridge, learntVLAN, learntCisco}, s.MIB) {
		return fmt.Errorf("switching: \"mib\" is %q, %q or %q, not %q", learntBridge, learntVLAN, learntCisco, s.MIB)
	}
	return nil
}

func (m *liveModel) compileParts(b *box, in []customPart) error {
	count := 0
	for i, c := range in {
		at := fmt.Sprintf("hardware[%d]", i)
		var out boxPart
		var err error
		if out.each, err = m.eachOf(at, c.Each); err != nil {
			return err
		}
		if count += m.most(out.each); count > MaxCustomInstances {
			return fmt.Errorf("a model has at most %d parts of hardware", MaxCustomInstances)
		}
		if out.class = partClasses[c.Class]; out.class == 0 {
			return fmt.Errorf("%s: a \"class\" is one of %s, not %q", at, strings.Join(sortedKeys(partClasses), ", "), c.Class)
		}
		for _, t := range []struct {
			to *template
			s  string
		}{{&out.index, string(c.Index)}, {&out.in, string(cmp.Or(c.In, "0"))}, {&out.position, string(cmp.Or(c.Position, "-1"))},
			{&out.port, string(cmp.Or(c.Interface, "0"))}, {&out.descr, c.Descr}, {&out.name, c.Name}, {&out.model, c.Model}, {&out.serial, c.Serial}} {
			if len(t.s) > 255 {
				return fmt.Errorf("%s: a text is at most 255 octets", at)
			}
			if *t.to, err = m.readText(t.s, out.each); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
		}
		for _, s := range m.all(out.each) {
			if n, err := strconv.Atoi(out.index.fill(s)); err != nil || n < 1 || n > math.MaxInt32 {
				return fmt.Errorf("%s: \"index\" is 1 to %d", at, math.MaxInt32)
			}
			for _, t := range []template{out.in, out.position, out.port} {
				if n, err := strconv.Atoi(t.fill(s)); err != nil || n < -1 || n > math.MaxInt32 {
					return fmt.Errorf("%s: \"in\", \"position\" and \"interface\" are whole numbers", at)
				}
			}
		}
		if c.Type != "" {
			id, err := parseOID(c.Type)
			if err != nil {
				return fmt.Errorf("%s: \"type\": %w", at, err)
			}
			out.vendorType = id.String()
		}
		out.hw, out.fw, out.sw, out.maker, out.fru = c.Hardware, c.Firmware, c.Software, c.Maker, c.Replaceable
		b.parts = append(b.parts, out)
	}
	return nil
}

// rows are the interfaces a device has, in the file's order.
func (b *box) rows(of *liveShape, do func(c *boxInterface, row int, at spot)) {
	for i := range b.ifs {
		c := &b.ifs[i]
		if c.each < 0 {
			do(c, 1, of.at(-1, 0))
			continue
		}
		for row := 1; row <= of.counts[c.each]; row++ {
			do(c, row, of.at(c.each, row))
		}
	}
}

// attached are the machines the device bridges for besides itself, by the port they
// are behind.
func (b *box) attached(m *liveModel) func(Identity) map[string][]net.HardwareAddr {
	if !slices.ContainsFunc(b.ifs, func(c boxInterface) bool { return c.behind > 0 }) {
		return nil
	}
	return func(id Identity) map[string][]net.HardwareAddr {
		out, n := map[string][]net.HardwareAddr{}, uint64(910)
		b.rows(m.shape(id), func(c *boxInterface, _ int, at spot) {
			for range c.behind {
				out[c.name.fill(at)] = append(out[c.name.fill(at)], stationMAC(id.Seed, n))
				n++
			}
		})
		return out
	}
}

// link is whether an interface is up and whether it was shut down, as v says.
func (c *boxInterface) link(v *liveView, row int) (up, adminDown bool) {
	up, adminDown = c.f.up, c.f.adminDown
	if c.up != nil {
		up = c.up.at(v, row) != 0
	}
	if c.adminDown != nil {
		adminDown = c.adminDown.at(v, row) != 0
	}
	return up, adminDown
}

func (c *boxInterface) follows() bool { return c.up != nil || c.adminDown != nil }

// links is the state of every interface that follows a formula, one after
// another: the device's tables are made again when it changes.
func (b *box) links(v *liveView) []byte {
	var out []byte
	for i := range b.ifs {
		c := &b.ifs[i]
		if !c.follows() {
			continue
		}
		for row := 1; row <= v.st.of.rows(c.each); row++ {
			up, down := c.link(v, row)
			state := byte(0)
			if up {
				state = 1
			}
			if down {
				state |= 2
			}
			out = append(out, state)
		}
	}
	return out
}

// down are the ports what v says keeps down, by name.
func (b *box) down(v *liveView) map[string]bool {
	out := map[string]bool{}
	b.rows(v.st.of, func(c *boxInterface, row int, at spot) {
		if up, adminDown := c.link(v, row); c.follows() && (!up || adminDown) {
			out[c.name.fill(at)] = true
		}
	})
	return out
}

// cages are the ports a module goes into, by name.
func (b *box) cages(of *liveShape) map[string]bool {
	out := map[string]bool{}
	b.rows(of, func(c *boxInterface, _ int, at spot) {
		if c.f.cage {
			out[c.name.fill(at)] = true
		}
	})
	return out
}

// plug has the ports of w that have a cable in them start up: a port nothing was
// plugged into starts down.
func (s *liveShape) plug(b *box, w *Wiring) {
	motions := s.starts(nil)
	s.moved = map[[2]int]float64{}
	b.rows(s, func(c *boxInterface, row int, at spot) {
		if !c.follows() {
			return
		}
		if _, cabled := w.Ports[c.name.fill(at)]; !cabled {
			return
		}
		if key, v, ok := s.reach(c, row, motions, func(up, adminDown bool) bool { return up && !adminDown }); ok {
			s.moved[key] = v
		}
	})
}

// reach is the control of the row, and the state of it, that puts an interface
// where want says; false when it is there, or when no control alone does.
func (s *liveShape) reach(c *boxInterface, row int, motions [][]motion, want func(up, adminDown bool) bool) (key [2]int, to float64, ok bool) {
	motions = slices.Clone(motions)
	v := (&liveState{of: s, motions: motions}).view(time.Time{})
	if want(c.link(v, row)) {
		return key, 0, false
	}
	for i := range s.m.controls {
		k := &s.m.controls[i]
		if k.each != c.each || k.level != nil || !(c.up != nil && c.up.controls[i] || c.adminDown != nil && c.adminDown.controls[i]) {
			continue
		}
		is := motions[i]
		for _, st := range k.states {
			motions[i] = slices.Clone(is)
			motions[i][row-1] = motion{to: float64(st.Value), from: float64(st.Value)}
			v.memo = nil
			if want(c.link(v, row)) {
				return [2]int{i, row}, float64(st.Value), true
			}
		}
		motions[i] = is
	}
	return key, 0, false
}

// admin is what a manager that writes 1 or 2 to an interface's ifAdminStatus
// sets, when the file says how it is shut down.
func (s *liveShape) admin(c *boxInterface, row int, motions [][]motion, to int) (key [2]int, v float64, ok bool) {
	shut := func(_, adminDown bool) bool { return adminDown }
	if to == 2 {
		return s.reach(c, row, motions, shut)
	}
	open := func(_, adminDown bool) bool { return !adminDown }
	key, v, ok = s.reach(c, row, motions, open)
	if !ok {
		return key, v, ok
	}
	// Opened again, it is as it was before anybody shut it: with something in it
	// or with nothing.
	at := slices.Clone(motions)
	at[key[0]] = slices.Clone(at[key[0]])
	first := s.start(key[0], key[1])
	at[key[0]][row-1] = motion{from: first, to: first}
	if open(c.link((&liveState{of: s, motions: at}).view(time.Time{}), row)) {
		return key, first, true
	}
	return key, v, true
}

// add adds what the blocks say to the objects of the device id is, whose ports
// are as at says.
func (b *box) add(o *objects, id Identity, of *liveShape, at *liveView) {
	if len(b.ifs) == 0 {
		return
	}
	var ifs []iface
	var sw *bridgeInfo
	if b.switching != nil {
		sw = b.bridge()
	}
	index := map[string]int{} // by name
	vlanIf := map[int]int{}   // the interface routing each VLAN
	starts := of.starts(nil)
	rest := of.first(starts, time.Time{}).view(time.Time{})
	b.rows(of, func(c *boxInterface, row int, s spot) {
		f := c.f
		f.index, _ = strconv.Atoi(c.index.fill(s))
		f.descr, f.name, f.alias = c.descr.fill(s), c.name.fill(s), c.alias.fill(s)
		f.up, f.adminDown = c.link(at, row)
		if f.held = c.follows(); f.held {
			f.plugged, _ = c.link(rest, row)
			if _, _, ok := of.admin(c, row, starts, 2); ok {
				f.admin = func(motions [][]motion, to int) ([2]int, float64, bool) { return of.admin(c, row, motions, to) }
			}
		}
		if !slices.Contains(unaddressed, f.ifType) {
			f.mac = deviceMAC(id.Seed, uint64(f.index))
		}
		f.of = of
		for k, r := range c.rates {
			if r != nil {
				f.by[k] = []formulaAt{{r, row}}
			}
		}
		ifs = append(ifs, f)
		index[f.name] = f.index
		if c.routed && f.ifType == ifTypePropVirtual && len(c.vlans) > 0 {
			vlanIf[c.vlans[(row-1)%len(c.vlans)]] = f.index
		}
		if sw == nil || c.routed || f.ifType != ifTypeEthernet {
			return
		}
		sw.ports = append(sw.ports, f.index)
		port, own := len(sw.ports), 1
		if len(c.vlans) > 0 {
			own = c.vlans[(row-1)%len(c.vlans)]
		}
		if f.name == b.switching.Uplink && f.up && !f.adminDown {
			sw.uplink = port
		}
		for k := range sw.vlans {
			switch v := &sw.vlans[k]; {
			case v.id == own:
				v.untagged = append(v.untagged, port)
			case c.trunk:
				v.tagged = append(v.tagged, port)
			}
		}
	})
	if b.network == nil {
		addInterfaces(o, id.Seed, ifs)
		return
	}
	ifs = append(ifs, b.tunnels.interfaces(id, ifs, at)...)
	s, lan := b.network.stack(id, ifs, at)
	b.bgp.join(&s, id, at)
	s.entity, s.bridge = b.hardware(of), sw
	if b.host != nil {
		s.modules = append(s.modules, moduleHostResources)
	}
	heard := b.heard(id, index, lan)
	if sw != nil {
		sw.fixed = map[int][]net.HardwareAddr{}
		for _, n := range heard {
			if p := slices.Index(sw.ports, n.ifIndex) + 1; p > 0 {
				sw.fixed[p] = slices.Concat(sw.fixed[p], []net.HardwareAddr{n.chassis}, n.behind)
			}
		}
	}
	if sw != nil || len(heard) > 0 {
		s.lldp = &lldpInfo{name: id.Name, descr: b.sys.descr.fill(of.at(-1, 0)), caps: b.network.caps(sw != nil)}
		for _, n := range heard {
			s.lldp.neighbours = append(s.lldp.neighbours, n.neighbour)
		}
	}
	addStack(o, id, s)
	if b.network.CDP {
		var cdp []cdpNeighbour
		for _, n := range heard {
			if n.platform != "" {
				cdp = append(cdp, cdpNeighbour{ifIndex: n.ifIndex, name: n.name, addr: n.addr, version: n.descr, port: cmp.Or(n.portDescr, n.port),
					platform: n.platform, caps: cdpCaps(n.caps), nativeVLAN: 1})
			}
		}
		addCDP(o, id, cdpOf(id, ifs, cdp))
	}
	if sw != nil && sw.perVLAN {
		vlans := make([]vtpVLAN, len(sw.vlans))
		for i, v := range sw.vlans {
			vlans[i] = vtpVLAN{id: v.id, name: v.name, ifIndex: vlanIf[v.id]}
		}
		addVTP(o, cmp.Or(b.switching.Domain, "OFFICE"), vlans)
	}
	b.bgp.add(o, id, at, s)
	b.tunnels.add(o, id, s.addrs[0].prefix.Masked(), at)
}

func (b *box) bridge() *bridgeInfo {
	s := b.switching
	out := &bridgeInfo{stations: s.Stations, uplinkStations: s.UplinkStations, priority: s.Priority, root: fictionalCoreChassis,
		qFDB: s.MIB == learntVLAN, perVLAN: s.MIB == learntCisco}
	for _, v := range s.VLANs {
		out.vlans = append(out.vlans, vlanInfo{id: v.ID, name: v.Name})
	}
	slices.SortFunc(out.vlans, func(a, b vlanInfo) int { return a.id - b.id })
	return out
}

// heardDevice is a neighbour, and what CDP says of it besides.
type heardDevice struct {
	neighbour
	platform string
	behind   []net.HardwareAddr
}

// heard are the devices the model hears where nothing of the bench is cabled: those
// its file says and, on the uplink of a switch that says none there, the core
// every simulated access switch hangs from. That core is one device whichever says it,
// by its name.
func (b *box) heard(id Identity, index map[string]int, lan netip.Prefix) []heardDevice {
	var out []heardDevice
	for i, n := range b.neighbours {
		at, ok := index[n.On]
		if !ok {
			continue
		}
		out = append(out, heardDevice{neighbour{ifIndex: at, name: n.Name, descr: n.Descr, port: n.Port, portDescr: n.PortDescr,
			chassis: peerMAC(id.Seed, 900+uint64(i)), caps: n.caps}, n.Platform, nil})
		if n.Name == fictionalCoreName {
			out[len(out)-1].chassis = fictionalCoreChassis
		}
		if n.Address != (machine{}) {
			out[len(out)-1].addr = n.Address.in(lan)
		}
		for k := range n.Behind {
			out[len(out)-1].behind = append(out[len(out)-1].behind, stationMAC(id.Seed, 920+uint64(i*maxCustomPorts+k)))
		}
	}
	if b.switching == nil {
		return out
	}
	up, ok := index[b.switching.Uplink]
	if ok && !slices.ContainsFunc(out, func(n heardDevice) bool { return n.ifIndex == up }) {
		out = append(out, heardDevice{neighbour{ifIndex: up, name: fictionalCoreName, descr: coreDescr, port: "Te1/1/3",
			portDescr: "TenGigabitEthernet1/1/3", chassis: fictionalCoreChassis, caps: capBridge | capRouter, addr: hostIn(lan, 1)},
			"cisco C9300-24T", nil})
	}
	return out
}

func (b *box) hardware(of *liveShape) []physical {
	var out []physical
	for i := range b.parts {
		c := &b.parts[i]
		add := func(s spot) {
			number := func(t template) int { n, _ := strconv.Atoi(t.fill(s)); return n }
			out = append(out, physical{index: number(c.index), container: number(c.in), relPos: number(c.position), class: c.class,
				descr: c.descr.fill(s), name: c.name.fill(s), model: c.model.fill(s), serial: c.serial.fill(s), hwRev: c.hw, fwRev: c.fw,
				swRev: c.sw, mfg: c.maker, vendorType: c.vendorType, fru: c.fru, ifIndex: number(c.port)})
		}
		if c.each < 0 {
			add(of.at(-1, 0))
			continue
		}
		for row := 1; row <= of.counts[c.each]; row++ {
			add(of.at(c.each, row))
		}
	}
	return out
}

// unaddressed are the types of an interface that has no address of its own.
var unaddressed = []int{ifTypeOther, ifTypeSoftwareLoopback, ifTypePPP, ifTypeTunnel}

// linkNotes are the linkDown and linkUp a device of the file sends by itself, when
// an interface of its may go down: about the first of them that starts as each says,
// or the first of all, until one does.
func (b *box) linkNotes(m *liveModel) []Notification {
	may := func(c boxInterface) bool { return c.follows() }
	if !slices.ContainsFunc(b.ifs, may) {
		may = func(c boxInterface) bool { return b.switching != nil && c.f.ifType == ifTypeEthernet }
	}
	first := slices.IndexFunc(b.ifs, may)
	if first < 0 {
		return nil
	}
	of := m.shape(Identity{})
	starts := of.first(of.starts(nil), time.Time{}).view(time.Time{})
	var out []Notification
	for _, up := range []bool{false, true} {
		c, row := &b.ifs[first], Spot{}
		for i := range b.ifs {
			rows := m.always(b.ifs[i].each)
			k := slices.IndexFunc(rows, func(at spot) bool {
				is, _ := b.ifs[i].link(starts, max(at.Row, 1))
				return is == up
			})
			if k >= 0 && may(b.ifs[i]) {
				c, row = &b.ifs[i], rows[k].Spot
				break
			}
		}
		n := linkNotification(up, 1)
		n.per, n.row = c.each+1, row
		for k, o := range n.Objects {
			t := template{parts: slices.Concat([]templatePart{{text: strings.TrimSuffix(o, "1")}}, c.index.parts)}
			n.of, n.Objects[k] = append(n.of, t), t.fill(n.spot())
		}
		out = append(out, n)
	}
	return out
}
