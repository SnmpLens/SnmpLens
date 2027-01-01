package mib

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// What helps with a value while it is typed: of what kind it is, and whether what there is so far
// may be the beginning of one, which is no mistake yet.

// Form is the kind of value an object takes.
type Form string

const (
	FormNumber Form = "number"
	FormSpan   Form = "span"
	FormIPv4   Form = "ipv4"
	// FormAddress is an IP address of either kind, or the name of a host.
	FormAddress Form = "address"
	FormText    Form = "text"
	FormCard    Form = "card"
	FormDate    Form = "date"
	FormBits    Form = "bits"
	FormPorts   Form = "ports"
	// FormOctets is octets nothing more is known of.
	FormOctets Form = "octets"
)

// cardOctets is how long the address of a network card is.
const cardOctets = 6

var cardRE = regexp.MustCompile(`(?i)mac-?addr|physaddress`)

// Form is that of the object, "" for what is helped with in no way: one of a list of names, an OID.
func (o ObjectInfo) Form() Form {
	w := o.Writing
	switch o.WireType {
	case "Integer", "Gauge32", "Counter32", "Counter64":
		if len(o.EnumValues) > 0 {
			return ""
		}
		return FormNumber
	case "TimeTicks":
		return FormSpan
	case "IpAddress":
		return FormIPv4
	case "Opaque":
		return FormOctets
	case "OctetString":
	default:
		return ""
	}
	switch {
	case w.Bits:
		return FormBits
	case w.Ports:
		return FormPorts
	case w.Hint == dateHint:
		return FormDate
	case w.Address, ipv6HintRE.MatchString(w.Hint) && o.fits(16) && !o.fits(2):
		return FormAddress
	case textHintRE.MatchString(w.Hint):
		return FormText
	case cardRE.MatchString(o.Syntax) && o.fits(cardOctets):
		return FormCard
	case w.Hint == "" && !o.fixed():
		return FormText
	}
	return FormOctets
}

// fixed says that the MIB gives it one length and no other.
func (o ObjectInfo) fixed() bool { return len(o.Sizes) == 1 && o.Sizes[0].Min == o.Sizes[0].Max }

// Longest is how many octets it may have at most, 0 when its MIB does not say.
func (o ObjectInfo) Longest() int {
	most := 0
	for _, s := range o.Sizes {
		most = max(most, s.Max)
	}
	return most
}

// Zoned says that a date of the object may have its time zone, and be without it.
func (o ObjectInfo) Zoned() (with, without bool) { return o.fits(11), o.fits(8) }

var (
	digitsRE   = regexp.MustCompile(`^[0-9]+$`)
	someHexRE  = regexp.MustCompile(`^(?:0[xX])?(?:[0-9A-Fa-f]{1,4}[:. -])*[0-9A-Fa-f]*$`)
	someAddrRE = regexp.MustCompile(`^[0-9]{1,3}(?:\.[0-9]{1,3}){0,3}\.?$`)
	someIPv6RE = regexp.MustCompile(`^[0-9A-Fa-f]{0,4}:[0-9A-Fa-f:.]*(?:%[0-9]*)?$`)
	someDateRE = regexp.MustCompile(`^[0-9]{1,4}(?:-(?:[0-9]{1,2}(?:-(?:[0-9]{1,2}(?:[ T,] *(?:[0-9]{1,2}(?::(?:[0-9]{1,2}(?::(?:[0-9]{1,2}(?:\.[0-9]?)?(?:[ ,]? *(?:U|UT|[+-][0-9]{0,2}:?[0-9]?))?)?)?)?)?)?)?)?)?)?)?$`)
	someSpanRE = regexp.MustCompile(`^(?:[0-9]+ *d[ ,]*)?[0-9]*(?::[0-9]{0,2}){0,2}$`)
	someListRE = regexp.MustCompile(`(?i)^(?:p|po|por|ports?|ports? +(?:n|no|non|[0-9, -]*))$`)
)

// SoFar is how much there is of a value of a known number of parts, an address's: 3 octets of 6.
// It is 0 of 0 for any other.
func (o ObjectInfo) SoFar(text string) (have, of int) {
	switch text = strings.TrimSpace(text); o.Form() {
	case FormCard:
		if b, _, ok := hexOctets(text); ok {
			return len(b), cardOctets
		}
		digits := 0
		for _, r := range strings.TrimPrefix(strings.ToLower(text), "0x") {
			if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' {
				digits++
			}
		}
		return digits / 2, cardOctets
	case FormIPv4:
		return len(strings.FieldsFunc(text, func(r rune) bool { return r == '.' })), 4
	}
	return 0, 0
}

// Begun says that text, which is no value of the object yet, may become one as it is typed on.
func (o ObjectInfo) Begun(text string) bool {
	if text = strings.TrimSpace(text); text == "" {
		return true
	}
	switch o.Form() {
	case FormNumber:
		return o.numberBegun(text)
	case FormSpan:
		return someSpanRE.MatchString(text) && !digitsRE.MatchString(text)
	case FormIPv4:
		return ipv4Begun(text)
	case FormAddress:
		return ipv4Begun(text) && (o.fits(4) || o.Writing.Address) || someIPv6RE.MatchString(text) && strings.Count(text, ":") <= 7 || strings.HasSuffix(text, ".") && hostRE.MatchString(strings.TrimSuffix(text, "."))
	case FormCard:
		have, _ := o.SoFar(text)
		return someHexRE.MatchString(text) && have < cardOctets
	case FormDate:
		return someDateRE.MatchString(text)
	case FormBits:
		words := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' })
		if len(words) == 0 {
			return false
		}
		last := words[len(words)-1]
		if before := words[:len(words)-1]; len(before) > 0 {
			if _, ok := o.bitsNamed(strings.Join(before, ",")); !ok {
				return false
			}
		}
		return slices.ContainsFunc(append(o.bitNames(), "none"), func(name string) bool { return strings.HasPrefix(name, last) })
	case FormPorts, FormOctets:
		b, _, _ := hexOctets(text)
		if h := o.Writing.Hint; h != "" && !hexHintRE.MatchString(h) {
			// As its own hint writes it: 10.0 of an address.
			b, ok := hinted(h, strings.TrimRight(text, ".:-,/ "))
			return ok && len(b) < o.Longest()
		}
		return o.Writing.Ports && someListRE.MatchString(text) || someHexRE.MatchString(text) && (o.Longest() == 0 || len(b) <= o.Longest())
	case FormText:
		// Too short for its MIB, and not as long as it may be.
		n := len(text)
		return utf8.ValidString(text) && len(o.Sizes) > 0 && !o.fits(n) && n < o.Longest()
	}
	return false
}

func ipv4Begun(text string) bool {
	if !someAddrRE.MatchString(text) || strings.Count(text, ".") > 3 {
		return false
	}
	return !slices.ContainsFunc(strings.Split(strings.TrimSuffix(text, "."), "."), func(n string) bool {
		v, _ := strconv.Atoi(n)
		return v > 255 || len(n) > 1 && n[0] == '0'
	})
}

// numberBegun says that more digits may bring it in its range: 1 where 100 to 4094 is allowed.
func (o ObjectInfo) numberBegun(text string) bool {
	all := whole[o.WireType]
	if text == "-" {
		return all.Min < 0 && (len(o.Ranges) == 0 || slices.ContainsFunc(o.Ranges, func(r Range) bool { return r.Min < 0 }))
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n == 0 {
		return false
	}
	for each := int64(10); each < math.MaxUint32*10; each *= 10 {
		from, to := n*each, n*each+each-1
		if n < 0 {
			from, to = n*each-each+1, n*each
		}
		if slices.ContainsFunc(o.Ranges, func(r Range) bool { return from <= r.Max && to >= r.Min }) {
			return true
		}
		if from > all.Max || to < all.Min {
			break
		}
	}
	return false
}
