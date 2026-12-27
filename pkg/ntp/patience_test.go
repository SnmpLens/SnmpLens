package ntp

import (
	"context"
	"encoding/binary"
	"net"
	"slices"
	"testing"
	"time"
)

// A server that never ends its answer does not hold whoever asked it: one more part comes
// just before it would be given up, for ever.
func TestAnAnswerThatNeverEndsIsGivenUp(t *testing.T) {
	t.Parallel()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		b := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFrom(b)
			if err != nil {
				return
			}
			q := slices.Clone(b[:n])
			if Mode(q[0]&7) != ModeControl {
				_, _ = conn.WriteTo(told(q, func(*Packet) {}), from)
				continue
			}
			go func() {
				part := append(slices.Clone(q[:controlHead]), 'a')
				part[1] = 0x80 | 0x20 | q[1]&0x1f
				binary.BigEndian.PutUint16(part[10:], 1)
				for at := range uint16(1 << 15) {
					binary.BigEndian.PutUint16(part[8:], at)
					if _, err := conn.WriteTo(part, from); err != nil {
						return
					}
					time.Sleep(100 * time.Millisecond)
				}
			}()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	q := Request{Server: conn.LocalAddr().String(), Readings: 1, Every: minEvery, Timeout: 200 * time.Millisecond, Strangers: true}
	if r, err := Analyse(ctx, q, nil); err != nil || !r.Done {
		t.Errorf("still listening to it after twenty seconds: %v", err)
	}
}

// What is asked of a server several people share is what it holds a question to, whatever
// their windows ask for.
func TestTheKeysOfNTSAreNotAskedWithInAHurry(t *testing.T) {
	t.Parallel()
	s := newNTSServer(t, ntsHow{})
	r, err := CheckNTS(t.Context(), NTSRequest{Server: s.ke, CA: s.ca, Readings: 4, Every: 1}, nil)
	if err != nil || len(r.Readings) != 4 {
		t.Fatalf("%v, %+v", err, r)
	}
	if took := r.Readings[3].Sent.Sub(r.Readings[0].Sent); took < 3*minEvery-20*time.Millisecond {
		t.Errorf("four questions in %v", took)
	}
}

// Stopped while a server says nothing of the keys, a test ends at once.
func TestAnExchangeOfKeysIsGivenUpAtOnce(t *testing.T) {
	t.Parallel()
	s := newNTSServer(t, ntsHow{silent: true})
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := CheckNTS(ctx, NTSRequest{Server: s.ke, CA: s.ca, Timeout: maxTimeout}, nil); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("stopped after half a second, and ended after %v", took)
	}
}

// A MAC is 4 octets and a digest, and what is longer is none.
func TestAMACIsNoLongerThanADigest(t *testing.T) {
	b := append(told((&Packet{Version: 3, Mode: ModeClient}).Append(nil), func(*Packet) {}), make([]byte, 60_000)...)
	if p, err := Read(b); err == nil || len(p.MAC) > 0 {
		t.Errorf("%d octets of MAC, %v", len(p.MAC), err)
	}
}
