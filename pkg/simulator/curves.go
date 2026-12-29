package simulator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The shapes a value may take by itself while the autopilot is on: what a model
// file says under "auto", and what a person picks for a value of a device.
//
// Each is a function of the time alone, so a value read twice at one instant is the
// same one, and two devices of a model are out of step with each other (seed).

// Auto is how a level goes by itself: one shape, its settings, and what is laid over it.
type Auto struct {
	Shape string
	// Set are the shape's settings by key (AutoFields): a time of the day and a
	// length are in seconds.
	Set map[string]float64
	// Of is the control followed, for ShapeFollow: its key.
	Of string
	// Noise is how far it trembles, nil for what the model says.
	Noise *float64
	// Spikes are laid over the shape, nil for none.
	Spikes *Spikes
}

// Spikes are rises that come at random times.
type Spikes struct{ Height, Every, Lasts float64 }

const (
	ShapeSteady = "steady"
	ShapeRise   = "rise"
	ShapeDay    = "day"
	ShapeWave   = "wave"
	ShapeSwitch = "switch"
	ShapeFill   = "fill"
	ShapePeaks  = "peaks"
	ShapeWander = "wander"
	ShapeDrift  = "drift"
	ShapeTimed  = "timed"
	ShapeFollow = "follow"
	ShapeSettle = "settle"
)

// AutoField is a setting of a shape, and what it is.
type AutoField struct{ Key, Kind string }

// The kinds of an AutoField.
const (
	// FieldLevel is in the value's own unit and within its bounds, FieldChange an
	// amount of it, more or less than none.
	FieldLevel   = "level"
	FieldChange  = "change"
	FieldPercent = "percent"
	// FieldLasts is a length of time, and FieldClock a time of the day.
	FieldLasts = "lasts"
	FieldClock = "clock"
	// FieldDays is DaysAll or DaysWork.
	FieldDays = "days"
)

const (
	DaysAll  = 0
	DaysWork = 1
)

// AutoShapes are the shapes in the order they are offered.
var AutoShapes = []string{ShapeSteady, ShapeRise, ShapeDay, ShapeWave, ShapeSwitch, ShapeFill, ShapePeaks, ShapeWander, ShapeDrift, ShapeTimed, ShapeFollow, ShapeSettle}

var autoFields = map[string][]AutoField{
	ShapeSteady: {{"at", FieldLevel}},
	ShapeRise:   {{"from", FieldLevel}, {"to", FieldLevel}, {"within", FieldLasts}, {"past", FieldPercent}},
	ShapeDay:    {{"night", FieldLevel}, {"day", FieldLevel}, {"start", FieldClock}, {"stop", FieldClock}, {"days", FieldDays}},
	ShapeWave:   {{"low", FieldLevel}, {"high", FieldLevel}, {"every", FieldLasts}},
	ShapeSwitch: {{"low", FieldLevel}, {"high", FieldLevel}, {"every", FieldLasts}, {"share", FieldPercent}},
	ShapeFill:   {{"from", FieldLevel}, {"to", FieldLevel}, {"every", FieldLasts}},
	ShapePeaks:  {{"base", FieldLevel}, {"high", FieldLevel}, {"every", FieldLasts}, {"lasts", FieldLasts}},
	ShapeWander: {{"low", FieldLevel}, {"high", FieldLevel}, {"every", FieldLasts}},
	ShapeDrift:  {{"from", FieldLevel}, {"by", FieldChange}, {"every", FieldLasts}},
	ShapeTimed:  {{"base", FieldLevel}, {"high", FieldLevel}, {"at", FieldClock}, {"lasts", FieldLasts}, {"days", FieldDays}},
	ShapeFollow: {{"base", FieldLevel}, {"adds", FieldChange}, {"rise", FieldLasts}, {"fall", FieldLasts}},
	ShapeSettle: {{"from", FieldLevel}, {"to", FieldLevel}, {"wait", FieldLasts}, {"within", FieldLasts}},
}

// AutoFields are the settings of a shape, in the order they are asked.
func AutoFields(shape string) []AutoField { return autoFields[shape] }

const (
	day      = 24 * time.Hour
	maxSpan  = 3650 * day
	minSpan  = time.Second
	daysWork = "mon-fri"
	daysAll  = "every-day"
)

// readSpan reads a length of time, "90s", "5m", "2h" or "7d".
func readSpan(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var days float64
		if days, err = strconv.ParseFloat(n, 64); err == nil && days >= 0 && days <= maxSpan.Hours()/24 {
			d = time.Duration(days * float64(day))
		} else if err == nil {
			err = errors.New("out of bounds")
		}
	}
	if err != nil || d < 0 || d > maxSpan {
		return 0, fmt.Errorf("%q is no length of time, as \"90s\", \"5m\", \"2h\" or \"7d\"", s)
	}
	return d, nil
}

// spanText is d as a model file writes it.
func spanText(d time.Duration) string {
	if d >= day && d%day == 0 {
		return strconv.FormatInt(int64(d/day), 10) + "d"
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

func clockText(sec float64) string {
	m := int(math.Round(sec/60)) % (24 * 60)
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func readClock(s string) (float64, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q is no time of the day, as \"08:30\"", s)
	}
	return float64(t.Hour()*3600 + t.Minute()*60), nil
}

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// MarshalJSON writes a as a model file does: {"day": {"night": 8, "start": "08:30"}, "noise": 7}.
func (a Auto) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	put := func(key string, v any) {
		if b.Len() > 1 && b.Bytes()[b.Len()-1] != '{' {
			b.WriteString(", ")
		}
		k, _ := json.Marshal(key)
		w, _ := json.Marshal(v)
		b.Write(k)
		b.WriteString(": ")
		b.Write(w)
	}
	b.WriteByte('{')
	if a.Shape != "" {
		k, _ := json.Marshal(a.Shape)
		b.Write(k)
		b.WriteString(": {")
		if a.Shape == ShapeFollow {
			put("of", a.Of)
		}
		for _, f := range autoFields[a.Shape] {
			x := a.Set[f.Key]
			switch f.Kind {
			case FieldLasts:
				put(f.Key, spanText(seconds(x)))
			case FieldClock:
				put(f.Key, clockText(x))
			case FieldDays:
				put(f.Key, map[bool]string{true: daysWork, false: daysAll}[x == DaysWork])
			default:
				put(f.Key, x)
			}
		}
		b.WriteByte('}')
	}
	if a.Noise != nil {
		put("noise", *a.Noise)
	}
	if a.Spikes != nil {
		if b.Len() > 1 {
			b.WriteString(", ")
		}
		b.WriteString(`"spikes": {`)
		put("height", a.Spikes.Height)
		put("every", spanText(seconds(a.Spikes.Every)))
		put("lasts", spanText(seconds(a.Spikes.Lasts)))
		b.WriteByte('}')
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// InFile is a as a model file says it of a control: its "auto", or its "follows" for one
// that goes after a level of those bounds.
func (a Auto) InFile(of Level) string {
	if a.Shape != ShapeFollow {
		b, _ := a.MarshalJSON()
		return `"auto": ` + string(b)
	}
	number := func(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }
	from := a.Of
	if of.Min != 0 {
		from = "(" + a.Of + " - " + number(of.Min) + ")"
	}
	f := number(a.Set["base"]) + " + " + from + " * " + number(math.Round(a.Set["adds"]/(of.Max-of.Min)*1e4)/1e4)
	return fmt.Sprintf(`"follows": {"value": %q, "rise": %q, "fall": %q}`, f, spanText(seconds(a.Set["rise"])), spanText(seconds(a.Set["fall"])))
}

// UnmarshalJSON reads what MarshalJSON writes, and refuses anything else.
func (a *Auto) UnmarshalJSON(raw []byte) error {
	var in map[string]json.RawMessage
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("\"auto\" is a shape and its settings: {\"wave\": {\"low\": 18, \"high\": 27, \"every\": \"24h\"}}")
	}
	*a = Auto{}
	for _, key := range slices.Sorted(maps.Keys(in)) {
		v := in[key]
		switch {
		case key == "noise":
			a.Noise = new(float64)
			if err := json.Unmarshal(v, a.Noise); err != nil {
				return errors.New("\"noise\" is a number, how far the value trembles")
			}
		case key == "spikes":
			set, _, err := readSettings("spikes", v, []AutoField{{"height", FieldChange}, {"every", FieldLasts}, {"lasts", FieldLasts}})
			if err != nil {
				return err
			}
			a.Spikes = &Spikes{Height: set["height"], Every: set["every"], Lasts: set["lasts"]}
		case autoFields[key] == nil:
			return fmt.Errorf("%q is no shape: %s", key, strings.Join(AutoShapes, ", "))
		case a.Shape != "":
			return fmt.Errorf("one shape, not both %q and %q", a.Shape, key)
		default:
			var err error
			a.Shape = key
			if a.Set, a.Of, err = readSettings(key, v, autoFields[key]); err != nil {
				return err
			}
		}
	}
	if a.Shape == "" {
		return fmt.Errorf("\"auto\" names a shape: %s", strings.Join(AutoShapes, ", "))
	}
	return nil
}

func readSettings(shape string, raw json.RawMessage, fields []AutoField) (map[string]float64, string, error) {
	var in map[string]json.RawMessage
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, "", fmt.Errorf("%q takes its settings by name", shape)
	}
	out, of := make(map[string]float64, len(fields)), ""
	if shape == ShapeFollow {
		if err := json.Unmarshal(in["of"], &of); err != nil || of == "" {
			return nil, "", errors.New("follow: \"of\" is the control it follows")
		}
		delete(in, "of")
	}
	for _, f := range fields {
		v, given := in[f.Key]
		delete(in, f.Key)
		if !given {
			if f.Kind == FieldDays || f.Kind == FieldPercent && f.Key == "past" {
				continue
			}
			return nil, "", fmt.Errorf("%s: %q is missing", shape, f.Key)
		}
		var err error
		switch f.Kind {
		case FieldLevel, FieldChange, FieldPercent:
			var x float64
			if err = json.Unmarshal(v, &x); err != nil {
				err = errors.New("it is a number")
			}
			out[f.Key] = x
		default:
			var s string
			if err = json.Unmarshal(v, &s); err != nil {
				err = errors.New("it is a text: \"08:30\", \"2h\"")
				break
			}
			switch f.Kind {
			case FieldLasts:
				var d time.Duration
				d, err = readSpan(s)
				out[f.Key] = d.Seconds()
			case FieldClock:
				out[f.Key], err = readClock(s)
			case FieldDays:
				if out[f.Key] = DaysAll; s == daysWork {
					out[f.Key] = DaysWork
				} else if s != daysAll {
					err = fmt.Errorf("%q or %q", daysWork, daysAll)
				}
			}
		}
		if err != nil {
			return nil, "", fmt.Errorf("%s: %q: %w", shape, f.Key, err)
		}
	}
	for key := range in {
		return nil, "", fmt.Errorf("%s has no setting %q", shape, key)
	}
	return out, of, nil
}

// check reports what keeps a from being how a level of those bounds goes.
func (a Auto) check(l *Level) error {
	fields, ok := autoFields[a.Shape]
	if !ok {
		return fmt.Errorf("%q is no shape", a.Shape)
	}
	wide := l.Max - l.Min
	for _, f := range fields {
		x := a.Set[f.Key]
		lo, hi := 0.0, 0.0
		switch f.Kind {
		case FieldLevel:
			lo, hi = l.Min, l.Max
		case FieldChange:
			lo, hi = -wide, wide
		case FieldPercent:
			if lo, hi = 0, 100; f.Key == "past" {
				hi = 60
			}
		case FieldLasts:
			lo, hi = minSpan.Seconds(), maxSpan.Seconds()
			if a.Shape == ShapeFollow || f.Key == "wait" {
				lo = 0
			}
		case FieldClock:
			hi = day.Seconds() - 1
		case FieldDays:
			hi = DaysWork
		}
		if !(x >= lo && x <= hi) {
			if f.Kind == FieldLasts {
				return fmt.Errorf("%s: %q goes from %s to %s", a.Shape, f.Key, spanText(seconds(lo)), spanText(seconds(hi)))
			}
			return fmt.Errorf("%s: %q goes from %v to %v, not to %v", a.Shape, f.Key, lo, hi, x)
		}
	}
	if a.Noise != nil && !(*a.Noise >= 0 && *a.Noise <= wide) {
		return errors.New("\"noise\" is 0 or more, and no more than the level goes over")
	}
	if s := a.Spikes; s != nil {
		switch {
		case !(math.Abs(s.Height) <= wide):
			return errors.New("spikes: \"height\" is no more than the level goes over")
		case !(s.Every >= minSpan.Seconds() && s.Every <= maxSpan.Seconds()) || !(s.Lasts >= minSpan.Seconds() && s.Lasts <= s.Every):
			return errors.New("spikes: \"lasts\" is no longer than the \"every\" they come at")
		}
	}
	return nil
}

// moment is when a curve is read: how many seconds the device has run and what
// its clock says, by its own time, and the rhythm it lives at.
type moment struct {
	ran    float64
	clock  time.Time
	rhythm string
}

func (m moment) unix() float64 { return float64(m.clock.UnixMilli()) / 1000 }

// daily is how many seconds of its day have passed.
func (m moment) daily() float64 {
	h, mi, s := m.clock.Local().Clock()
	return float64(h*3600+mi*60+s) + float64(m.clock.Nanosecond())/1e9
}

// curve is an Auto that was checked, for one row of a device.
type curve struct {
	a    Auto
	p    []float64 // its settings, in the order of autoFields
	seed uint64
}

func newCurve(a Auto, seed uint64) *curve {
	c := &curve{a: a, seed: seed}
	for _, f := range autoFields[a.Shape] {
		c.p = append(c.p, a.Set[f.Key])
	}
	return c
}

// still says that it is one value for ever.
func (c *curve) still() bool { return c.a.Shape == ShapeSteady && c.a.Spikes == nil }

// drawn is a number in [0, 1), always the same for one slot of time.
func (c *curve) drawn(slot int64, of uint64) float64 { return unit(mix(c.seed+of) + uint64(slot)) }

// walk is a motion between -1 and 1 that goes from one number drawn to the next in
// one unit of t, without a jump.
func (c *curve) walk(t float64, of uint64) float64 {
	i := math.Floor(t)
	f := t - i
	f *= f * (3 - 2*f)
	return 2*(c.drawn(int64(i), of)*(1-f)+c.drawn(int64(i)+1, of)*f) - 1
}

// pulse is 0, or up to 1 while one of what comes about every so often lasts.
func (c *curve) pulse(t, every, lasts float64, of uint64) float64 {
	slot := int64(math.Floor(t / every))
	from := (every - lasts) * c.drawn(slot, of)
	x := t - float64(slot)*every - from
	if x < 0 || x > lasts {
		return 0
	}
	edge := min(x, lasts-x) / (lasts * 0.12)
	return min(edge, 1) * (0.65 + 0.35*c.drawn(slot, of+1))
}

// busy is how much of its day a device has begun, from 0 to 1: people come one
// after another, go out at noon, and leave one after another.
func (c *curve) busy(at, start, stop float64, days float64, clock time.Time) float64 {
	h, from := at/3600, start/3600
	wide := math.Mod(stop/3600-from+24, 24)
	from += c.drawn(0, 3)*0.5 - 0.25
	ramp := func(x, width float64) float64 { return 1 / (1 + math.Exp(-x/width)) }
	sum := 0.0
	for k := -1; k <= 1; k++ {
		if d := clock.Local().AddDate(0, 0, k).Weekday(); days == DaysWork && (d == time.Saturday || d == time.Sunday) {
			continue
		}
		x := h - from - float64(24*k)
		sum += ramp(x, 0.3) - ramp(x-wide, 0.4)
	}
	if wide >= 6 && from < 11 && from+wide > 15 {
		sum *= 1 - 0.32*ramp(h-12.2, 0.12)*(1-ramp(h-13.6, 0.12))
	}
	return min(max(sum, 0), 1)
}

// The rhythms a device may live at.
const (
	RhythmOffice = ""
	RhythmAlways = "always"
	RhythmQuiet  = "quiet"
)

// at is where the value is.
func (c *curve) at(m moment) float64 {
	p := c.p
	// quiet has little of what comes and goes.
	quiet := 1.0
	if m.rhythm == RhythmQuiet {
		quiet = 0.35
	}
	var x float64
	switch c.a.Shape {
	case ShapeSteady:
		x = p[0]
	case ShapeRise:
		x = p[0] + (p[1]-p[0])*settling(m.ran/p[2], p[3]/100)
	case ShapeDay:
		var busy float64
		switch m.rhythm {
		case RhythmAlways:
			busy = 1
		case RhythmQuiet:
			busy = 0.1
		default:
			busy = c.busy(m.daily(), p[2], p[3], p[4], m.clock)
		}
		x = p[0] + (p[1]-p[0])*busy
	case ShapeWave:
		t := m.ran / p[2]
		if p[2] == day.Seconds() {
			t = (m.daily() - 5*3600) / p[2] // coldest at five in the morning
		}
		x = p[0] + (p[1]-p[0])*(0.5-0.5*math.Cos(2*math.Pi*t))
	case ShapeSwitch:
		if x = p[0]; frac(m.ran/p[2]+c.drawn(0, 4)) < p[3]/100 {
			x = p[1]
		}
	case ShapeFill:
		// It does not empty when the device restarts.
		x = p[0] + (p[1]-p[0])*frac(m.unix()/p[2]+c.drawn(0, 5))
	case ShapePeaks:
		x = p[0] + (p[1]-p[0])*c.pulse(m.unix(), p[2], min(p[3], p[2]), 6)*quiet
	case ShapeWander:
		t := m.unix() / p[2]
		x = p[0] + (p[1]-p[0])*(0.5+0.5*(0.7*c.walk(t, 8)+0.3*c.walk(t*3.1, 9)))
	case ShapeDrift:
		x = p[0] + p[1]*m.ran/p[2]
	case ShapeTimed:
		at := m.daily()
		since := math.Mod(at-p[2]+day.Seconds(), day.Seconds())
		began := m.clock.Local().Add(-seconds(since)).Weekday()
		if x = p[0]; since < p[3] && (p[4] != DaysWork || began != time.Saturday && began != time.Sunday) {
			x = p[1]
		}
	case ShapeSettle:
		if x = p[0]; m.ran > p[2] {
			x = p[0] + (p[1]-p[0])*settling((m.ran-p[2])/p[3], 0)
		}
	}
	if s := c.a.Spikes; s != nil {
		x += s.Height * c.pulse(m.unix(), s.Every, s.Lasts, 11) * quiet
	}
	return x
}

func frac(x float64) float64 { return x - math.Floor(x) }

// settling goes from 0 to 1, where it is to a fiftieth at 1, past it first by
// so much: what warms up, or is brought to its speed.
func settling(t, past float64) float64 {
	if t <= 0 {
		return 0
	}
	if past <= 0 {
		return 1 - math.Exp(-4*t)
	}
	w := 4 * math.Pi / -math.Log(past)
	return 1 - math.Exp(-4*t)*(math.Cos(w*t)+4/w*math.Sin(w*t))
}

// AutoSample is a shape drawn over the time that shows it: its values from one end
// to the other, and those it follows for ShapeFollow.
type AutoSample struct {
	Span         time.Duration
	Values, Lead []float64
}

// Sample draws a over a level of those bounds in n points, trembling by noise.
func (a Auto) Sample(l Level, n int) AutoSample {
	c := newCurve(a, 7)
	set := func(k string) time.Duration { return seconds(a.Set[k]) }
	s := AutoSample{Span: 2 * day}
	switch a.Shape {
	case ShapeSteady:
		s.Span = time.Hour
	case ShapeRise:
		s.Span = set("within") * 5 / 2
	case ShapeWave:
		s.Span = set("every") * 2
	case ShapeSwitch, ShapeFill:
		s.Span = set("every") * 4
	case ShapePeaks:
		s.Span = set("every") * 8
	case ShapeWander:
		s.Span = set("every") * 8
	case ShapeDrift:
		// As far as it goes, at most a dozen times.
		times := 12.0
		if by := a.Set["by"]; by < 0 {
			times = min(times, math.Ceil((l.Min-a.Set["from"])/by)+1)
		} else if by > 0 {
			times = min(times, math.Ceil((l.Max-a.Set["from"])/by)+1)
		}
		s.Span = seconds(a.Set["every"] * times)
	case ShapeFollow:
		s.Span = max(4*(set("rise")+set("fall")), 10*time.Minute)
	case ShapeSettle:
		s.Span = set("wait") + 2*set("within")
	}
	s.Span = min(max(s.Span, time.Second), 12*maxSpan)
	// A Monday, at midnight.
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local)
	if a.Shape == ShapeFill {
		// From empty.
		every := a.Set["every"]
		from = from.Add(seconds(every * (1 - frac(float64(from.Unix())/every+c.drawn(0, 5)))))
	}
	noise := 0.0
	if a.Noise != nil {
		noise = *a.Noise
	}
	x := a.Set["base"]
	for i := range n {
		at := s.Span * time.Duration(i) / time.Duration(max(n-1, 1))
		y := 0.0
		if a.Shape == ShapeFollow {
			lead := followed(float64(i) / float64(max(n-1, 1)))
			aim := a.Set["base"] + a.Set["adds"]*lead
			x = lagging(x, aim, (s.Span / time.Duration(max(n-1, 1))).Seconds(), a.Set["rise"], a.Set["fall"])
			s.Lead = append(s.Lead, l.Min+(l.Max-l.Min)*lead)
			if y = x; a.Spikes != nil {
				y += a.Spikes.Height * c.pulse(float64(i), 60, 8, 11)
			}
		} else {
			y = c.at(moment{ran: at.Seconds(), clock: from.Add(at)})
		}
		y += noise * c.walk(float64(i)*0.6, 12)
		s.Values = append(s.Values, min(max(y, l.Min), l.Max))
	}
	return s
}

// followed is what ShapeFollow is drawn following: something busy, idle, busy again.
func followed(t float64) float64 {
	switch {
	case t < 0.12:
		return 0.05
	case t < 0.42:
		return 0.9
	case t < 0.6:
		return 0.15
	case t < 0.78:
		return 0.62
	}
	return 0.08
}

// lagging is x after so many seconds on its way to aim, which it is at to a fiftieth
// after rise, or after fall when that is lower.
func lagging(x, aim, after, rise, fall float64) float64 {
	takes := rise
	if aim < x {
		takes = fall
	}
	if takes <= 0 {
		return aim
	}
	return x + (aim-x)*(1-math.Exp(-4*after/takes))
}

// DefaultAuto is a shape set for a level that is at x, to begin from.
func DefaultAuto(shape string, l Level, x float64) Auto {
	wide := l.Max - l.Min
	round := func(v float64) float64 {
		v = min(max(v, l.Min), l.Max)
		if l.Step > 0 {
			v = min(max(math.Round(v/l.Step)*l.Step, l.Min), l.Max)
		}
		return v
	}
	low, high := round(x-0.15*wide), round(x+0.15*wide)
	const h, m = 3600.0, 60.0
	set := map[string]map[string]float64{
		ShapeSteady: {"at": round(x)},
		ShapeRise:   {"from": low, "to": round(x), "within": 20 * m, "past": 8},
		ShapeDay:    {"night": low, "day": high, "start": 8.5 * h, "stop": 18 * h, "days": DaysWork},
		ShapeWave:   {"low": low, "high": high, "every": 24 * h},
		ShapeSwitch: {"low": low, "high": high, "every": 45 * m, "share": 35},
		ShapeFill:   {"from": low, "to": round(x + 0.4*wide), "every": 7 * 24 * h},
		ShapePeaks:  {"base": low, "high": round(x + 0.4*wide), "every": 2 * h, "lasts": 20 * m},
		ShapeWander: {"low": low, "high": high, "every": 3 * h},
		ShapeDrift:  {"from": round(x), "by": -round(0.03*wide+l.Min) + l.Min, "every": 30 * 24 * h},
		ShapeTimed:  {"base": low, "high": round(x + 0.4*wide), "at": 2 * h, "lasts": 90 * m, "days": DaysAll},
		ShapeFollow: {"base": low, "adds": round(l.Min+0.4*wide) - l.Min, "rise": 4 * m, "fall": 7 * m},
		ShapeSettle: {"from": high, "to": round(x), "wait": 10 * m, "within": 40 * m},
	}[shape]
	return Auto{Shape: shape, Set: set}
}
