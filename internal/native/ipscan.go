package native

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/oui"
)

// The IP scanner finds what is on a network whether or not it speaks SNMP,
// as an IP scanner does: an echo and a TCP connection to each port asked, a
// host there when any is answered (pkg/ipscan). It is this window's alone —
// the webview is removed before anything is added to it — beside the
// discovery, which finds what answers SNMP.

// ipScanTimeouts are how long a probe waits, 1 s first chosen.
var ipScanTimeouts = []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second}

// defaultScanPorts are the ports first asked: the remote shells, the web,
// file and desktop sharing — what an administrator's network answers on.
const defaultScanPorts = "22,23,80,443,445,3389,8080"

// fallbackRange is offered when this machine has no network of its own.
const fallbackRange = "192.168.1.0/24"

// ipScanPage is the scanner's form, what it found and how far it has got.
type ipScanPage struct {
	init             bool
	addresses, ports widget.Editor
	// offered is the range the program wrote in the form: another takes its place
	// while nobody has typed one.
	offered                 string
	timeout                 kit.Select
	names, services         widget.Bool
	scan, stop, addAll, csv widget.Clickable
	add, wake               map[string]*widget.Clickable
	wakeTips                map[string]*kit.Tip
	// gen numbers the scans, so that nothing of one is taken for another's.
	gen      int
	scanning bool
	cancel   context.CancelFunc
	// from is the computer they answered to.
	from int
	// hosts are those that answered, in address order, as they answer and
	// then as the report gives them, with their MACs.
	hosts []ipscan.Host
	// report is the last scan's, once it has ended.
	report      *ipscan.Report
	done, total int
	table       kit.Table
	version     int

	// asked is what the last scan was asked, and kept those remembered, which it is
	// compared with (ipscankept.go).
	asked   app.IPScanRequest
	key     string
	kept    keptScans
	earlier []ipscan.Kept
	against kit.Select
	changes map[string]ipscan.Change
	gone    []ipscan.Host

	kinds  kit.Choice
	made   ipScanMade
	rows   []ipscan.Host
	counts [scanKinds]int
	// open is the address whose details are beside the table, "" for none, and at the
	// one the table's cursor was last seen on.
	open, at string
	close    widget.Clickable
	pane     widget.List
	side     edged
	looks    map[int]*widget.Clickable
	all      widget.Clickable // tests the machine opened by everything
}

func (u *ui) ipScanEnsure() {
	p := &u.network.ips
	if p.init {
		return
	}
	p.init = true
	p.addresses.SingleLine, p.addresses.Submit = true, true
	p.ports.SingleLine, p.ports.Submit = true, true
	p.ports.SetText(defaultScanPorts)
	p.timeout.Selected = 2
	p.names.Value, p.services.Value = true, true
	p.looks = map[int]*widget.Clickable{}
	p.add, p.wake, p.wakeTips = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}, map[string]*kit.Tip{}
}

// offerRange writes in the form the network of the computer the scan would leave from.
func (u *ui) offerRange() {
	p := &u.network.ips
	if p.addresses.Text() != p.offered {
		return
	}
	if from, known := u.toolsComputer(); known {
		if r := cmp.Or(from.Network, fallbackRange); r != p.offered {
			p.offered = r
			p.addresses.SetText(r)
		}
	}
}

func (u *ui) ipScanUpdate(gtx C) {
	p := &u.network.ips
	u.ipScanEnsure()
	if !p.scanning {
		u.offerRange()
	}
	if (submitted(gtx, &p.addresses, &p.ports) || p.scan.Clicked(gtx)) && !p.scanning {
		u.startIPScan()
	}
	if p.stop.Clicked(gtx) && p.cancel != nil {
		p.cancel()
	}
	if p.addAll.Clicked(gtx) {
		u.addScanned()
	}
	if p.csv.Clicked(gtx) {
		u.saveIPScan()
	}
	u.ipScanLook(gtx)
	for _, h := range p.hosts {
		if b := p.add[h.IP]; b != nil && b.Clicked(gtx) {
			u.addFound(h.IP, "", app.FromScan)
		}
		// Kept while it is awake and its MAC is known: asleep, it answers no
		// scan (nettools.go).
		if b := p.wake[h.IP]; b != nil && b.Clicked(gtx) {
			u.keepMachine(wakeMachine{Name: cmp.Or(h.Name, h.IP), MAC: h.MAC})
		}
	}
}

// ipScanWrong says what is wrong with what was typed, before anything is asked: it names the
// part that is, and no key when there is none.
func ipScanWrong(req app.IPScanRequest) message {
	_, err := ipscan.ParseRange(req.Addresses)
	if err == nil {
		_, err = ipscan.ParsePorts(req.Ports)
	}
	var no *ipscan.Refusal
	if !errors.As(err, &no) {
		return message{}
	}
	switch part := cmp.Or(no.Part, req.Addresses); no.Code {
	case ipscan.RangeTooLarge:
		return message{key: "ipScanner.tooLarge", args: []any{"n", ipscan.MaxHosts}}
	case ipscan.NotPorts:
		return message{key: "ipScanner.wrongPorts", args: []any{"part", part}}
	case ipscan.TooManyPorts:
		return message{key: "ipScanner.manyPorts", args: []any{"n", ipscan.MaxPorts}}
	default:
		return message{key: "ipScanner.wrongRange", args: []any{"part", part}}
	}
}

// startIPScan scans what the form says. The hosts are shown as they answer,
// the progress at most ten times a second, and the report replaces both at
// the end: it carries the MACs, which the system's table gives once every
// probe has been sent.
func (u *ui) startIPScan() {
	p := &u.network.ips
	req := app.IPScanRequest{
		Addresses: strings.TrimSpace(p.addresses.Text()),
		Ports:     p.ports.Text(),
		Timeout:   ipScanTimeouts[p.timeout.Selected],
		Names:     p.names.Value,
		Services:  p.services.Value,
	}
	if req.Addresses == "" {
		u.m.tell(message{key: "ipScanner.rangeMissing"}, kit.StateBad)
		return
	}
	if why := ipScanWrong(req); why.key != "" {
		u.m.tell(why, kit.StateBad)
		return
	}
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.gen++
	gen := p.gen
	p.scanning, p.cancel, p.from, p.hosts, p.report, p.done, p.total = true, cancel, u.leaves(), nil, nil, 0, 0
	p.version++
	p.asked, p.key, p.earlier, p.changes, p.gone, p.open = req, u.scanKey(req.Addresses), nil, nil, nil, ""
	p.kinds.Selected = scanAll
	tools := u.netTools()
	var last atomic.Int64
	go func() {
		defer cancel()
		rep, err := tools.ScanIPs(ctx, req, func(h ipscan.Host) {
			u.m.post(func() {
				if p.gen == gen && p.scanning {
					i, _ := slices.BinarySearchFunc(p.hosts, h, func(a, b ipscan.Host) int { return a.Addr.Compare(b.Addr) })
					p.hosts = slices.Insert(p.hosts, i, h)
					p.version++
				}
			})
		}, func(done, total int) {
			now := time.Now().UnixMilli()
			if done < total && now-last.Load() < 100 {
				return
			}
			last.Store(now)
			u.m.post(func() {
				if p.gen == gen {
					p.done, p.total = max(p.done, done), total
				}
			})
		})
		switch {
		case err != nil:
			u.m.tell(message{key: "ipScanner.failed", args: []any{"error", u.reason(err)}}, kit.StateBad)
		case rep.Stopped:
			u.m.tell(message{key: "ipScanner.stopped", args: []any{"alive", len(rep.Hosts), "scanned", rep.Scanned}}, kit.StateValue)
		default:
			u.m.tell(message{key: "ipScanner.done", args: []any{"alive", len(rep.Hosts), "total", rep.Total}}, kit.StateGood)
		}
		if err == nil && rep.EchoError != "" {
			u.m.tell(message{key: "ipScanner.noEcho", args: []any{"error", rep.EchoError}}, kit.StateWarn)
		}
		u.m.post(func() {
			if p.gen != gen {
				return
			}
			p.scanning, p.cancel = false, nil
			if err == nil {
				p.report, p.hosts, p.done, p.total = &rep, rep.Hosts, rep.Scanned, rep.Total
				if rep.Whole() {
					u.keepScan()
				}
			}
			p.version++
		})
	}()
}

// addScanned is the discovery's Add all: every host found the list does not
// hold, in one change, with the default identifiers.
func (u *ui) addScanned() {
	p := &u.network.ips
	added := 0
	err := u.app.ChangeTargets(func(b *app.TargetBook) error {
		b.From = app.FromScan
		for _, h := range p.hosts {
			switch err := b.Add(h.IP, "", "", ""); {
			case err == nil:
				added++
			case !errors.Is(err, app.ErrDuplicateTarget):
				return err
			}
		}
		return nil
	})
	u.network.bookAt = time.Time{}
	switch {
	case err != nil:
		u.failed(err)
	case added == 0:
		u.m.tell(message{key: "ipScanner.allAlreadyInTargets"}, kit.StateValue)
	default:
		u.m.tell(message{key: "discovery.addedMultiple", args: []any{"count", added}}, kit.StateGood)
	}
}

// saveIPScan writes the hosts found as CSV, each cell through csvCell: those shown, which
// may be those that changed alone.
func (u *ui) saveIPScan() {
	p := &u.network.ips
	lines := []string{"IP,Hostname,NamedBy,Workgroup,MAC,Maker,Ping(ms),TTL,OpenPorts,Services,Change"}
	for _, h := range p.rows {
		ping, ttl := "", ""
		if h.Echoed {
			ping = strconv.FormatFloat(float64(h.RTT.Microseconds())/1000, 'f', 2, 64)
			ttl = strconv.Itoa(h.TTL)
		}
		var says []string
		for _, s := range h.Services {
			if is := s.Is(); is != "" {
				says = append(says, strconv.Itoa(s.Port)+": "+is)
			}
		}
		lines = append(lines, csvRow(h.IP, h.Name, h.NamedBy, h.Group, h.MAC, oui.Maker(h.MAC), ping, ttl, portList(h.Ports, " "), strings.Join(says, " | "), u.changeText(h.IP)))
	}
	u.saveExport(export{name: "ip-scan-" + fileStamp(time.Now()) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
}

func portList(ports []int, sep string) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, sep)
}

// pingText is an echo's round trip as the table shows it.
func pingText(h ipscan.Host) string {
	switch {
	case !h.Echoed:
		return "-"
	case h.RTT < time.Millisecond:
		return "<1 ms"
	}
	return strconv.FormatInt(int64(h.RTT.Round(time.Millisecond)/time.Millisecond), 10) + " ms"
}
