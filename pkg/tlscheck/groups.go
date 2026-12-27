package tlscheck

import (
	"slices"

	"SnmpLens/pkg/finding"
)

// Group is what the keys of a connection are agreed on with: a curve, a prime, or one of the
// exchanges that a quantum computer would not undo.
type Group struct {
	ID    uint16        `json:"id"`
	Name  string        `json:"name"`
	Grade finding.Grade `json:"grade"`
	// Quantum says that it holds against a quantum computer.
	Quantum bool `json:"quantum,omitempty"`
}

const (
	x25519 uint16 = 29
	secp   uint16 = 23
)

// groups13 are those of TLS 1.3. A server asked with no share of a key names the one it
// wants, and is asked again without it.
var groups13 = []Group{
	{ID: 0x11EC, Name: "X25519MLKEM768", Quantum: true},
	{ID: 0x11EB, Name: "SecP256r1MLKEM768", Quantum: true},
	{ID: 0x11ED, Name: "SecP384r1MLKEM1024", Quantum: true},
	{ID: 0x6399, Name: "X25519Kyber768Draft00", Quantum: true},
	{ID: 0x0200, Name: "MLKEM512", Quantum: true},
	{ID: 0x0201, Name: "MLKEM768", Quantum: true},
	{ID: 0x0202, Name: "MLKEM1024", Quantum: true},
	{ID: x25519, Name: "X25519"},
	{ID: 30, Name: "X448"},
	{ID: secp, Name: "P-256"},
	{ID: 24, Name: "P-384"},
	{ID: 25, Name: "P-521"},
	{ID: 31, Name: "brainpoolP256r1tls13"},
	{ID: 32, Name: "brainpoolP384r1tls13"},
	{ID: 33, Name: "brainpoolP512r1tls13"},
	{ID: 41, Name: "curveSM2"},
	{ID: 256, Name: "ffdhe2048"},
	{ID: 257, Name: "ffdhe3072"},
	{ID: 258, Name: "ffdhe4096"},
	{ID: 259, Name: "ffdhe6144"},
	{ID: 260, Name: "ffdhe8192"},
}

// curves are those of TLS 1.2 and before. No prime is among them: asked for one, a server of
// RFC 7919 that has another refuses the suites it would have taken.
var curves = []Group{
	{ID: x25519, Name: "X25519"},
	{ID: secp, Name: "P-256"},
	{ID: 24, Name: "P-384"},
	{ID: 25, Name: "P-521"},
	{ID: 30, Name: "X448"},
	{ID: 26, Name: "brainpoolP256r1"},
	{ID: 27, Name: "brainpoolP384r1"},
	{ID: 28, Name: "brainpoolP512r1"},
	{ID: 22, Name: "secp256k1"},
	{ID: 9, Name: "sect283k1"},
	{ID: 10, Name: "sect283r1"},
	{ID: 11, Name: "sect409k1"},
	{ID: 12, Name: "sect409r1"},
	{ID: 13, Name: "sect571k1"},
	{ID: 14, Name: "sect571r1"},
	{ID: 21, Name: "P-224"},
	{ID: 20, Name: "secp224k1"},
	{ID: 6, Name: "sect233k1"},
	{ID: 7, Name: "sect233r1"},
	{ID: 8, Name: "sect239k1"},
	{ID: 19, Name: "P-192", Grade: finding.Bad},
	{ID: 18, Name: "secp192k1", Grade: finding.Bad},
	{ID: 17, Name: "secp160r2", Grade: finding.Bad},
	{ID: 16, Name: "secp160r1", Grade: finding.Bad},
	{ID: 15, Name: "secp160k1", Grade: finding.Bad},
	{ID: 1, Name: "sect163k1", Grade: finding.Bad},
	{ID: 2, Name: "sect163r1", Grade: finding.Bad},
	{ID: 3, Name: "sect163r2", Grade: finding.Bad},
	{ID: 4, Name: "sect193r1", Grade: finding.Bad},
	{ID: 5, Name: "sect193r2", Grade: finding.Bad},
}

func ids(list []Group) []uint16 {
	out := make([]uint16, len(list))
	for i, g := range list {
		out[i] = g.ID
	}
	return out
}

func groupOf(id uint16) (Group, bool) {
	if i := place(id); i < len(groups) {
		return groups[i], true
	}
	return Group{}, false
}

var groups = slices.Concat(groups13, curves)

// place is where a group is among them all, the best first.
func place(id uint16) int {
	if i := slices.IndexFunc(groups, func(g Group) bool { return g.ID == id }); i >= 0 {
		return i
	}
	return len(groups)
}
