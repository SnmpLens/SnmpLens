package dhcp

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/netaddr"
)

const (
	serverPort = 67
	clientPort = 68

	// Default is how long the answers are waited for: a server that stands by for another
	// lets a few seconds go before it answers.
	Default = 6 * time.Second
	Longest = time.Minute

	between   = 2 * time.Second
	maxCards  = 16
	maxOffers = 64
)

// Find looks for the servers.
type Find struct {
	// Known are those the person says are theirs, by their addresses.
	Known []netip.Addr `json:"known,omitempty"`
	// Newcomer asks as a computer nobody has seen, instead of this one: a server that has
	// no address left, or gives none to those it does not know, answers the one and not
	// the other.
	Newcomer bool          `json:"newcomer,omitempty"`
	For      time.Duration `json:"for,omitempty"`
}

// Card is one of this computer's cards, and what became of the question there.
type Card struct {
	Name    string       `json:"name"`
	MAC     string       `json:"mac"`
	Address netip.Prefix `json:"address,omitzero"`
	// Networks are those it has an address in.
	Networks []netip.Prefix `json:"networks,omitempty"`
	Asked    int            `json:"asked"`
	Error    string         `json:"error,omitempty"`
	// Denied says that the system keeps the port for programs with a right this one has not.
	Denied bool `json:"denied,omitempty"`

	mac   net.HardwareAddr
	index int
}

// Report is what was found.
type Report struct {
	At       time.Time         `json:"at"`
	Took     time.Duration     `json:"took"`
	Newcomer bool              `json:"newcomer,omitempty"`
	Cards    []Card            `json:"cards"`
	Offers   []Offer           `json:"offers"`
	Given    []Given           `json:"given,omitempty"`
	Findings []finding.Finding `json:"findings"`
	Stopped  bool              `json:"stopped,omitempty"`
}

// Given is an address this computer has from a server, as its system says it.
type Given struct {
	Card    string       `json:"card"`
	Address netip.Prefix `json:"address"`
	Server  netip.Addr   `json:"server,omitzero"`
	Until   time.Time    `json:"until,omitzero"`
}

// opener opens the port the answers come to, on one card alone.
type opener func(Card) (net.PacketConn, error)

// Run asks on each card, says what there is each time something is heard, and ends once the
// time is over. macs gives the cards of the addresses given, those that are known.
func (f Find) Run(ctx context.Context, macs func(context.Context, []netip.Addr) map[netip.Addr]string, said func(Report)) (Report, error) {
	return f.run(ctx, cards(), given(ctx), open, macs, said)
}

func (f Find) run(ctx context.Context, on []Card, has []Given, open opener, macs func(context.Context, []netip.Addr) map[netip.Addr]string, said func(Report)) (Report, error) {
	if said == nil {
		said = func(Report) {}
	}
	wait := f.For
	if wait <= 0 {
		wait = Default
	}
	wait = min(wait, Longest)
	start := time.Now()
	r := Report{At: start, Newcomer: f.Newcomer, Cards: on, Given: has}
	var mu sync.Mutex
	say := func() { // called with mu
		c := r
		c.Cards, c.Offers = slices.Clone(r.Cards), slices.Clone(r.Offers)
		c.Took = time.Since(start)
		c.judge(f.Known, false)
		said(c)
	}

	until, cancel := context.WithDeadline(ctx, start.Add(wait))
	defer cancel()
	var wg sync.WaitGroup
	for i := range r.Cards {
		conn, err := open(r.Cards[i])
		if err != nil {
			mu.Lock() // the cards before this one are answered meanwhile
			r.Cards[i].Error = err.Error()
			r.Cards[i].Denied = netaddr.BindCause(clientPort, err) == netaddr.BindPrivileged
			mu.Unlock()
			continue
		}
		wg.Go(func() {
			f.ask(until, conn, start, &r.Cards[i], &mu, func(o Offer, boot bool) {
				mu.Lock()
				defer mu.Unlock()
				if fold(&r.Offers, o, boot) {
					say()
				}
			})
		})
	}
	mu.Lock()
	say()
	mu.Unlock()
	wg.Wait()

	r.Stopped = ctx.Err() != nil
	if macs != nil && len(r.Offers) > 0 && !r.Stopped {
		var from []netip.Addr
		for _, o := range r.Offers {
			from = append(from, o.From)
		}
		known := macs(ctx, from)
		for i := range r.Offers {
			r.Offers[i].MAC = known[r.Offers[i].From]
		}
	}
	r.Took = time.Since(start)
	r.judge(f.Known, true)
	return r, nil
}

// ask broadcasts on one card, twice each time: as a computer that starts, and as one that
// starts by the network, which some servers answer alone.
func (f Find) ask(ctx context.Context, conn net.PacketConn, start time.Time, c *Card, mu *sync.Mutex, heard func(o Offer, boot bool)) {
	var sending sync.WaitGroup
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer func() {
		stop()
		conn.Close()
		sending.Wait()
	}()
	mac := c.mac
	if f.Newcomer {
		mac = newcomer()
	}
	plain := rand.Uint32()
	boots := plain + 1
	var sent sync.Map // when each was last sent
	sending.Go(func() {
		again := time.NewTicker(between)
		defer again.Stop()
		for {
			for _, xid := range []uint32{plain, boots} {
				sent.Store(xid, time.Now())
				secs := uint16(time.Since(start) / time.Second)
				_, err := conn.WriteTo(ask(xid, mac, secs, xid == boots), &net.UDPAddr{IP: net.IPv4bcast, Port: serverPort})
				mu.Lock()
				if err == nil {
					c.Asked++
				} else if c.Asked == 0 && ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
					c.Error = err.Error()
				}
				mu.Unlock()
			}
			select {
			case <-ctx.Done():
				return
			case <-again.C:
			}
		}
	})
	b := make([]byte, 65536)
	for {
		n, from, err := conn.ReadFrom(b)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			// Windows gives here what an earlier send came to.
			select {
			case <-ctx.Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
			continue
		}
		at := time.Now()
		xid, o, err := read(b[:n])
		if err != nil || xid != plain && xid != boots {
			continue // the answer to somebody else
		}
		if when, ok := sent.Load(xid); ok {
			o.After = at.Sub(when.(time.Time))
		}
		if a, ok := from.(*net.UDPAddr); ok {
			ip, _ := netip.AddrFromSlice(a.IP)
			o.From = ip.Unmap()
		}
		if !o.Server.IsValid() {
			o.Server = o.From
		}
		o.Card = c.Name
		heard(o, xid == boots)
	}
}

// newcomer is a card nobody has: its second bit says that it was made up.
func newcomer() net.HardwareAddr {
	mac := make(net.HardwareAddr, 6)
	for i := range mac {
		mac[i] = byte(rand.Uint32())
	}
	mac[0] = mac[0]&^1 | 2
	return mac
}

// fold puts an answer with the others: a server is there once on a card, with what it says to
// a computer, and beside it what it says to one that starts by the network. False when
// nothing new was said.
func fold(list *[]Offer, o Offer, boot bool) bool {
	if boot {
		o.BootOnly = true
	} else {
		o.BootServer, o.BootFile = "", ""
	}
	for i := range *list {
		had := &(*list)[i]
		if had.Card != o.Card || had.Server != o.Server || had.From != o.From || had.Relay != o.Relay {
			continue
		}
		switch {
		case !boot && had.BootOnly:
			o.BootServer, o.BootFile = had.BootServer, had.BootFile
			*had = o
			return true
		case boot && !had.BootOnly && had.BootServer == "" && had.BootFile == "" && o.BootServer+o.BootFile != "":
			had.BootServer, had.BootFile = o.BootServer, o.BootFile
			return true
		}
		return false
	}
	if len(*list) >= maxOffers {
		return false
	}
	*list = append(*list, o)
	return true
}

// cards are those that are up and that a broadcast goes through, those with an address first.
// One that is a part of another, a port of a bridge, is asked through that one.
func cards() []Card {
	all, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []Card
	for _, c := range all {
		const wants = net.FlagUp | net.FlagBroadcast | net.FlagRunning
		if c.Flags&wants != wants || c.Flags&net.FlagLoopback != 0 || len(c.HardwareAddr) != 6 || part(c.Name) {
			continue
		}
		k := Card{Name: c.Name, MAC: c.HardwareAddr.String(), mac: c.HardwareAddr, index: c.Index}
		addrs, _ := c.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if ip = ip.Unmap(); !ok || !ip.Is4() {
				continue
			}
			ones, _ := n.Mask.Size()
			p := netip.PrefixFrom(ip, ones)
			if !k.Address.IsValid() {
				k.Address = p
			}
			k.Networks = append(k.Networks, p.Masked())
		}
		out = append(out, k)
	}
	slices.SortStableFunc(out, func(a, b Card) int {
		switch with, without := a.Address.IsValid(), b.Address.IsValid(); {
		case with == without:
			return 0
		case with:
			return -1
		}
		return 1
	})
	return out[:min(len(out), maxCards)]
}
