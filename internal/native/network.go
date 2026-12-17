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
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/topology"
)

// networkSource is what the Network tab asks: a scan, a ping, a traceroute,
// a switch's ports and the network's map, each device asked with its own
// identifiers, and the targets a device found is added to.
type networkSource interface {
	Discover(cidr, profile string, timeout int) ([]snmp.DiscoveryResult, error)
	NetworkPing(target string, count int) (network.PingResult, error)
	NetworkTraceroute(target string) ([]network.TracerouteHop, error)
	MapPorts(sw string, gateways []string, resolveNames bool) (portmap.Map, error)
	PortMapCancel()
	MapTopology(seeds []string, depth int) (topology.Graph, error)
	TopologyCancel()
	ScanIPs(ctx context.Context, req app.IPScanRequest, found func(ipscan.Host), progress func(done, total int)) (ipscan.Report, error)
	LocalNetwork() string
}

// The Network tab's views, DiscoveryPanel.svelte's sub-tabs in its order,
// with this window's IP scanner beside the discovery.
const (
	netDiscovery = iota
	netIPScan
	netPorts
	netTopology
	netPing
	netTraceroute
)

var netViews = []string{"network.discovery", "network.ipScanner", "network.ports", "network.topology", "network.ping", "network.traceroute"}

// scanTimeouts are the discovery's timeouts in seconds, 2 s first chosen.
var scanTimeouts = []int{1, 2, 5}

// pingCounts are how many echoes a ping sends.
var pingCounts = []int{4, 8, 16}

// networkPage is DiscoveryPanel.svelte: its sub-tabs, the discovery, the
// ping and the traceroute; the port map and the topology are their own.
type networkPage struct {
	init bool
	view kit.Choice
	// book is the targets, read again every few seconds and after a change
	// of this page's, as the Monitor tab reads them.
	book   *app.TargetBook
	bookAt time.Time

	// The discovery: the range, the identifiers asked with ('' the
	// defaults, or a profile's id), the timeout, and what answered.
	cidr          widget.Editor
	profile       kit.Select
	profiles      []app.ProfileRef
	timeout       kit.Select
	scan          widget.Clickable
	scanning      bool
	results       []snmp.DiscoveryResult
	scanned       bool
	reachableOnly widget.Bool
	addAll, csv   widget.Clickable
	add           map[string]*widget.Clickable
	table         kit.Table
	version       int

	// The ping.
	pingTarget widget.Editor
	pingCount  kit.Select
	ping       widget.Clickable
	pinging    bool
	pinged     *network.PingResult

	// The traceroute: the hops as they come, then as it ends.
	traceTarget widget.Editor
	trace       widget.Clickable
	tracing     bool
	hops        []network.TracerouteHop
	hopTable    kit.Table
	hopVersion  int

	ports portsPage
	topo  topoPage
	ips   ipScanPage
}

func (p *networkPage) ensure() {
	if p.init {
		return
	}
	p.init = true
	p.cidr.SingleLine, p.cidr.Submit = true, true
	p.cidr.SetText("192.168.1.0/24")
	p.timeout.Selected = 1
	p.pingTarget.SingleLine, p.pingTarget.Submit = true, true
	p.traceTarget.SingleLine, p.traceTarget.Submit = true, true
	p.add = map[string]*widget.Clickable{}
	p.ports.resolveNames.Value, p.ports.usedOnly.Value = true, true
	p.ports.query.SingleLine = true
}

// netProgress is what the scans running say of themselves, as their events
// arrive: kept by the model, read by the page.
type netProgress struct {
	disc struct {
		Current, Total int
		IP             string
	}
	hops  []network.TracerouteHop
	ports *app.PortMapProgress
	topo  *app.TopologyProgress
}

// networkUpdate is what was pressed and typed since the last frame.
func (u *ui) networkUpdate(gtx C) {
	p := &u.network
	p.ensure()
	if p.book == nil || p.bookAt.IsZero() || gtx.Now.Sub(p.bookAt) > 3*time.Second {
		p.book, p.bookAt = u.app.Targets(), gtx.Now
	}
	book := p.book
	p.profiles = book.Profiles
	if p.profile.Selected > len(p.profiles) {
		// The profile chosen was deleted: the defaults, as the webview does.
		p.profile.Selected = 0
	}
	p.view.Update(gtx)
	switch p.view.Selected {
	case netDiscovery:
		u.discoveryUpdate(gtx)
	case netIPScan:
		u.ipScanUpdate(gtx)
	case netPorts:
		u.portsUpdate(gtx, book)
	case netTopology:
		u.topoUpdate(gtx, book)
	case netPing:
		u.pingUpdate(gtx)
	case netTraceroute:
		u.traceUpdate(gtx)
	}
}

func (u *ui) discoveryUpdate(gtx C) {
	p := &u.network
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
		if b := p.add[r.IP]; b != nil && b.Clicked(gtx) {
			u.addFound(r.IP, p.scanProfile())
		}
	}
}

// scanProfile is the id of the profile the scan asks with, "" for the
// defaults.
func (p *networkPage) scanProfile() string {
	if i := p.profile.Selected - 1; i >= 0 && i < len(p.profiles) {
		return p.profiles[i].ID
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
	p.scanning, p.results, p.scanned = true, nil, false
	u.m.clearNetProgress(func(n *netProgress) { n.disc.Current, n.disc.Total, n.disc.IP = 0, 0, "" })
	profile, timeout := p.scanProfile(), scanTimeouts[p.timeout.Selected]
	go func() {
		results, err := u.app.Discover(cidr, profile, timeout)
		u.m.post(func() {
			p.scanning, p.results, p.scanned = false, results, true
			p.version++
		})
		if err != nil {
			u.m.tell(message{key: "discovery.scanFailed", args: []any{"error", err.Error()}}, kit.StateBad)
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
// asked.
func (p *networkPage) shownResults() []snmp.DiscoveryResult {
	if !p.reachableOnly.Value {
		return p.results
	}
	var out []snmp.DiscoveryResult
	for _, r := range p.results {
		if r.Reachable {
			out = append(out, r)
		}
	}
	return out
}

// addFound is addToTargets: the address at the end of the list, with the
// profile the discovery asked with, since it answered to those identifiers
// and to nothing else known; the IP scanner asks with none, and gives "".
func (u *ui) addFound(ip, profile string) {
	err := u.app.ChangeTargets(func(b *app.TargetBook) error { return b.Add(ip, "", "", profile) })
	u.network.bookAt = time.Time{}
	switch {
	case errors.Is(err, app.ErrDuplicateTarget):
		u.m.tell(message{key: "discovery.alreadyInTargets", args: []any{"ip", ip}}, kit.StateValue)
	case err != nil:
		u.m.tell(message{text: err.Error()}, kit.StateBad)
	default:
		u.m.tell(message{key: "discovery.addedToTargets", args: []any{"ip", ip}}, kit.StateGood)
	}
}

// addReachable is addAllReachable: every reachable address the list does not
// hold, in one change.
func (u *ui) addReachable() {
	p := &u.network
	profile := p.scanProfile()
	added := 0
	err := u.app.ChangeTargets(func(b *app.TargetBook) error {
		for _, r := range p.results {
			if !r.Reachable {
				continue
			}
			switch err := b.Add(r.IP, "", "", profile); {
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
		u.m.tell(message{text: err.Error()}, kit.StateBad)
	case added == 0:
		u.m.tell(message{key: "discovery.allAlreadyInTargets"}, kit.StateValue)
	default:
		u.m.tell(message{key: "discovery.addedMultiple", args: []any{"count", added}}, kit.StateGood)
	}
}

// saveDiscovery is exportCSV: the rows shown, as the webview writes them.
func (u *ui) saveDiscovery() {
	lines := []string{"IP,SysName,Vendor,SysObjectID,SysDescr,SysUpTime,ResponseTime(ms),Reachable"}
	for _, r := range u.network.shownResults() {
		lines = append(lines, csvRow(r.IP, r.SysName, r.Vendor, r.SysObjectID, r.SysDescr, r.SysUpTime)+
			","+strconv.FormatInt(r.ResponseTime, 10)+","+strconv.FormatBool(r.Reachable))
	}
	u.saveExport(export{name: "discovery-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

func (u *ui) pingUpdate(gtx C) {
	p := &u.network
	submitted := false
	for {
		e, ok := p.pingTarget.Update(gtx)
		if !ok {
			break
		}
		if _, ok := e.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	target := strings.TrimSpace(p.pingTarget.Text())
	if !(p.ping.Clicked(gtx) || submitted) || target == "" || p.pinging {
		return
	}
	p.pinging, p.pinged = true, nil
	count := pingCounts[p.pingCount.Selected]
	go func() {
		res, err := u.app.NetworkPing(target, count)
		u.m.post(func() {
			p.pinging = false
			if err == nil {
				p.pinged = &res
			}
		})
		if err != nil {
			u.m.tell(message{key: "network.pingFailed"}, kit.StateBad)
		}
	}()
}

func (u *ui) traceUpdate(gtx C) {
	p := &u.network
	submitted := false
	for {
		e, ok := p.traceTarget.Update(gtx)
		if !ok {
			break
		}
		if _, ok := e.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	if p.tracing {
		// The hops come as the traceroute finds them.
		if hops := u.m.netProgressNow().hops; len(hops) != len(p.hops) {
			p.hops = hops
			p.hopVersion++
		}
	}
	target := strings.TrimSpace(p.traceTarget.Text())
	if !(p.trace.Clicked(gtx) || submitted) || target == "" || p.tracing {
		return
	}
	p.tracing, p.hops = true, nil
	p.hopVersion++
	u.m.clearNetProgress(func(n *netProgress) { n.hops = nil })
	go func() {
		hops, err := u.app.NetworkTraceroute(target)
		u.m.post(func() {
			p.tracing = false
			if err == nil && hops != nil {
				p.hops = hops
			} else {
				p.hops = u.m.netProgressNow().hops
			}
			p.hopVersion++
		})
		if err != nil {
			u.m.tell(message{key: "network.tracerouteFailed"}, kit.StateBad)
		}
	}()
}

// onNetEvent keeps what a scan says of itself, from whichever goroutine the
// application says it on.
func (m *model) onNetEvent(name string, data any) {
	m.mu.Lock()
	n := &m.net
	switch name {
	case "discoveryProgress":
		_ = readJSON(data, &n.disc)
	case "tracerouteProgress":
		var hop network.TracerouteHop
		if readJSON(data, &hop) == nil {
			n.hops = append(n.hops, hop)
		}
	case "portmap:progress":
		var pr app.PortMapProgress
		if readJSON(data, &pr) == nil {
			n.ports = &pr
		}
	case "topology:progress":
		var pr app.TopologyProgress
		if readJSON(data, &pr) == nil {
			n.topo = &pr
		}
	}
	m.mu.Unlock()
	m.invalidate()
}

// netProgressNow is a copy of what the scans last said.
func (m *model) netProgressNow() netProgress {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.net
	n.hops = append([]network.TracerouteHop(nil), n.hops...)
	return n
}

// clearNetProgress forgets what a scan said before it starts again.
func (m *model) clearNetProgress(f func(*netProgress)) {
	m.mu.Lock()
	f(&m.net)
	m.mu.Unlock()
}
