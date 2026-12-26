package fido

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// How a key is spoken to over USB (CTAPHID, in FIDO's Client to Authenticator Protocol): in
// reports of 64 bytes, a message in as many as it takes, on a channel the key gives first.

// port is a key as the system opens it: a report is written or read whole, and closing it
// ends what waits.
type port interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
}

const (
	reportSize = 64
	firstHolds = reportSize - 7
	nextHolds  = reportSize - 5
	// maxMessage is as long as one can be: a first report and 128 after it.
	maxMessage = firstHolds + 128*nextHolds

	toAll = 0xffffffff

	hidMsg       = 0x03
	hidInit      = 0x06
	hidCBOR      = 0x10
	hidCancel    = 0x11
	hidKeepAlive = 0x3b
	hidError     = 0x3f

	// What a key says of itself with its channel.
	saysCBOR  = 0x04
	saysNoMsg = 0x08

	hidBusy = 0x06
)

// channel is a conversation with one key.
type channel struct {
	on  port
	id  uint32
	can byte
}

// sayWithin is how long a key has to say something, if only that it waits to be touched,
// which it does every tenth of a second.
var sayWithin = 3 * time.Second

// begin opens a channel.
func begin(ctx context.Context, on port) (*channel, error) {
	c := &channel{on: on, id: toAll}
	nonce := make([]byte, 8)
	rand.Read(nonce)
	if err := c.write(hidInit, nonce); err != nil {
		return nil, err
	}
	for {
		// Somebody else's answer may come first: everybody who opened the key hears it.
		is, err := c.read(ctx, hidInit)
		if err != nil {
			return nil, err
		}
		if len(is) >= 17 && string(is[:8]) == string(nonce) {
			c.id, c.can = binary.BigEndian.Uint32(is[8:]), is[16]
			return c, nil
		}
	}
}

func (c *channel) write(what byte, message []byte) error {
	if len(message) > maxMessage {
		return errors.New("this is longer than a security key reads")
	}
	// The first byte is the number of the report, which these have none of.
	report := make([]byte, 1+reportSize)
	binary.BigEndian.PutUint32(report[1:], c.id)
	report[5] = what | 0x80
	binary.BigEndian.PutUint16(report[6:], uint16(len(message)))
	n := copy(report[8:], message)
	for next := byte(0); ; next++ {
		if _, err := c.on.Write(report); err != nil {
			return err
		}
		if message = message[n:]; len(message) == 0 {
			return nil
		}
		clear(report[5:])
		report[5] = next
		n = copy(report[6:], message)
	}
}

// report is the next one of this channel.
func (c *channel) report(ctx context.Context) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := c.on.SetReadDeadline(time.Now().Add(sayWithin)); err != nil {
			return nil, err
		}
		report := make([]byte, reportSize)
		n, err := c.on.Read(report)
		if err != nil {
			return nil, err
		}
		if n == reportSize && binary.BigEndian.Uint32(report) == c.id {
			return report, nil
		}
	}
}

// read is the answer to what, once the key has it: it says meanwhile that it is there.
func (c *channel) read(ctx context.Context, what byte) ([]byte, error) {
	for {
		first, err := c.report(ctx)
		if err != nil {
			return nil, err
		}
		if first[4]&0x80 == 0 {
			continue // the end of something nobody waits for any more
		}
		is, long := first[4]&^0x80, int(binary.BigEndian.Uint16(first[5:]))
		if long > maxMessage {
			return nil, errors.New("the security key says more than one can")
		}
		message := append([]byte(nil), first[7:7+min(long, firstHolds)]...)
		for next := byte(0); len(message) < long; next++ {
			more, err := c.report(ctx)
			if err != nil {
				return nil, err
			}
			if more[4] != next {
				return nil, errors.New("the security key left out a part of its answer")
			}
			message = append(message, more[5:5+min(long-len(message), nextHolds)]...)
		}
		switch is {
		case what:
			return message, nil
		case hidKeepAlive:
		case hidError:
			if len(message) == 1 && message[0] == hidBusy {
				return nil, errBusy
			}
			return nil, fmt.Errorf("the security key answers with error %x", message)
		}
	}
}

// errBusy is a key that something else on this computer is asking.
var errBusy = errors.New("the security key is asked something else")

// ask says something to the key and gives its answer, however long somebody takes to touch
// it. Given up, the key is told so and stops blinking.
func (c *channel) ask(ctx context.Context, what byte, message []byte) ([]byte, error) {
	for {
		if err := c.write(what, message); err != nil {
			return nil, err
		}
		end := context.AfterFunc(ctx, func() {
			_ = c.write(hidCancel, nil)
			_ = c.on.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		})
		answer, err := c.read(ctx, what)
		if !end() && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !errors.Is(err, errBusy) {
			return answer, err
		}
		if err := pause(ctx, 100*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
