// Package distance has a connection behave as if its other end were far away:
// what the tests of a window and its server are run at. No build of SnmpLens
// holds it.
package distance

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Counts are the octets that came and went.
type Counts struct{ Came, Went atomic.Int64 }

// Dial connects over TCP to somewhere there and back away, and counts what goes
// each way when count is not nil.
func Dial(thereAndBack time.Duration, count *Counts) func(context.Context, string) (net.Conn, error) {
	if count == nil {
		count = &Counts{}
	}
	return func(ctx context.Context, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
		if err != nil {
			return nil, err
		}
		return far(conn, thereAndBack/2, count), nil
	}
}

type parcel struct {
	b   []byte
	at  time.Time
	err error
}

type farConn struct {
	net.Conn
	oneWay  time.Duration
	count   *Counts
	in, out chan parcel
	left    []byte
	closed  chan struct{}
	once    sync.Once
}

// far gives what is written, and what comes, oneWay later, in order, and as much
// at once as before.
func far(conn net.Conn, oneWay time.Duration, count *Counts) *farConn {
	f := &farConn{Conn: conn, oneWay: oneWay, count: count,
		in: make(chan parcel, 1<<14), out: make(chan parcel, 1<<14), closed: make(chan struct{})}
	go func() {
		defer close(f.in)
		for {
			b := make([]byte, 32<<10)
			n, err := conn.Read(b)
			count.Came.Add(int64(n))
			select {
			case f.in <- parcel{b[:n], time.Now().Add(oneWay), err}:
			case <-f.closed:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for {
			select {
			case p := <-f.out:
				time.Sleep(time.Until(p.at))
				if _, err := conn.Write(p.b); err != nil {
					return
				}
			case <-f.closed:
				return
			}
		}
	}()
	return f
}

func (f *farConn) Read(b []byte) (int, error) {
	if len(f.left) == 0 {
		select {
		case p, ok := <-f.in:
			if !ok {
				return 0, net.ErrClosed
			}
			time.Sleep(time.Until(p.at))
			if p.err != nil && len(p.b) == 0 {
				return 0, p.err
			}
			f.left = p.b
		case <-f.closed:
			return 0, net.ErrClosed
		}
	}
	n := copy(b, f.left)
	f.left = f.left[n:]
	return n, nil
}

func (f *farConn) Write(b []byte) (int, error) {
	f.count.Went.Add(int64(len(b)))
	select {
	case f.out <- parcel{b: append([]byte(nil), b...), at: time.Now().Add(f.oneWay)}:
		return len(b), nil
	case <-f.closed:
		return 0, net.ErrClosed
	}
}

func (f *farConn) Close() error {
	f.once.Do(func() { close(f.closed) })
	return f.Conn.Close()
}
