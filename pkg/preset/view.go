package preset

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// How a widget is drawn, beside what it draws.
//
// A frozen vocabulary, for the reason the widget kinds are one: a preset is a
// file somebody else wrote, and it PICKS from what this package lists. None of
// it changes what is polled, so a session's widgets can be set again while it
// runs, and a version that does not know an option draws the widget without it.

// Sizes of a widget's figure, cells or chart.
const (
	SizeSmall  = "small"
	SizeNormal = "normal"
	SizeLarge  = "large"
)

// Styles of a chart. Absent is an area, which is what every chart was.
const (
	StyleArea = "area"
	StyleLine = "line"
	StyleBars = "bars"
)

// Orders of a widget's cells or lines. Absent is the device's own, and the
// highest first for a ranking.
const (
	SortName    = "name"
	SortWorst   = "worst"
	SortHighest = "highest"
	SortLowest  = "lowest"
)

// Shapes of a gauge. Absent is an arc.
const (
	GaugeArc = "arc"
	GaugeBar = "bar"
)

// What a ranking is made by, beside the statistics: absent is the latest
// reading.
const ByLast = "last"

// What of the journal an events widget keeps. Absent is all of it.
const (
	OnlyTraps     = "traps"
	OnlyIncidents = "incidents"
)

// Statistics shown beside a figure.
const (
	StatAvg = "avg"
	StatMin = "min"
	StatMax = "max"
	StatP95 = "p95"
)

// Colours a state can be given.
const (
	StateGood = "good"
	StateWarn = "warn"
	StateBad  = "bad"
	StateNone = "none"
)

const (
	// MinPeriodSec and MaxPeriodSec bound what a chart shows. Thirty days is
	// what a session keeps unless the settings say more.
	MinPeriodSec = 300
	MaxPeriodSec = 30 * 86400
	// MaxDecimals is past what any reading means.
	MaxDecimals = 6
	// PaletteSize is how many colours a chart has for its curves, and
	// MaxWidgetSeries how many curves: the same eight.
	PaletteSize = 8
	// MaxTop is how many lines a widget may be told to keep to.
	MaxTop = 100
	// dayLong is what a state is looked back over when nothing says: an hour
	// of a port that went down last night shows nothing.
	dayLong = 86400
)

// ViewWords is the vocabulary of the options that are words, in the order an
// interface offers them.
func ViewWords() map[string][]string {
	return map[string][]string{
		"size":  {SizeSmall, SizeNormal, SizeLarge},
		"style": {StyleArea, StyleLine, StyleBars},
		"sort":  {SortName, SortWorst, SortHighest, SortLowest},
		"shape": {GaugeArc, GaugeBar},
		"by":    {ByLast, StatAvg, StatMax, StatP95},
		"only":  {OnlyTraps, OnlyIncidents},
		"stats": {StatAvg, StatMin, StatMax, StatP95},
		"state": {StateGood, StateWarn, StateBad, StateNone},
	}
}

// SortsOf are the orders a kind can be put in: a ranking by name is no ranking,
// and a table is of many things, none of which is its highest.
func SortsOf(kind string) []string {
	switch kind {
	case KindRanking:
		return []string{SortHighest, SortLowest}
	case KindTable, KindTimeline, KindAvailability:
		return []string{SortName, SortWorst}
	case KindStatus, KindGrid:
		return ViewWords()["sort"]
	}
	return nil
}

// View is the options of one widget. The zero value draws it as it was before
// there were any.
type View struct {
	Size string `json:"size,omitempty"`
	// PeriodSec is what a chart shows, and what an average, a lowest and a
	// highest are of. Absent, Period works one out from the cadence.
	PeriodSec int `json:"periodSec,omitempty"`

	Style   string `json:"style,omitempty"`
	Stacked bool   `json:"stacked,omitempty"`
	Log     bool   `json:"log,omitempty"`
	// FromZero and Legend are on unless a preset says otherwise.
	FromZero *bool `json:"fromZero,omitempty"`
	Legend   *bool `json:"legend,omitempty"`
	// Colours are the places in the palette, from 1, of the widget's readings
	// in their order; a missing one, or 0, is the reading's own place.
	Colours []int `json:"colours,omitempty"`

	Decimals *int `json:"decimals,omitempty"`
	Spark    bool `json:"spark,omitempty"`
	Trend    bool `json:"trend,omitempty"`
	// Stats are shown beside the latest figure. Absent, a rate shows its
	// average and its highest and a value nothing; an empty list is nothing.
	Stats *[]string `json:"stats,omitempty"`

	Sort string `json:"sort,omitempty"`
	// Problems keeps the cells that are not well: a wall of ninety ports where
	// two are down shows two.
	Problems bool `json:"problems,omitempty"`

	// Shape, Min and Max are a gauge's: what it looks like and its ends, 0 and
	// 100 for a percentage unless said.
	Shape string   `json:"shape,omitempty"`
	Min   *float64 `json:"min,omitempty"`
	Max   *float64 `json:"max,omitempty"`
	// Top is how many lines are kept: ten of a ranking and of the events unless
	// said, and all of a table's.
	Top int `json:"top,omitempty"`
	// By is what a ranking is made by: the latest reading, or its average, its
	// highest or its 95th percentile over the period.
	By string `json:"by,omitempty"`
	// Goal is the availability to hold, in percent: under it the figure is
	// coloured.
	Goal *float64 `json:"goal,omitempty"`
	// Only keeps the traps, or the readings out of bounds and the devices that
	// stopped answering.
	Only string `json:"only,omitempty"`
}

// viewOf is a widget's options, the zero value when it has none.
func (w Widget) viewOf() View {
	if w.View == nil {
		return View{}
	}
	return *w.View
}

// Drawn is a widget's options with what is absent filled in.
func (w Widget) Drawn() View {
	v := w.viewOf()
	if v.Size == "" {
		v.Size = SizeNormal
	}
	if v.Style == "" {
		v.Style = StyleArea
	}
	yes := true
	if v.FromZero == nil {
		v.FromZero = &yes
	}
	if v.Legend == nil {
		v.Legend = &yes
	}
	if v.Stats == nil {
		stats := []string{}
		if w.Kind == KindRate {
			stats = []string{StatAvg, StatMax}
		}
		v.Stats = &stats
	}
	if v.Shape == "" {
		v.Shape = GaugeArc
	}
	if v.By == "" {
		v.By = ByLast
	}
	if v.Sort == "" && w.Kind == KindRanking {
		v.Sort = SortHighest
	}
	if v.Top == 0 && (w.Kind == KindRanking || w.Kind == KindEvents) {
		v.Top = 10
	}
	return v
}

// Period is what the widget shows, in seconds, for a session read every
// intervalSec: what the preset says, else sixty readings and five minutes at
// least. Five minutes whatever the cadence was five points for a session read
// every minute.
func (w Widget) Period(intervalSec int) int {
	if v := w.viewOf(); v.PeriodSec > 0 {
		return v.PeriodSec
	}
	if w.Kind == KindTimeline || w.Kind == KindAvailability {
		return dayLong
	}
	return min(max(MinPeriodSec, 60*intervalSec), MaxPeriodSec)
}

// viewFields says which kinds have a use for each option, in the order they
// are reported.
var viewFields = []struct {
	name  string
	set   func(View) bool
	kinds []string
}{
	{"size", func(v View) bool { return v.Size != "" }, []string{KindValue, KindRate, KindStatus, KindGrid, KindChart,
		KindGauge, KindRanking, KindTable, KindTimeline, KindAvailability, KindEvents, KindText}},
	{"periodSec", func(v View) bool { return v.PeriodSec != 0 }, []string{KindChart, KindValue, KindRate, KindRanking, KindTimeline, KindAvailability}},
	{"style", func(v View) bool { return v.Style != "" }, []string{KindChart}},
	{"stacked", func(v View) bool { return v.Stacked }, []string{KindChart}},
	{"log", func(v View) bool { return v.Log }, []string{KindChart}},
	{"fromZero", func(v View) bool { return v.FromZero != nil }, []string{KindChart}},
	{"legend", func(v View) bool { return v.Legend != nil }, []string{KindChart}},
	{"colours", func(v View) bool { return len(v.Colours) > 0 }, []string{KindChart}},
	{"decimals", func(v View) bool { return v.Decimals != nil }, []string{KindValue, KindRate, KindChart, KindGrid, KindGauge, KindRanking, KindAvailability}},
	{"spark", func(v View) bool { return v.Spark }, []string{KindValue, KindRate}},
	{"trend", func(v View) bool { return v.Trend }, []string{KindValue, KindRate}},
	{"stats", func(v View) bool { return v.Stats != nil }, []string{KindValue, KindRate}},
	{"sort", func(v View) bool { return v.Sort != "" }, []string{KindStatus, KindGrid, KindRanking, KindTable, KindTimeline, KindAvailability}},
	{"problems", func(v View) bool { return v.Problems }, []string{KindStatus, KindGrid, KindTable, KindTimeline}},
	{"shape", func(v View) bool { return v.Shape != "" }, []string{KindGauge}},
	{"min", func(v View) bool { return v.Min != nil }, []string{KindGauge}},
	{"max", func(v View) bool { return v.Max != nil }, []string{KindGauge}},
	{"top", func(v View) bool { return v.Top != 0 }, []string{KindRanking, KindTable, KindEvents}},
	{"by", func(v View) bool { return v.By != "" }, []string{KindRanking}},
	{"goal", func(v View) bool { return v.Goal != nil }, []string{KindAvailability}},
	{"only", func(v View) bool { return v.Only != "" }, []string{KindEvents}},
}

// ViewTakes reports whether a kind has a use for an option, by its name in the
// file: what an interface offers is what a file may say.
func ViewTakes(kind, option string) bool {
	for _, f := range viewFields {
		if f.name == option {
			return slices.Contains(f.kinds, kind)
		}
	}
	return false
}

// TakesStates and TakesThreshold say as much of a widget's states and band.
func TakesStates(kind string) bool { return kindTakesLabels(kind) }
func TakesThreshold(kind string) bool {
	switch kind {
	case KindValue, KindChart, KindStatus, KindGrid, KindMap, KindGauge, KindRanking:
		return true
	}
	return false
}

// checkView validates a widget's options.
func checkView(at string, w Widget) []Error {
	if w.View == nil {
		return nil
	}
	v := *w.View
	var errs []Error
	if _, known := widgetDoc(w.Kind); known {
		for _, f := range viewFields {
			if f.set(v) && !slices.Contains(f.kinds, w.Kind) {
				errs = append(errs, errf(at+"."+f.name, "optionNotForKind", map[string]string{"option": f.name, "kind": clip(w.Kind)}))
			}
		}
	}
	words := ViewWords()
	word := func(field, list, value string) {
		if value != "" && !slices.Contains(words[list], value) {
			errs = append(errs, errf(at+"."+field, "unknownWord", map[string]string{"value": clip(value), "allowed": strings.Join(words[list], ", ")}))
		}
	}
	word("size", "size", v.Size)
	word("style", "style", v.Style)
	word("sort", "sort", v.Sort)
	word("shape", "shape", v.Shape)
	word("by", "by", v.By)
	word("only", "only", v.Only)
	if of := SortsOf(w.Kind); len(of) > 0 && slices.Contains(words["sort"], v.Sort) && !slices.Contains(of, v.Sort) {
		errs = append(errs, errf(at+".sort", "unknownWord", map[string]string{"value": v.Sort, "allowed": strings.Join(of, ", ")}))
	}
	rng := func(field string, n, lo, hi int) {
		if n < lo || n > hi {
			errs = append(errs, errf(at+"."+field, "outOfRange", map[string]string{"min": fmt.Sprint(lo), "max": fmt.Sprint(hi)}))
		}
	}
	if v.PeriodSec != 0 {
		rng("periodSec", v.PeriodSec, MinPeriodSec, MaxPeriodSec)
	}
	if v.Decimals != nil {
		rng("decimals", *v.Decimals, 0, MaxDecimals)
	}
	if v.Top != 0 {
		rng("top", v.Top, 1, MaxTop)
	}
	if v.Goal != nil && (*v.Goal < 0 || *v.Goal > 100) {
		errs = append(errs, errf(at+".goal", "outOfRange", map[string]string{"min": "0", "max": "100"}))
	}
	if v.Min != nil && v.Max != nil && *v.Min >= *v.Max {
		errs = append(errs, errf(at+".max", "scaleInverted", map[string]string{"min": trimFloat(*v.Min), "max": trimFloat(*v.Max)}))
	}
	if v.Stats != nil {
		for i, s := range *v.Stats {
			field := fmt.Sprintf("stats[%d]", i)
			if s == "" {
				s = "\"\""
			}
			word(field, "stats", s)
			if slices.Contains((*v.Stats)[:i], s) {
				errs = append(errs, errf(at+"."+field, "saidTwice", map[string]string{"value": clip(s)}))
			}
		}
	}
	if doc, known := widgetDoc(w.Kind); known && doc.MaxOIDs > 0 && len(v.Colours) > doc.MaxOIDs {
		errs = append(errs, errf(at+".colours", "tooManyForKind", map[string]string{
			"kind": w.Kind, "found": fmt.Sprint(len(v.Colours)), "max": fmt.Sprint(doc.MaxOIDs),
		}))
	}
	for i, c := range v.Colours {
		rng(fmt.Sprintf("colours[%d]", i), c, 0, PaletteSize)
	}
	if v.Stacked && v.Log {
		// Heights that are added up mean nothing on a scale of powers.
		errs = append(errs, errf(at+".stacked", "stackedOnLog", nil))
	}
	return errs
}

// checkStates validates the colours given to the states.
func checkStates(at string, w Widget) []Error {
	var errs []Error
	if len(w.States) > 0 && !kindTakesLabels(w.Kind) {
		errs = append(errs, errf(at, "labelsOnlyForStatus", map[string]string{"kind": clip(w.Kind)}))
	}
	return append(errs, checkStateMap(at, w.States)...)
}

func checkStateMap(at string, states map[string]string) []Error {
	var errs []Error
	for k, v := range states {
		if _, err := strconv.ParseInt(k, 10, 64); err != nil {
			errs = append(errs, errf(at, "labelKey", map[string]string{"key": clip(k)}))
			continue
		}
		if !slices.Contains(ViewWords()["state"], v) {
			errs = append(errs, errf(at+"."+k, "unknownWord", map[string]string{"value": clip(v), "allowed": strings.Join(ViewWords()["state"], ", ")}))
		}
	}
	return errs
}

// CheckDrawing validates what a widget already bound may be set to: everything
// but its readings, which the session holds and which are keys, where they are
// computed, rather than OIDs.
func CheckDrawing(widgets []Widget) []Error {
	var errs []Error
	if len(widgets) == 0 {
		errs = append(errs, errf("widgets", "empty", nil))
	}
	if len(widgets) > MaxWidgets {
		errs = append(errs, errf("widgets", "tooMany", map[string]string{
			"found": fmt.Sprint(len(widgets)), "max": fmt.Sprint(MaxWidgets),
		}))
	}
	for i, w := range widgets {
		errs = append(errs, checkDrawn(fmt.Sprintf("widgets[%d]", i), w)...)
	}
	errs = append(errs, checkLayoutOverlaps(widgets)...)
	return append(errs, checkThresholdConflicts(widgets)...)
}

// checkDrawn is one widget's half of CheckDrawing.
func checkDrawn(at string, w Widget) []Error {
	var errs []Error
	errs = append(errs, checkText(at+".title", w.Title)...)
	errs = append(errs, checkText(at+".unit", w.Unit)...)
	if _, known := widgetDoc(w.Kind); !known {
		errs = append(errs, errf(at+".kind", "unknownKind", map[string]string{"kind": clip(w.Kind)}))
	}
	errs = append(errs, checkLayout(at+".layout", w.Layout)...)
	errs = append(errs, checkThreshold(at+".threshold", w.Kind, w.Threshold, w.Labels)...)
	errs = append(errs, checkMap(at, w)...)
	errs = append(errs, checkColumns(at, w)...)
	errs = append(errs, checkBody(at, w)...)
	errs = append(errs, checkLabels(at, w)...)
	errs = append(errs, checkStates(at+".states", w)...)
	return append(errs, checkView(at+".view", w)...)
}

func checkLabels(at string, w Widget) []Error {
	var errs []Error
	if len(w.Labels) > 0 && !kindTakesLabels(w.Kind) {
		errs = append(errs, errf(at+".labels", "labelsOnlyForStatus", map[string]string{"kind": clip(w.Kind)}))
	}
	return append(errs, checkLabelMap(at+".labels", w.Labels)...)
}

func checkLabelMap(at string, labels map[string]string) []Error {
	var errs []Error
	for k, v := range labels {
		// The KEY as well as the value. It is author-supplied text that is
		// interpolated into Error.Field and rendered as the name of the
		// state it maps, so a newline or a hundred characters in it travel
		// exactly as far as one in the value would.
		if _, err := strconv.ParseInt(k, 10, 64); err != nil {
			errs = append(errs, errf(at, "labelKey", map[string]string{"key": clip(k)}))
			continue
		}
		errs = append(errs, checkText(at+"."+k, v)...)
	}
	return errs
}
