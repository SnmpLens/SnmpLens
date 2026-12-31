package native

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// What the Monitoring page says of a device, of a part of it and of a value.

// condWords are the conditions, condCounts how many are in one, each written out for
// keys_test, condIcons what is drawn before them.
var (
	condWords = map[watch.Condition]string{
		watch.Unread: "native.watch.is.unread", watch.Paused: "native.watch.is.paused", watch.Normal: "native.watch.is.normal",
		watch.Attention: "native.watch.is.attention", watch.Alert: "native.watch.is.alert", watch.Silent: "native.watch.is.silent",
	}
	condCounts = map[watch.Condition]string{
		watch.Unread: "native.watch.count.unread", watch.Paused: "native.watch.count.paused", watch.Normal: "native.watch.count.normal",
		watch.Attention: "native.watch.count.attention", watch.Alert: "native.watch.count.alert", watch.Silent: "native.watch.count.silent",
	}
	condIcons = map[watch.Condition]string{
		watch.Unread: "circle-dot", watch.Paused: "circle-pause", watch.Normal: "circle-check",
		watch.Attention: "circle-alert", watch.Alert: "triangle-alert", watch.Silent: "circle-x",
	}
	// conditions are they, the worst first.
	conditions = []watch.Condition{watch.Silent, watch.Alert, watch.Attention, watch.Normal, watch.Paused, watch.Unread}

	// familyCounts are how many parts of a kind a device has, familyNames the kind's own
	// name, and familyIcons what it is drawn by.
	familyCounts = map[watch.Family]string{
		watch.Processor: "native.watch.some.processor", watch.Memory: "native.watch.some.memory", watch.Disk: "native.watch.some.disk",
		watch.Port: "native.watch.some.port", watch.Sensor: "native.watch.some.sensor", watch.Power: "native.watch.some.power",
		watch.Wireless: "native.watch.some.wireless", watch.Routing: "native.watch.some.routing", watch.Printer: "native.watch.some.printer",
		watch.System: "native.watch.some.system", watch.Other: "native.watch.some.other",
	}
	familyNames = map[watch.Family]string{
		watch.Processor: "native.watch.all.processor", watch.Memory: "native.watch.all.memory", watch.Disk: "native.watch.all.disk",
		watch.Port: "native.watch.all.port", watch.Sensor: "native.watch.all.sensor", watch.Power: "native.watch.all.power",
		watch.Wireless: "native.watch.all.wireless", watch.Routing: "native.watch.all.routing", watch.Printer: "native.watch.all.printer",
		watch.System: "native.watch.all.system", watch.Other: "native.watch.all.other",
	}
	familyIcons = map[watch.Family]string{
		watch.Processor: "activity", watch.Memory: "layers", watch.Disk: "hard-drive", watch.Port: "ethernet-port",
		watch.Sensor: "thermometer", watch.Power: "battery-charging", watch.Wireless: "wifi", watch.Routing: "route",
		watch.Printer: "printer", watch.System: "timer", watch.Other: "sliders-horizontal",
	}
)

// writesOf is how a value's figures are written.
func (u *ui) writesOf(v *watchedValue) func(float64) string {
	if _, ok := v.session.Calc(v.reading); ok {
		return inUnit(v.unit)
	}
	typ := ""
	if v.last != nil {
		typ = v.last.typ
	}
	object, _ := u.names.of(v.reading)
	return formatter(object, typ, v.unit, v.rate(), nil)
}

// writesLimit writes a limit as a person gave it: 90 %, and not 90.0 %.
func (u *ui) writesLimit(v *watchedValue) func(float64) string {
	write := u.writesOf(v)
	return func(n float64) string { return wholeRE.ReplaceAllString(write(n), "$1") }
}

// wholeRE is the decimals of a figure that has none to say.
var wholeRE = regexp.MustCompile(`\.0+(\D|$)`)

// valueNow is a value as it was last read: a state by its word.
func (u *ui) valueNow(v *watchedValue) string {
	switch {
	case v.last == nil || v.last.absent():
		return "—"
	case v.last.err != "":
		return u.whyNot(v.last.why())
	case v.states != nil:
		word, _ := stateOf(v.last, *v.states)
		return u.word(word)
	}
	f := v.figure()
	if f == nil {
		return "—" // a rate takes two readings
	}
	if v.unit == "" && !v.rate() {
		if word := u.wordOf(v.reading, *f); word != "" {
			return word
		}
	}
	return u.writesOf(v)(*f)
}

// wordOf is what the loaded MIBs call a value of an enumeration, "" for a figure.
func (u *ui) wordOf(oid string, value float64) string {
	n := u.mib.byOID[strings.TrimSuffix(oid, ".0")]
	for at := oid; n == nil; {
		i := strings.LastIndexByte(at, '.')
		if i < 0 || strings.Count(oid[i:], ".") > 6 {
			return ""
		}
		at = at[:i]
		n = u.mib.byOID[at]
	}
	for word, is := range n.EnumValues {
		if float64(is) == value {
			return word
		}
	}
	return ""
}

// limitText is the limit a value is past, the worse of the two when it is past both.
func (u *ui) limitText(v *watchedValue) string {
	if v.last == nil || v.last.value == nil {
		return ""
	}
	at, l := *v.last.value, v.limits
	switch {
	case l.Max != nil && at > *l.Max:
		return u.writesLimit(v)(*l.Max)
	case l.Min != nil && at < *l.Min:
		return u.writesLimit(v)(*l.Min)
	case l.WarnMax != nil && at > *l.WarnMax:
		return u.writesLimit(v)(*l.WarnMax)
	case l.WarnMin != nil && at < *l.WarnMin:
		return u.writesLimit(v)(*l.WarnMin)
	}
	return ""
}

// wrongStates are those of a state that a band says are wrong, by value: named, or told
// by the bounds they are out of.
func wrongStates(b *storage.Thresholds, w *preset.Widget) []string {
	if b == nil || w == nil {
		return nil
	}
	var out []string
	for value := range w.Labels {
		n, err := strconv.ParseFloat(value, 64)
		if _, named := b.Is[value]; named || err == nil && (b.Min != nil && n < *b.Min || b.Max != nil && n > *b.Max) {
			out = append(out, value)
		}
	}
	slices.SortFunc(out, kit.NaturalCompare)
	return out
}

// partSays is a part in a few words, by what tells the most of it: "Gi1/0/24 at 94 % of
// its speed for 12 min".
func (u *ui) partSays(p *watchedPart, now time.Time) string {
	v := p.head
	if v == nil {
		return u.anon.shownText(p.name)
	}
	name, value := u.anon.shownText(p.name), u.valueNow(v)
	var said string
	switch {
	case v.last != nil && v.last.failed():
		said = u.tr.T("native.watch.say.failed", "name", name, "why", value)
	case v.place.Quantity == watch.InUse || v.place.Quantity == watch.OutUse:
		said = u.tr.T("native.watch.say.use", "name", name, "value", value)
	case v.place.Quantity == watch.Used && p.family == watch.Disk:
		said = u.tr.T("native.watch.say.full", "name", name, "value", value)
	case v.states == nil && strings.HasSuffix(value, "%") && (v.place.Quantity == watch.Load || v.place.Quantity == watch.Used || u.shownOwn(p, v) == ""):
		said = u.tr.T("native.watch.say.at", "name", name, "value", value)
	default:
		if own := u.shownOwn(p, v); own != "" {
			name += ", " + own
		}
		said = u.tr.T("native.watch.say.is", "name", name, "value", value)
	}
	switch {
	case !v.raised.IsZero():
		return u.tr.T("native.watch.say.for", "what", said, "time", lengthShort(max(now.Sub(v.raised), time.Second)))
	case v.states == nil && v.cond == watch.Attention && u.limitText(v) != "":
		return u.tr.T("native.watch.say.limit", "what", said, "limit", u.limitText(v))
	}
	return said
}

// shownOwn is what a value is called beside its part, "" when the part's name says it.
func (u *ui) shownOwn(p *watchedPart, v *watchedValue) string {
	name := v.own
	if key := quantityWords[v.place.Quantity]; key != "" {
		name = u.tr.T(key)
	}
	if name == p.name || len(p.values) == 1 && p.row == "" {
		return ""
	}
	return u.anon.shownText(name)
}

// deviceLine is a device's line: what is wrong with it, or what is nearest its limit.
func (u *ui) deviceLine(d *watchedDevice, now time.Time) string {
	switch {
	case d.held != "":
		return u.tr.T("native.versions.held", "version", "SNMP"+d.held)
	case d.cond == watch.Silent:
		return u.tr.T("native.watch.say.silent", "time", lengthShort(max(now.Sub(d.since), time.Second)))
	case d.why != "" && d.at.IsZero() && d.cond == watch.Attention:
		return u.whyNot(d.why)
	case d.worst != nil:
		return u.partSays(d.worst, now)
	case d.cond == watch.Unread:
		return u.tr.T("native.watch.say.unread")
	}
	took := u.tr.T("native.watch.say.lessMs")
	if ms := d.took.Milliseconds(); ms > 0 {
		took = durationText(ms)
	}
	return u.tr.T("native.watch.say.answers", "time", took)
}

// watchesWhat is what is watched of a device: "52 ports · processor · memory".
func (u *ui) watchesWhat(d *watchedDevice) string {
	families, count := d.families()
	words := make([]string, len(families))
	for i, f := range families {
		words[i] = u.tr.T(familyCounts[f], "count", count[f])
	}
	return strings.Join(words, " · ")
}

// readAgo is when something was last read.
func (u *ui) readAgo(at, now time.Time) string {
	if at.IsZero() {
		return "—"
	}
	return u.tr.T("native.watch.ago", "time", lengthShort(max(now.Sub(at), time.Second)))
}

// condsSay counts the conditions of several devices, less those a line of their own says.
func (u *ui) condsSay(devices []*watchedDevice, most watch.Condition) string {
	var of [watch.Silent + 1]int
	for _, d := range devices {
		of[d.cond]++
	}
	var words []string
	for _, cond := range conditions {
		if of[cond] > 0 && cond <= most {
			words = append(words, u.tr.T(condCounts[cond], "count", of[cond]))
		}
	}
	return strings.Join(words, " · ")
}

// modelsOf are the names of the models a device follows.
func (u *ui) modelsOf(d *watchedDevice) (names []string) {
	for _, s := range d.sessions {
		if s.Drawn() {
			names = append(names, u.sessionModel(s))
		}
	}
	return names
}

func (u *ui) sessionModel(s *storage.Session) string {
	return u.presetNamed(s.Preset.File, cmp.Or(s.Preset.Name, s.Name))
}
