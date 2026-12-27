package tlscheck

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/cryptobyte"

	"SnmpLens/pkg/certificate"
)

// The records and the messages that are read.
const (
	typeAlert     = 21
	typeHandshake = 22

	helloClient     = 1
	helloServer     = 2
	certificateIs   = 11
	keyExchange     = 12
	certificateAsks = 13
	helloDone       = 14
	statusIs        = 22
)

// What is read of a server for one hello: a chain of certificates is a few kilobytes, and
// what is longer is somebody who wants to be read for ever.
const (
	maxRecord      = 16<<10 + 2048
	maxAnswer      = 256 << 10
	maxAuthorities = 50
)

// answer is what a server said to a hello.
type answer struct {
	version, suite uint16
	// group is what TLS 1.3 agrees with, or asks for (retry); in the others, the curve that
	// the keys are made on.
	group uint16
	retry bool
	// prime is how long the prime of a Diffie-Hellman exchange is, in bits.
	prime      int
	compressed bool
	// renegotiation says that the server knows the safe one (RFC 5746).
	renegotiation bool
	certificates  [][]byte
	staple        []byte
	// client says that a certificate is asked of the client, from one of the authorities.
	client      bool
	authorities []string
}

// alert is a refusal in good form.
type alert struct{ code uint8 }

func (a alert) Error() string {
	if name := alerts[a.code]; name != "" {
		return "the server refuses: " + name
	}
	return fmt.Sprintf("the server refuses: alert %d", a.code)
}

const (
	alertHandshake = 40
	alertName      = 112
)

// alerts are RFC 8446's, and the ones before.
var alerts = map[uint8]string{
	0: "close_notify", 10: "unexpected_message", 20: "bad_record_mac", 40: "handshake_failure", 42: "bad_certificate", 46: "certificate_unknown",
	47: "illegal_parameter", 49: "access_denied", 50: "decode_error", 51: "decrypt_error", 70: "protocol_version", 71: "insufficient_security",
	80: "internal_error", 86: "inappropriate_fallback", 109: "missing_extension", 110: "unsupported_extension", alertName: "unrecognized_name",
	116: "certificate_required", 120: "no_application_protocol",
}

var (
	errNotTLS  = errors.New("what the server answers is not TLS")
	errTooLong = errors.New("the server says more than an answer holds")
	errBroken  = errors.New("the answer cannot be read")
)

// read reads what a server answers, up to where it waits for the client. After the hello of
// TLS 1.3 all is hidden, and nothing more is read.
func read(in io.Reader) (*answer, error) {
	var a *answer
	var message []byte
	for total := 0; ; {
		var head [5]byte
		if _, err := io.ReadFull(in, head[:]); err != nil {
			return a, err
		}
		kind, n := head[0], int(head[3])<<8|int(head[4])
		if head[1] != 3 || kind < 20 || kind > 24 {
			return a, errNotTLS
		}
		if total += n; n > maxRecord || total > maxAnswer {
			return a, errTooLong
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(in, body); err != nil {
			return a, err
		}
		switch kind {
		case typeAlert:
			if n < 2 {
				return a, errBroken
			}
			// A warning that the name is not known: the server goes on with another.
			if body[0] == 1 && body[1] == alertName {
				continue
			}
			return a, alert{body[1]}
		case typeHandshake:
			message = append(message, body...)
		default:
			return a, errBroken
		}
		for len(message) >= 4 {
			long := int(message[1])<<16 | int(message[2])<<8 | int(message[3])
			if long > maxAnswer {
				return a, errTooLong
			}
			if len(message) < 4+long {
				break
			}
			kind, one := message[0], message[4:4+long]
			message = message[4+long:]
			if a == nil && kind != helloServer {
				return nil, errBroken
			}
			switch kind {
			case helloServer:
				if a != nil {
					return a, errBroken
				}
				var err error
				if a, err = readHello(one); err != nil || a.version > tls12 {
					return a, err
				}
			case certificateIs:
				a.certificates = readCertificates(one)
			case statusIs:
				var status cryptobyte.String
				if s := cryptobyte.String(one); s.Skip(1) && s.ReadUint24LengthPrefixed(&status) {
					a.staple = status
				}
			case keyExchange:
				a.readExchange(one)
			case certificateAsks:
				a.client = true
				a.authorities = readAuthorities(one, a.version)
			case helloDone:
				return a, nil
			}
		}
	}
}

// retry is the hello that asks for another (RFC 8446, 4.1.3), known by what stands for its
// random octets.
var retryRandom = [32]byte{0xCF, 0x21, 0xAD, 0x74, 0xE5, 0x9A, 0x61, 0x11, 0xBE, 0x1D, 0x8C, 0x02, 0x1E, 0x65, 0xB8, 0x91,
	0xC2, 0xA2, 0x11, 0x16, 0x7A, 0xBB, 0x8C, 0x5E, 0x07, 0x9E, 0x09, 0xE2, 0xC8, 0xA8, 0x33, 0x9C}

func readHello(message []byte) (*answer, error) {
	s := cryptobyte.String(message)
	a := &answer{}
	var random, session []byte
	var compression uint8
	if !s.ReadUint16(&a.version) || !s.ReadBytes(&random, 32) || !s.ReadUint8LengthPrefixed((*cryptobyte.String)(&session)) ||
		!s.ReadUint16(&a.suite) || !s.ReadUint8(&compression) || a.version>>8 != 3 || a.version > tls12 {
		return nil, errBroken
	}
	a.retry = [32]byte(random) == retryRandom
	a.compressed = compression != 0
	if s.Empty() {
		return a, nil
	}
	var extensions cryptobyte.String
	if !s.ReadUint16LengthPrefixed(&extensions) {
		return nil, errBroken
	}
	for !extensions.Empty() {
		var kind uint16
		var one cryptobyte.String
		if !extensions.ReadUint16(&kind) || !extensions.ReadUint16LengthPrefixed(&one) {
			return nil, errBroken
		}
		switch kind {
		case extRenegotiate:
			a.renegotiation = true
		case extVersions:
			if !one.ReadUint16(&a.version) {
				return nil, errBroken
			}
		case extShare:
			if !one.ReadUint16(&a.group) {
				return nil, errBroken
			}
		}
	}
	return a, nil
}

func readCertificates(message []byte) [][]byte {
	s := cryptobyte.String(message)
	var list cryptobyte.String
	var out [][]byte
	if !s.ReadUint24LengthPrefixed(&list) {
		return nil
	}
	for !list.Empty() && len(out) < 30 {
		var one cryptobyte.String
		if !list.ReadUint24LengthPrefixed(&one) {
			break
		}
		out = append(out, one)
	}
	return out
}

// readExchange reads what the keys are to be made with: a curve by its number, or a prime.
func (a *answer) readExchange(message []byte) {
	name := known[a.suite].Name
	s := cryptobyte.String(message)
	switch {
	case ephemeral(name, "ECDH"):
		var form uint8
		if s.ReadUint8(&form) && form == 3 {
			s.ReadUint16(&a.group)
		}
	case ephemeral(name, "DH"):
		var p cryptobyte.String
		if s.ReadUint16LengthPrefixed(&p) {
			a.prime = bits(p)
		}
	}
}

// bits is how long a number is.
func bits(n []byte) int {
	for len(n) > 0 && n[0] == 0 {
		n = n[1:]
	}
	if len(n) == 0 {
		return 0
	}
	first := 0
	for v := n[0]; v > 0; v >>= 1 {
		first++
	}
	return first + 8*(len(n)-1)
}

// readAuthorities are those a client's certificate is to come from.
func readAuthorities(message []byte, version uint16) []string {
	s := cryptobyte.String(message)
	var types, signatures, names cryptobyte.String
	if !s.ReadUint8LengthPrefixed(&types) || version >= tls12 && !s.ReadUint16LengthPrefixed(&signatures) || !s.ReadUint16LengthPrefixed(&names) {
		return nil
	}
	var out [][]byte
	for !names.Empty() && len(out) < maxAuthorities {
		var one cryptobyte.String
		if !names.ReadUint16LengthPrefixed(&one) {
			break
		}
		out = append(out, one)
	}
	return authorityNames(out)
}

func authorityNames(list [][]byte) []string {
	var out []string
	for _, raw := range list[:min(len(list), maxAuthorities)] {
		var name pkix.RDNSequence
		if rest, err := asn1.Unmarshal(raw, &name); err == nil && len(rest) == 0 {
			out = append(out, certificate.Clean(name.String()))
		}
	}
	return out
}
