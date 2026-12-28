// Package preset defines what a dashboard preset is, and refuses one that is
// not.
//
// A preset is a file somebody else wrote. It is bound to a target when the
// target is added, and it says three things: WHAT TO POLL, HOW OFTEN, and HOW
// TO SHOW IT. That first one is why this package exists at all — a preset makes
// this application emit SNMP traffic to the operator's own equipment, at OIDs
// the preset chose.
//
// The shape of the answer is not new here. pkg/notify/template.go faced the
// same question for message templates and answered it with a FROZEN VOCABULARY
// rather than a language: a fixed set of names that can be listed, validated at
// save, and cannot reach a field nobody chose to expose. This follows that
// precedent deliberately. A preset picks a widget KIND from a list this package
// owns; it cannot describe one.
//
// What this package does NOT do, on purpose:
//
//   - It does not cap the work a preset asks for as a policy. Sixty OIDs
//     against a chassis on the same switch cost less than five over a satellite
//     link, so the OID count does not predict the cost and a limit drawn on it
//     would refuse legitimate presets while admitting expensive ones. The
//     guardrail is the MEASURED cycle time, which lives with the scheduler.
//     The bound below is a sanity check against a malformed file, set where no
//     real preset will ever meet it.
//   - It does not resolve OID names. A preset carries numeric OIDs, because a
//     numeric OID can be checked for what it is without consulting the MIB
//     tree, which would make what a preset polls depend on which MIBs happen
//     to be loaded.
package preset

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"SnmpLens/pkg/calc"
)

// FormatVersion is the shape this package writes and understands.
//
// Carried in the file so a preset written today can be recognised — and
// refused with a sentence rather than a parse error — by a version that has
// moved on.
//
// 2 adds computed values (calcs.go) and the kinds after the first six, and a
// preset with none stays at 1: what it needs is what a version that knows only
// 1 can do. 3 adds what a model of a kind of device says: which rows it takes,
// the several ways a figure may be given, and one value made of many rows
// (fit.go).
const FormatVersion = 3

// Bounds. These are sanity checks against a malformed or hostile file, not the
// cost guardrail: see the package comment.
const (
	// MaxOIDsPerPreset is what a preset may poll: past any real dashboard,
	// which is tens of OIDs, but for what a computed value reads. The share of
	// a port's packets in error is worked out from eight counters, and a stack
	// has four hundred ports.
	MaxOIDsPerPreset = 5000
	// MaxWidgets bounds the panel, and the render loop that draws it.
	MaxWidgets = 40
	// MinIntervalSec floors the declared cadence, and it is a POLICY rather
	// than a restatement of something downstream. The scheduler's own floor is
	// minInterval = 250 ms (pkg/monitor/scheduler.go), which exists to stop a
	// corrupt row spinning a goroutine; this one is the only real cap on how
	// much traffic a file somebody else wrote can make this application emit.
	MinIntervalSec = 5
	// MaxIntervalSec is a day: past that, a dashboard is a report.
	MaxIntervalSec = 86400
	// MaxTextLen caps author-supplied LABELS: the preset's name, a widget
	// title, a unit, a state's word. Each of those lands in a panel, and one
	// the length of a novel is a layout attack whatever the intent.
	MaxTextLen = 120
	// MaxDescriptionLen caps the one field that is PROSE rather than a label.
	//
	// It exists because 120 was applied to it and should not have been: the
	// reasoning above is about a title in a panel, and a description is a
	// paragraph in the library's detail view, where explaining that the
	// storage indexes are per device takes more than a dozen words. Every
	// example preset that ships was refused by the label bound before this
	// existed, which is the clearest possible evidence that the bound was
	// being asked to do two jobs.
	//
	// The control-character rule is unchanged and applies to both: that half is
	// about what travels into a log line and a syslog collector, not layout.
	MaxDescriptionLen = 600
	// MaxBodyLen caps a text widget's: a page of instructions, not a manual.
	MaxBodyLen = 4000
)

// Widget kinds. This IS the vocabulary: a preset chooses from here and cannot
// describe a widget of its own.
const (
	// KindValue shows the latest reading, formatted for its type.
	KindValue = "value"
	// KindRate shows a counter's per-second rate, corrected for wraps.
	KindRate = "rate"
	// KindChart plots readings over time.
	KindChart = "chart"
	// KindStatus shows one reading as a state, mapped through the widget's own
	// labels — ifOperStatus 1 as "up" rather than as 1.
	KindStatus = "status"
	// KindGrid shows one cell per OID, all sharing the widget's label map:
	// the port panel of a switch, where forty-eight readings are one thing to
	// look at rather than forty-eight things.
	KindGrid = "grid"
	// KindMap draws a picture whose parts are readings — a rack elevation, a
	// site plan — from a frozen shape vocabulary over an optional background
	// the OPERATOR supplies. See map.go, and in particular why it is not SVG.
	KindMap = "map"
	// KindGauge shows a reading between two ends, with its levels.
	KindGauge = "gauge"
	// KindRanking shows the highest of many readings, or the lowest: the ten
	// busiest ports.
	KindRanking = "ranking"
	// KindTable shows a line per instance and a column per object. See
	// table.go, and in particular why it is no walk.
	KindTable = "table"
	// KindTimeline shows a state over time: when a port went down.
	KindTimeline = "timeline"
	// KindAvailability shows how much of the time a reading answered and was
	// not in a bad state.
	KindAvailability = "availability"
	// KindEvents shows the device's latest events and traps, from the journal.
	KindEvents = "events"
	// KindText is words: a note, or with a title alone a heading over what
	// comes under it.
	KindText = "text"
)

// WidgetDoc describes one kind for the settings UI.
//
// Description and Unit are i18n KEY SUFFIXES, not prose — the UI looks up
// preset.widget.<name>. Keeping the English out of Go is what stops the
// vocabulary from being the one part of the application that never translates,
// which is the same reason notify.VariableDoc does it.
type WidgetDoc struct {
	Kind        string `json:"kind"`
	Description string `json:"description"`
	// MaxOIDs is how many readings this kind can show. A value tile shows one;
	// a chart shows several. Zero means it shows none.
	MaxOIDs int `json:"maxOids"`
	// since is the format version the kind came with, 0 for the first.
	since int
}

var widgetKinds = []WidgetDoc{
	{Kind: KindValue, MaxOIDs: 1},
	{Kind: KindRate, MaxOIDs: 1},
	{Kind: KindStatus, MaxOIDs: 1},
	{Kind: KindChart, MaxOIDs: 8},
	{Kind: KindGrid, MaxOIDs: maxRows},
	// The same bound as a grid: a map is a wall of readings that happens to be
	// arranged by hand rather than in rows.
	{Kind: KindMap, MaxOIDs: 96},
	{Kind: KindGauge, MaxOIDs: 16, since: 2},
	{Kind: KindRanking, MaxOIDs: maxRows, since: 2},
	{Kind: KindTable, MaxOIDs: maxTableCells, since: 2},
	{Kind: KindTimeline, MaxOIDs: 64, since: 2},
	{Kind: KindAvailability, MaxOIDs: 64, since: 2},
	{Kind: KindEvents, since: 2},
	{Kind: KindText, since: 2},
}

// kindTakesLabels: a label map turns a number into a state, so it belongs to
// the kinds that show a state and nowhere else. On any other kind it is a
// sign the author expected something this vocabulary does not do, and silence
// would leave them wondering why nothing happened. A table's are its columns'.
func kindTakesLabels(kind string) bool {
	switch kind {
	case KindStatus, KindGrid, KindMap, KindTimeline, KindAvailability:
		return true
	}
	return false
}

// TakesReadings reports whether a kind shows readings at all: the journal's
// events and a text ask nothing of the device.
func TakesReadings(kind string) bool { return kind != KindEvents && kind != KindText }

// WidgetKinds serves the vocabulary to the UI.
//
// Generated from Go rather than mirrored in JavaScript: a hand-copied list is a
// list that drifts, and the first symptom would be a kind the editor offers and
// the validator rejects.
func WidgetKinds() []WidgetDoc {
	out := make([]WidgetDoc, len(widgetKinds))
	copy(out, widgetKinds)
	for i := range out {
		out[i].Description = "preset.widget." + out[i].Kind
	}
	return out
}

func widgetDoc(kind string) (WidgetDoc, bool) {
	for _, w := range widgetKinds {
		if w.Kind == kind {
			return w, true
		}
	}
	return WidgetDoc{}, false
}

// Preset is one dashboard description.
type Preset struct {
	FormatVersion int    `json:"formatVersion"`
	Name          string `json:"name"`
	Author        string `json:"author,omitempty"`
	Description   string `json:"description,omitempty"`

	// Match says which devices this preset is FOR. It is advice to the person
	// binding it, never an automatic action: binding happens when a target is
	// added, by someone who chose this file.
	Match Match `json:"match,omitzero"`

	// IntervalSec is the cadence the preset asks for, and it is REQUIRED.
	//
	// Declared rather than inferred because the cost has to be arithmetic
	// before the first poll: the person binding this is told how many requests
	// an hour it will make, and that number cannot be computed from a file
	// that does not say how often.
	IntervalSec int `json:"intervalSec"`

	Widgets []Widget `json:"widgets"`
}

// Match is how a preset says what it is for.
type Match struct {
	// SysObjectIDPrefix matches the device's sysObjectID. A prefix, because a
	// vendor's enterprise arc identifies the family and the full value
	// identifies the model.
	SysObjectIDPrefix []string `json:"sysObjectIdPrefix,omitempty"`
	// Vendor is free text for the person reading the list.
	Vendor string `json:"vendor,omitempty"`
	// Answers are objects the device must have, or columns with a row, and Kinds what
	// it must say it is, one of them. See Fit.
	Answers []string `json:"answers,omitempty"`
	Kinds   []string `json:"kinds,omitempty"`
	// Addition says that it goes beside a device's own model, and is not the one to
	// give it.
	Addition bool `json:"addition,omitempty"`
}

// Widget is one tile.
type Widget struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// OIDs are its readings, and Calcs the values computed from others. A
	// widget has either, or both.
	OIDs  []string `json:"oids,omitempty"`
	Calcs []Calc   `json:"calcs,omitempty"`
	// Columns and Rows are a table's, in their place. The rows are written by
	// hand, or by the discovery.
	Columns []Column   `json:"columns,omitempty"`
	Rows    []Instance `json:"rows,omitempty"`
	// Text is a text widget's, in the Markdown a release's notes are read in.
	Text string `json:"text,omitempty"`
	// Unit is an i18n key suffix when it names one this application knows, and
	// is otherwise shown as written.
	Unit string `json:"unit,omitempty"`
	// Labels maps an integer reading to a name, for the kinds that show a
	// state. Nothing else reads it.
	Labels map[string]string `json:"labels,omitempty"`
	// States are the colours of those states: good, warn, bad or none. One
	// absent is read off its word, which only knows English ones.
	States map[string]string `json:"states,omitempty"`
	// Discover says where this widget's instances come from, instead of
	// listing them. See discover.go: the walk happens ONCE, at bind time, and
	// what is stored afterwards is a plain widget.
	Discover *Discover `json:"discover,omitempty"`
	// OIDLabels names each discovered OID with what the walk found — the port's
	// own name rather than its index. Written by expansion, never by an author:
	// a hand-written preset titles its own widgets.
	OIDLabels map[string]string `json:"oidLabels,omitempty"`
	// From is what its readings were made of. Written by expansion too, and
	// never read from a file: see bound.go.
	From *From `json:"from,omitempty"`
	// Variant is one way among several of showing the same thing: of the widgets with
	// one name here, the first the device answers is kept, and none when it answers
	// none. A processor is read somewhere else on every make. See fit.go.
	Variant string `json:"variant,omitempty"`
	// Part is its number on a dashboard of several devices, where every
	// device's session holds the widgets it is in: one number is one widget.
	// The binding's to say, as From is.
	Part int `json:"part,omitempty"`
	// Absent stands for a widget of such a dashboard in the list of a device
	// that is not in it, while they are side by side. It is never written.
	Absent bool `json:"-"`
	// Threshold is the band this widget's readings should stay inside. It is
	// materialised into the session's own threshold map at bind time and read
	// by the ordinary evaluator; see threshold.go for what it can and cannot
	// be put on.
	Threshold *Threshold `json:"threshold,omitempty"`
	// Map is the drawing a map widget shows. Only a map widget may carry one,
	// and every map widget must. See map.go.
	Map *Map `json:"map,omitempty"`
	// Layout is where this widget goes on the twelve-column grid. Optional and
	// per widget: a preset that places nothing keeps the reflowing list of
	// cards, and one that places some widgets lets the browser find room for
	// the rest. See layout.go.
	Layout *Layout `json:"layout,omitempty"`
	// View is how it is drawn: the size, the period, the style. See view.go.
	View *View `json:"view,omitempty"`
}

// Error is one reason a preset was refused.
//
// Field is the path to what is wrong (`widgets[2].oids[0]`) so the UI can point
// at it, and Message is an i18n key suffix with its arguments, for the same
// reason WidgetDoc.Description is.
type Error struct {
	Field   string            `json:"field"`
	Message string            `json:"message"`
	Args    map[string]string `json:"args,omitempty"`
}

func (e Error) Error() string { return e.Field + ": " + e.Message }

func errf(field, msg string, args map[string]string) Error {
	return Error{Field: field, Message: "preset.err." + msg, Args: args}
}

// numericOID is a dotted decimal OID, optionally leading with a dot.
//
// Deliberately not a name: see the package comment. Also deliberately not
// permissive about what follows — an OID with a trailing dot or a doubled
// separator is a typo that would otherwise reach gosnmp and fail somewhere far
// from the file that caused it.
var numericOID = regexp.MustCompile(`^\.?\d+(\.\d+)+$`)

// maxOIDDepth and maxSubIdentifier are what an OID can BE on the wire.
//
// The regexp above says the shape; these say the range. gosnmp marshals a
// sub-identifier as a uint32 and an object identifier is at most 128 of them
// (RFC 2578 7.1.3), so a value past either is not a large OID — it is not an
// OID, and refusing it here is the difference between a message naming the
// file and a failure somewhere inside the encoder.
const (
	maxOIDDepth      = 128
	maxSubIdentifier = 4294967295
)

// checkOID validates one OID string completely.
func checkOID(field, oid string) []Error {
	if !numericOID.MatchString(oid) {
		return []Error{errf(field, "notAnOid", map[string]string{"value": clip(oid)})}
	}
	arcs := strings.Split(strings.TrimPrefix(oid, "."), ".")
	if len(arcs) > maxOIDDepth {
		return []Error{errf(field, "oidTooDeep", map[string]string{
			"found": fmt.Sprint(len(arcs)), "max": fmt.Sprint(maxOIDDepth),
		})}
	}
	for _, a := range arcs {
		// Parsed rather than compared as a string: "0000000000004" is four.
		n, err := strconv.ParseUint(a, 10, 64)
		if err != nil || n > maxSubIdentifier {
			return []Error{errf(field, "oidOutOfRange", map[string]string{"value": clip(oid)})}
		}
	}
	// The root has three children and always did: ccitt, iso, joint-iso-ccitt.
	if arcs[0] != "0" && arcs[0] != "1" && arcs[0] != "2" {
		return []Error{errf(field, "notAnOid", map[string]string{"value": clip(oid)})}
	}
	return nil
}

// Validate checks a preset completely and returns every problem, not the first.
//
// Everything, because a preset is edited in a text editor by someone who is not
// looking at this code: reporting one error per attempt turns a five-minute fix
// into five round trips.
func Validate(p Preset) []Error {
	var errs []Error

	if p.FormatVersion < 1 {
		// Below one, not equal to zero: a negative version fell through both
		// branches and was accepted as though it had been read.
		errs = append(errs, errf("formatVersion", "missing", nil))
	} else if p.FormatVersion > FormatVersion {
		errs = append(errs, errf("formatVersion", "tooNew", map[string]string{
			"found": fmt.Sprint(p.FormatVersion), "supported": fmt.Sprint(FormatVersion),
		}))
	}

	if strings.TrimSpace(p.Name) == "" {
		errs = append(errs, errf("name", "missing", nil))
	}
	errs = append(errs, checkText("name", p.Name)...)
	errs = append(errs, checkText("author", p.Author)...)
	errs = append(errs, checkProse("description", p.Description)...)
	errs = append(errs, checkMatch(p.Match)...)

	if p.IntervalSec == 0 {
		// Not defaulted. A preset that does not say how often it polls cannot
		// have its cost stated before it runs, which is the whole point of
		// naming the cost at bind time.
		errs = append(errs, errf("intervalSec", "missing", nil))
	} else if p.IntervalSec < MinIntervalSec || p.IntervalSec > MaxIntervalSec {
		errs = append(errs, errf("intervalSec", "outOfRange", map[string]string{
			"min": fmt.Sprint(MinIntervalSec), "max": fmt.Sprint(MaxIntervalSec),
		}))
	}

	if len(p.Widgets) == 0 {
		errs = append(errs, errf("widgets", "empty", nil))
	}
	if len(p.Widgets) > MaxWidgets {
		errs = append(errs, errf("widgets", "tooMany", map[string]string{
			"found": fmt.Sprint(len(p.Widgets)), "max": fmt.Sprint(MaxWidgets),
		}))
	}

	for i, w := range p.Widgets {
		at := fmt.Sprintf("widgets[%d]", i)
		errs = append(errs, checkDrawn(at, w)...)

		doc, known := widgetDoc(w.Kind)
		shown := len(w.readings())
		switch {
		case !known || w.Kind == KindTable: // what it is, or its columns, is said
		case !TakesReadings(w.Kind) && shown > 0:
			errs = append(errs, errf(at+".oids", "readingsNotForKind", map[string]string{"kind": w.Kind}))
		case TakesReadings(w.Kind) && shown == 0:
			errs = append(errs, errf(at+".oids", "empty", nil))
		}
		if known && doc.MaxOIDs > 0 && shown > doc.MaxOIDs {
			errs = append(errs, errf(at+".oids", "tooManyForKind", map[string]string{
				"kind": w.Kind, "found": fmt.Sprint(shown), "max": fmt.Sprint(doc.MaxOIDs),
			}))
		}
		for j, oid := range w.OIDs {
			// A template is checked as the OID it becomes: substituting a
			// single instance keeps every other rule — the arcs, the depth,
			// the root — while allowing the one thing that is not a digit.
			probe := strings.ReplaceAll(oid, InstancePlaceholder, "1")
			errs = append(errs, checkOID(fmt.Sprintf("%s.oids[%d]", at, j), probe)...)
		}
		errs = append(errs, checkCalcs(at, w)...)
		errs = append(errs, checkLines(at, w)...)
		errs = append(errs, checkDiscovery(at, w)...)
		errs = append(errs, checkFit(at, w)...)
		if doc.since > p.FormatVersion && p.FormatVersion >= 1 {
			errs = append(errs, errf("formatVersion", "kindNeedsVersion", map[string]string{"kind": w.Kind, "needed": fmt.Sprint(doc.since)}))
		}
	}
	if len(p.Widgets) > 0 && !slices.ContainsFunc(p.Widgets, func(w Widget) bool { return TakesReadings(w.Kind) }) {
		errs = append(errs, errf("widgets", "readsNothing", nil))
	}

	// After the loop, because both of these are relationships BETWEEN widgets
	// rather than properties of either one.
	errs = append(errs, checkLayoutOverlaps(p.Widgets)...)
	errs = append(errs, checkThresholdConflicts(p.Widgets)...)

	if p.FormatVersion == 1 && slices.ContainsFunc(p.Widgets, func(w Widget) bool { return len(w.Calcs) > 0 }) {
		// A version that knows only 1 would accept the file and show nothing.
		errs = append(errs, errf("formatVersion", "calcsNeedVersion", map[string]string{"needed": "2"}))
	}

	if p.FormatVersion >= 1 && p.FormatVersion < 3 {
		for _, w := range p.Widgets {
			if name := w.newer(); name != "" {
				errs = append(errs, errf("formatVersion", "fieldNeedsVersion", map[string]string{"field": name, "needed": "3"}))
				break
			}
		}
	}

	// What is polled, once each. A discovering widget counts for its BOUND: the
	// limit has to hold after the walk, on equipment nobody has seen yet.
	if polled, _ := countPolled(p); polled > MaxOIDsPerPreset {
		errs = append(errs, errf("widgets", "tooManyOids", map[string]string{
			"found": fmt.Sprint(polled), "max": fmt.Sprint(MaxOIDsPerPreset),
		}))
	}

	return errs
}

// Cost is what binding this preset will do, in numbers that can be stated
// before anything is polled.
//
// Arithmetic, not a prediction: it says how much will be ASKED, never how long
// it will take. What it takes is measured once it runs, and that measurement is
// what the guardrail acts on — sixty OIDs against a chassis on the same switch
// cost less than five over a satellite link, so a number derived from the count
// alone would be a guess dressed as a fact.
type Cost struct {
	OIDs        int `json:"oids"`
	Widgets     int `json:"widgets"`
	IntervalSec int `json:"intervalSec"`
	// PollsPerDay and VarbindsPerDay are stated over a DAY, not an hour.
	//
	// Not a presentation choice: MaxIntervalSec is a day, so an hourly base is
	// integer-divided to ZERO for every cadence slower than 3600 s — a preset
	// polling twice a day reported "0 requests, 0 varbinds" on the one screen
	// whose job is to say what it will cost. A day is the coarsest cadence the
	// format admits, so the count is at least one for every valid preset.
	PollsPerDay int `json:"pollsPerDay"`
	// Discovered is how many of the OIDs counted above come from a BOUND rather
	// than from a list.
	//
	// When it is not zero, every figure here is an UPPER BOUND: a discovering
	// widget's real count is whatever the walk finds on the equipment, and that
	// is not knowable from the file. The screen showing this says so, because
	// "at most 3 072 values a day" and "3 072 values a day" are different
	// statements and only one of them is true here.
	Discovered int `json:"discovered"`
	// VarbindsPerDay is the honest measure of what the device is asked for:
	// one request carries every OID, so counting rounds alone understates what
	// the agent does work for.
	//
	// There is no REQUEST count here on purpose. How many requests a round
	// takes depends on the transport's chunk size, which is pkg/snmp's to know
	// and not this package's — a copy of it here is a copy that drifts.
	VarbindsPerDay int `json:"varbindsPerDay"`
	// Watched is how many readings carry a band, and Alerting how many of those
	// route an episode to the notification sinks.
	//
	// Alerting is the one figure here that is not about this machine: a preset
	// with it set will, on a breach, send mail or POST to a webhook the operator
	// configured. That is the file reaching outside, so it is stated before
	// binding beside the request count rather than discovered afterwards.
	Watched  int `json:"watched"`
	Alerting int `json:"alerting"`
}

// secondsPerDay is the base Estimate divides. Equal to MaxIntervalSec, and
// that is the point: the slowest cadence the format admits still counts one.
const secondsPerDay = 86400

// Estimate reports what one target bound to this preset will ask for.
func Estimate(p Preset) Cost {
	c := Cost{Widgets: len(p.Widgets), IntervalSec: p.IntervalSec}
	c.OIDs, c.Discovered = countPolled(p)

	// The watched set apart: a band and a reading are different things to
	// count once, since one widget may watch what another merely draws.
	watched, alerting := map[string]int{}, map[string]int{}
	for _, w := range dearest(p.Widgets) {
		for _, b := range w.bands() {
			key, n, _ := counted(w, b.reading)
			watched[key] = max(watched[key], n)
			if b.band.Alerts() {
				alerting[key] = max(alerting[key], n)
			}
		}
	}
	c.Watched, c.Alerting = sum(watched), sum(alerting)

	if c.IntervalSec <= 0 {
		return c
	}
	c.PollsPerDay = secondsPerDay / c.IntervalSec
	c.VarbindsPerDay = c.PollsPerDay * c.OIDs
	return c
}

// counted is what one reading of w is counted as: under which key, how many
// readings it stands for, and whether that is a bound rather than a count.
//
// A template stands for as many as the walk may find. Two widgets with the same
// one over the same column read the same rows, so it counts once: a grid of
// what comes in and one of what goes out both divide by the port's speed.
func counted(w Widget, reading string) (key string, n int, bound bool) {
	if !hasPlaceholder(reading) {
		return normaliseOID(reading), 1, false
	}
	walk := ""
	if w.Discover != nil {
		walk = normaliseOID(w.Discover.Walk)
		if w.Discover.Together && slices.ContainsFunc(w.Calcs, func(c Calc) bool { return c.Formula == reading }) {
			return walk + "|" + reading, 1, false
		}
	}
	return walk + "|" + normaliseOID(reading), discoverInstanceLimit(w), true
}

// countPolled is how many OIDs a round asks for, and how many of them are a
// bound: two widgets showing the same OID are polled once.
func countPolled(p Preset) (oids, discovered int) {
	fixed, bounds := map[string]int{}, map[string]int{}
	for _, w := range dearest(p.Widgets) {
		for _, oid := range w.polled() {
			key, n, bound := counted(w, oid)
			if bound {
				bounds[key] = max(bounds[key], n)
			} else {
				fixed[key] = 1
			}
		}
	}
	discovered = sum(bounds)
	return len(fixed) + discovered, discovered
}

func sum(of map[string]int) (n int) {
	for _, v := range of {
		n += v
	}
	return n
}

// PollOIDs is the deduplicated set of what the preset polls and shows, in a
// stable order so a bound preset polls the same way on every run. What only its
// computed values read is the session's to ask for (pkg/monitor), since it is
// neither shown nor stored.
func PollOIDs(p Preset) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, w := range p.Widgets {
		for _, oid := range w.OIDs {
			// A template is not an OID. Expand() runs before this at bind time,
			// so reaching one here means somebody polled an unexpanded preset —
			// and "1.3.6.1.2.1.2.2.1.8.{#}" on the wire is a failure far from
			// its cause.
			if hasPlaceholder(oid) || calc.IsKey(oid) {
				continue
			}
			key := normaliseOID(oid)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

// hasPlaceholder reports whether an OID is a discovery TEMPLATE rather than an
// address. One rule, because three places ask: validation substitutes an
// instance before checking it, PollOIDs refuses to put one on the wire, and a
// threshold cannot be keyed by an OID that does not exist yet.
func hasPlaceholder(oid string) bool { return strings.Contains(oid, InstancePlaceholder) }

// normaliseOID is the form an OID is keyed and polled by. ".1.3.6.1" and
// "1.3.6.1" are the same reading, and a map keyed by the raw string would hold
// two entries for it — so the leading dot comes off once, here.
func normaliseOID(oid string) string { return strings.TrimPrefix(oid, ".") }

// checkText bounds a LABEL. checkProse bounds the one field that is a
// paragraph; both refuse control characters, which is the half that is about
// what travels rather than what fits.
func checkText(field, s string) []Error { return checkBounded(field, s, MaxTextLen) }

func checkProse(field, s string) []Error { return checkBounded(field, s, MaxDescriptionLen) }

// checkBody bounds a text widget's, the one field that has lines.
func checkBody(at string, w Widget) []Error {
	if w.Kind != KindText {
		if w.Text != "" {
			return []Error{errf(at+".text", "textOnlyForText", map[string]string{"kind": clip(w.Kind)})}
		}
		return nil
	}
	if strings.TrimSpace(w.Title) == "" && strings.TrimSpace(w.Text) == "" {
		return []Error{errf(at+".text", "missing", nil)}
	}
	return checkBounded(at+".text", strings.NewReplacer("\r\n", " ", "\n", " ", "\t", " ").Replace(w.Text), MaxBodyLen)
}

func checkBounded(field, s string, max int) []Error {
	if s == "" {
		return nil
	}
	var errs []Error
	// Runes, not bytes. MaxTextLen is about LAYOUT, which is a property of what
	// is displayed — and this application ships a zh locale, where a
	// forty-character title is a hundred and twenty bytes and would be refused
	// for being too long to fit in a panel it fits in comfortably.
	if n := utf8.RuneCountInString(s); n > max {
		errs = append(errs, errf(field, "tooLong", map[string]string{
			"found": fmt.Sprint(n), "max": fmt.Sprint(max),
		}))
	}
	// A control character in a title reaches a panel, a log line and — through
	// the event journal — a syslog collector. pkg/notify escapes them on the
	// way out; refusing them on the way IN means they never travel.
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			errs = append(errs, errf(field, "controlCharacter", nil))
			break
		}
	}
	return errs
}

// clip shortens a value for an error message, on a RUNE boundary.
//
// Slicing bytes splits a multi-byte rune, and the result travels: Error.Args
// crosses the bridge as JSON, where encoding/json rewrites the broken tail to
// U+FFFD — so the message naming the offending value would misquote it.
func clip(s string) string {
	const max = 40
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i] + "…"
		}
		n++
	}
	return s
}
