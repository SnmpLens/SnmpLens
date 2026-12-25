package vpn

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"
)

// Family is a make whose MIB is read: Root is above everything asked of it, so
// that one GETNEXT says whether a device has it.
type Family struct {
	Name    string
	Root    string
	Sources []Source
	// UpOnly is a make that lists a tunnel only while it is up.
	UpOnly bool
}

// Source is a table rows are read from, by their columns.
type Source struct {
	Name    string
	Columns []string
	// Brief are those a Summary is made of, none when it needs nothing of the
	// table.
	Brief []string
	entry string
	// read turns a row into what the table gains, false for one that says
	// nothing.
	read func(t *Table, r row) bool
	// instead is the newer table this one is the older form of: it is left alone
	// when that one gave rows, which are the same tunnels.
	instead string
}

// Row is a row of a table: its index, and its cells by their column's OID.
type Row struct {
	Instance string
	Cells    map[string]gosnmp.SnmpPDU
}

// row is a Row being read: its cells by their column's number.
type row struct {
	Row
	entry string
}

func source(name, entry string, read func(*Table, row) bool, columns ...int) Source {
	s := Source{Name: name, entry: entry, read: read}
	for _, c := range columns {
		s.Columns = append(s.Columns, entry+strconv.Itoa(c))
	}
	return s
}

// brief names the columns a Summary needs.
func brief(s Source, columns ...int) Source {
	for _, c := range columns {
		s.Brief = append(s.Brief, s.entry+strconv.Itoa(c))
	}
	return s
}

func older(s Source, instead string) Source {
	s.instead = instead
	return s
}

// The entries of the tables read, from CISCO-IPSEC-FLOW-MONITOR-MIB and
// FORTINET-FORTIGATE-MIB.
const (
	ciscoRoot      = "1.3.6.1.4.1.9.9.171.1"
	cikeTunnel     = ciscoRoot + ".2.3.1."
	cipSecTunnel   = ciscoRoot + ".3.2.1."
	cipSecEndPt    = ciscoRoot + ".3.3.1."
	cipSecSpi      = ciscoRoot + ".3.4.1."
	fortinetRoot   = "1.3.6.1.4.1.12356.101.12"
	fgVpnDialup    = fortinetRoot + ".2.1.1."
	fgVpnTun       = fortinetRoot + ".2.2.1."
	fgVpn2Dialup   = fortinetRoot + ".4.1.1."
	fgVpn2Tun      = fortinetRoot + ".4.2.1."
	fgVirtualEntry = "1.3.6.1.4.1.12356.101.3.2.1.1."
)

// Families are the makes read, each table after those its rows belong to.
var Families = []Family{
	{Name: "Cisco", Root: ciscoRoot, UpOnly: true, Sources: []Source{
		brief(source("cikeTunnelTable", cikeTunnel, readCiscoIKE, 2, 3, 4, 6, 7, 8, 10, 11, 12, 13, 14, 15, 16, 18, 19, 20, 21, 27, 28, 29, 35),
			4, 6, 7, 8, 16, 35),
		brief(source("cipSecTunnelTable", cipSecTunnel, readCiscoTunnel, 2, 4, 5, 6, 7, 8, 9, 10, 13, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25,
			26, 27, 28, 32, 33, 34, 36, 38, 39, 40, 41, 45, 46, 48, 50, 51), 2, 4, 5, 10, 26, 27, 28, 39, 40, 41, 51),
		brief(source("cipSecEndPtTable", cipSecEndPt, readCiscoEndPoint, 3, 4, 5, 6, 7, 9, 10, 11, 13), 3, 4, 5, 6, 7, 9, 10, 11, 13),
		source("cipSecSpiTable", cipSecSpi, readCiscoSPI, 2, 3, 4, 5),
	}},
	{Name: "Fortinet", Root: fortinetRoot, Sources: []Source{
		brief(source("fgVpn2TunTable", fgVpn2Tun, readFortinetTunnel(fortinetTunnel2), fortinetTunnel2.columns()...), fortinetTunnel2.brief()...),
		older(brief(source("fgVpnTunTable", fgVpnTun, readFortinetTunnel(fortinetTunnel1), fortinetTunnel1.columns()...), fortinetTunnel1.brief()...), "fgVpn2TunTable"),
		brief(source("fgVpn2DialupTable", fgVpn2Dialup, readFortinetDialup2, 3, 4, 5, 7, 9, 11, 13, 14, 15, 16, 17), 3, 7, 9, 11, 13, 14, 15, 16),
		older(brief(source("fgVpnDialupTable", fgVpnDialup, readFortinetDialup, 2, 3, 4, 5, 6, 7, 8, 9, 10), 2, 5, 6, 7, 9, 10), "fgVpn2DialupTable"),
		source("fgVdTable", fgVirtualEntry, readVirtualDomain, 2),
	}},
}

// Wants says whether a table still has something to add: an older one has not
// once the newer gave rows, and with no row there is nothing to name.
func (t *Table) Wants(s Source) bool {
	if s.Name == "fgVdTable" {
		return len(t.Entries) > 0
	}
	return s.instead == "" || !slices.Contains(t.From, s.instead)
}

// Add reads rows of a source.
func (t *Table) Add(s Source, rows []Row) {
	before := len(t.Entries)
	for _, r := range rows {
		if !s.read(t, row{r, s.entry}) {
			t.Unread++
		}
	}
	if len(t.Entries) > before && !slices.Contains(t.From, s.Name) {
		t.From = append(t.From, s.Name)
	}
}

func (r row) cell(column int) gosnmp.SnmpPDU { return r.Cells[r.entry+strconv.Itoa(column)] }

func (r row) number(column int) (int64, bool) {
	p := r.cell(column)
	switch p.Value.(type) {
	case nil, string, []byte:
		return 0, false
	}
	return gosnmp.ToBigInt(p.Value).Int64(), true
}

func (r row) count(column int) *uint64 {
	p := r.cell(column)
	switch p.Value.(type) {
	case nil, string, []byte:
		return nil
	}
	n := gosnmp.ToBigInt(p.Value).Uint64()
	return &n
}

// address reads an IpAddress, or the octets of an address of either family.
func (r row) address(column int) netip.Addr {
	switch v := r.cell(column).Value.(type) {
	case string:
		if a, err := netip.ParseAddr(v); err == nil {
			return a.Unmap()
		}
	case []byte:
		switch len(v) {
		case 8, 20: // with a zone, which is an interface of the device's
			v = v[:len(v)-4]
		}
		if a, ok := netip.AddrFromSlice(v); ok {
			return a.Unmap()
		}
	}
	return netip.Addr{}
}

// peer is an address that is somebody's: 0.0.0.0 is how a device says it has none
// to give.
func (r row) peer(column int) netip.Addr {
	if a := r.address(column); a.IsValid() && !a.IsUnspecified() {
		return a
	}
	return netip.Addr{}
}

// text is what a device wrote, without what would not be a line of text.
func (r row) text(column int) (string, bool) {
	v, ok := r.cell(column).Value.([]byte)
	if !ok {
		return "", false
	}
	s := strings.TrimRight(string(v), "\x00")
	if !utf8.ValidString(s) {
		runes := make([]rune, len(s))
		for i := range len(s) {
			runes[i] = rune(s[i])
		}
		s = string(runes)
	}
	return strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, s)), true
}

func (r row) word(column int, names []string) Word {
	n, ok := r.number(column)
	w := Word{N: n, Given: ok}
	if ok && n > 0 && n <= int64(len(names)) {
		w.Name = names[n-1]
	}
	return w
}

// The facts of a row, one of each reading.

func (r row) named(w What, column int, names []string) Fact {
	v := r.word(column, names)
	return Fact{What: w, N: uint64(max(v.N, 0)), Text: v.String(), Given: v.Given}
}

func (r row) said(w What, column int) Fact {
	s, ok := r.text(column)
	return Fact{What: w, Text: s, Given: ok && s != ""}
}

func (r row) counted(w What, column int, times uint64) Fact {
	n := r.count(column)
	if n == nil {
		return Fact{What: w}
	}
	return Fact{What: w, N: *n * times, Given: true}
}

// seconds reads a time in hundredths of a second, -1 when it is not given.
func (r row) seconds(column int) int64 {
	n, ok := r.number(column)
	if !ok || n < 0 {
		return -1
	}
	return n / 100
}

// arcs are the numbers of an index, nil when it is none.
func (r row) arcs() []int {
	parts := strings.Split(r.Instance, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	return out
}
