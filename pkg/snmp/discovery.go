package snmp

import (
	"context"
	"fmt"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/enterprise"
)

// DiscoveryResult represents the outcome of scanning a single IP.
type DiscoveryResult struct {
	IP      string `json:"ip"`
	SysName string `json:"sysName"`
	// SysObjectID is the vendor and model, as an OID. It is what a dashboard
	// preset matches on: sysDescr is prose that differs between two firmware
	// revisions of the same switch, and this does not.
	SysObjectID string `json:"sysObjectId,omitempty"`
	// Vendor is the organisation IANA assigned the sysObjectID's enterprise
	// number to (pkg/enterprise), "" when it is not under enterprises.
	Vendor       string `json:"vendor,omitempty"`
	SysDescr     string `json:"sysDescr"`
	SysUpTime    string `json:"sysUpTime"`
	ResponseTime int64  `json:"responseTime"`
	Reachable    bool   `json:"reachable"`
	Error        string `json:"error,omitempty"`
	// Credential is the ID of the identifiers it answered to, or of those
	// Error is about.
	Credential string `json:"credential,omitempty"`
	// AnswersV3 says that a device not reachable speaks SNMPv3 and accepted
	// no user it was asked as.
	AnswersV3 bool `json:"answersV3,omitempty"`
	// Started is when it says that it started, for whoever scans: two addresses that
	// answer the same one are likely to be of one device.
	Started time.Time `json:"-"`
}

// DiscoveryCredential is one set of identifiers a scan tries, under the ID its
// caller knows it by.
type DiscoveryCredential struct {
	ID, Community, Version string
	V3                     V3Params
}

// Scanned is how far a scan has got, and the address it has just done with.
type Scanned struct {
	Current int    `json:"current"`
	Total   int    `json:"total"`
	IP      string `json:"ip"`
}

// scanSockets bounds the requests the scans of a client have out at once, under
// macOS's 256 open files, whatever the number of identifiers they try: one that
// is done again by itself may come while a person scans.
const scanSockets = 128

// sockets are those they share.
type sockets struct {
	// turn has whoever takes several take them all before the next one does: two that
	// each had half of what they need would wait for each other.
	turn  sync.Mutex
	once  sync.Once
	taken chan struct{}
}

// take waits for n of them, and gives back what puts them back.
func (s *sockets) take(n int) (put func()) {
	s.once.Do(func() { s.taken = make(chan struct{}, scanSockets) })
	n = min(max(n, 1), scanSockets)
	s.turn.Lock()
	defer s.turn.Unlock()
	for range n {
		s.taken <- struct{}{}
	}
	return func() {
		for range n {
			<-s.taken
		}
	}
}

// DiscoverWith scans a CIDR range with several identifiers, those a person
// already holds, and says which each device answered to: the first of creds,
// when it answers to more than one.
//
// An address is tried in two phases. The SNMPv3 users first, all at once, and
// the communities only where none of them was accepted: a v3 message carries no
// passphrase, while a community travels in clear, so a device that knows a
// user is never shown one. And a phase is sent at once because a wrong
// community is met with silence: tried in turn, each would cost its timeout.
//
// progress is told of each address done with, from several goroutines. An
// address ctx ended the scan before is in no result.
func (c *Client) DiscoverWith(ctx context.Context, cidr string, creds []DiscoveryCredential, port, timeoutSec int, progress func(Scanned)) []DiscoveryResult {
	ips, err := expandCIDR(cidr)
	if err != nil {
		return []DiscoveryResult{{IP: cidr, Error: err.Error()}}
	}
	var done atomic.Int64
	results := make([]DiscoveryResult, len(ips))
	c.tryEach(ctx, ips, creds, port, timeoutSec, func(i int, r DiscoveryResult) {
		results[i] = r
		if n := int(done.Add(1)); progress != nil {
			progress(Scanned{n, len(ips), ips[i]})
		}
	})
	if ctx.Err() != nil {
		results = slices.DeleteFunc(results, func(r DiscoveryResult) bool { return r.IP == "" })
	}
	sort.Slice(results, func(i, j int) bool {
		return compareIPs(results[i].IP, results[j].IP)
	})
	return results
}

// FindTargets is DiscoverWith for addresses given one by one — an IP address or
// a name, with the port it is asked on when it names one — and tells each as
// its fate is known, one at a time. What ctx ends is not told.
func (c *Client) FindTargets(ctx context.Context, targets []string, creds []DiscoveryCredential, port, timeoutSec int, found func(DiscoveryResult)) {
	var mu sync.Mutex
	c.tryEach(ctx, targets, creds, port, timeoutSec, func(_ int, r DiscoveryResult) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() == nil {
			found(r)
		}
	})
}

// tryEach tries the identifiers on every address, as DiscoverWith says, and
// tells what each answered, from several goroutines.
func (c *Client) tryEach(ctx context.Context, ips []string, creds []DiscoveryCredential, port, timeoutSec int, each func(i int, r DiscoveryResult)) {
	var users, communities []DiscoveryCredential
	seen := map[DiscoveryCredential]bool{}
	var off error
	for _, cr := range creds {
		// The same identifiers under two names are sent once.
		same := cr
		same.ID = ""
		if err := c.off(cr.Version); err != nil {
			off = err
			continue
		}
		switch {
		case seen[same]:
		case cr.Version == "v3":
			users = append(users, cr)
		default:
			communities = append(communities, cr)
		}
		seen[same] = true
	}

	if off != nil && len(users)+len(communities) == 0 {
		for i, ip := range ips { // which says why nobody was asked, and not that nobody is there
			each(i, DiscoveryResult{IP: ip, Error: off.Error()})
		}
		return
	}

	var wg sync.WaitGroup
	atOnce := max(1, len(users), len(communities))
	sem := make(chan struct{}, min(50, max(1, scanSockets/atOnce)))
	for i, ip := range ips {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			defer c.scans.take(atOnce)()
			if ctx.Err() == nil {
				each(i, c.discoverOne(ctx, ip, users, communities, port, timeoutSec))
			}
		}()
	}
	wg.Wait()
}

// discoverOne tries the users, then the communities, on one address.
func (c *Client) discoverOne(ctx context.Context, ip string, users, communities []DiscoveryCredential, port, timeoutSec int) DiscoveryResult {
	var tried DiscoveryResult
	if len(users) > 0 {
		tried = c.discoverAny(ctx, ip, users, port, timeoutSec)
		// A closed port is closed to a community too.
		if tried.Reachable || len(communities) == 0 || tried.Error == noListener {
			return tried
		}
	}
	r := c.discoverAny(ctx, ip, communities, port, timeoutSec)
	if !r.Reachable && tried.AnswersV3 {
		// More is known of it than that it was silent.
		return tried
	}
	return r
}

// noListener is how a read says that nothing listens (errNothingListens).
var noListener = fmt.Sprintf("get failed: %v", errNothingListens)

// discoverAny tries creds on one address at once. The first answer is kept,
// after a moment for those before it in the list, so that a device answering
// to two is given the same one at each scan; the others are given up.
func (c *Client) discoverAny(parent context.Context, ip string, creds []DiscoveryCredential, port, timeoutSec int) DiscoveryResult {
	if len(creds) == 0 {
		return DiscoveryResult{IP: ip}
	}
	ctx, giveUp := context.WithCancel(parent)
	defer giveUp()
	type answer struct {
		at int
		r  DiscoveryResult
	}
	// Each attempt ends, given up or not, before this returns: the scan's
	// bound is on what it has open.
	answers := make(chan answer, len(creds))
	for i, cr := range creds {
		go func() { answers <- answer{i, c.attempt(ctx, ip, cr, port, timeoutSec)} }()
	}
	got := make([]*DiscoveryResult, len(creds))
	best := -1
	var moment <-chan time.Time
	for range creds {
		var a answer
		select {
		case a = <-answers:
		case <-moment:
			giveUp()
			a = <-answers
		}
		got[a.at] = &a.r
		if a.r.Reachable && (best < 0 || a.at < best) && ctx.Err() == nil {
			best = a.at
			if moment == nil {
				moment = time.After(min(max(2*time.Duration(a.r.ResponseTime)*time.Millisecond, 100*time.Millisecond), 500*time.Millisecond))
			}
		}
		if best >= 0 && !slices.Contains(got[:best], nil) {
			giveUp()
		}
	}
	if best >= 0 {
		return *got[best]
	}
	for _, r := range got {
		if r.AnswersV3 {
			return *r
		}
	}
	return *got[0]
}

// attempt asks one address for its system group with one set of identifiers,
// until it is given up.
func (c *Client) attempt(ctx context.Context, ip string, cr DiscoveryCredential, port, timeoutSec int) DiscoveryResult {
	start := time.Now()
	result := DiscoveryResult{IP: ip, Credential: cr.ID}
	g, err := c.newGoSNMP(ip, cr.Community, cr.Version, port, timeoutSec, 0, cr.V3)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	if err = g.Connect(); err != nil {
		result.Error = fmt.Sprintf("connect failed: %v", err)
		return result
	}
	// gosnmp looks at its context between two requests and not while it
	// waits for an answer: closing the socket is what ends that.
	conn := g.Conn
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	const (
		sysDescr    = ".1.3.6.1.2.1.1.1.0"
		sysName     = ".1.3.6.1.2.1.1.5.0"
		sysUpTime   = ".1.3.6.1.2.1.1.3.0"
		sysObjectID = ".1.3.6.1.2.1.1.2.0"
	)
	oids := []string{sysDescr, sysName, sysUpTime, sysObjectID}
	// readOIDs, so that a refusal is not read as a device answering
	// NULLs, and an SNMPv1 device lacking one of the four is still
	// found with the other three.
	values, errs := map[string]*Result{}, map[string]string{}
	readOIDs(ctx, g.Get, oids, values, errs)
	result.ResponseTime = time.Since(start).Milliseconds()

	if len(values) == 0 {
		result.Error = errs[sysDescr]
		// Any SNMPv3 agent gives its engine ID to whoever asks (RFC 3414 4),
		// before it looks at the user: with one, the device is there.
		if usm, ok := g.SecurityParameters.(*gosnmp.UsmSecurityParameters); ok {
			result.AnswersV3 = usm.AuthoritativeEngineID != ""
		}
		return result
	}

	result.Reachable = true
	text := func(oid string) string {
		if r := values[oid]; r != nil {
			return fmt.Sprintf("%v", r.Value)
		}
		return ""
	}
	result.SysDescr = text(sysDescr)
	result.SysName = text(sysName)
	result.SysUpTime = text(sysUpTime)
	result.SysObjectID = text(sysObjectID)
	result.Vendor = enterprise.Vendor(result.SysObjectID)
	if r := values[sysUpTime]; r != nil {
		if ticks, ok := r.Value.(int64); ok && ticks > 0 {
			result.Started = time.Now().Add(-time.Duration(ticks) * 10 * time.Millisecond)
		}
	}
	return result
}

// MaxDiscoveryHosts caps a scan.
//
// Not a preference. expandCIDR materialises every address into a slice and
// Discover allocates one channel slot per address, so the prefix decides the
// allocation before a single packet is sent: 10.0.0.0/8 is 16.7 million
// strings, and an IPv6 /64 is 1.8e19 — the loop never terminates and the
// process dies with nothing on screen to say why. Nothing stopped either from
// being typed.
const MaxDiscoveryHosts = 65536

// ScanSize is how many addresses a scan of a network asks, or why it is refused.
func ScanSize(cidr string) (int, error) {
	ips, err := expandCIDR(cidr)
	return len(ips), err
}

func expandCIDR(cidr string) ([]string, error) {
	if ip := net.ParseIP(strings.TrimSpace(cidr)); ip != nil {
		return []string{ip.String()}, nil
	}

	ip, ipNet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return nil, fmt.Errorf("invalid CIDR or IP: %s", cidr)
	}

	// Counted from the prefix, never by walking: walking is the thing that
	// cannot be allowed to start.
	ones, bits := ipNet.Mask.Size()
	if bits == 0 {
		return nil, fmt.Errorf("invalid netmask in %s", cidr)
	}
	hostBits := bits - ones
	if hostBits > 31 || uint64(1)<<uint(hostBits) > MaxDiscoveryHosts {
		return nil, fmt.Errorf(
			"%s covers more than %d addresses; scan a smaller prefix (/%d or longer)",
			cidr, MaxDiscoveryHosts, bits-16)
	}

	ips := make([]string, 0, uint64(1)<<uint(hostBits))
	for ip := ip.Mask(ipNet.Mask); ipNet.Contains(ip); incrementIP(ip) {
		ips = append(ips, ip.String())
	}

	// The first and last addresses of an IPv4 subnet are the network and the
	// broadcast, and neither answers SNMP. IPv6 has no broadcast and no
	// reserved subnet-router address a host cannot also hold, so dropping them
	// there just skips two real hosts — 2001:db8::/126 lost ::0 and ::3.
	if ipNet.IP.To4() != nil && len(ips) > 2 {
		ips = ips[1 : len(ips)-1]
	}
	return ips, nil
}

func incrementIP(ip net.IP) {
	for j := len(ip) - 1; j >= 0; j-- {
		ip[j]++
		if ip[j] > 0 {
			break
		}
	}
}

func compareIPs(a, b string) bool {
	ipA := net.ParseIP(a)
	ipB := net.ParseIP(b)
	if ipA == nil || ipB == nil {
		return a < b
	}
	return string(ipA.To16()) < string(ipB.To16())
}
