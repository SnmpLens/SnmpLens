package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"SnmpLens/pkg/logs"
)

// A window drawn in Go reads and writes the settings document the webview
// keeps (`settings`, see state.go). It reads what it shows with
// settingsStore's defaults where the document says nothing, field by field as
// withDefaults merges: a value of the wrong type is the default and the
// others are kept. It writes the fields it changed and nothing else: the
// renderer's sealed credentials are in the same document.

// WindowSettings is what the header shows.
type WindowSettings struct {
	Theme  string `json:"theme"`
	Locale string `json:"locale"`
	// Targets is the list as the settings hold it, one per line.
	Targets     string `json:"targets"`
	SnmpVersion string `json:"snmpVersion"`
	TrapPort    int    `json:"trapPort"`
	// AutoGet is the Operations tab's Auto GET.
	AutoGet bool `json:"autoGetEnabled"`
	// AutoFillSet is the Operations tab's Auto-fill SET.
	AutoFillSet bool `json:"autoFillSetEnabled"`
	// What the desktop is told, as trapStore and eventsStore read it: a trap
	// while the window is elsewhere, a major or critical event, and whether
	// the event's notification sounds.
	TrapNotifications    bool `json:"trapNotifications"`
	MonitorNotifications bool `json:"monitorNotifications"`
	AlertSound           bool `json:"alertSound"`
	// References are the servers the tools offer.
	References References `json:"references"`
}

// TargetList is the targets, one per line and blank lines left out, as the
// header counts them (App.svelte, targetCount).
func (s WindowSettings) TargetList() []string {
	var out []string
	for _, t := range strings.Split(s.Targets, "\n") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// GeneralSettings is the settings dialog's General section, named as the
// document names each field.
type GeneralSettings struct {
	Port     int
	TrapPort int
	Timeout  int // seconds
	Retries  int
	// WalkRepetitions is how many values each request of a walk asks for.
	WalkRepetitions int
	// Timeouts are the operations' own.
	Timeouts       OpTimeouts
	References     References
	TimeWatch      TimeWatch
	SkipSetConfirm bool
	// polling
	RetentionDays int
	// traps
	TrapNotifications bool
	// monitor
	MonitorNotifications bool
	// updates
	AutoCheckUpdates bool
	Theme            string
	Look             Look
	Locale           string
}

// Limit is the range a number of the General section is held to.
type Limit struct{ Min, Max int }

// The limits the dialog holds its numbers to, and that saving checks again.
var (
	PortLimit        = Limit{1, 65535}
	TimeoutLimit     = Limit{1, 3600}
	WalkMinutesLimit = Limit{0, 1440}
	RetriesLimit     = Limit{0, 100}
	RepetitionsLimit = Limit{1, 100}
	RetentionLimit   = Limit{0, 365} // 0 keeps everything
)

// Themes are the theme switch's, in its order; Locales the languages the
// interface speaks.
var (
	Themes  = []string{"system", "dark", "light"}
	Locales = []string{"en", "fr", "de", "es", "zh"}
)

// The defaults of frontend/src/stores/settingsStore.js for what is read
// here, held to it by TestTheWindowReadsTheWebviewsDefaults.
var (
	windowDefaults  = WindowSettings{Theme: "system", Targets: "127.0.0.1", SnmpVersion: "v2c", TrapPort: 162, TrapNotifications: true}
	generalDefaults = GeneralSettings{
		Port: 161, TrapPort: 162, Timeout: 5, Retries: 1, WalkRepetitions: identityDefaults.Repetitions,
		TimeWatch: timeWatchDefaults, RetentionDays: 30, TrapNotifications: true, AutoCheckUpdates: true,
		Theme: "system", Look: lookDefault,
	}
)

// settingsDoc is the settings document as its fields, nested objects left as
// they were written until something reads or writes into them.
type settingsDoc map[string]json.RawMessage

// readSettings is the document, empty when there is none and an error when
// there is one that is not an object, which is not to be written over.
func (a *App) readSettings() (settingsDoc, error) {
	d, _, err := settingsOf(a.documents())
	return d, err
}

// settingsOf reads them out of docs, and gives the text they were read from.
func settingsOf(docs documents) (settingsDoc, string, error) {
	raw, _, err := docs.get("settings")
	if err != nil {
		return nil, "", err
	}
	doc, err := settingsText(raw)
	return doc, raw, err
}

// settingsText reads the document, "" being one that says nothing.
func settingsText(raw string) (settingsDoc, error) {
	doc := settingsDoc{}
	if raw == "" {
		return doc, nil
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, fmt.Errorf("the settings cannot be read: %w", err)
	}
	if doc == nil {
		return nil, errors.New("the settings cannot be read: they are null")
	}
	return doc, nil
}

// field decodes the value at path into *into, and leaves it as it was when
// there is none or it is of another type.
func field[T any](d settingsDoc, into *T, path ...string) {
	cur := d
	for _, k := range path[:len(path)-1] {
		var next settingsDoc
		if r, ok := cur[k]; !ok || json.Unmarshal(r, &next) != nil || next == nil {
			return
		}
		cur = next
	}
	r, ok := cur[path[len(path)-1]]
	if !ok {
		return
	}
	var v T
	if json.Unmarshal(r, &v) == nil {
		*into = v
	}
}

// set writes value at path, keeping every other field of every object on the
// way. An object on the way that is something else is replaced by one.
func (d settingsDoc) set(value any, path ...string) error {
	if len(path) == 1 {
		v, err := json.Marshal(value)
		if err != nil {
			return err
		}
		d[path[0]] = v
		return nil
	}
	var inner settingsDoc
	if r, ok := d[path[0]]; !ok || json.Unmarshal(r, &inner) != nil || inner == nil {
		inner = settingsDoc{}
	}
	if err := inner.set(value, path[1:]...); err != nil {
		return err
	}
	v, err := json.Marshal(inner)
	if err != nil {
		return err
	}
	d[path[0]] = v
	return nil
}

// loadSettings is the document for reading: empty, and said in the log, when
// it cannot be read.
func (a *App) loadSettings() settingsDoc {
	d, err := a.readSettings()
	if err != nil {
		logs.Warnf("settings: %v; the window shows the defaults", err)
		return settingsDoc{}
	}
	return d
}

func (a *App) windowSettings() WindowSettings {
	d, s := a.loadSettings(), windowDefaults
	field(d, &s.Theme, "theme")
	field(d, &s.Locale, "locale")
	field(d, &s.Targets, "targets")
	field(d, &s.SnmpVersion, "snmpVersion")
	field(d, &s.AutoGet, "autoGetEnabled")
	field(d, &s.AutoFillSet, "autoFillSetEnabled")
	field(d, &s.TrapNotifications, "traps", "nativeNotifications")
	field(d, &s.MonitorNotifications, "monitor", "systemNotifications")
	field(d, &s.AlertSound, "monitor", "alertSound")
	s.References = referencesOf(d)
	port := s.TrapPort
	if field(d, &port, "trapPort"); PortLimit.holds(port) {
		s.TrapPort = port
	}
	return s
}

func (a *App) generalSettings() GeneralSettings {
	d, g := a.loadSettings(), generalDefaults
	field(d, &g.Port, "port")
	field(d, &g.TrapPort, "trapPort")
	field(d, &g.Timeout, "timeout")
	field(d, &g.Retries, "retries")
	field(d, &g.WalkRepetitions, "walkRepetitions")
	g.Timeouts = opTimeouts(d)
	g.References = referencesOf(d)
	g.TimeWatch = timeWatchOf(d)
	field(d, &g.SkipSetConfirm, "skipSetConfirm")
	field(d, &g.RetentionDays, "polling", "retentionDays")
	field(d, &g.TrapNotifications, "traps", "nativeNotifications")
	field(d, &g.MonitorNotifications, "monitor", "systemNotifications")
	field(d, &g.AutoCheckUpdates, "updates", "autoCheck")
	field(d, &g.Theme, "theme")
	g.Look = lookOf(d)
	field(d, &g.Locale, "locale")
	return g
}

// OpTimeouts is how long each operation of the Operations tab waits for an
// answer, in seconds: 0 for as long as anything else does (Timeout). It is this
// window's own, which the webview keeps and does not read.
type OpTimeouts struct {
	Get     int `json:"get,omitempty"`
	Set     int `json:"set,omitempty"`
	GetNext int `json:"getNext,omitempty"`
	GetBulk int `json:"getBulk,omitempty"`
	Walk    int `json:"walk,omitempty"`
	// WalkMinutes ends a walk that takes longer, for each device; 0 never.
	WalkMinutes int `json:"walkMinutes,omitempty"`
}

// opTimeouts is what the document gives them, one out of its bounds being
// none.
func opTimeouts(d settingsDoc) OpTimeouts {
	var t OpTimeouts
	field(d, &t, "operationTimeouts")
	for _, n := range []*int{&t.Get, &t.Set, &t.GetNext, &t.GetBulk, &t.Walk} {
		if !TimeoutLimit.holds(*n) {
			*n = 0
		}
	}
	if !WalkMinutesLimit.holds(t.WalkMinutes) {
		t.WalkMinutes = 0
	}
	return t
}

// of is an operation's own timeout, 0 for none.
func (t OpTimeouts) of(kind string) int {
	return map[string]int{OpGet: t.Get, OpSet: t.Set, OpGetNext: t.GetNext, OpGetBulk: t.GetBulk, OpWalk: t.Walk}[kind]
}

func (t OpTimeouts) check() error {
	var errs []error
	for _, n := range []int{t.Get, t.Set, t.GetNext, t.GetBulk, t.Walk} {
		if n != 0 {
			errs = append(errs, TimeoutLimit.check("an operation's timeout", n))
		}
	}
	return errors.Join(append(errs, WalkMinutesLimit.check("the longest a walk may take", t.WalkMinutes))...)
}

func (l Limit) holds(n int) bool { return n >= l.Min && n <= l.Max }

func (l Limit) check(name string, n int) error {
	if !l.holds(n) {
		return fmt.Errorf("%s is %d, outside %d to %d", name, n, l.Min, l.Max)
	}
	return nil
}

func oneOf(name, v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%s %q is none of %s", name, v, strings.Join(allowed, ", "))
}

// check refuses what the dialog would not have let through.
func (g GeneralSettings) check() error {
	return errors.Join(
		PortLimit.check("the polling port", g.Port),
		PortLimit.check("the trap port", g.TrapPort),
		TimeoutLimit.check("the timeout", g.Timeout),
		RetriesLimit.check("the retries", g.Retries),
		RepetitionsLimit.check("the values a walk asks for at once", g.WalkRepetitions),
		g.Timeouts.check(),
		g.References.check(),
		g.TimeWatch.check(),
		RetentionLimit.check("the retention", g.RetentionDays),
		oneOf("the theme", g.Theme, Themes...),
		g.Look.check(),
		// No language is the system's.
		oneOf("the language", g.Locale, append([]string{""}, Locales...)...),
	)
}

// changeSettings reads the document, lets change write into it, and saves it. It
// is called from the frame that changes something, and waits for no disk.
func (a *App) changeSettings(change func(settingsDoc) error) error {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	d, was, err := settingsOf(a.documents())
	if err != nil {
		// Writing over a document that cannot be read would lose it.
		return err
	}
	if err := change(d); err != nil {
		return err
	}
	out, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := checkDocument("settings", string(out)); err != nil {
		return err
	}
	return a.documents().save("settings", was, string(out))
}

func (a *App) setSetting(value any, path ...string) error {
	return a.changeSettings(func(d settingsDoc) error { return d.set(value, path...) })
}

// written is where each of them goes in the document, always in the same order.
func (g GeneralSettings) written() []writtenField {
	return []writtenField{
		{g.Port, []string{"port"}},
		{g.TrapPort, []string{"trapPort"}},
		{g.Timeout, []string{"timeout"}},
		{g.Retries, []string{"retries"}},
		{g.WalkRepetitions, []string{"walkRepetitions"}},
		{g.Timeouts, []string{"operationTimeouts"}},
		{g.References.written(), []string{"references"}},
		{g.TimeWatch, []string{"timeWatch"}},
		{g.SkipSetConfirm, []string{"skipSetConfirm"}},
		{g.RetentionDays, []string{"polling", "retentionDays"}},
		{g.TrapNotifications, []string{"traps", "nativeNotifications"}},
		{g.MonitorNotifications, []string{"monitor", "systemNotifications"}},
		{g.AutoCheckUpdates, []string{"updates", "autoCheck"}},
		{g.Theme, []string{"theme"}},
		{g.Look.Theme, []string{"look", "theme"}},
		{g.Look.Density, []string{"look", "density"}},
		{g.Look.TextSize, []string{"look", "textSize"}},
		{g.Locale, []string{"locale"}},
	}
}

type writtenField struct {
	value any
	path  []string
}

// saveGeneralSettings writes what differs from was, which is what whoever changed it
// was shown: what somebody else changed meanwhile stays, and nobody is taken to have
// chosen what they left alone.
func (a *App) saveGeneralSettings(was, is GeneralSettings) error {
	if err := is.check(); err != nil {
		return err
	}
	return a.changeSettings(func(d settingsDoc) error {
		before := was.written()
		for i, f := range is.written() {
			if f.value == before[i].value {
				continue
			}
			if err := d.set(f.value, f.path...); err != nil {
				return err
			}
		}
		return nil
	})
}
