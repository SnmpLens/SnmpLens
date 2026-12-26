package syslog

import (
	"errors"
	"io"
	"net"
	"time"
)

// Link is a way to a collector that is kept open from one line to the next. One goroutine uses
// it.
type Link struct {
	Collector
	// Timeout bounds what is waited for: 5 s for 0.
	Timeout time.Duration

	conn net.Conn
	// ended is closed when the collector ended the connection.
	ended chan struct{}
}

// settles is how long the lines just written wait for a collector to end the connection they
// were written on. Syslog says nothing back: what is written on one that is over is taken by
// this computer, and the answer that nobody is there comes after.
const settles = 200 * time.Millisecond

var errEnded = errors.New("the collector ended the connection")

// Send sends lines, all of them or an error: some may have arrived before one, and are sent
// again with the rest.
func (l *Link) Send(lines ...string) error {
	if l.conn != nil && l.over(0) {
		l.Close()
	}
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if l.conn == nil {
		conn, err := l.Dial(timeout)
		if err != nil {
			return err
		}
		l.conn, l.ended = conn, make(chan struct{})
		if l.Protocol != UDP {
			go func(ended chan struct{}) {
				_, _ = io.Copy(io.Discard, conn) // which has nothing to say
				close(ended)
			}(l.ended)
		}
	}
	if err := l.conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		l.Close()
		return err
	}
	for _, line := range lines {
		if l.Protocol != UDP {
			line = Framed(line)
		}
		if _, err := l.conn.Write([]byte(line)); err != nil {
			l.Close()
			return err
		}
	}
	if l.Protocol != UDP && l.over(settles) {
		l.Close()
		return errEnded
	}
	return nil
}

// over says whether the collector ended the connection, or does within a while.
func (l *Link) over(within time.Duration) bool {
	select {
	case <-l.ended:
		return true
	default:
	}
	if within == 0 {
		return false
	}
	t := time.NewTimer(within)
	defer t.Stop()
	select {
	case <-l.ended:
		return true
	case <-t.C:
		return false
	}
}

// Close ends the connection there is.
func (l *Link) Close() {
	if l.conn != nil {
		l.conn.Close()
		l.conn = nil
	}
}
