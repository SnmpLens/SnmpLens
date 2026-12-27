package tlscheck

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strings"

	"golang.org/x/crypto/cryptobyte"
	"golang.org/x/crypto/cryptobyte/asn1"

	"SnmpLens/pkg/certificate"
)

// The protocols that ask for TLS in words of their own before it begins, and Direct for those
// that begin with it.
const (
	Direct     = "tls"
	SMTP       = "smtp"
	IMAP       = "imap"
	POP3       = "pop3"
	FTP        = "ftp"
	LDAP       = "ldap"
	PostgreSQL = "postgresql"
	RDP        = "rdp"
)

// Protocols are all of them, in the order they are offered, each with its port.
var Protocols = []struct {
	Name string
	Port int
}{{Direct, 443}, {SMTP, 25}, {IMAP, 143}, {POP3, 110}, {FTP, 21}, {LDAP, 389}, {PostgreSQL, 5432}, {RDP, 3389}}

// ByPort is what is spoken on a port when nobody says: TLS at once, unless the port is known
// for another beginning.
func ByPort(port int) string {
	if port == 587 {
		return SMTP
	}
	for _, p := range Protocols {
		if p.Port == port {
			return p.Name
		}
	}
	return Direct
}

func speaks(protocol string) bool {
	for _, p := range Protocols {
		if p.Name == protocol {
			return true
		}
	}
	return false
}

func portOf(protocol string) int {
	for _, p := range Protocols {
		if p.Name == protocol {
			return p.Port
		}
	}
	return 443
}

// noStart is a server that speaks the protocol and has no TLS in it, and wrongWords one that
// does not speak it: what it said instead.
type noStart struct{ said string }

func (e noStart) Error() string { return "the server has no TLS in this protocol: " + e.said }

type wrongWords struct{ said string }

func (e wrongWords) Error() string { return "the server does not speak this protocol: " + e.said }

// start has a server begin TLS, in the words of its protocol. It reads not one octet beyond
// what is said before that: what follows belongs to TLS.
func start(conn net.Conn, protocol string) error {
	switch protocol {
	case SMTP:
		return startSMTP(conn)
	case IMAP:
		return startIMAP(conn)
	case POP3:
		if err := expect(conn, "+OK"); err != nil {
			return turnedAway(err, "-ERR")
		}
		return ask(conn, "STLS", "+OK")
	case FTP:
		if _, err := reply(conn, "220"); err != nil {
			return turnedAway(err, "4", "5")
		}
		if err := send(conn, "AUTH TLS"); err != nil {
			return err
		}
		_, err := reply(conn, "234")
		return refusedStart(err)
	case LDAP:
		return startLDAP(conn)
	case PostgreSQL:
		return startPostgreSQL(conn)
	case RDP:
		return startRDP(conn)
	}
	return nil
}

func startSMTP(conn net.Conn) error {
	if _, err := reply(conn, "220"); err != nil {
		return turnedAway(err, "4", "5")
	}
	// The address of this end, as a client with no name of its own says it (RFC 5321, 4.1.3).
	me := "[127.0.0.1]"
	if host, _, err := net.SplitHostPort(conn.LocalAddr().String()); err == nil {
		if me = "[" + host + "]"; strings.Contains(host, ":") {
			host, _, _ = strings.Cut(host, "%")
			me = "[IPv6:" + host + "]"
		}
	}
	if err := send(conn, "EHLO "+me); err != nil {
		return err
	}
	can, err := reply(conn, "250")
	if err != nil {
		return err
	}
	offered := false
	for _, l := range can {
		offered = offered || len(l) > 4 && strings.EqualFold(strings.TrimSpace(l[4:]), "STARTTLS")
	}
	if !offered {
		return noStart{"STARTTLS is not among what it can do"}
	}
	if err := send(conn, "STARTTLS"); err != nil {
		return err
	}
	_, err = reply(conn, "220")
	return refusedStart(err)
}

func startIMAP(conn net.Conn) error {
	if err := expect(conn, "* OK"); err != nil {
		return turnedAway(err, "* BYE")
	}
	if err := send(conn, "a STARTTLS"); err != nil {
		return err
	}
	// What it has to say to everybody may come before the answer.
	for range maxLines {
		l, err := line(conn)
		switch {
		case err != nil:
			return err
		case strings.HasPrefix(l, "* "):
		case strings.HasPrefix(strings.ToUpper(l), "A OK"):
			return nil
		default:
			return noStart{certificate.Clean(l)}
		}
	}
	return errTooLong
}

// startLDAP sends the extended request of RFC 4511, 4.14.
func startLDAP(conn net.Conn) error {
	b := cryptobyte.NewBuilder(nil)
	b.AddASN1(asn1.SEQUENCE, func(b *cryptobyte.Builder) {
		b.AddASN1Int64(1)
		b.AddASN1(asn1.Tag(0x77), func(b *cryptobyte.Builder) {
			b.AddASN1(asn1.Tag(0).ContextSpecific(), func(b *cryptobyte.Builder) { b.AddBytes([]byte("1.3.6.1.4.1.1466.20037")) })
		})
	})
	if _, err := conn.Write(b.BytesOrPanic()); err != nil {
		return err
	}
	body, err := ber(conn)
	if err != nil {
		return err
	}
	s := cryptobyte.String(body)
	var id int64
	var response, why cryptobyte.String
	var tag asn1.Tag
	var code int
	if !s.ReadASN1Integer(&id) || !s.ReadAnyASN1(&response, &tag) || tag != 0x78 || !response.ReadASN1Enum(&code) {
		return wrongWords{"an answer that is not one of LDAP"}
	}
	if code == 0 {
		return nil
	}
	response.SkipASN1(asn1.OCTET_STRING)
	response.ReadASN1(&why, asn1.OCTET_STRING)
	return noStart{certificate.Clean(string(why))}
}

// ber reads one SEQUENCE and gives what is in it.
func ber(conn io.Reader) ([]byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return nil, err
	}
	n := int(head[1])
	if n >= 0x80 {
		long := make([]byte, n&0x7F)
		if head[0] != 0x30 || len(long) == 0 || len(long) > 4 {
			return nil, wrongWords{"an answer that is not one of LDAP"}
		}
		if _, err := io.ReadFull(conn, long); err != nil {
			return nil, err
		}
		n = 0
		for _, o := range long {
			n = n<<8 | int(o)
		}
	}
	if head[0] != 0x30 || n > 4096 {
		return nil, wrongWords{"an answer that is not one of LDAP"}
	}
	body := make([]byte, n)
	_, err := io.ReadFull(conn, body)
	return body, err
}

// startPostgreSQL sends SSLRequest, whose answer is one letter.
func startPostgreSQL(conn net.Conn) error {
	if _, err := conn.Write(binary.BigEndian.AppendUint32([]byte{0, 0, 0, 8}, 80877103)); err != nil {
		return err
	}
	var said [1]byte
	if _, err := io.ReadFull(conn, said[:]); err != nil {
		return err
	}
	switch said[0] {
	case 'S':
		return nil
	case 'N':
		return noStart{"N"}
	}
	return wrongWords{certificate.Clean(string(said[:]))}
}

// startRDP asks for TLS, alone or with CredSSP, in the first message of the protocol
// ([MS-RDPBCGR] 2.2.1.1).
func startRDP(conn net.Conn) error {
	if _, err := conn.Write([]byte{3, 0, 0, 19, 14, 0xE0, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}); err != nil {
		return err
	}
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint16(head[2:]))
	if head[0] != 3 || n < 11 || n > 1024 {
		return wrongWords{"an answer that is not one of RDP"}
	}
	body := make([]byte, n-4)
	if _, err := io.ReadFull(conn, body); err != nil {
		return err
	}
	switch {
	case body[1]&0xF0 != 0xD0:
		return wrongWords{"an answer that is not one of RDP"}
	case len(body) < 15 || body[7] == 2 && binary.LittleEndian.Uint32(body[11:]) == 0:
		return noStart{"it has only the encryption of RDP itself"}
	case body[7] != 2:
		return noStart{"it refuses, with the code " + string('0'+rune(body[11]%10))}
	}
	return nil
}

const (
	maxLine  = 2048
	maxLines = 100
)

func send(conn net.Conn, words string) error {
	_, err := conn.Write([]byte(words + "\r\n"))
	return err
}

// line reads one, an octet at a time so as to leave the next.
func line(conn io.Reader) (string, error) {
	var out []byte
	for one := make([]byte, 1); len(out) < maxLine; {
		if _, err := io.ReadFull(conn, one); err != nil {
			return string(out), err
		}
		if one[0] == '\n' {
			return strings.TrimSuffix(string(out), "\r"), nil
		}
		out = append(out, one[0])
	}
	return "", errTooLong
}

// reply reads an answer of SMTP or FTP, on as many lines as it takes, and wants a code.
func reply(conn net.Conn, code string) ([]string, error) {
	var out []string
	for range maxLines {
		l, err := line(conn)
		if err != nil {
			return nil, err
		}
		if len(out) == 0 && (len(l) < 3 || strings.Trim(l[:3], "0123456789") != "") {
			return nil, wrongWords{certificate.Clean(l)}
		}
		if out = append(out, l); len(l) >= 4 && l[3] == '-' || len(out) > 1 && !strings.HasPrefix(l, out[0][:min(len(out[0]), 3)]+" ") {
			continue
		}
		if !strings.HasPrefix(l, code) {
			return nil, wrongWords{certificate.Clean(l)}
		}
		return out, nil
	}
	return nil, errTooLong
}

func expect(conn net.Conn, begins string) error {
	l, err := line(conn)
	if err == nil && !strings.HasPrefix(strings.ToUpper(l), begins) {
		err = wrongWords{certificate.Clean(l)}
	}
	return err
}

func ask(conn net.Conn, words, begins string) error {
	if err := send(conn, words); err != nil {
		return err
	}
	return refusedStart(expect(conn, begins))
}

// refusedStart is what an answer in the protocol means once TLS was asked for: it speaks it,
// and has no TLS.
func refusedStart(err error) error {
	var words wrongWords
	if errors.As(err, &words) {
		return noStart(words)
	}
	return err
}

// turnedAway is a first word that sends us away as the protocol has it: a server that is not
// for whoever asks from here, or not now, and no other protocol.
func turnedAway(err error, with ...string) error {
	var words wrongWords
	if errors.As(err, &words) && slices.ContainsFunc(with, func(w string) bool { return strings.HasPrefix(strings.ToUpper(words.said), w) }) {
		return noStart(words)
	}
	return err
}
