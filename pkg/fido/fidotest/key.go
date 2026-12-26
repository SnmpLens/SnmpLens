// Package fidotest is a security key made of software, for the tests: what one answers, and
// how it says it over USB, written from the specifications (CTAP 2.1, U2F 1.2) and not from
// what asks it.
package fidotest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"time"

	"github.com/fxamacker/cbor/v2"

	"SnmpLens/pkg/fido"
)

// Key is one. Its zero value speaks FIDO2 and U2F, has no PIN, and is touched as soon as it
// blinks.
type Key struct {
	// Old speaks U2F alone, and New FIDO2 alone.
	Old, New bool
	// PIN says it has one, and Lax that it makes keys without it all the same (CTAP 2.1).
	PIN, Lax bool
	// Left says nobody touches it.
	Left bool
	// Others has something else on this computer speak to it at the same time.
	Others bool

	mu    sync.Mutex
	made  map[string]*ecdsa.PrivateKey
	Count uint32
	// Touches is how many times it was touched, and Cancelled how many times it was told to
	// stop waiting for it.
	Touches, Cancelled int
}

// --- Without a wire ---

// Make and Sign are what the window asks of one, answered at once.
func (k *Key) Make(r fido.Request) fido.Answer {
	k.mu.Lock()
	defer k.mu.Unlock()
	id, public := k.one()
	return fido.Answer{Data: k.data(fido.RP, 0x41, id, public)}
}

func (k *Key) Sign(r fido.Request) (fido.Answer, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, id := range r.Known {
		if on := k.made[string(id)]; on != nil {
			k.Count++
			data, digest := k.data(fido.RP, 0x01, nil, nil), sha256.Sum256(r.ClientData)
			return fido.Answer{ID: id, Data: data, Signature: signs(on, data, digest[:])}, nil
		}
	}
	return fido.Answer{}, fido.ErrStranger
}

// Copy is another key with everything that is in this one.
func (k *Key) Copy() *Key {
	k.mu.Lock()
	defer k.mu.Unlock()
	return &Key{made: k.made, Count: k.Count}
}

func (k *Key) one() (id, public []byte) {
	on, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id = make([]byte, 64)
	rand.Read(id)
	if k.made == nil {
		k.made = map[string]*ecdsa.PrivateKey{}
	}
	k.made[string(id)] = on
	point, err := on.PublicKey.Bytes()
	if err != nil {
		panic(err)
	}
	return id, point
}

func (k *Key) data(rp string, flags byte, id, point []byte) []byte {
	app := sha256.Sum256([]byte(rp))
	out := binary.BigEndian.AppendUint32(append(app[:], flags), k.Count)
	if id == nil {
		return out
	}
	out = append(append(out, bytes.Repeat([]byte{7}, 16)...), byte(len(id)>>8), byte(len(id)))
	return append(append(out, id...), encoded(map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})...)
}

func signs(on *ecdsa.PrivateKey, data, digest []byte) []byte {
	sum := sha256.Sum256(append(bytes.Clone(data), digest...))
	out, err := ecdsa.SignASN1(rand.Reader, on, sum[:])
	if err != nil {
		panic(err)
	}
	return out
}

func encoded(v any) []byte {
	m, _ := cbor.CTAP2EncOptions().EncMode()
	out, err := m.Marshal(v)
	if err != nil {
		panic(err)
	}
	return out
}

// --- Over USB ---

// Plugged is the key as the system opens it: a report is written with its number before it,
// and read without.
func (k *Key) Plugged() net.Conn {
	host, device := net.Pipe()
	go k.serve(device)
	return host
}

type said struct {
	channel uint32
	what    byte
	message []byte
}

func (k *Key) serve(on net.Conn) {
	defer on.Close()
	asked := make(chan said)
	stop := make(chan struct{}, 1)
	var writing sync.Mutex
	say := func(channel uint32, what byte, message []byte) {
		writing.Lock()
		defer writing.Unlock()
		report := make([]byte, 64)
		binary.BigEndian.PutUint32(report, channel)
		report[4] = what | 0x80
		binary.BigEndian.PutUint16(report[5:], uint16(len(message)))
		n := copy(report[7:], message)
		for next := byte(0); ; next++ {
			if _, err := on.Write(report); err != nil {
				return
			}
			if message = message[n:]; len(message) == 0 {
				return
			}
			clear(report[4:])
			report[4] = next
			n = copy(report[5:], message)
		}
	}
	go func() {
		defer close(asked)
		for {
			report := make([]byte, 65)
			if _, err := io.ReadFull(on, report); err != nil {
				return
			}
			is := said{channel: binary.BigEndian.Uint32(report[1:]), what: report[5] &^ 0x80}
			if report[0] != 0 || report[5]&0x80 == 0 {
				panic("a message that does not begin")
			}
			long := int(binary.BigEndian.Uint16(report[6:]))
			is.message = append(is.message, report[8:]...)
			for next := byte(0); len(is.message) < long; next++ {
				if _, err := io.ReadFull(on, report); err != nil {
					return
				}
				if binary.BigEndian.Uint32(report[1:]) != is.channel || report[5] != next {
					panic("a message with a part that is not its own")
				}
				is.message = append(is.message, report[6:]...)
			}
			is.message = is.message[:long]
			if is.what == 0x11 {
				k.mu.Lock()
				k.Cancelled++
				k.mu.Unlock()
				select {
				case stop <- struct{}{}:
				default:
				}
				continue
			}
			asked <- is
		}
	}()
	busy := k.Others
	for is := range asked {
		switch is.what {
		case 0x06:
			if k.Others {
				say(is.channel, 0x06, append([]byte("somebody"), 0, 0, 0, 9, 2, 5, 4, 3, 4))
			}
			can := byte(0x04)
			if k.Old {
				can = 0
			} else if k.New {
				can |= 0x08
			}
			say(is.channel, 0x06, append(bytes.Clone(is.message), 0, 0x22, 0, 2, 2, 5, 4, 3, can))
		case 0x03, 0x10:
			if k.Others {
				say(9, is.what, []byte{0}) // to whoever else asked
			}
			if busy {
				busy = false
				say(is.channel, 0x3f, []byte{6})
				continue
			}
			wait := func() bool {
				say(is.channel, 0x3b, []byte{1})
				say(is.channel, 0x3b, []byte{2})
				if k.Left {
					for {
						select {
						case <-stop:
							return false
						case <-time.After(20 * time.Millisecond):
							say(is.channel, 0x3b, []byte{2})
						}
					}
				}
				k.Touches++
				return true
			}
			if is.what == 0x10 {
				say(is.channel, is.what, k.now(is.message, wait))
			} else {
				say(is.channel, is.what, k.before(is.message))
			}
		default:
			say(is.channel, 0x3f, []byte{1})
		}
	}
}

type named struct {
	ID   []byte `cbor:"id"`
	Type string `cbor:"type"`
}

// now answers in FIDO2's words.
func (k *Key) now(message []byte, touched func() bool) []byte {
	if len(message) == 0 {
		return []byte{0x03}
	}
	var is map[int]cbor.RawMessage
	if message[0] != 4 {
		if err := cbor.Unmarshal(message[1:], &is); err != nil {
			return []byte{0x12}
		}
		// What is not written the one way there is to write it is refused by a real one.
		if !bytes.Equal(message[1:], encoded(is)) {
			return []byte{0x12}
		}
	}
	get := func(n int, into any) bool { return is[n] != nil && cbor.Unmarshal(is[n], into) == nil }
	k.mu.Lock()
	defer k.mu.Unlock()
	switch message[0] {
	case 4:
		versions := []string{"FIDO_2_0", "FIDO_2_1"}
		if !k.New {
			versions = append(versions, "U2F_V2")
		}
		options := map[string]bool{"rk": true, "up": true, "clientPin": k.PIN}
		if k.Lax {
			options["makeCredUvNotRqd"] = true
		}
		return append([]byte{0}, encoded(map[int]any{1: versions, 3: make([]byte, 16), 4: options, 5: 1200})...)
	case 1:
		var digest []byte
		var rp struct {
			ID string `cbor:"id"`
		}
		var user named
		var ways []struct {
			Alg  int    `cbor:"alg"`
			Type string `cbor:"type"`
		}
		var not []named
		if !get(1, &digest) || len(digest) != 32 || !get(2, &rp) || !get(3, &user) || len(user.ID) == 0 || !get(4, &ways) {
			return []byte{0x14}
		}
		if len(ways) == 0 || ways[0].Alg != -7 || ways[0].Type != "public-key" {
			return []byte{0x26}
		}
		if get(5, &not) {
			for _, one := range not {
				if k.made[string(one.ID)] != nil {
					return []byte{0x19}
				}
			}
		}
		if k.PIN && !k.Lax {
			return []byte{0x36}
		}
		if !touched() {
			return []byte{0x2d}
		}
		id, point := k.one()
		return append([]byte{0}, encoded(map[int]any{1: "packed", 2: k.data(rp.ID, 0x41, id, point), 3: map[string]any{"alg": -7, "sig": []byte{1}}})...)
	case 2:
		var rp string
		var digest []byte
		var known []named
		var how map[string]bool
		if !get(1, &rp) || !get(2, &digest) || len(digest) != 32 || !get(3, &known) {
			return []byte{0x14}
		}
		get(5, &how)
		for _, one := range known {
			on := k.made[string(one.ID)]
			if on == nil {
				continue
			}
			flags := byte(1)
			if up, said := how["up"]; said && !up {
				flags = 0
			} else if !touched() {
				return []byte{0x2d}
			} else {
				k.Count++
			}
			data := k.data(rp, flags, nil, nil)
			return append([]byte{0}, encoded(map[int]any{1: map[string]any{"id": one.ID, "type": "public-key"}, 2: data, 3: signs(on, data, digest)})...)
		}
		return []byte{0x2e}
	}
	return []byte{0x01}
}

// before answers in U2F's, in which a key does not wait to be touched: it is asked again.
func (k *Key) before(message []byte) []byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.New {
		return []byte{0x6d, 0}
	}
	if len(message) < 9 || message[0] != 0 || message[4] != 0 {
		return []byte{0x67, 0}
	}
	what, how, long := message[1], message[2], int(binary.BigEndian.Uint16(message[5:]))
	if len(message) != 7+long+2 || long < 64 {
		return []byte{0x67, 0}
	}
	data := message[7 : 7+long]
	digest, app := data[:32], data[32:64]
	touched := func() bool {
		if !k.Left {
			k.Touches++
		}
		// One is touched a moment after it began to blink.
		return !k.Left && k.Touches%2 == 0
	}
	switch what {
	case 1:
		if !touched() {
			return []byte{0x69, 0x85}
		}
		id, point := k.one()
		out := append(append(append([]byte{5}, point...), byte(len(id))), id...)
		return append(append(out, 0x30, 0x03, 2, 1, 1, 0x30, 0x03, 2, 1, 1), 0x90, 0)
	case 2:
		id := data[65:]
		on := k.made[string(id)]
		if len(id) != int(data[64]) || on == nil {
			return []byte{0x6a, 0x80}
		}
		if how == 7 || !touched() {
			return []byte{0x69, 0x85}
		}
		k.Count++
		says := binary.BigEndian.AppendUint32([]byte{1}, k.Count)
		sum := sha256.Sum256(append(append(bytes.Clone(app), says...), digest...))
		signature, err := ecdsa.SignASN1(rand.Reader, on, sum[:])
		if err != nil {
			panic(err)
		}
		return append(append(says, signature...), 0x90, 0)
	}
	return []byte{0x6d, 0}
}
