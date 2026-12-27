package ipscan

import (
	"cmp"
	"net/netip"
	"slices"
	"time"
)

// Kept is what is remembered of a scan, to say what changed when the same range is scanned
// again.
type Kept struct {
	At    time.Time  `json:"at"`
	Ports []int      `json:"ports,omitempty"`
	Hosts []KeptHost `json:"hosts"`
}

type KeptHost struct {
	IP    string `json:"ip"`
	MAC   string `json:"mac,omitempty"`
	Name  string `json:"name,omitempty"`
	Ports []int  `json:"ports,omitempty"`
}

// Whole says that a scan can be compared: one that was stopped, or that could send no echo,
// did not find what is there.
func (r *Report) Whole() bool { return !r.Stopped && r.EchoError == "" }

// Keep is what to remember of a scan that ended at a time.
func Keep(at time.Time, ports []int, hosts []Host) Kept {
	k := Kept{At: at.UTC().Truncate(time.Second), Ports: ports, Hosts: make([]KeptHost, len(hosts))}
	for i, h := range hosts {
		k.Hosts[i] = KeptHost{IP: h.IP, MAC: h.MAC, Name: h.Name, Ports: h.Ports}
	}
	return k
}

// Change is what became of an address since a scan.
type Change struct {
	// Came is an address that answers and did not, Gone one that did and does not.
	Came, Gone bool
	// From is where the same machine was, when it only changed address, and To, of the
	// address it left, where it is.
	From, To string
	// MAC is that of who had the address, when it is another's.
	MAC string
	// Opened and Closed are ports, among those both scans asked.
	Opened, Closed []int
}

// Compare is what changed since a scan, by address: nothing of an address that is as it was.
// The addresses that are gone are given apart, as they were.
func Compare(was Kept, ports []int, hosts []Host) (changes map[string]Change, gone []Host) {
	changes = map[string]Change{}
	before, now := map[string]KeptHost{}, map[string]bool{}
	// A card that has one address before and one now, elsewhere, is a machine that moved. A
	// router answers for others with its own, and has several.
	wasAt, isAt := map[string][]string{}, map[string][]string{}
	for _, h := range was.Hosts {
		before[h.IP] = h
		if h.MAC != "" {
			wasAt[h.MAC] = append(wasAt[h.MAC], h.IP)
		}
	}
	for _, h := range hosts {
		now[h.IP] = true
		if h.MAC != "" {
			isAt[h.MAC] = append(isAt[h.MAC], h.IP)
		}
	}
	moved := func(mac string) (from, to string) {
		if a, b := wasAt[mac], isAt[mac]; mac != "" && len(a) == 1 && len(b) == 1 && a[0] != b[0] {
			return a[0], b[0]
		}
		return "", ""
	}
	both := func(p int) bool { return slices.Contains(was.Ports, p) && slices.Contains(ports, p) }
	for _, h := range hosts {
		old, there := before[h.IP]
		var c Change
		c.From, _ = moved(h.MAC)
		if !there {
			c.Came = true
			changes[h.IP] = c
			continue
		}
		if old.MAC != "" && h.MAC != "" && old.MAC != h.MAC {
			c.MAC = old.MAC
		} else {
			c.From = ""
		}
		for _, p := range h.Ports {
			if both(p) && !slices.Contains(old.Ports, p) {
				c.Opened = append(c.Opened, p)
			}
		}
		for _, p := range old.Ports {
			if both(p) && !slices.Contains(h.Ports, p) {
				c.Closed = append(c.Closed, p)
			}
		}
		if c.MAC != "" || c.Opened != nil || c.Closed != nil {
			changes[h.IP] = c
		}
	}
	for _, h := range was.Hosts {
		a, err := netip.ParseAddr(h.IP)
		if now[h.IP] || err != nil {
			continue
		}
		_, to := moved(h.MAC)
		changes[h.IP] = Change{Gone: true, To: to}
		gone = append(gone, Host{Addr: a, IP: h.IP, MAC: h.MAC, Name: h.Name, Ports: h.Ports})
	}
	slices.SortFunc(gone, func(a, b Host) int { return cmp.Or(a.Addr.Compare(b.Addr), cmp.Compare(a.IP, b.IP)) })
	return changes, gone
}
