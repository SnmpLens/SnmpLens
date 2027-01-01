package mib

import (
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	gm "github.com/gosnmp/gomib/mib"

	"SnmpLens/pkg/textual"
)

// A value typed for an object, and what is sent for it: OidInfo.Octets read backwards. Whatever
// a person would read as a card's address, a date or a list of ports is written as the octets it
// stands for, or refused; its letters are never sent in their place.

// Reading is how a text that may be read two ways is meant.
type Reading string

const (
	AsText Reading = "text"
	AsHex  Reading = "hex"
)

// Size is a length the MIB allows octets to have.
type Size struct{ Min, Max int }

func (s Size) String() string {
	if s.Min == s.Max {
		return strconv.Itoa(s.Min)
	}
	return strconv.Itoa(s.Min) + ".." + strconv.Itoa(s.Max)
}

func sizesOf(o *gm.Object) []Size {
	var out []Size
	for _, r := range o.EffectiveSizes() {
		lo, lowest := strconv.Atoi(r.Min.String())
		hi, highest := strconv.Atoi(r.Max.String())
		if lowest != nil || highest != nil {
			return nil // in words, MIN and MAX bound nothing
		}
		out = append(out, Size{lo, hi})
	}
	return out
}

func (o ObjectInfo) fits(n int) bool {
	return len(o.Sizes) == 0 || slices.ContainsFunc(o.Sizes, func(s Size) bool { return n >= s.Min && n <= s.Max })
}

// sizes are its lengths, in words.
func (o ObjectInfo) sizes() string {
	parts := make([]string, len(o.Sizes))
	for i, s := range o.Sizes {
		parts[i] = s.String()
	}
	return strings.Join(parts, ", ")
}

// Why a value cannot be sent as it was typed.
const (
	NotOctets  = "octets"
	NotDate    = "date"
	NotAddress = "address"
	NotBits    = "bits"
	NotHint    = "hint"
	NotPorts   = "ports"
	NotNumber  = "number"
	NotSpan    = "span"
	NotIPv4    = "ipv4"
	WrongSize  = "size"
	WrongRange = "range"
	TwoWays    = "twoWays"
)

// TypedError is a value that is not sent, and why.
type TypedError struct {
	// Name is the object, Text what was typed, and Why one of the constants above.
	Name, Text, Why string
	// Octets is how many there would be, and Allowed what its MIB says: the sizes, the ranges, the
	// names of its bits, its DISPLAY-HINT, what a number of it counts.
	Octets  int
	Allowed string
}

func (e *TypedError) Error() string {
	switch e.Why {
	case WrongSize:
		return fmt.Sprintf("%s: %q is %d octets, and its MIB allows %s", e.Name, e.Text, e.Octets, e.Allowed)
	case NotDate:
		return fmt.Sprintf("%s: %q is not a date and time: it is written 2027-01-31 09:05:00, with its zone after it or not (+01:00, UTC)", e.Name, e.Text)
	case NotAddress:
		return fmt.Sprintf("%s: %q is neither an IP address nor the name of a host", e.Name, e.Text)
	case NotBits:
		return fmt.Sprintf("%s: %q does not name its bits: %s, or none", e.Name, e.Text, e.Allowed)
	case NotHint:
		return fmt.Sprintf("%s: %q is not written as its MIB says to (%s)", e.Name, e.Text, e.Allowed)
	case NotPorts:
		return fmt.Sprintf("%s: %q is not a list of ports: it is written ports 1-11, 24, or ports none, or its octets in hexadecimal", e.Name, e.Text)
	case NotNumber:
		if e.Allowed != "" {
			return fmt.Sprintf("%s: %q is not a whole number, and it counts in %s", e.Name, e.Text, e.Allowed)
		}
		return fmt.Sprintf("%s: %q is not a whole number that fits its type", e.Name, e.Text)
	case WrongRange:
		return fmt.Sprintf("%s: its MIB allows %s, and not %s", e.Name, e.Allowed, e.Text)
	case NotSpan:
		return fmt.Sprintf("%s: %q is not a length of time: it is written 1d 02:30:00, or in hundredths of a second", e.Name, e.Text)
	case NotIPv4:
		return fmt.Sprintf("%s: %q is not an IPv4 address", e.Name, e.Text)
	case TwoWays:
		return fmt.Sprintf("%s: %q may be a text or octets in hexadecimal, and its MIB does not say which: the SET form asks, except in the classic window", e.Name, e.Text)
	}
	return fmt.Sprintf("%s: %q is not octets, which are written in hexadecimal: 00:1A:2B", e.Name, e.Text)
}

// Sent is what a value typed is sent as.
type Sent struct {
	// Type is the ASN.1 type, and Value the text of the value.
	Type, Value string
	// Octets are what goes in the place of Value, when they are not its letters.
	Octets []byte
}

// Typed is what text is sent as for the object. as settles a text that may be read two ways,
// which is refused (TwoWays) when nobody said.
func (o ObjectInfo) Typed(text string, as Reading) (Sent, error) {
	s := Sent{Type: o.WireType, Value: text}
	if o.WireType != "OctetString" && o.WireType != "Opaque" {
		var no *TypedError
		if s.Value, no = o.otherTyped(strings.TrimSpace(text)); no != nil {
			no.Name, no.Text = o.Name, text
			return Sent{}, no
		}
		return s, nil
	}
	b, no := o.octetsTyped(text, as)
	if no == nil && !o.fits(len(b)) {
		no = &TypedError{Why: WrongSize, Octets: len(b), Allowed: o.sizes()}
	}
	if no != nil {
		no.Name, no.Text = o.Name, text
		return Sent{}, no
	}
	if string(b) != text {
		s.Octets = b
	}
	return s, nil
}

func (o ObjectInfo) octetsTyped(text string, as Reading) ([]byte, *TypedError) {
	w := o.Writing
	inHex, plain, isHex := hexOctets(text)
	// orHex is for what is shown in hexadecimal because it is not what its type says: a date of
	// zeros, on a device that has no clock.
	orHex := func(b []byte, ok bool, why, allowed string) ([]byte, *TypedError) {
		switch {
		case ok:
			return b, nil
		case isHex && !plain:
			return inHex, nil
		}
		return nil, &TypedError{Why: why, Allowed: allowed}
	}
	switch {
	case as == AsText:
		return []byte(text), nil
	case as == AsHex, o.WireType == "Opaque":
		if !isHex {
			return nil, &TypedError{Why: NotOctets}
		}
		return inHex, nil
	case w.Bits:
		b, ok := o.bitsNamed(text)
		return orHex(b, ok, NotBits, strings.Join(o.bitNames(), ", "))
	case text == "", textHintRE.MatchString(w.Hint):
		return []byte(text), nil
	case w.Ports && portsRE.MatchString(text):
		ports, ok := ParsePorts(text)
		if !ok {
			return nil, &TypedError{Why: NotPorts}
		}
		return PortOctets(ports, 0), nil
	case w.Address:
		b, ok := addressOctets(text)
		if !ok && hostRE.MatchString(text) && strings.ContainsFunc(text, unicode.IsLetter) {
			b, ok = []byte(text), true
		}
		return orHex(b, ok, NotAddress, "")
	case w.Hint == dateHint:
		b, ok := textual.ParseDate(text)
		return orHex(b, ok, NotDate, "")
	case ipv6HintRE.MatchString(w.Hint):
		why := NotAddress
		b, ok := addressOctets(text)
		if ok = ok && len(b) >= 16; !ok && o.fits(2) {
			// Nothing says that it is an address: "2x:" is any octets too, two by two.
			b, ok = hinted(w.Hint, text)
			why = NotOctets
		}
		return orHex(b, ok, why, "")
	case hexHintRE.MatchString(w.Hint):
		if b, ok := hinted(w.Hint, text); ok {
			return b, nil
		}
		if !isHex {
			return nil, &TypedError{Why: NotOctets}
		}
		return inHex, nil
	case w.Hint != "":
		b, ok := hinted(w.Hint, text)
		return orHex(b, ok, NotHint, w.Hint)
	}
	// Octets its MIB says nothing of: a text, unless it can be none.
	switch asText := o.fits(len(text)); {
	case !isHex, plain && (asText || !o.fits(len(inHex))):
		return []byte(text), nil
	case asText:
		return nil, &TypedError{Why: TwoWays}
	}
	return inHex, nil
}

var (
	pairsRE = regexp.MustCompile(`^[0-9A-Fa-f]{2}(?:(?::[0-9A-Fa-f]{2})+|(?:-[0-9A-Fa-f]{2})+|(?: [0-9A-Fa-f]{2})+)$`)
	foursRE = regexp.MustCompile(`^[0-9A-Fa-f]{4}(?:\.[0-9A-Fa-f]{4})+$`)
)

// hexOctets reads octets in hexadecimal as they are usually written: 00:1A:2B, 00-1a-2b,
// 00 1A 2B, 001a.2b3c, 0x001A2B and 001A2B. plain says that it is one of those that a text is
// as often: the last one, and Cisco's, which has dots.
func hexOctets(text string) (b []byte, plain, ok bool) {
	text = strings.TrimSpace(text)
	switch digits, marked := strings.CutPrefix(strings.ToLower(text), "0x"); {
	case marked:
		text = digits
	case pairsRE.MatchString(text):
		text = strings.NewReplacer(":", "", "-", "", " ", "").Replace(text)
	case foursRE.MatchString(text):
		text, plain = strings.ReplaceAll(text, ".", ""), true
	default:
		plain = true
	}
	b, err := hex.DecodeString(text)
	return b, plain, err == nil && len(b) > 0
}

// addressOctets are those of an IP address, with the number of its zone after it or not.
func addressOctets(text string) ([]byte, bool) {
	at, zone, zoned := strings.Cut(strings.TrimSpace(text), "%")
	a, err := netip.ParseAddr(at)
	if err != nil {
		return nil, false
	}
	b := a.AsSlice()
	if zoned {
		n, err := strconv.ParseUint(zone, 10, 32)
		if err != nil {
			return nil, false
		}
		b = binary.BigEndian.AppendUint32(b, uint32(n))
	}
	return b, true
}

// bitNames are the names of a BITS in the order of their places.
func (o ObjectInfo) bitNames() []string {
	names := make([]string, 0, len(o.EnumValues))
	for name := range o.EnumValues {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Compare(o.EnumValues[a], o.EnumValues[b]) })
	return names
}

// bitRE is a bit as it is shown: bridge(2), or bit(7) for one without a name.
var bitRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9-]*)(?:\((\d{1,4})\))?$`)

// bitsNamed sets those that are named, "bridge(2), router(4)", or none of them for "none". As
// many octets go as all its names need, whichever are set (RFC 3417 8).
func (o ObjectInfo) bitsNamed(text string) ([]byte, bool) {
	words := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' })
	last := int64(0)
	for _, at := range o.EnumValues {
		last = max(last, at)
	}
	b := make([]byte, last/8+1)
	if len(words) == 1 && words[0] == "none" {
		return b, true
	}
	for _, word := range words {
		m := bitRE.FindStringSubmatch(word)
		if m == nil {
			return nil, false
		}
		at, known := o.EnumValues[m[1]]
		if m[2] != "" {
			said, _ := strconv.ParseInt(m[2], 10, 64)
			if known && said != at || !known && m[1] != "bit" {
				return nil, false
			}
			at, known = said, true
		}
		if !known {
			return nil, false
		}
		if more := int(at/8) + 1 - len(b); more > 0 {
			b = append(b, make([]byte, more)...)
		}
		b[at/8] |= 0x80 >> (at % 8)
	}
	return b, len(words) > 0
}

// hinted reads what a DISPLAY-HINT (RFC 2579 3.1) writes. A number in hexadecimal has every
// digit of its octets, or 00:1A would be four of them under "2x:".
func hinted(hint, text string) ([]byte, bool) {
	h := gm.ParseDisplayHint(hint).OctetString()
	if h == nil {
		return nil, false
	}
	var out []byte
	for i := 0; text != ""; i++ {
		// The last segment goes on for as long as there is something to read.
		s := h.Segments[min(i, len(h.Segments)-1)]
		if s.Repeat || s.Length < 1 {
			return nil, false
		}
		b, rest, ok := hintedPart(s, text)
		if !ok {
			return nil, false
		}
		out = append(out, b...)
		if s.Separator != 0 && rest != "" {
			if rest[0] != s.Separator || len(rest) == 1 {
				return nil, false
			}
			rest = rest[1:]
		}
		text = rest
	}
	return out, len(out) > 0
}

// hintedPart reads what one segment of a hint writes at the start of text.
func hintedPart(s gm.OctetSegment, text string) (b []byte, rest string, ok bool) {
	in, most, base := "0123456789", len(text), 10
	switch s.Format {
	case gm.OctetHex:
		in, most = "0123456789abcdefABCDEF", 2*s.Length
	case gm.OctetOctal:
		in, base = "01234567", 8
	case gm.OctetASCII, gm.OctetUtf8:
		n := min(s.Length, len(text))
		if at := strings.IndexByte(text[:n], s.Separator); s.Separator != 0 && at > 0 {
			n = at
		}
		return []byte(text[:n]), text[n:], true
	}
	n := 0
	for n < min(most, len(text)) && strings.IndexByte(in, text[n]) >= 0 {
		n++
	}
	digits, rest := text[:n], text[n:]
	if s.Format == gm.OctetHex {
		b, err := hex.DecodeString(digits)
		return b, rest, err == nil && len(b) > 0 && (len(b) == s.Length || rest == "")
	}
	v, err := strconv.ParseUint(digits, base, 64)
	if err != nil || s.Length > 8 || s.Length < 8 && v>>(8*s.Length) != 0 {
		return nil, "", false
	}
	return binary.BigEndian.AppendUint64(nil, v)[8-s.Length:], rest, true
}
