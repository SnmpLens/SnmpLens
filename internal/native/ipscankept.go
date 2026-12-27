package native

import (
	"encoding/json"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/ipscan"
)

// scansKey is the document of the last scans, by range: this computer's, and what changed
// is told against one of them (design/advanced-tools.md).
const scansKey = "snmplens_native_scans"

const (
	// maxScansKept is how many of a range are kept, and maxRangesKept of how many ranges.
	maxScansKept  = 5
	maxRangesKept = 20
	maxScanBytes  = 4 << 20
)

// keptScans are the scans of each range, the newest first.
type keptScans map[string][]ipscan.Kept

func readScans(raw string) keptScans {
	k := keptScans{}
	if raw == "" || json.Unmarshal([]byte(raw), &k) != nil || k == nil {
		return keptScans{}
	}
	return k
}

// write is the document, once the oldest scans are left out of one too large.
func (k keptScans) write() (string, error) {
	for first := true; ; first = false {
		raw, err := json.Marshal(k)
		if err != nil || len(raw) <= maxScanBytes && len(k) <= maxRangesKept {
			return string(raw), err
		}
		if first && len(raw) > maxScanBytes {
			// One that will never fit goes before the others are left out for it.
			for key, list := range k {
				k[key] = slices.DeleteFunc(slices.Clone(list), func(s ipscan.Kept) bool {
					one, err := json.Marshal(s)
					return err != nil || len(one) > maxScanBytes
				})
				if len(k[key]) == 0 {
					delete(k, key)
				}
			}
			continue
		}
		oldest := ""
		for key, list := range k {
			if len(list) == 0 {
				delete(k, key)
			} else if oldest == "" || list[len(list)-1].At.Before(k[oldest][len(k[oldest])-1].At) {
				oldest = key
			}
		}
		if oldest == "" {
			return "{}", nil
		}
		if k[oldest] = k[oldest][:len(k[oldest])-1]; len(k[oldest]) == 0 {
			delete(k, oldest)
		}
	}
}

// scanKey is a range as its scans are kept under: that of a server is of another network
// than this computer's, whatever its addresses are.
func (u *ui) scanKey(addresses string) string {
	key := strings.Join(strings.Fields(addresses), "")
	if u.leaves() == fromServer {
		key = u.team.now.Address + " " + key
	}
	return key
}

// keepScan remembers the scan that has just ended, and compares it with the one before.
func (u *ui) keepScan() {
	p := &u.network.ips
	ports, _ := ipscan.ParsePorts(p.asked.Ports)
	p.earlier = p.kept[p.key]
	p.against.Selected = 0
	u.compareScan(ports)
	if p.kept == nil {
		p.kept = keptScans{}
	}
	list := append([]ipscan.Kept{ipscan.Keep(time.Now(), ports, p.hosts)}, p.earlier...)
	p.kept[p.key] = list[:min(len(list), maxScansKept)]
	raw, err := p.kept.write()
	if err != nil {
		u.failed(err)
		return
	}
	src := u.app
	go func() {
		if err := src.StateSave(scansKey, raw); err != nil {
			u.failed(err)
		}
	}()
}

func (u *ui) compareScan(ports []int) {
	p := &u.network.ips
	p.changes, p.gone = nil, nil
	if len(p.earlier) > 0 {
		p.changes, p.gone = ipscan.Compare(p.earlier[min(p.against.Selected, len(p.earlier)-1)], ports, p.hosts)
	}
	p.version++
}

// What the scanner lists, in the order of its choice.
const (
	scanAll = iota
	scanCame
	scanChanged
	scanGone
	scanKinds
)

func kindOfChange(c ipscan.Change) int {
	switch {
	case c.Gone:
		return scanGone
	case c.Came:
		return scanCame
	}
	return scanChanged
}

// ipScanMade is what the rows shown were found from.
type ipScanMade struct{ version, kind int }

// ipScanLook reads the table and what is beside it, then finds the rows to show.
func (u *ui) ipScanLook(gtx C) {
	p := &u.network.ips
	p.kinds.Update(gtx)
	if p.against.Update(gtx, len(p.earlier)) {
		ports, _ := ipscan.ParsePorts(p.asked.Ports)
		u.compareScan(ports)
	}
	if p.close.Clicked(gtx) {
		p.open = ""
		p.table.Select()
	}
	p.table.Update(gtx)
	// The details follow the row pressed or reached with the arrows.
	if c := p.table.Cursor(); c >= 0 && c < len(p.rows) && p.rows[c].IP != p.at {
		p.at = p.rows[c].IP
		p.open = p.at
	} else if c < 0 {
		p.at = ""
	}
	if h := p.opened(); h != nil {
		if p.all.Clicked(gtx) {
			u.testAll(h.IP)
			return
		}
		for _, s := range h.Services {
			if b := p.looks[s.Port]; b != nil && b.Clicked(gtx) {
				u.takeTo(netTLS, net.JoinHostPort(h.IP, strconv.Itoa(s.Port)))
				u.network.pages.tls.check(u)
			}
		}
	}
	if now := (ipScanMade{p.version, p.kinds.Selected}); now != p.made {
		p.made = now
		p.find()
		p.version++
		p.made.version = p.version
	}
}

func (p *ipScanPage) find() {
	p.counts = [scanKinds]int{scanAll: len(p.hosts) + len(p.gone)}
	for _, c := range p.changes {
		p.counts[kindOfChange(c)]++
	}
	p.rows = nil
	for _, h := range slices.Concat(p.hosts, p.gone) {
		if c, changed := p.changes[h.IP]; p.kinds.Selected == scanAll || changed && kindOfChange(c) == p.kinds.Selected {
			p.rows = append(p.rows, h)
		}
	}
	slices.SortStableFunc(p.rows, func(a, b ipscan.Host) int { return a.Addr.Compare(b.Addr) })
}

// opened is the host whose details are shown.
func (p *ipScanPage) opened() *ipscan.Host {
	for i := range p.rows {
		if p.rows[i].IP == p.open {
			return &p.rows[i]
		}
	}
	return nil
}

// changeText is what became of an address, "" when nothing did.
func (u *ui) changeText(ip string) string {
	c, ok := u.network.ips.changes[ip]
	if !ok {
		return ""
	}
	tr := u.tr
	switch {
	case c.Gone && c.To != "":
		return tr.T("native.scan.movedTo", "ip", u.anon.shownAddr(c.To))
	case c.Gone:
		return tr.T("native.scan.goneNow")
	case c.From != "":
		return tr.T("native.scan.movedFrom", "ip", u.anon.shownAddr(c.From))
	case c.Came:
		return tr.T("native.scan.cameNow")
	}
	var said []string
	if c.MAC != "" {
		said = append(said, tr.T("native.scan.another"))
	}
	if len(c.Opened) > 0 {
		said = append(said, "+"+portList(c.Opened, " +"))
	}
	if len(c.Closed) > 0 {
		said = append(said, "−"+portList(c.Closed, " −"))
	}
	return strings.Join(said, ", ")
}
