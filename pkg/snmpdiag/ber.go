package snmpdiag

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// The little BER this file reads (X.690, as RFC 3417 restricts it) is what a message says of
// itself before anything in it can be opened: whose answer it is, and in SNMPv3 the engine
// that sent it and what its Report refuses. gosnmp opens the rest, once there is a key to
// open it with, and puts a Report aside without saying what was in it.

const (
	tagInteger  = 0x02
	tagOctets   = 0x04
	tagOID      = 0x06
	tagSequence = 0x30
	pduReport   = 0xa8
	pduResponse = 0xa2
)

var errMalformed = errors.New("not a well-formed SNMP message")

// element is one tag, its value and what comes after it.
type element struct {
	tag   byte
	value []byte
}

// reader takes the elements of a value one after the other, and keeps the first error.
type reader struct {
	b   []byte
	err error
}

// element holds each length to what is there: all of it comes from the network.
func (r *reader) element() element {
	if r.err != nil {
		return element{}
	}
	bad := func() element {
		r.err = errMalformed
		return element{}
	}
	if len(r.b) < 2 || r.b[0]&0x1f == 0x1f { // a tag of several octets, which SNMP has none of
		return bad()
	}
	tag, n, at := r.b[0], int(r.b[1]), 2
	if n&0x80 != 0 {
		// No length at all is the indefinite form, which SNMP leaves out, and four octets
		// of it are already more than a datagram holds.
		size := n & 0x7f
		if size == 0 || size > 4 || len(r.b) < 2+size {
			return bad()
		}
		n = 0
		for _, c := range r.b[2 : 2+size] {
			if n > math.MaxInt32>>8 {
				return bad()
			}
			n = n<<8 | int(c)
		}
		at += size
	}
	if n > len(r.b)-at {
		return bad()
	}
	e := element{tag, r.b[at : at+n]}
	r.b = r.b[at+n:]
	return e
}

func (r *reader) tagged(tag byte) []byte {
	e := r.element()
	if r.err == nil && e.tag != tag {
		r.err = errMalformed
	}
	if r.err != nil {
		return nil
	}
	return e.value
}

func (r *reader) sequence() *reader {
	v := r.tagged(tagSequence)
	return &reader{b: v, err: r.err}
}

func (r *reader) octets() []byte { return r.tagged(tagOctets) }

func (r *reader) integer() int64 {
	v := r.tagged(tagInteger)
	if r.err != nil {
		return 0
	}
	if len(v) == 0 || len(v) > 8 {
		r.err = errMalformed
		return 0
	}
	n := int64(int8(v[0]))
	for _, c := range v[1:] {
		n = n<<8 | int64(c)
	}
	return n
}

// header is what a message says before it is opened.
type header struct {
	version int64
	// id is what tells whose answer it is: the msgID in SNMPv3, the request-id otherwise.
	id uint32
	// pdu is its kind, 0 when it is encrypted.
	pdu byte
	// first is the object of its first value: what a Report counts, which is why it was
	// sent.
	first string

	engine      string
	boots, secs int64
	maxSize     int64
}

// readHeader reads a message of any version.
func readHeader(msg []byte) (header, error) {
	body := (&reader{b: msg}).sequence()
	h := header{version: body.integer()}
	switch {
	case body.err != nil:
		return header{}, body.err
	case h.version == 0 || h.version == 1:
		body.octets() // the community
		h.readPDU(body)
	case h.version == 3:
		global := body.sequence()
		id := global.integer()
		h.maxSize = global.integer()
		global.octets()  // msgFlags
		global.integer() // the security model
		usm := (&reader{b: body.octets(), err: body.err}).sequence()
		h.engine, h.boots, h.secs = string(usm.octets()), usm.integer(), usm.integer()
		if err := errors.Join(body.err, global.err, usm.err); err != nil {
			return header{}, errMalformed
		}
		if id < 0 || id > math.MaxInt32 || h.boots < 0 || h.boots > math.MaxInt32 || h.secs < 0 || h.secs > math.MaxInt32 {
			return header{}, errMalformed
		}
		h.id = uint32(id)
		if scoped := (&reader{b: body.b}).element(); scoped.tag == tagSequence {
			in := &reader{b: scoped.value}
			in.octets() // contextEngineID
			in.octets() // contextName
			of := h.id
			h.readPDU(in)
			h.id = of
			body.err = in.err
		}
	default:
		return header{}, errMalformed
	}
	if body.err != nil {
		return header{}, body.err
	}
	return h, nil
}

// readPDU reads the kind of a PDU, its number and the object of its first value.
func (h *header) readPDU(r *reader) {
	e := r.element()
	if r.err != nil {
		return
	}
	in := &reader{b: e.value}
	id := in.integer()
	if e.tag&0xe0 != 0xa0 || in.err != nil || id < 0 || id > math.MaxInt32 {
		r.err = errMalformed
		return
	}
	h.pdu, h.id = e.tag, uint32(id)
	in.integer() // error-status
	in.integer() // error-index
	first := in.sequence().sequence()
	if name := first.tagged(tagOID); first.err == nil {
		h.first = oidText(name)
	}
}

// oidText is an object's numbers, "" when it is not one SNMP can have.
func oidText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var out strings.Builder
	var arc uint64
	for i, c := range b {
		if arc > math.MaxUint32>>7 {
			return ""
		}
		arc = arc<<7 | uint64(c&0x7f)
		if c&0x80 != 0 {
			if i == len(b)-1 {
				return ""
			}
			continue
		}
		if out.Len() == 0 {
			top := min(arc/40, 2)
			out.WriteString(strconv.FormatUint(top, 10) + "." + strconv.FormatUint(arc-top*40, 10))
		} else {
			out.WriteString("." + strconv.FormatUint(arc, 10))
		}
		arc = 0
	}
	return out.String()
}
