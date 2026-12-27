package tlscheck

import (
	"crypto/ecdh"
	"crypto/rand"
	"net/netip"

	"golang.org/x/crypto/cryptobyte"
)

// The versions, as they are written on the wire.
const (
	ssl30 uint16 = 0x0300
	tls10 uint16 = 0x0301
	tls11 uint16 = 0x0302
	tls12 uint16 = 0x0303
	tls13 uint16 = 0x0304
)

// The extensions that are sent, and those that are read.
const (
	extName        uint16 = 0
	extStatus      uint16 = 5
	extGroups      uint16 = 10
	extPoints      uint16 = 11
	extSignatures  uint16 = 13
	extALPN        uint16 = 16
	extPadding     uint16 = 21
	extMaster      uint16 = 23
	extTicket      uint16 = 35
	extVersions    uint16 = 43
	extPSKModes    uint16 = 45
	extShare       uint16 = 51
	extRenegotiate uint16 = 0xFF01
)

// scsv says, as a suite, that the renegotiation is the safe one (RFC 5746), to a server of
// SSL 3, which has no extensions.
const scsv uint16 = 0x00FF

// signatures are all those a server may sign with, the old ones included: it is the server
// that is looked at, and one that has no other must not be taken for one that refuses.
var signatures = []uint16{
	0x0403, 0x0503, 0x0603, 0x0807, 0x0808, 0x0804, 0x0805, 0x0806, 0x0809, 0x080A, 0x080B, 0x0401, 0x0501, 0x0601,
	0x0904, 0x0905, 0x0906, 0x081A, 0x081B, 0x081C, 0x0708, 0x0303, 0x0301, 0x0203, 0x0201, 0x0402, 0x0302, 0x0202, 0x0101,
}

// hello is the first thing a client says: what it can do. Nothing here goes on after the
// answer, so no secret is ever made.
type hello struct {
	version uint16
	suites  []uint16
	groups  []uint16
	// name is who is asked for, "" when it is an address.
	name string
	// empty sends no share of a key, which has the server name the group it wants.
	empty bool
	// deflate offers to compress, which no server should take.
	deflate bool
}

// share is the X25519 key that every hello of TLS 1.3 carries. Nothing is ever hidden with
// it, so one is enough.
var share = func() []byte {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		panic(err) // the system has no randomness left to give
	}
	return k.PublicKey().Bytes()
}()

// record is the hello as it is sent.
func (h *hello) record() []byte {
	b := cryptobyte.NewBuilder(make([]byte, 0, 1024))
	b.AddUint8(typeHandshake)
	// What servers are used to: the oldest that has this form.
	b.AddUint16(min(h.version, tls10))
	b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(h.message()) })
	return b.BytesOrPanic()
}

func (h *hello) message() []byte {
	body := h.body(0)
	// Some balancers of load never answer one whose length has its first octet at 1 (RFC 7685).
	if n := len(body); n >= 256 && n < 512 && h.version > ssl30 {
		body = h.body(max(512-n-4, 1))
	}
	b := cryptobyte.NewBuilder(nil)
	b.AddUint8(helloClient)
	b.AddUint24LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(body) })
	return b.BytesOrPanic()
}

func (h *hello) body(padding int) []byte {
	b := cryptobyte.NewBuilder(nil)
	b.AddUint16(min(h.version, tls12))
	b.AddBytes(randomBytes(32))
	b.AddUint8LengthPrefixed(func(b *cryptobyte.Builder) {
		if h.version == tls13 {
			b.AddBytes(randomBytes(32)) // so that what is in between takes it for an older one
		}
	})
	b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
		for _, s := range h.suites {
			b.AddUint16(s)
		}
		if h.version == ssl30 {
			b.AddUint16(scsv)
		}
	})
	b.AddUint8LengthPrefixed(func(b *cryptobyte.Builder) {
		if h.deflate && h.version < tls13 {
			b.AddUint8(1)
		}
		b.AddUint8(0)
	})
	if h.version == ssl30 {
		return b.BytesOrPanic()
	}
	b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { h.extensions(b, padding) })
	return b.BytesOrPanic()
}

func (h *hello) extensions(b *cryptobyte.Builder, padding int) {
	add := func(kind uint16, inside func(*cryptobyte.Builder)) {
		b.AddUint16(kind)
		b.AddUint16LengthPrefixed(inside)
	}
	list := func(values []uint16) func(*cryptobyte.Builder) {
		return func(b *cryptobyte.Builder) {
			b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
				for _, v := range values {
					b.AddUint16(v)
				}
			})
		}
	}
	nothing := func(*cryptobyte.Builder) {}
	if h.name != "" {
		add(extName, func(b *cryptobyte.Builder) {
			b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
				b.AddUint8(0)
				b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes([]byte(h.name)) })
			})
		})
	}
	add(extStatus, func(b *cryptobyte.Builder) { b.AddBytes([]byte{1, 0, 0, 0, 0}) })
	if len(h.groups) > 0 {
		add(extGroups, list(h.groups))
	}
	add(extSignatures, list(signatures))
	add(extMaster, nothing)
	if h.version < tls13 {
		add(extPoints, func(b *cryptobyte.Builder) { b.AddBytes([]byte{3, 0, 1, 2}) })
		add(extTicket, nothing)
		add(extRenegotiate, func(b *cryptobyte.Builder) { b.AddUint8(0) })
	} else {
		add(extVersions, func(b *cryptobyte.Builder) {
			b.AddUint8LengthPrefixed(func(b *cryptobyte.Builder) { b.AddUint16(tls13) })
		})
		add(extPSKModes, func(b *cryptobyte.Builder) { b.AddBytes([]byte{1, 1}) })
		add(extShare, func(b *cryptobyte.Builder) {
			b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
				if !h.empty {
					b.AddUint16(x25519)
					b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(share) })
				}
			})
		})
	}
	if padding > 0 {
		add(extPadding, func(b *cryptobyte.Builder) { b.AddBytes(make([]byte, padding)) })
	}
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // which never fails
	return b
}

// asked is the name as a hello carries it: none for an address (RFC 6066, 3).
func asked(name string) string {
	if _, err := netip.ParseAddr(name); err == nil || len(name) > 255 {
		return ""
	}
	return name
}
