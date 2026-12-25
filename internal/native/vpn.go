package native

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/vpn"
)

// The Network tab's VPN: the IKE and IPsec security associations of the devices
// chosen, each under the one it belongs to, and which tunnel carries an address
// (design/vpn.md). Read when asked, and kept nowhere. This window's alone.

type vpnPage struct {
	reads[vpn.Table]

	// find is the address looked for, onlyHits leaving what concerns it alone,
	// and only the rows of a kind, or those that are down, are listed by kinds.
	find     widget.Editor
	onlyHits widget.Bool
	kinds    kit.Choice

	table   kit.Table
	made    vpnMade
	found   vpnFound
	version int

	// open is the row whose details are beside the table, "" for none, and at the
	// one the table's cursor was last seen on.
	open  string
	at    string
	close widget.Clickable
	pane  widget.List
	side  edged
}

// What the page lists, in the order of its choice.
const (
	vpnAll = iota
	vpnIKE
	vpnTunnels
	vpnSAs
	vpnDown
	vpnKinds
)

// vpnMade is what the rows shown were found from.
type vpnMade struct {
	changed  int
	only     string
	address  string
	onlyHits bool
	kind     int
}

// vpnFound is what the page shows.
type vpnFound struct {
	rows []vpnRow
	// counts is how many rows there are of each choice, whatever is looked for.
	counts [vpnKinds]int
	// address is the one looked for, not valid when there is none; owners are the
	// devices it belongs to, without those with no tunnel for it, and routed says
	// that a tunnel takes whatever is routed to it.
	address netip.Addr
	owners  []string
	without []string
	routed  bool
	// named says that a row has a name of its own, and not a number alone.
	named bool
}

// vpnRow is a row of a device: level is how far it is under another, and peers
// are the devices its other end is an address of.
type vpnRow struct {
	device string
	*vpn.Entry
	of    *vpn.Table
	level int
	peers []string
	hit   bool
}

// key is the row from one reading to the next.
func (r vpnRow) key() string { return r.device + "|" + r.Key }

func (u *ui) vpnUpdate(gtx C, book *app.TargetBook) {
	p := &u.network.vpn
	if p.ensure() {
		p.onlyHits.Value = true
		p.find.SingleLine = true
	}
	p.update(gtx, u, book, u.app.ReadVPN, func(t *vpn.Table) int { return len(t.Entries) })
	submitted(gtx, &p.find)
	p.onlyHits.Update(gtx)
	p.kinds.Update(gtx)
	if p.close.Clicked(gtx) {
		p.open = ""
		p.table.Select()
	}
	p.table.Update(gtx)
	// The details follow the row pressed or reached with the arrows.
	if c := p.table.Cursor(); c >= 0 && c < len(p.found.rows) && p.found.rows[c].key() != p.at {
		p.at = p.found.rows[c].key()
		p.open = p.at
	} else if c < 0 {
		p.at = ""
	}
	p.look()
	if p.csv.Clicked(gtx) {
		u.saveVPN()
	}
}

// readVPNOf goes to the page and reads the devices given.
func (u *ui) readVPNOf(devices []string) {
	p := &u.network.vpn
	if p.ensure() {
		p.onlyHits.Value = true
		p.find.SingleLine = true
	}
	if p.left > 0 {
		p.cancel()
	}
	p.pick.explicit, p.pick.on = true, map[string]bool{}
	for _, d := range devices {
		p.pick.on[d] = true
	}
	p.devices, p.only = p.among(devices), ""
	p.start(u, p.devices, u.app.ReadVPN, func(t *vpn.Table) int { return len(t.Entries) })
	u.network.view.Selected = netVPN
}

// look finds the rows to show, when what they come from changed.
func (p *vpnPage) look() {
	now := vpnMade{changed: p.changed, only: p.only, address: strings.TrimSpace(p.find.Text()), onlyHits: p.onlyHits.Value, kind: p.kinds.Selected}
	if now == p.made {
		return
	}
	p.made = now
	p.found = findVPN(p.devices, p.shown(), now)
	p.version++
}

// listed says whether a row is among those of a choice.
func listed(e *vpn.Entry, kind int) bool {
	switch kind {
	case vpnIKE:
		return e.Kind == vpn.IKE
	case vpnTunnels:
		return e.Kind == vpn.Tunnel
	case vpnSAs:
		return e.Kind == vpn.SA
	case vpnDown:
		return e.State == vpn.Down
	}
	return true
}

// findVPN are the rows of the devices shown. all of them say whose address the
// other end of a tunnel is.
func findVPN(all, shown []*readOf[vpn.Table], by vpnMade) vpnFound {
	owners := routes.Owners{}
	for _, d := range all {
		if d.table != nil {
			owners.Know(d.device, d.table.Addresses...)
		} else {
			owners.Know(d.device)
		}
	}
	var out vpnFound
	if a, err := netip.ParseAddr(by.address); err == nil {
		out.address = a.Unmap().WithZone("")
		out.owners = owners.Of(out.address)
	}
	for _, d := range shown {
		if d.table == nil {
			continue
		}
		var concerned map[string]bool
		if out.address.IsValid() {
			if concerned = d.table.Find(out.address); len(concerned) == 0 && len(d.table.Entries) > 0 {
				out.without = append(out.without, d.device)
			}
		}
		for i := range d.table.Entries {
			e := &d.table.Entries[i]
			for k := range out.counts {
				if listed(e, k) {
					out.counts[k]++
				}
			}
			hit := concerned[e.Key]
			out.routed = out.routed || hit && takesAll(e)
			if out.address.IsValid() && by.onlyHits && !hit || !listed(e, by.kind) {
				continue
			}
			out.named = out.named || e.Name != ""
			r := vpnRow{device: d.device, Entry: e, of: d.table, hit: hit, peers: owners.Of(e.Remote)}
			if by.kind == vpnAll {
				r.level = d.table.Level(e)
			}
			out.rows = append(out.rows, r)
		}
	}
	return out
}

// takesAll says that a tunnel's networks are every address there is: what goes
// through it is then the routing table's to say.
func takesAll(e *vpn.Entry) bool {
	return slices.ContainsFunc(e.Selectors, func(s vpn.Selector) bool {
		p, ok := s.Remote.Prefix()
		return ok && p.Bits() == 0
	})
}

// opened is the row whose details are shown, nil when it is not there any more.
func (p *vpnPage) opened() *vpnRow {
	device, key, _ := strings.Cut(p.open, "|")
	for _, d := range p.devices {
		if d.device == device && d.table != nil {
			if e := d.table.Entry(key); e != nil {
				return &vpnRow{device: device, Entry: e, of: d.table}
			}
		}
	}
	return nil
}

// silent is how a tunnel that is up carries nothing one way, or both.
type silent int

const (
	carries silent = iota
	nothingIn
	nothingOut
	nothingAtAll
)

func silence(e *vpn.Entry) silent {
	if e.Kind != vpn.Tunnel || e.State != vpn.Up || e.In == nil || e.Out == nil {
		return carries
	}
	switch {
	case *e.In == 0 && *e.Out == 0:
		return nothingAtAll
	case *e.In == 0:
		return nothingIn
	case *e.Out == 0:
		return nothingOut
	}
	return carries
}

// spi is an SPI as every tool writes it.
func spi(n uint32) string {
	s := strconv.FormatUint(uint64(n), 16)
	return "0x" + strings.Repeat("0", 8-len(s)) + s
}

// The kinds, the ways and the states, as a file names them.
var (
	vpnKindNames  = map[vpn.Kind]string{vpn.IKE: "ikeSA", vpn.Tunnel: "tunnel", vpn.SA: "ipsecSA"}
	vpnWayNames   = map[vpn.Way]string{vpn.Inbound: "in", vpn.Outbound: "out"}
	vpnStateNames = map[vpn.State]string{vpn.Up: "up", vpn.Down: "down", vpn.Expiring: "expiring"}
)

// saveVPN writes the rows shown as CSV, in the order they are shown, with all
// that their device says of each and nothing where it says nothing.
func (u *ui) saveVPN() {
	p := &u.network.vpn
	address := func(a netip.Addr) string {
		if !a.IsValid() {
			return ""
		}
		return a.String()
	}
	port := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	octets := func(n *uint64) string {
		if n == nil {
			return ""
		}
		return strconv.FormatUint(*n, 10)
	}
	head := []string{"device", "label", "kind", "dialup", "index", "belongsTo", "name", "phase2", "direction", "spi", "protocol", "local", "localPort", "peer", "peerPort",
		"peerIdentity", "peerDevice", "networks", "state", "status", "active(s)", "inOctets", "outOctets"}
	for _, w := range vpn.Whats() {
		head = append(head, w.String())
	}
	lines := []string{strings.Join(head, ",")}
	for _, i := range p.table.Rows() {
		if i >= len(p.found.rows) {
			continue
		}
		r := p.found.rows[i]
		peers := make([]string, len(r.peers))
		for j, d := range r.peers {
			peers[j] = cmpOr(p.labels[d], d)
		}
		networks := make([]string, len(r.Selectors))
		for j, s := range r.Selectors {
			networks[j] = selectorText(s, vpn.Range.String)
		}
		number, since := "", ""
		if r.Kind == vpn.SA {
			number = spi(r.SPI)
		}
		if r.Active >= 0 {
			since = strconv.FormatInt(r.Active, 10)
		}
		cells := []string{r.device, p.labels[r.device], vpnKindNames[r.Kind], strconv.FormatBool(r.Dialup), r.ID, r.ParentID, r.Name, r.Part, vpnWayNames[r.Way], number, r.Protocol.String(),
			address(r.Local), port(r.LocalPort), address(r.Remote), port(r.RemotePort), r.RemoteName, strings.Join(peers, " "), strings.Join(networks, " "),
			vpnStateNames[r.State], r.Status.String(), since, octets(r.In), octets(r.Out)}
		said := make([]string, len(vpn.Whats()))
		for _, f := range r.Facts {
			switch {
			case !f.Given:
			case f.What.Unit() == vpn.Named:
				said[f.What] = f.Text
			default:
				said[f.What] = strconv.FormatUint(f.N, 10)
			}
		}
		lines = append(lines, csvRow(append(cells, said...)...))
	}
	u.saveExport(export{name: "vpn-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

// selectorText is a pair of networks, this end's first, each written by side.
func selectorText(s vpn.Selector, side func(vpn.Range) string) string {
	one := func(r vpn.Range, port int) string {
		text := cmpOr(side(r), "—")
		if port != 0 {
			text += ":" + strconv.Itoa(port)
		}
		return text
	}
	text := one(s.Local, s.LocalPort) + " ↔ " + one(s.Remote, s.RemotePort)
	if s.Protocol != 0 {
		text += " (" + ipProtocol(s.Protocol) + ")"
	}
	return text
}

// ipProtocol is a protocol's name, for those a tunnel is made for, or its number.
func ipProtocol(n int) string {
	switch n {
	case 1:
		return "ICMP"
	case 4:
		return "IP-in-IP"
	case 6:
		return "TCP"
	case 17:
		return "UDP"
	case 47:
		return "GRE"
	case 89:
		return "OSPF"
	}
	return "IP " + strconv.Itoa(n)
}
