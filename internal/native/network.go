package native

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/timewatch"
	"SnmpLens/pkg/traffic"
	"SnmpLens/pkg/vpn"
)

// networkSource is what the Network tab asks: a scan, a switch's ports and the
// network's map, each device asked with its own identifiers, the tools that ask
// no device anything (toolsfrom.go), and the targets a device found is added to.
type networkSource interface {
	Discover(ctx context.Context, cidr string, profiles []string, timeout int, progress func(snmp.Scanned)) ([]snmp.DiscoveryResult, error)
	NetTools(own bool) app.NetTools
	MapPorts(sw string, gateways []string, resolveNames bool) (portmap.Map, error)
	PortMapCancel()
	mapSource
	ReadTraffic(ctx context.Context, device string, before *traffic.Reading) (*traffic.Reading, error)
	ReadRoutes(ctx context.Context, device string, said func(read int)) (*routes.Table, error)
	ReadVPN(ctx context.Context, device string, said func(read int)) (*vpn.Table, error)
	ReadClock(ctx context.Context, device string) (*clocks.Clock, error)
	repeatSource
}

// The Network tab's tools, as netViews has them.
const (
	netDiscovery = iota
	netIPScan
	netPorts
	netTraffic
	netRoutes
	netVPN
	netClocks
	netTopology
	netPing
	netTraceroute
	netDNS
	netTime
	netSubnet
	netWake
	netSNMP
	netTLS
	netRADIUS
	netDHCP
	netSyslog
	netAll
)

// scanTimeouts are the discovery's timeouts in seconds, 2 s first chosen.
var scanTimeouts = []int{1, 2, 5}

// networkPage is DiscoveryPanel.svelte: its sub-tabs and the discovery; the others
// are their own.
type networkPage struct {
	init bool
	view int
	// refs are the servers the settings refer to, which the tools offer.
	refs app.References
	// watch is what the supervision knows of the time by itself.
	watch timewatch.State
	list  netList
	// book is the targets, read again every few seconds and after a change
	// of this page's, as the Monitor tab reads them.
	book   *app.TargetBook
	bookAt time.Time

	// The discovery: the range, the identifiers tried, by their profile's
	// ID and "" for the defaults, the timeout, and what answered. defaults
	// is the version the default ones are spoken in.
	cidr          widget.Editor
	asks          map[string]*widget.Bool
	profiles      []app.ProfileRef
	defaults      string
	timeout       kit.Select
	scan          widget.Clickable
	scanning      bool
	results       []snmp.DiscoveryResult
	scanned       bool
	reachableOnly widget.Bool
	addAll, csv   widget.Clickable
	add           map[string]*widget.Clickable
	// sheets open the sheet of a device found, by its address.
	sheets  map[string]*widget.Clickable
	table   kit.Table
	version int
	// closed takes what a scan found away, and repeats are the scans done again and again.
	closed  widget.Clickable
	repeats repeatsPage

	ports portsPage
	topo  topoPage
	from  toolsFrom
	ips   ipScanPage
	ping  pingPage
	trace tracePage
	tools toolsPage
	pages netPages

	traffic trafficPage
	routes  routesPage
	vpn     vpnPage
	clocks  clocksPage
}

func (p *networkPage) ensure() {
	if p.init {
		return
	}
	p.init = true
	p.cidr.SingleLine, p.cidr.Submit = true, true
	p.cidr.SetText("192.168.1.0/24")
	p.timeout.Selected = 1
	p.asks = map[string]*widget.Bool{"": {Value: true}}
	p.add = map[string]*widget.Clickable{}
	p.sheets = map[string]*widget.Clickable{}
	p.ports.resolveNames.Value, p.ports.usedOnly.Value = true, true
	p.ports.query.SingleLine = true
}

// netProgress is what the scans running say of themselves, as their events
// arrive: kept by the model, read by the page.
type netProgress struct {
	disc  snmp.Scanned
	ports *app.PortMapProgress
}

// networkBook is the target list, read again every few seconds.
func (u *ui) networkBook(gtx C) *app.TargetBook {
	p := &u.network
	if p.book == nil || p.bookAt.IsZero() || gtx.Now.Sub(p.bookAt) > 3*time.Second {
		p.book, p.bookAt = u.app.Targets(), gtx.Now
	}
	return p.book
}

// networkUpdate is what was pressed and typed since the last frame.
func (u *ui) networkUpdate(gtx C) {
	p := &u.network
	p.ensure()
	if u.mapHere() {
		p.topo.menu.keys(gtx)
	}
	book := u.networkBook(gtx)
	p.profiles = book.Profiles
	for _, pr := range p.profiles {
		if p.asks[pr.ID] == nil {
			p.asks[pr.ID] = new(widget.Bool)
		}
	}
	u.netListUpdate(gtx)
	switch p.view {
	case netDiscovery:
		u.discoveryUpdate(gtx)
	case netIPScan:
		u.ipScanUpdate(gtx)
	case netPorts:
		u.portsUpdate(gtx, book)
	case netTraffic:
		u.trafficUpdate(gtx, book)
	case netRoutes:
		u.routesUpdate(gtx, book)
	case netVPN:
		u.vpnUpdate(gtx, book)
	case netClocks:
		u.clocksUpdate(gtx, book)
	case netTopology:
		if !u.aside.open {
			u.topoUpdate(gtx, book)
		}
	case netPing:
		u.pingUpdate(gtx)
	case netTraceroute:
		u.traceUpdate(gtx)
	default:
		if page := u.pageOf(p.view); page != nil {
			page.update(u, gtx)
			return
		}
		u.toolsUpdate(gtx, p.view)
	}
}

func (u *ui) discoveryUpdate(gtx C) {
	p := &u.network
	u.repeatsUpdate(gtx)
	if p.closed.Clicked(gtx) {
		p.results, p.scanned = nil, false
	}
	submitted := false
	for {
		e, ok := p.cidr.Update(gtx)
		if !ok {
			break
		}
		if _, ok := e.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	if (p.scan.Clicked(gtx) || submitted) && !p.scanning {
		u.startScan()
	}
	if p.reachableOnly.Update(gtx) {
		p.version++
	}
	if p.addAll.Clicked(gtx) {
		u.addReachable()
	}
	if p.csv.Clicked(gtx) {
		u.saveDiscovery()
	}
	for _, r := range p.results {
		if b := p.sheets[r.IP]; b != nil && b.Clicked(gtx) {
			u.openSheet(r.IP, r.Credential)
		}
		if b := p.add[r.IP]; b != nil && b.Clicked(gtx) {
			u.addFound(r.IP, r.Credential, app.FromDiscovery)
		}
	}
}

// scanProfiles are the identifiers ticked, the defaults first, and how many of
// them are communities. A profile deleted since is not among them.
func (p *networkPage) scanProfiles() (ids []string, communities int) {
	for _, pr := range append([]app.ProfileRef{{Version: p.defaults}}, p.profiles...) {
		if b := p.asks[pr.ID]; b == nil || !b.Value {
			continue
		}
		ids = append(ids, pr.ID)
		if pr.Version != "v3" {
			communities++
		}
	}
	return ids, communities
}

// identifiersName is what the identifiers a device answered to are called.
func (u *ui) identifiersName(id string) string {
	if id == "" {
		return u.tr.T("profiles.useDefault")
	}
	for _, pr := range u.network.profiles {
		if pr.ID == id {
			return pr.Name
		}
	}
	return ""
}

// startScan is handleScan.
func (u *ui) startScan() {
	p := &u.network
	cidr := strings.TrimSpace(p.cidr.Text())
	if cidr == "" {
		u.m.tell(message{key: "discovery.cidrPlaceholder"}, kit.StateBad)
		return
	}
	profiles, _ := p.scanProfiles()
	if len(profiles) == 0 {
		return
	}
	p.scanning, p.results, p.scanned = true, nil, false
	u.m.setNetProgress(func(n *netProgress) { n.disc = snmp.Scanned{} })
	timeout := scanTimeouts[p.timeout.Selected]
	go func() {
		results, err := u.app.Discover(context.Background(), cidr, profiles, timeout, func(s snmp.Scanned) {
			u.m.setNetProgress(func(n *netProgress) {
				// Said from several goroutines: the count never goes back.
				if s.Current >= n.disc.Current {
					n.disc = s
				}
			})
		})
		u.m.post(func() {
			p.scanning, p.results, p.scanned = false, results, true
			p.version++
		})
		if err != nil {
			u.m.tell(message{key: "discovery.scanFailed", args: []any{"error", u.reason(err)}}, kit.StateBad)
			return
		}
		found := 0
		for _, r := range results {
			if r.Reachable {
				found++
			}
		}
		u.m.tell(message{key: "discovery.scanComplete", args: []any{"count", found, "total", len(results)}}, kit.StateGood)
	}()
}

// shownResults are the results the table shows: the reachable alone when
// asked, with the devices that are there and refused every user.
func (p *networkPage) shownResults() []snmp.DiscoveryResult {
	if !p.reachableOnly.Value {
		return p.results
	}
	var out []snmp.DiscoveryResult
	for _, r := range p.results {
		if r.Reachable || r.AnswersV3 {
			out = append(out, r)
		}
	}
	return out
}

// addFound is addToTargets: the address at the end of the list, with the
// profile it answered to, among those the discovery tried; the IP scanner asks with none, and gives "".
func (u *ui) addFound(ip, profile, from string) {
	err := u.app.ChangeTargets(func(b *app.TargetBook) error {
		b.From = from
		return b.Add(ip, "", "", profile)
	})
	u.network.bookAt = time.Time{}
	switch {
	case errors.Is(err, app.ErrDuplicateTarget):
		u.m.tell(message{key: "discovery.alreadyInTargets", args: []any{"ip", ip}}, kit.StateValue)
	case err != nil:
		u.failed(err)
	default:
		u.m.tell(message{key: "discovery.addedToTargets", args: []any{"ip", ip}}, kit.StateGood)
	}
}

// addReachable is addAllReachable: every reachable address the list does not
// hold, in one change.
func (u *ui) addReachable() {
	p := &u.network
	added := 0
	err := u.app.ChangeTargets(func(b *app.TargetBook) error {
		b.From = app.FromDiscovery
		for _, r := range p.results {
			if !r.Reachable {
				continue
			}
			switch err := b.Add(r.IP, "", "", r.Credential); {
			case err == nil:
				added++
			case !errors.Is(err, app.ErrDuplicateTarget):
				return err
			}
		}
		return nil
	})
	p.bookAt = time.Time{}
	switch {
	case err != nil:
		u.failed(err)
	case added == 0:
		u.m.tell(message{key: "discovery.allAlreadyInTargets"}, kit.StateValue)
	default:
		u.m.tell(message{key: "discovery.addedMultiple", args: []any{"count", added}}, kit.StateGood)
	}
}

// saveDiscovery is exportCSV: the rows shown, as the webview writes them, and
// the identifiers each answered to.
func (u *ui) saveDiscovery() {
	lines := []string{"IP,SysName,Vendor,SysObjectID,SysDescr,SysUpTime,ResponseTime(ms),Reachable,Identifiers"}
	for _, r := range u.network.shownResults() {
		by := ""
		if r.Reachable {
			by = u.identifiersName(r.Credential)
		}
		lines = append(lines, csvRow(r.IP, r.SysName, r.Vendor, r.SysObjectID, r.SysDescr, r.SysUpTime)+
			","+strconv.FormatInt(r.ResponseTime, 10)+","+strconv.FormatBool(r.Reachable)+","+csvRow(by))
	}
	u.saveExport(export{name: "discovery-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

// netProgressNow is what the scans last said.
func (m *model) netProgressNow() netProgress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.net
}

// setNetProgress changes what the scans say of themselves: what one says as it goes, or
// nothing before it starts again.
func (m *model) setNetProgress(f func(*netProgress)) {
	m.mu.Lock()
	f(&m.net)
	m.mu.Unlock()
	m.invalidate()
}
