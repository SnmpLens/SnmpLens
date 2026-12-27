package snmpdiag

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"

	"SnmpLens/pkg/moment"
	"SnmpLens/pkg/netaddr"
)

// MaxAsked is how many questions a diagnosis sends at most, whatever it meets.
const MaxAsked = 100

// line is what questions leave by, and what their answers come back by.
//
// There are two sockets, since neither hears all there is. One is connected to the device:
// the system says on it that the port is closed, and drops what comes from any other
// address, as it does for every program that asks a device this way, SnmpLens among them.
// The other hears whoever answers.
type line struct {
	to   netip.AddrPort
	near *net.UDPConn
	wide *net.UDPConn // made when it is first wanted
	in   chan arrival
	// asked is when each question left, by its number: an answer that comes after the next
	// one has left is still known for what it is.
	asked map[uint32]time.Time
	left  *atomic.Int32
}

// arrival is what came in on either: an answer, or what the system says of the way.
type arrival struct {
	msg  []byte
	head header
	from netip.AddrPort
	at   time.Time
	err  error
}

func newLine(to netip.AddrPort, left *atomic.Int32) (*line, error) {
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(to))
	if err != nil {
		return nil, err
	}
	netaddr.HearRefusals(c)
	hearWay(c)
	l := &line{to: to, near: c, in: make(chan arrival, 32), asked: map[uint32]time.Time{}, left: left}
	go l.read(c)
	return l, nil
}

func (l *line) close() {
	_ = l.near.Close()
	if l.wide != nil {
		_ = l.wide.Close()
	}
}

// read hears one socket until it is closed. What nobody takes in time is dropped: a device
// that answers without end is not waited for.
func (l *line) read(c *net.UDPConn) {
	buf := make([]byte, 1<<16)
	for wrong := 0; wrong < 100; {
		n, from, err := c.ReadFromUDPAddrPort(buf)
		a := arrival{from: netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), at: moment.Now(), err: err}
		switch {
		case errors.Is(err, net.ErrClosed):
			return
		case err != nil:
			wrong++
		default:
			if a.head, err = readHeader(buf[:n]); err != nil {
				continue // it is no SNMP
			}
			a.msg = slices.Clone(buf[:n])
		}
		select {
		case l.in <- a:
		default:
		}
	}
}

// send has a question leave, by the one or the other.
func (l *line) send(id uint32, msg []byte, wide bool) error {
	l.asked[id] = moment.Now()
	if !wide {
		_, err := l.near.Write(msg)
		return err
	}
	if l.wide == nil {
		network := "udp4"
		if l.to.Addr().Is6() {
			network = "udp6"
		}
		c, err := net.ListenUDP(network, nil)
		if err != nil {
			return err
		}
		l.wide = c
		go l.read(c)
	}
	_, err := l.wide.WriteToUDPAddrPort(msg, l.to)
	return err
}

// What became of a question.
const (
	Answered    = "answered"
	Silent      = "silent"      // nothing came back
	Refused     = "refused"     // the address says that nothing listens there
	Unreachable = "unreachable" // the system or a router says that there is no way there
	Failed      = "failed"      // this computer could not send it
	Stopped     = "stopped"
	Denied      = "denied"  // the device answered, and refuses
	Nothing     = "nothing" // it answered that it has nothing there
)

// reply is what became of a question asked as often as it takes.
type reply struct {
	state string
	err   string
	msg   []byte
	head  header
	from  netip.AddrPort
	took  time.Duration
	tries int
}

// how is how often a question is asked, and how long each is waited for. wide has each ask
// where an answer from any address is heard, and not every other one.
type how struct {
	tries int
	wait  time.Duration
	wide  bool
}

// ask sends what write makes until something comes back. Every second question leaves by the
// socket that hears any address, so that one that is silent twice is silent for good.
func (l *line) ask(ctx context.Context, h how, write func() (uint32, []byte, error)) reply {
	r := reply{state: Silent}
	mine := map[uint32]bool{}
	for i := range h.tries {
		id, msg, err := write()
		if err != nil {
			return reply{state: Failed, err: err.Error()}
		}
		if l.left.Add(-1) < 0 {
			return r
		}
		r.tries++
		mine[id] = true
		if err := l.send(id, msg, h.wide || i%2 == 1); err != nil && !l.trouble(&r, err) {
			r.state, r.err = Failed, err.Error()
		}
		if r.state != Silent {
			return r
		}
		over := time.NewTimer(h.wait)
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				over.Stop()
				r.state = Stopped
				return r
			case <-over.C:
				waiting = false
			case a := <-l.in:
				if a.err != nil {
					if l.trouble(&r, a.err) {
						over.Stop()
						return r
					}
					continue
				}
				sent, ours := l.asked[a.head.id]
				if !ours || !mine[a.head.id] {
					continue
				}
				over.Stop()
				r.state, r.msg, r.head, r.from, r.took = Answered, a.msg, a.head, a.from, a.at.Sub(sent)
				return r
			}
		}
	}
	return r
}

// trouble reads what the system says of the way, and is false when it is something else.
func (l *line) trouble(r *reply, err error) bool {
	switch {
	case netaddr.Refused(err) || netaddr.Reset(err):
		r.state = Refused
	case noWay(err):
		r.state = Unreachable
	default:
		return false
	}
	return true
}
