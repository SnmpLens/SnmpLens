// Package worded says what the network's tools find, for whoever has no window: the sentences
// are the native window's own, in English (frontend/src/i18n/en.json).
//
// The packages that look give a code and its arguments (pkg/finding), and the window words each
// in the language it is in. An AI agent is told the same thing by the same sentence: the tests
// that hold every code to its words in the window hold these to them.
package worded

import (
	"cmp"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/native/i18n"
	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/tlscheck"
)

// Words are the sentences. With none to read, in a build that lost them, a finding is its code
// and its arguments, which still says what it is.
type Words struct{ tr *i18n.Catalog }

// English reads them in locales, which holds en.json.
func English(locales fs.FS) (*Words, error) {
	if locales == nil {
		return &Words{}, fs.ErrNotExist
	}
	tr, err := i18n.Load(locales, "en")
	if err != nil {
		return &Words{}, err
	}
	return &Words{tr}, nil
}

// say is the sentence of a key, or what is known of the finding without one.
func (w *Words) say(key string, f finding.Finding, args []any) string {
	if w.tr != nil && w.tr.Has(key) {
		return w.tr.T(key, args...)
	}
	parts := []string{f.Code}
	for i := 0; i+1 < len(args); i += 2 {
		if name, ok := args[i].(string); ok {
			parts = append(parts, name+"="+text(args[i+1]))
		}
	}
	return strings.Join(parts, " ")
}

func text(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

// value is an argument of a finding, nil when it has none of that name.
func value(f finding.Finding, name string) any {
	for i := 0; i+1 < len(f.Args); i += 2 {
		if f.Args[i] == name {
			return f.Args[i+1]
		}
	}
	return nil
}

// arguments are a finding's as a sentence shows them, each written by how, which leaves alone
// what it answers nil for.
func arguments(f finding.Finding, how func(name string, v any) any) []any {
	out := make([]any, len(f.Args))
	copy(out, f.Args)
	for i := 0; i+1 < len(out); i += 2 {
		name, _ := out[i].(string)
		if v := how(name, f.Args[i+1]); v != nil {
			out[i+1] = v
			continue
		}
		if n, whole := integer(f.Args[i+1]); whole {
			out[i+1] = n
			switch name {
			case "ms":
				out[i+1] = Length(time.Duration(n) * time.Millisecond)
			case "seconds":
				if out[i+1] = Length(time.Duration(n) * time.Second); n < 60 {
					out[i+1] = strconv.FormatInt(n, 10) + " s"
				}
			case "held", "broke", "lost", "of", "octets": // "count" stays a number, which a plural is chosen by
				out[i+1] = i18n.FormatNumber("en", float64(n))
			}
		}
	}
	return out
}

func integer(v any) (int64, bool) {
	switch v := v.(type) {
	case int:
		return int64(v), true
	case int64:
		return v, true
	case float64:
		return int64(v), v == math.Trunc(v)
	}
	return 0, false
}

func plain(string, any) any { return nil }

// DNS is a finding of pkg/dnscheck.
func (w *Words) DNS(f finding.Finding) string {
	return w.say("native.dns.found."+f.Code, f, arguments(f, plain))
}

// Time is one of pkg/ntp, NTS among them.
func (w *Words) Time(f finding.Finding) string {
	key := f.Code
	switch group, rest, _ := strings.Cut(f.Code, "."); group {
	case "wrong", "nts":
		first, more, _ := strings.Cut(rest, ".") // nts.cert.expired
		key = first + upper(more)
	case "key", "load":
		key = group + upper(rest)
	}
	return w.say("native.time.found."+key, f, arguments(f, plain))
}

func upper(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// TLS is one of pkg/tlscheck or of pkg/certificate, for a server that speaks protocol before
// TLS.
func (w *Words) TLS(f finding.Finding, protocol string) string {
	const found = "native.tls.found."
	args := arguments(f, plain)
	if code, ok := strings.CutPrefix(f.Code, "cert."); ok {
		said := w.say(found+"cert"+upper(code), f, args)
		if at, _ := value(f, "address").(string); at != "" && w.tr != nil && (code == "incomplete" || code == "unsent") {
			return w.tr.T(found+"certAt", "text", said, "address", at)
		}
		return said
	}
	code := strings.TrimPrefix(strings.TrimPrefix(f.Code, "tls."), "suite.")
	theirs, _ := value(f, "said").(string)
	switch code {
	case tlscheck.TripleDES:
		code, theirs = "tripleDES", ""
	case "wrongWords":
		args = append(args, "protocol", Protocol(protocol))
	case "unreachable":
		args, theirs = append(args, "error", theirs), ""
	case "noStart", "notTLS", "noTLS":
	default:
		theirs = ""
	}
	said := w.say(found+code, f, args)
	if theirs != "" && w.tr != nil {
		return w.tr.T(found+"said", "text", said, "said", theirs)
	}
	return said
}

// Protocol is the name of what is spoken before TLS.
func Protocol(protocol string) string {
	switch protocol {
	case tlscheck.PostgreSQL:
		return "PostgreSQL"
	case "":
		return "TLS"
	}
	return strings.ToUpper(protocol)
}

// protocols are the names of SNMPv3's, where they are not what SnmpLens calls them.
var protocols = map[string]string{
	"SHA224": "SHA-224", "SHA256": "SHA-256", "SHA384": "SHA-384", "SHA512": "SHA-512",
	"AES": "AES-128", "AES192C": "AES-192", "AES256C": "AES-256", "AES192": "AES-192 (Blumenthal)", "AES256": "AES-256 (Blumenthal)",
}

// Security is an authentication or a privacy protocol of SNMPv3 as a person calls it.
func Security(protocol string) string { return cmp.Or(protocols[protocol], protocol) }

// SNMP is one of pkg/snmpdiag.
func (w *Words) SNMP(f finding.Finding) string {
	args := arguments(f, func(name string, v any) any {
		s, _ := v.(string)
		switch name {
		case "took":
			switch v := v.(type) {
			case float64:
				return Took(v)
			case int:
				return Took(float64(v))
			}
		case "from":
			if s == "" && w.tr != nil {
				// What a computer with no address of its own would have said.
				return w.tr.T("native.tools.here")
			}
		case "protocol":
			return Security(s)
		case "version", "answers":
			return "SNMP" + s
		}
		return nil
	})
	return w.say("native.snmpdiag.found."+f.Code, f, args)
}

// Path is one of the way to a host. A time of the day is written in UTC, as all that an agent
// is told of time is.
func (w *Words) Path(r *network.PathReport, f finding.Finding) string {
	args := arguments(f, func(name string, v any) any {
		n, isFloat := v.(float64)
		switch {
		case !isFloat:
			return nil
		case name == "at":
			return r.At.Add(time.Duration(n * float64(time.Second))).UTC().Format("15:04:05")
		case name == "ms", name == "all", name == "low", name == "high":
			return Millis(n) + " ms"
		case name == "percent":
			return i18n.FormatNumber("en", n)
		}
		return nil
	})
	code := strings.TrimPrefix(f.Code, "path.")
	switch code {
	case "refused":
		code = "refusedBarred"
		switch value(f, "why") {
		case network.PathNoNet:
			code = "refusedNet"
		case network.PathNoHost:
			code = "refusedHost"
		case network.PathFiltered:
			code = "refusedFiltered"
		}
	case "silent":
		if r.Request.Over == network.PathTCP {
			code, args = "silentTcp", append(args, "port", r.Request.Port)
		}
	case "slow":
		if value(f, "from") == 0 {
			code = "slowFirst"
		}
	}
	return w.say("native.path.found."+code, f, args)
}

// Took is how long an answer took, in milliseconds, in as many figures as say something.
func Took(ms float64) string {
	digits := 0
	if ms < 10 {
		digits = 1
	}
	if ms < 1 {
		digits = 2
	}
	return strconv.FormatFloat(ms, 'f', digits, 64) + " ms"
}

// Millis is a round trip as ping writes it: three decimals below a millisecond, two above.
func Millis(ms float64) string {
	if ms < 1 {
		return strconv.FormatFloat(ms, 'f', 3, 64)
	}
	return strconv.FormatFloat(ms, 'f', 2, 64)
}

// Length is a length of time in a unit that shows it.
func Length(d time.Duration) string {
	sign := ""
	if d < 0 {
		sign, d = "-", -d
	}
	in := func(unit time.Duration, digits int, name string) string {
		return sign + strconv.FormatFloat(float64(d)/float64(unit), 'f', digits, 64) + " " + name
	}
	switch {
	case d >= time.Minute:
		s := int64(d.Round(time.Second) / time.Second)
		var parts []string
		for _, u := range []struct {
			n    int64
			name string
		}{{86400, "d"}, {3600, "h"}, {60, "m"}, {1, "s"}} {
			if (s/u.n > 0 || len(parts) > 0) && len(parts) < 3 {
				parts = append(parts, strconv.FormatInt(s/u.n, 10)+u.name)
			}
			s %= u.n
		}
		for len(parts) > 1 && strings.HasPrefix(parts[len(parts)-1], "0") {
			parts = parts[:len(parts)-1]
		}
		return sign + strings.Join(parts, " ")
	case d >= time.Second:
		return in(time.Second, 3, "s")
	case d >= time.Millisecond:
		return in(time.Millisecond, 3, "ms")
	case d >= time.Microsecond:
		return in(time.Microsecond, 1, "µs")
	}
	return in(time.Nanosecond, 0, "ns")
}
