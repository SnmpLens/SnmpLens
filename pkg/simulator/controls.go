package simulator

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// What a model file says a device can be adjusted by while it runs: numbers
// chosen when it is made, controls, what is computed from them, and breakdowns.
// Its page is drawn from this and its answers follow it (live.go).

// The bounds, far above what a device needs.
const (
	maxParameters  = 16
	maxControls    = 64
	maxControlRows = 4096
	maxComputed    = 64
	maxStates      = 32
	maxBreakdowns  = 32
	maxSteps       = 16
	maxParts       = 16
	maxLabel       = 80
	maxLanguages   = 20
	maxTranslated  = 600
	maxBreakdown   = 24 * time.Hour
)

// The tones of a state, which say how it is drawn.
const (
	ToneGood = "good"
	ToneWarn = "warn"
	ToneBad  = "bad"
	// ToneOff is neither good nor wrong: a port nothing is plugged into.
	ToneOff = "off"
)

var (
	// symbolPattern is a name a formula can write.
	symbolPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,31}$`)
	languagePattern = regexp.MustCompile(`^[a-z]{2}$`)
)

// State is one state of a control or of a computed value: its name, the number
// its MIB gives it, and how it is drawn.
type State struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
	Tone  string `json:"tone"`
}

// Level is what bounds a control that is a number, and what is said of it.
type Level struct {
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
	Step float64 `json:"step"`
	Unit string  `json:"unit,omitempty"`
	// Low and High are the limits it is drawn as wrong past.
	Low  *float64 `json:"low,omitempty"`
	High *float64 `json:"high,omitempty"`
}

// Part is a subtree a fault may be limited to.
type Part struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
}

type customParameter struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Min     int    `json:"min"`
	Max     int    `json:"max"`
	Default int    `json:"default"`
	// Count is one nobody is asked, in the place of the three.
	Count *int `json:"count"`
	// Per is another parameter there are as many of for each of: the ports of
	// each member of a stack.
	Per string `json:"per"`
}

type customControl struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Group  string            `json:"group"`
	Each   string            `json:"each"`
	Level  *customLevel      `json:"level"`
	States orderedStates     `json:"states"`
	Start  oneOrMany[string] `json:"start"`
	Warn   []string          `json:"warn"`
	Bad    []string          `json:"bad"`
	Off    []string          `json:"off"`
	Notify map[string]string `json:"notify"`
	// Follows is what it always goes after, and Auto how it goes while the autopilot is on:
	// a shape for a level (curves.go), steps for something that has states.
	Follows *customFollows  `json:"follows"`
	Auto    json.RawMessage `json:"auto"`
}

type customLevel struct {
	Min       *float64           `json:"min"`
	Max       *float64           `json:"max"`
	Start     oneOrMany[float64] `json:"start"`
	Step      float64            `json:"step"`
	Swing     float64            `json:"swing"`
	PeriodSec float64            `json:"periodSec"`
	Unit      string             `json:"unit"`
	Low       *float64           `json:"low"`
	High      *float64           `json:"high"`
}

type customComputed struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Group   string            `json:"group"`
	Each    string            `json:"each"`
	Formula string            `json:"formula"`
	Unit    string            `json:"unit"`
	States  orderedStates     `json:"states"`
	Warn    []string          `json:"warn"`
	Bad     []string          `json:"bad"`
	Off     []string          `json:"off"`
	Notify  map[string]string `json:"notify"`
}

type customBreakdown struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Note   string           `json:"note,omitempty"`
	Choose string           `json:"choose,omitempty"`
	Steps  []customStep     `json:"steps"`
	For    string           `json:"for,omitempty"`
	Every  string           `json:"every,omitempty"`
	End    *customBreakdEnd `json:"end,omitempty"`
	// Chance is about how often it comes by itself, "90d" when nothing says, or
	// "never", and Repair how long it then stays so.
	Chance string `json:"chance,omitempty"`
	Repair string `json:"repair,omitempty"`
	// When is a formula that brings it once it has been so for Lasting.
	When    string `json:"when,omitempty"`
	Lasting string `json:"lasting,omitempty"`
}

type customStep struct {
	After  string                     `json:"after,omitempty"`
	Set    map[string]json.RawMessage `json:"set,omitempty"`
	Over   string                     `json:"over,omitempty"`
	Notify string                     `json:"notify,omitempty"`
}

type customBreakdEnd struct {
	Over   string `json:"over,omitempty"`
	Notify string `json:"notify,omitempty"`
}

// oneOrMany is one value, or a list a table's rows take in turn.
type oneOrMany[T any] []T

func (o *oneOrMany[T]) UnmarshalJSON(b []byte) error {
	var many []T
	if bytes.HasPrefix(bytes.TrimSpace(b), []byte("[")) {
		err := json.Unmarshal(b, &many)
		*o = many
		return err
	}
	var one T
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*o = oneOrMany[T]{one}
	return nil
}

// orderedStates are states as a file writes them, {"ok": 2, "failed": 4}, in
// the order it writes them.
type orderedStates []State

func (o *orderedStates) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return errors.New(`"states" gives each state its number: {"ok": 2, "failed": 4}`)
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return err
		}
		var v int32
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("the state %q is a whole number", name)
		}
		*o = append(*o, State{Name: name.(string), Value: int(v), Tone: ToneGood})
	}
	return nil
}

// control is something of a device that is set while it runs.
type control struct {
	id, name, group string
	// each is the parameter there is one of it for, or -1.
	each int
	// level is what bounds one that is a number, nil for one that has states.
	level  *Level
	swing  float64
	period time.Duration
	states []State
	// starts are what its rows start at, in turn.
	starts []float64
	// notify names the notification sent on coming into a state, by its number.
	notify map[int]string
	// follows is what it always goes after, and auto and turns how it goes while the
	// autopilot is on: a level by a shape, states by turns.
	follows *law
	auto    *Auto
	turns   *law
}

func (c *control) start(row int) float64 { return c.starts[(row-1)%len(c.starts)] }

// computed is a value worked out from the controls.
type computed struct {
	id, name, group, unit string
	each                  int
	formula               *formula
	states                []State
	notify                map[int]string
}

type breakdown struct {
	id, name, note string
	// choose is the parameter whose row is chosen when it is started, or -1.
	choose int
	steps  []breakStep
	// last is how long it lasts, 0 until it is stopped.
	last time.Duration
	// every is how long after it began it begins again, 0 for never.
	every     time.Duration
	endOver   time.Duration
	endNotify string
	// chance is about how often it comes by itself, 0 when nothing says, never that it
	// does not, and repair how long it then stays so.
	chance, repair time.Duration
	never          bool
	// when brings it once it has been so for lasting.
	when    *formula
	lasting time.Duration
}

type breakStep struct {
	after, over time.Duration
	sets        []setting
	notify      string
}

// setting is what a step sets. The row is 0 when it does not say which (meant); one
// it names a device may not have: nothing is set there.
type setting struct {
	control, row int
	to           float64
}

// liveModel is what a model file declares beside its objects.
type liveModel struct {
	// format is the version of the file's.
	format int
	params []ModelParam
	// rows are what each parameter comes to: how many a device has at least and
	// at most, and the parameter it goes by, or -1.
	rows []paramRows
	// called is what the rows of a parameter are called: the first control there is
	// one of for each, whose name says which.
	called     map[int]string
	controls   []control
	computed   []computed
	breakdowns []breakdown
	parts      []Part
	symbols    map[string]symbol
	// catalogue are the notifications a device of the model sends.
	catalogue []Notification
	// work is what its formulas take (maxFormulaWork).
	work int
	// draws is how many numbers its formulas draw, and latches the limits they come back
	// from later than they go past them.
	draws   int
	latches []latch
	// box is what the file says of the interfaces and of what goes with them.
	box *box
	// present are the formulas that say whether rows are there.
	present []*formula
}

// following is one or the other, kept with those the device's tables follow.
func (m *liveModel) following(w whether) (switched, error) {
	if w.formula == "" {
		return switched{is: w.is}, nil
	}
	f, err := m.presence(w.formula, -1)
	return switched{by: f}, err
}

// switched is what is on or off, by itself or as a formula says.
type switched struct {
	is bool
	by *formula
}

func (s switched) at(v *liveView) bool {
	if s.by == nil {
		return s.is
	}
	return s.by.at(v, 1) != 0
}

// presence is a formula that says whether the rows of each are there, kept once
// however many objects a row has.
func (m *liveModel) presence(src string, each int) (*formula, error) {
	for _, f := range m.present {
		if f.src == src && f.each == each {
			return f, nil
		}
	}
	f, err := m.parseFormula(src, each)
	if err != nil {
		return nil, fmt.Errorf("\"while\": %w", err)
	}
	m.present = append(m.present, f)
	return f, nil
}

// there is which of the rows that come and go are there, one after another: the
// device's tables are made again when it changes.
func (m *liveModel) there(v *liveView) []bool {
	var out []bool
	for _, f := range m.present {
		for row := 1; row <= v.st.of.rows(f.each); row++ {
			out = append(out, f.at(v, row) != 0)
		}
	}
	return out
}

type paramRows struct{ per, fewest, most int }

// asked are the parameters a person chooses, those that can be only one number
// left out.
func (m *liveModel) asked() []ModelParam {
	return slices.DeleteFunc(slices.Clone(m.params), func(p ModelParam) bool { return p.Min == p.Max })
}

// spot is which row of each a row is, group being how many there are in a group.
func (m *liveModel) spot(each, row, group int) Spot {
	if each < 0 || m.rows[each].per < 0 {
		group = 0
	}
	return spotIn(row, group)
}

// spotIn is a row of those that go by groups of so many, 0 for none.
func spotIn(row, group int) Spot {
	at := Spot{Row: row}
	if group > 0 {
		at.Of, at.Place = (row-1)/group+1, (row-1)%group+1
	}
	return at
}

func label(what, s string, needed bool) (string, error) {
	s = strings.TrimSpace(s)
	if needed && s == "" || utf8.RuneCountInString(s) > maxLabel {
		return "", fmt.Errorf("%s is 1 to %d characters", what, maxLabel)
	}
	return s, nil
}

// declare gives a name of the file its meaning; a formula after it may use it.
func (m *liveModel) declare(at, id string, s symbol) error {
	if !symbolPattern.MatchString(id) {
		return fmt.Errorf("%s: \"id\" is a letter, then letters and digits, 32 at most, not %q", at, id)
	}
	if _, taken := m.symbols[id]; taken {
		return fmt.Errorf("%s: %q is already the id of a parameter, a control or a computed value", at, id)
	}
	if _, taken := formulaFunctions[id]; taken || id == startWord {
		return fmt.Errorf("%s: %q is a function of the formulas", at, id)
	}
	m.symbols[id] = s
	return nil
}

// eachOf is the parameter "each" names, or -1 for none.
func (m *liveModel) eachOf(at, id string) (int, error) {
	if id == "" {
		return -1, nil
	}
	if s, ok := m.symbols[id]; ok && s.kind == symParameter {
		return s.index, nil
	}
	return 0, fmt.Errorf("%s: %q is no parameter of the model", at, id)
}

func compileParameters(format int, in []customParameter) (*liveModel, error) {
	m := &liveModel{format: format, symbols: map[string]symbol{}, called: map[int]string{}}
	if len(in) > maxParameters {
		return nil, fmt.Errorf("a model has at most %d parameters", maxParameters)
	}
	for i, p := range in {
		at := fmt.Sprintf("parameters[%d]", i)
		if err := m.declare(at, p.ID, symbol{kind: symParameter, index: i, each: -1}); err != nil {
			return nil, err
		}
		name, err := label(at+": \"name\"", p.Name, true)
		if err != nil {
			return nil, err
		}
		if p.Count != nil {
			if p.Min != 0 || p.Max != 0 || p.Default != 0 {
				return nil, fmt.Errorf("%s: \"count\" is the number, in the place of \"min\", \"max\" and \"default\"", at)
			}
			p.Min, p.Max, p.Default = *p.Count, *p.Count, *p.Count
		}
		if p.Min < 0 || p.Max < p.Min || p.Max > MaxCustomInstances || p.Default < p.Min || p.Default > p.Max {
			return nil, fmt.Errorf("%s: \"min\", \"default\" and \"max\" are in that order, from 0 to %d", at, MaxCustomInstances)
		}
		rows := paramRows{per: -1, fewest: p.Min, most: p.Max}
		if p.Per != "" {
			s, ok := m.symbols[p.Per]
			if !ok || s.index == i || m.rows[s.index].per >= 0 {
				return nil, fmt.Errorf("%s: \"per\" is a parameter before this one that has no \"per\" itself, not %q", at, p.Per)
			}
			rows = paramRows{per: s.index, fewest: p.Min * m.rows[s.index].fewest, most: p.Max * m.rows[s.index].most}
			if rows.most > MaxCustomInstances {
				return nil, fmt.Errorf("%s: a device has at most %d of anything, and this may be %d", at, MaxCustomInstances, rows.most)
			}
		}
		m.rows = append(m.rows, rows)
		m.params = append(m.params, ModelParam{Name: p.ID, Label: name, Min: p.Min, Max: p.Max, Default: p.Default})
	}
	return m, nil
}

// checkStates gives states their tones, once they are ones a formula can name.
func checkStates(at string, states orderedStates, warn, bad, off []string) ([]State, error) {
	if len(states) > maxStates {
		return nil, fmt.Errorf("%s: at most %d states", at, maxStates)
	}
	out := slices.Clone([]State(states))
	for i, s := range out {
		if !symbolPattern.MatchString(s.Name) {
			return nil, fmt.Errorf("%s: a state is named by a letter, then letters and digits, not %q", at, s.Name)
		}
		if slices.ContainsFunc(out[:i], func(o State) bool { return o.Name == s.Name || o.Value == s.Value }) {
			return nil, fmt.Errorf("%s: the state %q, or its number, is given twice", at, s.Name)
		}
	}
	for tone, names := range map[string][]string{ToneWarn: warn, ToneBad: bad, ToneOff: off} {
		for _, name := range names {
			i := slices.IndexFunc(out, func(s State) bool { return s.Name == name })
			if i < 0 {
				return nil, fmt.Errorf("%s: %q is none of its states", at, name)
			}
			out[i].Tone = tone
		}
	}
	return out, nil
}

// checkNotify reads which notification each state sends.
func (m *liveModel) checkNotify(at string, states []State, each int, notify map[string]string) (map[int]string, error) {
	out := make(map[int]string, len(notify))
	for _, name := range slices.Sorted(maps.Keys(notify)) {
		i := slices.IndexFunc(states, func(s State) bool { return s.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("%s: \"notify\" names the state %q, which is none of its states", at, name)
		}
		if err := m.sends(at, notify[name], each); err != nil {
			return nil, err
		}
		out[states[i].Value] = notify[name]
	}
	return out, nil
}

// sends checks that a device can send the notification of that name about a row
// of each.
func (m *liveModel) sends(at, name string, each int) error {
	i := slices.IndexFunc(m.catalogue, func(n Notification) bool { return n.Name == name })
	if i < 0 {
		return fmt.Errorf("%s: %q is none of the model's notifications", at, name)
	}
	if per := m.catalogue[i].per; per > 0 && per-1 != each {
		return fmt.Errorf("%s: %s is about one of %s, and nothing says which", at, name, m.params[per-1].Name)
	}
	return nil
}

func rowsNamed(name string, each int) string {
	if each >= 0 && !Numbered(name) {
		return name + " " + instancePlaceholder
	}
	return name
}

func (m *liveModel) compileControls(in []customControl) error {
	if len(in) > maxControls {
		return fmt.Errorf("a model has at most %d controls", maxControls)
	}
	rows := 0
	for i, c := range in {
		at := fmt.Sprintf("controls[%d]", i)
		each, err := m.eachOf(at, c.Each)
		if err != nil {
			return err
		}
		if err := m.declare(at, c.ID, symbol{kind: symControl, index: i, each: each}); err != nil {
			return err
		}
		at += " (" + c.ID + ")"
		out := control{id: c.ID, each: each}
		if out.name, err = label(at+": \"name\"", c.Name, true); err != nil {
			return err
		}
		out.name = rowsNamed(out.name, each)
		if out.group, err = label(at+": \"group\"", c.Group, false); err != nil {
			return err
		}
		switch {
		case (c.Level == nil) == (len(c.States) == 0):
			return fmt.Errorf("%s: a control is a \"level\" or has \"states\"", at)
		case c.Level != nil:
			if len(c.Start)+len(c.Warn)+len(c.Bad)+len(c.Off)+len(c.Notify) > 0 {
				return fmt.Errorf("%s: \"start\" goes in the level, and \"warn\", \"bad\", \"off\" and \"notify\" are for states: compute one from the level", at)
			}
			if err := out.setLevel(*c.Level); err != nil {
				return fmt.Errorf("%s: %w", at, err)
			}
		default:
			if out.states, err = checkStates(at, c.States, c.Warn, c.Bad, c.Off); err != nil {
				return err
			}
			if out.notify, err = m.checkNotify(at, out.states, each, c.Notify); err != nil {
				return err
			}
			for _, name := range c.Start {
				k := slices.IndexFunc(out.states, func(s State) bool { return s.Name == name })
				if k < 0 {
					return fmt.Errorf("%s: \"start\": %q is none of its states", at, name)
				}
				out.starts = append(out.starts, float64(out.states[k].Value))
			}
			if len(out.starts) == 0 {
				out.starts = []float64{float64(out.states[0].Value)}
			}
		}
		if rows += m.most(each); rows > maxControlRows {
			return fmt.Errorf("the controls make more than %d to set", maxControlRows)
		}
		m.controls = append(m.controls, out)
		if m.called[out.each] == "" && Numbered(out.name) {
			m.called[out.each] = out.name
		}
	}
	return nil
}

// most is how many rows there can be of what there is one of for each.
func (m *liveModel) most(each int) int {
	if each < 0 {
		return 1
	}
	return m.rows[each].most
}

// ends are the first and the last row of each there can be, which is what a
// template is tried on.
func (m *liveModel) ends(each int) []spot {
	most, group := max(m.rows[each].most, 1), 0
	if m.rows[each].per >= 0 {
		group = max(m.params[each].Max, 1)
	}
	return []spot{rowSpot(m.spot(each, 1, group)), rowSpot(m.spot(each, most, group))}
}

func (c *control) setLevel(l customLevel) error {
	if l.Min == nil || l.Max == nil || !(*l.Min < *l.Max) || math.Abs(*l.Min) > 1e15 || math.Abs(*l.Max) > 1e15 {
		return errors.New("a level goes from a \"min\" to a higher \"max\"")
	}
	lo, hi := *l.Min, *l.Max
	unit, err := label("\"unit\"", l.Unit, false)
	if err != nil {
		return err
	}
	if !(l.Step >= 0 && l.Step <= hi-lo) || !(l.Swing >= 0 && l.Swing <= hi-lo) {
		return errors.New("\"step\" and \"swing\" are 0 or more, and no more than the level goes over")
	}
	if c.period, err = periodOf(l.PeriodSec); err != nil {
		return err
	}
	given := slices.Clone(l.Start)
	for _, limit := range []*float64{l.Low, l.High} {
		if limit != nil {
			given = append(given, *limit)
		}
	}
	for _, x := range given {
		if !(x >= lo && x <= hi) {
			return fmt.Errorf("%v is outside of the level's bounds", x)
		}
	}
	if c.starts = l.Start; len(c.starts) == 0 {
		c.starts = []float64{lo}
	}
	c.swing = l.Swing
	c.level = &Level{Min: lo, Max: hi, Step: cmp.Or(l.Step, 1), Unit: unit, Low: l.Low, High: l.High}
	return nil
}

func (m *liveModel) compileComputed(in []customComputed) error {
	if len(in) > maxComputed {
		return fmt.Errorf("a model has at most %d computed values", maxComputed)
	}
	for i, c := range in {
		at := fmt.Sprintf("computed[%d] (%s)", i, c.ID)
		each, err := m.eachOf(at, c.Each)
		if err != nil {
			return err
		}
		out := computed{id: c.ID, each: each}
		if out.name, err = label(at+": \"name\"", c.Name, false); err != nil {
			return err
		}
		if out.name != "" {
			out.name = rowsNamed(out.name, each)
		}
		if out.group, err = label(at+": \"group\"", c.Group, false); err != nil {
			return err
		}
		if out.unit, err = label(at+": \"unit\"", c.Unit, false); err != nil {
			return err
		}
		if out.states, err = checkStates(at, c.States, c.Warn, c.Bad, c.Off); err != nil {
			return err
		}
		if out.notify, err = m.checkNotify(at, out.states, each, c.Notify); err != nil {
			return err
		}
		if out.formula, err = m.parseFormula(c.Formula, each); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		// Declared once its formula is read: one cannot name itself, nor
		// another that names it.
		if err := m.declare(at, c.ID, symbol{kind: symComputed, index: i, each: each}); err != nil {
			return err
		}
		m.computed = append(m.computed, out)
	}
	return nil
}

func (m *liveModel) compileBreakdowns(in []customBreakdown) error {
	if len(in) > maxBreakdowns {
		return fmt.Errorf("a model has at most %d breakdowns", maxBreakdowns)
	}
	for i, b := range in {
		at := fmt.Sprintf("breakdowns[%d] (%s)", i, b.ID)
		out, err := m.compileBreakdown(b)
		if err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		if slices.ContainsFunc(m.breakdowns, func(o breakdown) bool { return o.id == out.id }) {
			return fmt.Errorf("%s: two breakdowns have this id", at)
		}
		m.breakdowns = append(m.breakdowns, out)
	}
	return nil
}

func (m *liveModel) compileBreakdown(b customBreakdown) (breakdown, error) {
	fail := func(err error) (breakdown, error) { return breakdown{}, err }
	if !customIDPattern.MatchString(b.ID) {
		return fail(fmt.Errorf("\"id\" is 1 to 48 lower-case letters, digits and inner hyphens, not %q", b.ID))
	}
	out := breakdown{id: b.ID}
	var err error
	if out.name, err = label("\"name\"", b.Name, true); err != nil {
		return fail(err)
	}
	if out.note, err = label("\"note\"", b.Note, false); err != nil {
		return fail(err)
	}
	if out.choose, err = m.eachOf("\"choose\"", b.Choose); err != nil {
		return fail(err)
	}
	if out.last, err = lasting("\"for\"", b.For); err != nil {
		return fail(err)
	}
	if out.every, err = lasting("\"every\"", b.Every); err != nil {
		return fail(err)
	}
	if b.Chance == "never" {
		out.never = true
	} else if b.Chance != "" {
		if out.chance, err = readSpan(b.Chance); err != nil || out.chance < time.Minute {
			return fail(fmt.Errorf("\"chance\" is about how often it comes by itself, \"90d\", or \"never\", not %q", b.Chance))
		}
	}
	if b.Repair != "" {
		if out.repair, err = readSpan(b.Repair); err != nil || out.repair < minSpan {
			return fail(fmt.Errorf("\"repair\" is a length of time, as \"2h\", not %q", b.Repair))
		}
	}
	if (b.When == "") != (b.Lasting == "") && b.When == "" {
		return fail(errors.New("\"lasting\" is for how long \"when\" has to be so"))
	}
	if b.When != "" {
		if out.when, err = m.readFormula(b.When, formulaParser{each: out.choose, plain: true}); err != nil {
			return fail(fmt.Errorf("\"when\": %w", err))
		}
		if out.lasting, err = readSpan(cmp.Or(b.Lasting, "1s")); err != nil {
			return fail(fmt.Errorf("\"lasting\": %w", err))
		}
		out.lasting = max(out.lasting, minSpan)
	}
	if out.every > 0 && (out.last == 0 || out.every <= out.last) {
		return fail(errors.New("\"every\" is longer than the \"for\" it needs"))
	}
	if len(b.Steps) == 0 || len(b.Steps) > maxSteps {
		return fail(fmt.Errorf("a breakdown has 1 to %d steps", maxSteps))
	}
	for k, s := range b.Steps {
		st, err := m.compileStep(s, out.choose)
		if err != nil {
			return fail(fmt.Errorf("steps[%d]: %w", k, err))
		}
		if out.last > 0 && st.after >= out.last {
			return fail(fmt.Errorf("steps[%d]: it comes once the breakdown is over", k))
		}
		out.steps = append(out.steps, st)
	}
	slices.SortStableFunc(out.steps, func(a, b breakStep) int { return cmp.Compare(a.after, b.after) })
	if b.End != nil {
		if out.endOver, err = lasting("end: \"over\"", b.End.Over); err != nil {
			return fail(err)
		}
		if b.End.Notify != "" {
			if err := m.sends("end", b.End.Notify, out.choose); err != nil {
				return fail(err)
			}
			out.endNotify = b.End.Notify
		}
	}
	return out, nil
}

// lasting reads a time, "90s" or "5m"; empty is none.
func lasting(what, s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 || d > maxBreakdown {
		return 0, fmt.Errorf("%s is a time up to %v, as \"90s\" or \"5m\", not %q", what, maxBreakdown, s)
	}
	return d, nil
}

func (m *liveModel) compileStep(s customStep, choose int) (breakStep, error) {
	var out breakStep
	var err error
	if out.after, err = lasting("\"after\"", s.After); err != nil {
		return out, err
	}
	if out.over, err = lasting("\"over\"", s.Over); err != nil {
		return out, err
	}
	levels := false
	for _, key := range slices.Sorted(maps.Keys(s.Set)) {
		id, at, fixed := strings.Cut(key, ".")
		sym, ok := m.symbols[id]
		if !ok || sym.kind != symControl {
			return out, fmt.Errorf("\"set\" names %q, which is no control", id)
		}
		c := &m.controls[sym.index]
		set := setting{control: sym.index}
		if fixed {
			k, err := strconv.Atoi(at)
			if err != nil || k < 1 || sym.each < 0 || k > m.rows[sym.each].most {
				return out, fmt.Errorf("\"set\" names %q, which no device of the model has", key)
			}
			set.row = k
		}
		var name string
		if c.level != nil {
			if err := json.Unmarshal(s.Set[key], &set.to); err != nil || !(set.to >= c.level.Min && set.to <= c.level.Max) {
				return out, fmt.Errorf("%s is set to a number from %v to %v", key, c.level.Min, c.level.Max)
			}
			levels = true
		} else {
			_ = json.Unmarshal(s.Set[key], &name)
			i := slices.IndexFunc(c.states, func(s State) bool { return s.Name == name })
			if i < 0 {
				return out, fmt.Errorf("%s is set to one of its states, not %s", key, clipped(s.Set[key]))
			}
			set.to = float64(c.states[i].Value)
		}
		out.sets = append(out.sets, set)
	}
	if out.over > 0 && !levels {
		return out, errors.New("\"over\" is for a level: a state changes at once")
	}
	if len(out.sets) == 0 && s.Notify == "" {
		return out, errors.New("a step sets something or sends a notification")
	}
	if s.Notify != "" {
		if err := m.sends("\"notify\"", s.Notify, choose); err != nil {
			return out, err
		}
		out.notify = s.Notify
	}
	return out, nil
}

func clipped(b []byte) string {
	if len(b) > 40 {
		return string(b[:40]) + "…"
	}
	return string(b)
}

func checkParts(in []Part) ([]Part, error) {
	if len(in) > maxParts {
		return nil, fmt.Errorf("a model names at most %d parts", maxParts)
	}
	out := make([]Part, len(in))
	for i, p := range in {
		name, err := label(fmt.Sprintf("parts[%d]: \"name\"", i), p.Name, true)
		if err != nil {
			return nil, err
		}
		id, err := parseOID(p.OID)
		if err != nil {
			return nil, fmt.Errorf("parts[%d]: %w", i, err)
		}
		out[i] = Part{Name: name, OID: id.String()}
	}
	return out, nil
}

func checkTranslations(in map[string]map[string]string) error {
	if len(in) > maxLanguages {
		return fmt.Errorf("a model is translated into at most %d languages", maxLanguages)
	}
	for lang, texts := range in {
		if !languagePattern.MatchString(lang) {
			return fmt.Errorf("translations: a language is its two letters, not %q", lang)
		}
		if len(texts) > maxTranslated {
			return fmt.Errorf("translations.%s: at most %d texts", lang, maxTranslated)
		}
		for _, to := range texts {
			if to == "" || utf8.RuneCountInString(to) > maxCustomDescription {
				return fmt.Errorf("translations.%s: a text is 1 to %d characters", lang, maxCustomDescription)
			}
		}
	}
	return nil
}
