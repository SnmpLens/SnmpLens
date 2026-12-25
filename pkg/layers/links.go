package layers

import (
	_ "embed"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/portmap"
)

// What a link is: the speed of the ports at its ends, whether it is copper or
// fibre, the module in the port, and the ports that work as one. No single MIB
// says it all and most devices answer one of them: MAU-MIB says what the port is,
// ENTITY-MIB what is plugged into it, EtherLike-MIB how it was negotiated, and
// three tables which ports are one aggregate.

// Medium is what a cable is made of, "" when nobody says.
type Medium string

const (
	Copper    Medium = "copper"
	Fibre     Medium = "fibre"
	Coax      Medium = "coax"
	Backplane Medium = "backplane"
)

// Duplex is how a port was negotiated.
type Duplex string

const (
	Half Duplex = "half"
	Full Duplex = "full"
)

// Ports is what a device says of its own.
type Ports struct {
	Ports []Port `json:"ports,omitempty"`
}

// Port is a port that is up, or one of an aggregate that is not.
type Port struct {
	Index int    `json:"i"`
	Name  string `json:"n,omitempty"`
	Mbps  int    `json:"s,omitempty"`
	Down  bool   `json:"down,omitempty"`
	// Medium is worked out from Type, what the port says it is ("1000BASE-SX"),
	// or from Module, what is plugged into it ("SFP-10G-SR").
	Medium Medium `json:"m,omitempty"`
	Type   string `json:"t,omitempty"`
	Module string `json:"mod,omitempty"`
	// Duplex is half for a port that sends or receives and never both at once,
	// "" when it is not said.
	Duplex Duplex `json:"d,omitempty"`
	// Into is the ifIndex of the aggregate it is one of the ports of, and IntoAs
	// that aggregate's name.
	Into   int    `json:"into,omitempty"`
	IntoAs string `json:"as,omitempty"`
}

const (
	ifType         = "1.3.6.1.2.1.2.2.1.3"
	ifOperStatus   = "1.3.6.1.2.1.2.2.1.8"
	ifDescr        = "1.3.6.1.2.1.2.2.1.2"
	ifSpeed        = "1.3.6.1.2.1.2.2.1.5"
	ifName         = "1.3.6.1.2.1.31.1.1.1.1"
	ifHighSpeed    = "1.3.6.1.2.1.31.1.1.1.15"
	ifStackStatus  = "1.3.6.1.2.1.31.1.2.1.3"
	ifMauType      = "1.3.6.1.2.1.26.2.1.1.3"
	mauTypeRoot    = "1.3.6.1.2.1.26.4"
	dot3Duplex     = "1.3.6.1.2.1.10.7.2.1.19"
	lagAttached    = "1.2.840.10006.300.43.1.2.1.1.13"
	lagSelected    = "1.2.840.10006.300.43.1.2.1.1.12"
	pagpGroup      = "1.3.6.1.4.1.9.9.98.1.1.1.1.8"
	entDescr       = "1.3.6.1.2.1.47.1.1.1.1.2"
	entContainedIn = "1.3.6.1.2.1.47.1.1.1.1.4"
	entClass       = "1.3.6.1.2.1.47.1.1.1.1.5"
	entName        = "1.3.6.1.2.1.47.1.1.1.1.7"
	entModel       = "1.3.6.1.2.1.47.1.1.1.1.13"
	entAlias       = "1.3.6.1.2.1.47.1.3.2.1.2"
	ifIndexColumn  = "1.3.6.1.2.1.2.2.1.1"
)

// PortRoots are the columns ReadPorts reads. PartRoots are those of the hardware,
// walked only on a device that says which part is which port: a chassis has
// thousands of parts, and they are of no use without it.
var (
	PortRoots = []string{ifType, ifOperStatus, ifDescr, ifSpeed, ifName, ifHighSpeed, ifStackStatus, ifMauType, dot3Duplex, lagAttached, lagSelected,
		pagpGroup, entAlias}
	PartRoots = []string{entDescr, entContainedIn, entClass, entName, entModel}
)

// SaysParts says that a walk of PortRoots names the parts the ports are.
func SaysParts(w portmap.Walk) bool {
	return slices.ContainsFunc(w, func(p gosnmp.SnmpPDU) bool { return strings.HasPrefix(strings.TrimPrefix(p.Name, "."), entAlias+".") })
}

// The ifTypes of what a cable goes into, and of an aggregate of them.
const lagType = 161

var cabled = map[int]bool{6: true, 7: true, 26: true, 56: true, 62: true, 69: true, 117: true}

// maxPorts bounds what is kept of a device.
const maxPorts = 2000

// ReadPorts reads a walk of PortRoots, and of PartRoots when it says parts.
func ReadPorts(w portmap.Walk) *Ports {
	kind, ports := map[int]int{}, map[int]*Port{}
	name, descr := map[int]string{}, map[int]string{}
	numbered(w, ifType, func(i int, v any) {
		if kind[i] = number(v); cabled[kind[i]] {
			ports[i] = &Port{Index: i, Down: true}
		}
	})
	numbered(w, ifName, func(i int, v any) { name[i] = text(v) })
	numbered(w, ifDescr, func(i int, v any) { descr[i] = text(v) })
	of := func(root string, f func(p *Port, v any)) {
		numbered(w, root, func(i int, v any) {
			if p := ports[i]; p != nil {
				f(p, v)
			}
		})
	}
	of(ifOperStatus, func(p *Port, v any) { p.Down = number(v) != 1 })
	of(ifSpeed, func(p *Port, v any) { p.Mbps = number(v) / 1_000_000 })
	of(ifHighSpeed, func(p *Port, v any) {
		// 4 294 967 295 bit/s is what ifSpeed says of all it cannot count.
		if n := number(v); n > 0 {
			p.Mbps = n
		}
	})
	of(dot3Duplex, func(p *Port, v any) { p.Duplex = map[int]Duplex{2: Half, 3: Full}[number(v)] })
	column(w, ifMauType, func(instance string, v any) {
		index, mau, _ := strings.Cut(instance, ".")
		i, _ := strconv.Atoi(index)
		oid, _ := v.(string)
		p, t := ports[i], mauTypes()[lastArc(oid)]
		if p == nil || t.name == "" || !strings.HasPrefix(strings.TrimPrefix(oid, "."), mauTypeRoot+".") || p.Type != "" && mau != "1" {
			return
		}
		if p.Type, p.Medium = t.name, t.medium; t.half && p.Duplex == "" {
			p.Duplex = Half
		}
	})
	readModules(w, ports)

	for i, whole := range aggregates(w, func(i int) bool { return !cabled[kind[i]] }) {
		if p := ports[i]; p != nil {
			p.Into = whole
		}
	}

	out := &Ports{}
	for _, i := range sorted(ports) {
		p := ports[i]
		if p.Down && p.Into == 0 || len(out.Ports) == maxPorts {
			continue
		}
		if p.Name = name[i]; p.Name == "" {
			p.Name = descr[i]
		}
		if p.Into != 0 {
			if p.IntoAs = name[p.Into]; p.IntoAs == "" {
				p.IntoAs = descr[p.Into]
			}
		}
		if p.Down {
			p.Duplex = ""
		}
		out.Ports = append(out.Ports, *p)
	}
	return out
}

// aggregateRoots are the columns that say which ports work as one.
var aggregateRoots = []string{ifType, ifStackStatus, lagAttached, lagSelected, pagpGroup}

// aggregates is the ifIndex of the aggregate each port is of, from the table that
// says it best: one that a table leaves alone may be in the next. could says
// whether an interface may be one.
func aggregates(w portmap.Walk, could func(whole int) bool) map[int]int {
	out, lag := map[int]int{}, map[int]bool{}
	into := func(i, whole int) {
		if out[i] == 0 && whole != i && whole > 0 && could(whole) {
			out[i] = whole
		}
	}
	for _, root := range []string{lagAttached, lagSelected, pagpGroup} {
		numbered(w, root, func(i int, v any) { into(i, number(v)) })
	}
	numbered(w, ifType, func(i int, v any) { lag[i] = number(v) == lagType })
	column(w, ifStackStatus, func(instance string, _ any) {
		over, under, _ := strings.Cut(instance, ".")
		higher, _ := strconv.Atoi(over)
		lower, _ := strconv.Atoi(under)
		if lag[higher] {
			into(lower, higher)
		}
	})
	return out
}

// part is an entry of ENTITY-MIB.
type part struct {
	in, class          int
	descr, name, model string
	ports              int
}

// The classes of a part.
const (
	partModule = 9
	partPort   = 10
	// lanesOfModule is how many ports a module that is plugged into one may give:
	// a card with more of them is no such module.
	lanesOfModule = 4
)

// readModules finds the module in each port: what the port is in, or what is in
// it, when it is one that is plugged into a port.
func readModules(w portmap.Walk, ports map[int]*Port) {
	parts := map[int]*part{}
	of := func(i int) *part {
		if parts[i] == nil {
			parts[i] = &part{}
		}
		return parts[i]
	}
	numbered(w, entDescr, func(i int, v any) { of(i).descr = text(v) })
	numbered(w, entContainedIn, func(i int, v any) { of(i).in = number(v) })
	numbered(w, entClass, func(i int, v any) { of(i).class = number(v) })
	numbered(w, entName, func(i int, v any) { of(i).name = text(v) })
	numbered(w, entModel, func(i int, v any) { of(i).model = text(v) })
	if len(parts) == 0 {
		return
	}
	inside := map[int][]int{}
	for _, i := range sorted(parts) {
		p := parts[i]
		if inside[p.in] = append(inside[p.in], i); p.class == partPort && parts[p.in] != nil {
			parts[p.in].ports++
		}
	}
	column(w, entAlias, func(instance string, v any) {
		at, _, _ := strings.Cut(instance, ".")
		i, _ := strconv.Atoi(at)
		oid, _ := v.(string)
		p, self := (*Port)(nil), parts[i]
		if rest, ok := strings.CutPrefix(strings.TrimPrefix(oid, "."), ifIndexColumn+"."); ok {
			index, _ := strconv.Atoi(rest)
			p = ports[index]
		}
		if p == nil || self == nil || p.Module != "" {
			return
		}
		var near []*part
		if in := parts[self.in]; in != nil && in.class == partModule && in.ports <= lanesOfModule {
			near = append(near, in)
		}
		for _, j := range inside[i] {
			near = append(near, parts[j])
		}
		for _, m := range near {
			for _, words := range []string{m.model, m.descr, m.name} {
				medium, plugged := moduleMedium(words)
				if !plugged {
					continue
				}
				if p.Module == "" {
					p.Module = words
				}
				if p.Medium == "" {
					p.Medium = medium
				}
			}
			if p.Module != "" {
				return
			}
		}
	})
}

var (
	pluggedWord = regexp.MustCompile(`(?i)\b(Q?SFP(P|DD|28|56|\+)?|XFP|GBIC|GLC|CFP[248]?|OSFP|XENPAK|X2|TRANSCEIVER)\b|\d+G?BASE`)
	fibreWord   = regexp.MustCompile(`^(SX\d*|LX\d*|LH\d*|LHX?|EX\d*|ZX\d*|FX|BX\d*[DU]?|[SLEFZDVB]R\d*[A-Z]?|LRM|LRL|LX4|SW\d?|LW\d?|EW\d?|PSM\d?|CWDM\d*|DWDM\d*|AOC\d*M?|MMF|SMF|SMD|MMD|FIBER|FIBRE|OPTICAL|850NM|1310NM|1550NM)$`)
	copperWord  = regexp.MustCompile(`^(T|TE|TX|CX\d?|CR\d*|DAC|PDAC|CU\d*[A-Z]*|CU\d+(\.\d+)?M|RJ45|COPPER|TWINAX|UTP)$`)
	betweenWord = regexp.MustCompile(`[^A-Za-z0-9.]+|(?i:BASE)`)
)

// moduleMedium says whether a part is one that is plugged into a port, by what it
// is called, and what cable goes into it, "" when the name does not tell.
func moduleMedium(words string) (m Medium, plugged bool) {
	if !pluggedWord.MatchString(words) {
		return "", false
	}
	for _, word := range betweenWord.Split(strings.ToUpper(words), -1) {
		switch {
		case copperWord.MatchString(word):
			return Copper, true
		case fibreWord.MatchString(word):
			return Fibre, true
		}
	}
	return "", true
}

type mauType struct {
	name   string
	medium Medium
	half   bool
}

//go:embed mautypes.tsv
var mauText string

// mauTypes are IANA's (IANA-MAU-MIB, dot3MauType): the name of each, what it goes
// over and whether it is half duplex, by its number.
var mauTypes = sync.OnceValue(func() map[int]mauType {
	out := map[int]mauType{}
	for line := range strings.Lines(mauText) {
		f := append(strings.Split(strings.TrimRight(line, "\r\n"), "\t"), "", "")
		n, _ := strconv.Atoi(f[0])
		out[n] = mauType{name: f[1], medium: Medium(f[2]), half: f[3] == "half"}
	}
	return out
})
