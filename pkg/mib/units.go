package mib

import (
	"regexp"
	"strings"
	"sync"
)

// Measure is what an object's figures count, as its UNITS and its DISPLAY-HINT
// say: in a short unit, and by how much a figure is to be multiplied to be in
// it. Vendors write the same thing in a hundred ways, and half of those who
// count tenths say so there.
type Measure struct {
	// Unit is the unit, by its symbol when it has one and as the MIB writes it
	// otherwise, "" when there is none to say.
	Unit string
	// Power is the power of ten a figure is multiplied by: -1 for tenths.
	Power int
	// Aside says that the unit holds a figure of its own which was not
	// understood, 500ms: it is written beside the figure, never after it.
	Aside bool
}

// unitLong is how long a unit may be, past which it is a sentence.
const unitLong = 32

// measured are the clauses read already: a walk has one for thousands of values.
var measured sync.Map

// measureOf reads a UNITS clause.
func measureOf(units string) Measure {
	if m, ok := measured.Load(units); ok {
		return m.(Measure)
	}
	m := readUnits(units)
	measured.Store(units, m)
	return m
}

func readUnits(units string) Measure {
	said := countRE.ReplaceAllString(strings.Join(strings.Fields(units), " "), "")
	if symbol, ok := symbolOf(said); ok {
		return Measure{Unit: symbol}
	}
	if power, rest, ok := scaleOf(said); ok {
		if symbol, ok := symbolOf(rest); ok {
			return Measure{Unit: symbol, Power: power}
		}
		if wordy(rest) {
			return Measure{Unit: lowered(rest), Power: power}
		}
	}
	// "percentage (0-100)" is a percentage, "dBm - decibel milliwatts" are dBm.
	for _, before := range []string{"(", " - "} {
		if name, _, ok := strings.Cut(said, before); ok && name != "" {
			if symbol, ok := symbolOf(strings.TrimSpace(name)); ok {
				return Measure{Unit: symbol}
			}
		}
	}
	if len([]rune(said)) > unitLong {
		return Measure{}
	}
	if !wordy(said) {
		return Measure{Unit: said, Aside: true}
	}
	return Measure{Unit: lowered(said)}
}

// countRE is what a unit begins with when it is a sentence: number of sessions.
var countRE = regexp.MustCompile(`(?i)^(?:in|(?:the )?(?:number|count|units?) of|time ticks in) `)

// capitalRE is a word written as a sentence begins, and no acronym.
var capitalRE = regexp.MustCompile(`\b[A-Z][a-z]{2,}\b`)

func lowered(words string) string { return capitalRE.ReplaceAllStringFunc(words, strings.ToLower) }

// wordy says that a unit is words and no figure, nor a sign that could be
// taken for the figure's.
func wordy(unit string) bool {
	return unit != "" && !strings.ContainsAny(unit, "0123456789") && !strings.ContainsAny(unit[:1], "-+.*/^(")
}

// scales are the ways of saying that figures are in tenths, or in hundreds, each
// before the unit it is of.
var scales = []struct {
	re    *regexp.Regexp
	power int
}{
	{regexp.MustCompile(`(?i)^(?:tenths?|deci)(?:\s+of)?(?:\s+(?-i:an?|the)\b)?[\s-]*`), -1},
	{regexp.MustCompile(`(?i)^(?:hundredths?|hundreths?|centi)(?:\s+of)?(?:\s+(?-i:an?|the)\b)?[\s-]*`), -2},
	{regexp.MustCompile(`(?i)^(?:thousandths?)(?:\s+of)?(?:\s+(?-i:an?|the)\b)?[\s-]*`), -3},
	{regexp.MustCompile(`(?i)^milli-?\s*(?:percent)`), -3},
}

// factorRE is a power of ten in figures, before a unit: 0.1, .01, 1/100, 1/100ths
// of a, 100, 100s of.
var factorRE = regexp.MustCompile(`(?i)^x?\s*(0?\.0*1|1/10+|10*)(?:ths?|s\b)?(?:\s+of)?(?:\s+(?-i:an?|the)\b)?[\s*x-]*([^\s\d].*)?$`)

// scaleOf takes what a UNITS clause says of a scale off it.
func scaleOf(said string) (power int, rest string, ok bool) {
	for _, s := range scales {
		if m := s.re.FindString(said); m != "" {
			if rest = said[len(m):]; strings.HasSuffix(strings.ToLower(m), "percent") {
				rest = "percent" + rest
			}
			return s.power, rest, true
		}
	}
	// dB/10 is a tenth of one.
	if before, ok := strings.CutSuffix(said, "/10"); ok {
		return -1, before, before != ""
	}
	m := factorRE.FindStringSubmatch(said)
	if m == nil || m[2] == "" && !strings.HasPrefix(m[1], "1/") && !strings.Contains(m[1], ".") {
		return 0, "", false // 100 alone is no scale
	}
	switch f := m[1]; {
	case strings.Contains(f, "/"):
		power = -(len(f) - len("1/1"))
	case strings.Contains(f, "."):
		power = -(len(f) - strings.Index(f, ".") - 1)
	default:
		power = len(f) - 1
	}
	return power, m[2], true
}

// exact are the symbols that are read as they are written, where the case is
// what tells one from another: a milliwatt from a megawatt.
var exact = map[string]string{
	"mW": "mW", "MW": "MW", "mV": "mV", "mA": "mA", "KB": "kB", "kB": "kB", "MB": "MB", "GB": "GB", "TB": "TB",
	"MBps": "MB/s", "KBps": "kB/s", "MB/s": "MB/s", "KB/s": "kB/s", "kB/s": "kB/s",
}

// symbols are the units by their names, without the case, the spaces nor the
// hyphens they are written with.
var symbols = map[string]string{
	"": "", "none": "", "n/a": "", "na": "", "0": "", "unit": "", "units": "", "nounits": "", "count": "", "number": "", "integer": "", "noneorunknown": "",
	"%": "%", "percent": "%", "percents": "%", "percentage": "%", "percentages": "%", "pct": "%", "onepercent": "%", "percentrelativehumidity": "%", "%rh": "%",
	"s": "s", "sec": "s", "secs": "s", "second": "s", "seconds": "s",
	"ms": "ms", "msec": "ms", "msecs": "ms", "millisec": "ms", "millisecs": "ms", "us": "µs", "usec": "µs", "usecs": "µs", "µs": "µs", "microsec": "µs", "ns": "ns", "nsec": "ns",
	"min": "min", "mins": "min", "minute": "min", "minutes": "min", "h": "h", "hr": "h", "hrs": "h", "hour": "h", "hours": "h",
	"bit": "bit", "bits": "bit", "kbit": "kbit", "kbits": "kbit", "mbit": "Mbit", "mbits": "Mbit",
	"byte": "B", "bytes": "B", "octet": "B", "octets": "B", "kbyte": "kB", "kbytes": "kB", "mbyte": "MB", "mbytes": "MB", "gbyte": "GB", "gbytes": "GB", "koctets": "kB",
	"bps": "bit/s", "kbps": "kbit/s", "mbps": "Mbit/s", "gbps": "Gbit/s",
	"pps": "pkt/s", "packet/s": "pkt/s", "packets/s": "pkt/s",
	"hz": "Hz", "hertz": "Hz", "khz": "kHz", "mhz": "MHz", "ghz": "GHz",
	"rpm": "rpm", "revolutions/min": "rpm", "rotations/min": "rpm", "revolution/min": "rpm", "rotation/min": "rpm",
	"db": "dB", "decibel": "dB", "decibels": "dB", "dbm": "dBm", "dbmv": "dBmV", "dbuv": "dBµV", "dbi": "dBi",
	"c": "°C", "°c": "°C", "degc": "°C", "degreec": "°C", "degreesc": "°C", "celsius": "°C", "celcius": "°C", "degreecelsius": "°C", "degreescelsius": "°C",
	"degreecelcius": "°C", "degreescelcius": "°C", "degcelsius": "°C", "centigrade": "°C", "degreecentigrade": "°C", "degreescentigrade": "°C", "celsiusdegree": "°C", "celsiusdegrees": "°C",
	"f": "°F", "°f": "°F", "degf": "°F", "degreesf": "°F", "fahrenheit": "°F", "degreefahrenheit": "°F", "degreesfahrenheit": "°F",
	"v": "V", "volt": "V", "volts": "V", "rmsvolts": "V", "rmsvolt": "V", "voltsrms": "V", "vrms": "V", "vac": "V", "vdc": "V", "voltsacrms": "V", "voltacrms": "V", "voltsac": "V", "voltsdc": "V",
	"a": "A", "amp": "A", "amps": "A", "ampere": "A", "amperes": "A", "rmsamps": "A", "rmsamp": "A", "ampsrms": "A", "ampsacrms": "A", "ampacrms": "A", "milliamp": "mA", "milliamps": "mA",
	"w": "W", "watt": "W", "watts": "W", "kw": "kW", "va": "VA", "voltamp": "VA", "voltamps": "VA", "voltampere": "VA", "voltamperes": "VA", "kva": "kVA",
	"wh": "Wh", "watthour": "Wh", "watthours": "Wh", "kwh": "kWh", "kilowatthour": "kWh", "kilowatthours": "kWh",
	"m": "m", "meter": "m", "meters": "m", "metre": "m", "metres": "m", "km": "km", "nm": "nm",
	"timeticks": "", // the type says more
}

// prefixes are those of the units whose names are written whole.
var prefixes = []struct{ name, symbol string }{
	{"nano", "n"}, {"micro", "µ"}, {"milli", "m"}, {"kilo", "k"}, {"mega", "M"}, {"giga", "G"}, {"tera", "T"},
}

var (
	perRE   = regexp.MustCompile(`(?i)(?:\s+|-|\b)(?:per)(?:\s+|-)|\s*/\s*`)
	splitRE = regexp.MustCompile(`[\s_-]+`)
)

// symbolOf is the symbol of a unit, by its name.
func symbolOf(said string) (string, bool) {
	if s, ok := exact[said]; ok {
		return s, true
	}
	if strings.HasPrefix(said, "-") || len(said) == 1 && strings.Contains("MHS", said) {
		return "", false // -dBm are not dBm, nor is M a metre
	}
	name := strings.TrimSuffix(strings.ToLower(perRE.ReplaceAllString(said, "/")), ".")
	name = splitRE.ReplaceAllString(name, "")
	if s, ok := symbols[name]; ok {
		return s, true
	}
	if of, in, ok := strings.Cut(name, "/"); ok {
		time, ok := symbols[in]
		if !ok || time != "s" && time != "min" && time != "h" {
			return "", false
		}
		if s, ok := symbols[of+"/"+time]; ok {
			return s, true
		}
		switch s, ok := symbolOf(of); {
		case !ok || s == "":
			return "", false
		default:
			return s + "/" + time, true
		}
	}
	for _, p := range prefixes {
		rest, ok := strings.CutPrefix(name, p.name)
		if !ok || len(rest) < 3 {
			continue
		}
		if s, ok := symbols[rest]; ok && s != "" && !strings.ContainsAny(s, "%°/") {
			return p.symbol + s, true
		}
	}
	return "", false
}

// Shift is a whole number, by its digits, multiplied by a power of ten: what is
// before the decimal point and what is after it. By its digits, so that none of a
// Counter64's is lost.
func Shift(digits string, power int) (whole, frac string) {
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	if power >= 0 {
		if digits == "0" {
			return sign + digits, ""
		}
		return sign + digits + strings.Repeat("0", power), ""
	}
	if n := -power + 1 - len(digits); n > 0 {
		digits = strings.Repeat("0", n) + digits
	}
	at := len(digits) + power
	return sign + digits[:at], digits[at:]
}
