package ntp

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"SnmpLens/pkg/moment"
)

// Serving is how SnmpLens answers as a time server, to try clients with
// (design/ntp.md). With nothing said it answers this computer's time, as a clock that
// follows no other does.
type Serving struct {
	// Port is the one to listen on, 0 for any that is free, and Everywhere listens to the
	// network rather than to this computer alone.
	Port       int  `json:"port"`
	Everywhere bool `json:"everywhere,omitempty"`
	Stratum    int  `json:"stratum,omitempty"` // 10 when it is 0
	Key        *Key `json:"key,omitempty"`
	// What a server that is wrong does: it is not synchronised, it is Ahead of the time,
	// it answers with a kiss, or not at all so many times in a hundred.
	NotSet bool          `json:"notSet,omitempty"`
	Ahead  time.Duration `json:"ahead,omitempty"`
	Kiss   string        `json:"kiss,omitempty"`
	Lose   int           `json:"lose,omitempty"`
}

// Client is one that asked the time.
type Client struct {
	Address string    `json:"address"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Asked   int       `json:"asked"`
	// Version and Mode are those of its last question, and Key the number of the key it
	// used, KeyGood saying that it is the one served with.
	Version int    `json:"version"`
	Mode    Mode   `json:"mode"`
	Key     uint32 `json:"key,omitempty"`
	KeyGood bool   `json:"keyGood,omitempty"`
}

// Service is a server that answers.
type Service struct {
	conn net.PacketConn
	end  chan struct{}

	mu      sync.Mutex
	with    Serving
	started time.Time
	clients map[netip.Addr]*Client
	asked   int // by all of them, those that are no longer kept included
	refused int
}

// maxClients bounds what is kept of who asked: an address is easily made up.
const maxClients = 4096

// Serve answers until the service is closed.
func Serve(ctx context.Context, with Serving) (*Service, error) {
	if err := with.check(); err != nil {
		return nil, err
	}
	host := "127.0.0.1"
	if with.Everywhere {
		host = ""
	}
	conn, err := (&net.ListenConfig{}).ListenPacket(ctx, "udp", net.JoinHostPort(host, strconv.Itoa(with.Port)))
	if err != nil {
		return nil, err
	}
	s := &Service{conn: conn, end: make(chan struct{}), with: with, started: time.Now(), clients: map[netip.Addr]*Client{}}
	go s.run()
	return s, nil
}

func (w *Serving) check() error {
	if w.Port < 0 || w.Port > 65535 || w.Stratum < 0 || w.Stratum > 15 || w.Lose < 0 || w.Lose > 100 || len(w.Kiss) > 4 {
		return errors.New("a server cannot answer so")
	}
	if w.Stratum == 0 {
		w.Stratum = 10
	}
	if w.Key != nil {
		return w.Key.check()
	}
	return nil
}

// Addr is where it answers.
func (s *Service) Addr() netip.AddrPort {
	a, _ := netip.ParseAddrPort(s.conn.LocalAddr().String())
	return a
}

// Close ends it.
func (s *Service) Close() {
	_ = s.conn.Close()
	<-s.end
}

// Change has it answer otherwise from the next question on.
func (s *Service) Change(with Serving) error {
	if err := with.check(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	with.Port, with.Everywhere = s.with.Port, s.with.Everywhere
	s.with = with
	return nil
}

// Clients are those that asked, the last first, with how many questions there were in
// all, and how many came from an address it does not answer.
func (s *Service) Clients() (list []Client, asked, refused int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.clients {
		list = append(list, *c)
	}
	slices.SortFunc(list, func(a, b Client) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Address, b.Address))
	})
	return list, s.asked, s.refused
}

func (s *Service) run() {
	defer close(s.end)
	buf := make([]byte, 65535)
	for {
		n, from, err := s.conn.ReadFrom(buf)
		at := moment.Now()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue // Windows says here that an answer was refused
		}
		who, err := netip.ParseAddrPort(from.String())
		if err != nil {
			continue
		}
		if b := s.answer(buf[:n], who.Addr().Unmap(), at); b != nil {
			_, _ = s.conn.WriteTo(b, from)
		}
	}
}

// private says that an address is of a network that is nobody else's.
func private(a netip.Addr) bool {
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()
}

// answer is what a question is answered with, nil for nothing.
func (s *Service) answer(b []byte, from netip.Addr, at time.Time) []byte {
	q, err := Read(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !private(from) {
		s.refused++
		return nil
	}
	if err != nil || q.Version < 1 || q.Version > 4 || q.Mode != ModeClient && (q.Version != 1 || q.Mode != ModeNone) {
		return nil
	}
	s.asked++
	c := s.clients[from]
	if c == nil {
		if len(s.clients) >= maxClients {
			s.forget()
		}
		c = &Client{Address: from.String(), First: at}
		s.clients[from] = c
	}
	c.Asked++
	c.Last, c.Version, c.Mode, c.Key, c.KeyGood = at, int(q.Version), q.Mode, 0, false
	if len(q.MAC) >= 4 {
		c.Key = binary.BigEndian.Uint32(q.MAC)
		c.KeyGood = s.with.Key != nil && s.with.Key.Signed(b, &q)
	}
	if s.with.Lose > rand.IntN(100) {
		return nil
	}
	return s.with.reply(b, &q, c, at, s.started)
}

// forget drops the client that has asked nothing for the longest.
func (s *Service) forget() {
	var oldest netip.Addr
	var last time.Time
	for a, c := range s.clients {
		if last.IsZero() || c.Last.Before(last) {
			oldest, last = a, c.Last
		}
	}
	delete(s.clients, oldest)
}

func (w *Serving) reply(b []byte, q *Packet, c *Client, at, started time.Time) []byte {
	p := Packet{Version: q.Version, Mode: ModeServer, Stratum: uint8(w.Stratum), Poll: q.Poll, Precision: -20,
		RootDispersion: 10 * time.Millisecond, Reference: [4]byte{127, 127, 1, 1}, Origin: q.Transmit,
		Updated: Stamp(started.Add(w.Ahead)), Receive: Stamp(at.Add(w.Ahead))}
	if w.NotSet {
		p.Leap, p.Stratum, p.Reference = NotSynchronised, 0, [4]byte{'I', 'N', 'I', 'T'}
	}
	if w.Kiss != "" {
		p.Leap, p.Stratum = NotSynchronised, 0
		p.Reference = [4]byte{}
		copy(p.Reference[:], w.Kiss)
	}
	p.Transmit = Stamp(moment.Now().Add(w.Ahead))
	switch out := p.Append(nil); {
	case c.Key == 0:
		return out
	case c.KeyGood:
		return w.Key.Sign(out)
	default: // the four octets of zeros that say no
		return append(out, 0, 0, 0, 0)
	}
}
