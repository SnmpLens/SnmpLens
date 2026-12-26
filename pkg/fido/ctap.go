package fido

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/fxamacker/cbor/v2"
)

// What a key is asked: in FIDO2's words (CTAP 2), or in those of the keys of before (U2F),
// which many of FIDO2 still speak, and which never ask for a PIN.

// writes makes what a key reads, which takes one way to write a thing and no other.
var writes = func() cbor.EncMode {
	m, err := cbor.CTAP2EncOptions().EncMode()
	if err != nil {
		panic(err)
	}
	return m
}()

const (
	ctapMake = 0x01
	ctapSign = 0x02
	ctapInfo = 0x04

	ctapExcluded   = 0x19
	ctapDenied     = 0x27
	ctapCancelled  = 0x2d
	ctapNone       = 0x2e
	ctapNotTouched = 0x2f
	ctapWantsPIN   = 0x36
	ctapTooLate    = 0x3a
)

// status is a key saying no.
type status byte

func (s status) Error() string { return fmt.Sprintf("the security key answers 0x%02x", byte(s)) }

type named struct {
	ID   []byte `cbor:"id"`
	Type string `cbor:"type"`
}

func (c *channel) command(ctx context.Context, what byte, params, into any) error {
	message := []byte{what}
	if params != nil {
		raw, err := writes.Marshal(params)
		if err != nil {
			return err
		}
		message = append(message, raw...)
	}
	answer, err := c.ask(ctx, hidCBOR, message)
	if err != nil {
		return err
	}
	if len(answer) == 0 {
		return errors.New("the security key answers nothing")
	}
	if answer[0] != 0 {
		return status(answer[0])
	}
	return reads.Unmarshal(answer[1:], into)
}

// about is what a key says it can do.
type about struct {
	Versions []string        `cbor:"1,keyasint"`
	Options  map[string]bool `cbor:"4,keyasint"`
}

// u2f says that a key speaks the words of before as well.
func (c *channel) u2f() bool { return c.can&saysNoMsg == 0 }

// make has a key make one more of what it signs with. It is touched for it.
func (c *channel) make(ctx context.Context, r Request) (Answer, error) {
	if c.can&saysCBOR == 0 {
		return c.oldMake(ctx, r)
	}
	var is about
	if err := c.command(ctx, ctapInfo, nil, &is); err != nil {
		return Answer{}, err
	}
	// One that has a PIN and wants it to make something, though not to sign: asked in the
	// words of before, it does not.
	if is.Options["clientPin"] && !is.Options["makeCredUvNotRqd"] && c.u2f() && slices.Contains(is.Versions, "U2F_V2") {
		return c.oldMake(ctx, r)
	}
	type who struct {
		ID   []byte `cbor:"id"`
		Name string `cbor:"name"`
	}
	type way struct {
		Alg  int    `cbor:"alg"`
		Type string `cbor:"type"`
	}
	digest := sha256.Sum256(r.ClientData)
	var made struct {
		Data []byte `cbor:"2,keyasint"`
	}
	err := c.command(ctx, ctapMake, struct {
		Digest []byte `cbor:"1,keyasint"`
		For    struct {
			ID   string `cbor:"id"`
			Name string `cbor:"name"`
		} `cbor:"2,keyasint"`
		User who     `cbor:"3,keyasint"`
		Ways []way   `cbor:"4,keyasint"`
		Not  []named `cbor:"5,keyasint,omitempty"`
	}{Digest: digest[:], For: struct {
		ID   string `cbor:"id"`
		Name string `cbor:"name"`
	}{RP, "SnmpLens"}, User: who{r.User, r.Name}, Ways: []way{{es256, publicKey}}, Not: r.known()}, &made)
	return Answer{Data: made.Data}, err
}

const publicKey = "public-key"

func (r Request) known() (list []named) {
	for _, id := range r.Known {
		list = append(list, named{id, publicKey})
	}
	return list
}

type signing struct {
	For    string          `cbor:"1,keyasint"`
	Digest []byte          `cbor:"2,keyasint"`
	Known  []named         `cbor:"3,keyasint"`
	How    map[string]bool `cbor:"5,keyasint,omitempty"`
}

// sign has a key sign, with the one of r.Known that it made. It is touched for it.
func (c *channel) sign(ctx context.Context, r Request) (Answer, error) {
	if c.can&saysCBOR == 0 {
		return c.oldSign(ctx, r)
	}
	digest := sha256.Sum256(r.ClientData)
	// Which it made is asked first, without a touch and one at a time: how many it reads at
	// once is small, and one that made none is not to be touched for nothing.
	for _, one := range r.known() {
		var is struct {
			Data      []byte `cbor:"2,keyasint"`
			Signature []byte `cbor:"3,keyasint"`
		}
		ask := signing{For: RP, Digest: digest[:], Known: []named{one}, How: map[string]bool{"up": false}}
		if err := c.command(ctx, ctapSign, ask, &is); errors.Is(err, status(ctapNone)) {
			continue
		} else if err != nil {
			return Answer{}, err
		}
		ask.How = nil
		err := c.command(ctx, ctapSign, ask, &is)
		return Answer{ID: one.ID, Data: is.Data, Signature: is.Signature}, err
	}
	if c.u2f() {
		return c.oldSign(ctx, r) // one it made in the words of before
	}
	return Answer{}, ErrStranger
}

// --- The words of before ---

const (
	oldRegister = 0x01
	oldAsk      = 0x02

	oldTouch = 0x03
	oldCheck = 0x07

	oldDone       = 0x9000
	oldNotTouched = 0x6985
	oldNotMine    = 0x6a80
)

// say asks in the words of before, and gives the answer and how it went.
func (c *channel) say(ctx context.Context, what, how byte, data []byte) ([]byte, uint16, error) {
	message := append([]byte{0, what, how, 0, 0, byte(len(data) >> 8), byte(len(data))}, data...)
	answer, err := c.ask(ctx, hidMsg, append(message, 0, 0))
	if err != nil {
		return nil, 0, err
	}
	if len(answer) < 2 {
		return nil, 0, errors.New("the security key answers nothing")
	}
	end := len(answer) - 2
	return answer[:end], binary.BigEndian.Uint16(answer[end:]), nil
}

// sayTouched asks again until the key is touched: such a key does not wait.
func (c *channel) sayTouched(ctx context.Context, what byte, data []byte) ([]byte, error) {
	for {
		answer, how, err := c.say(ctx, what, oldTouch, data)
		if err != nil {
			return nil, err
		}
		switch how {
		case oldDone:
			return answer, nil
		case oldNotTouched:
		case oldNotMine:
			return nil, ErrStranger
		default:
			return nil, fmt.Errorf("the security key answers 0x%04x", how)
		}
		if err := pause(ctx, 200*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

// mine is the one of those there are that this key made, nil for none.
func (c *channel) mine(ctx context.Context, r Request, head []byte) ([]byte, error) {
	for _, id := range r.Known {
		if len(id) > 255 {
			continue
		}
		_, how, err := c.say(ctx, oldAsk, oldCheck, slices.Concat(head, []byte{byte(len(id))}, id))
		if err != nil {
			return nil, err
		}
		if how == oldNotTouched { // which is how it says yes
			return id, nil
		}
	}
	return nil, nil
}

func (r Request) old() []byte {
	digest, app := sha256.Sum256(r.ClientData), sha256.Sum256([]byte(RP))
	return append(digest[:], app[:]...)
}

func (c *channel) oldMake(ctx context.Context, r Request) (Answer, error) {
	if !c.u2f() {
		return Answer{}, ErrWantsPIN
	}
	if id, err := c.mine(ctx, r, r.old()); err != nil {
		return Answer{}, err
	} else if id != nil {
		return Answer{}, ErrAlready
	}
	is, err := c.sayTouched(ctx, oldRegister, r.old())
	if err != nil {
		return Answer{}, err
	}
	// 5, the public key, how long its name is, its name, then who made it.
	if len(is) < 67 || is[0] != 5 || is[1] != 4 || len(is) < 67+int(is[66]) {
		return Answer{}, ErrWrong
	}
	public, err := writes.Marshal(map[int]any{1: 2, 3: es256, -1: 1, -2: is[2:34], -3: is[34:66]})
	if err != nil {
		return Answer{}, err
	}
	// As a key of now would have said it.
	app := sha256.Sum256([]byte(RP))
	return Answer{Data: slices.Concat(app[:], []byte{touched | hasKey, 0, 0, 0, 0}, make([]byte, 16),
		[]byte{0, is[66]}, is[67:67+int(is[66])], public)}, nil
}

func (c *channel) oldSign(ctx context.Context, r Request) (Answer, error) {
	id, err := c.mine(ctx, r, r.old())
	if err != nil {
		return Answer{}, err
	}
	if id == nil {
		return Answer{}, ErrStranger
	}
	is, err := c.sayTouched(ctx, oldAsk, slices.Concat(r.old(), []byte{byte(len(id))}, id))
	if err != nil {
		return Answer{}, err
	}
	if len(is) < 5 {
		return Answer{}, ErrWrong
	}
	app := sha256.Sum256([]byte(RP))
	return Answer{ID: id, Data: slices.Concat(app[:], is[:5]), Signature: bytes.Clone(is[5:])}, nil
}

// --- Whichever is plugged in ---

// means is an error of a key as this package has it.
func means(err error) error {
	var s status
	if !errors.As(err, &s) {
		return err
	}
	switch s {
	case ctapExcluded:
		return ErrAlready
	case ctapNone:
		return ErrStranger
	case ctapWantsPIN:
		return ErrWantsPIN
	case ctapDenied, ctapCancelled, ctapNotTouched, ctapTooLate:
		return ErrNotTouched
	}
	return err
}

// anyOf asks all of the keys at once, for the one that is touched, and closes them.
func anyOf(ctx context.Context, keys []port, do func(*channel, context.Context) (Answer, error)) (Answer, error) {
	ctx, enough := context.WithCancel(ctx)
	defer enough()
	type outcome struct {
		Answer
		error
	}
	done := make(chan outcome, len(keys))
	for _, k := range keys {
		go func() {
			defer k.Close()
			c, err := begin(ctx, k)
			if err != nil {
				done <- outcome{error: err}
				return
			}
			a, err := do(c, ctx)
			done <- outcome{a, means(err)}
		}()
	}
	var why error
	for range keys {
		is := <-done
		if is.error == nil {
			return is.Answer, nil
		}
		// One that is not theirs, beside one that nobody touched, is not what went wrong.
		if why == nil || errors.Is(why, ErrStranger) {
			why = is.error
		}
	}
	return Answer{}, why
}
