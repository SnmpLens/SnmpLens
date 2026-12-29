package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/again"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/preset"
)

// A model may be given by itself to the devices that are added from now on, by a discovery
// that repeats or by hand (design/monitoring.md, 4). It is done where the settings and the
// identifiers are, as a repeated discovery is.

const (
	// nextModelsField is in the settings, so that a team shares it: which models are, by
	// their files.
	nextModelsField = "nextModels"
	// nextDevicesKey is the document of the targets that are known already, and of those
	// that wait to be recognised. A backup has nothing to do with it.
	nextDevicesKey = "snmplens_native_next_devices"
)

// NextModel says to which of the devices added next a model is given: those it recognises,
// of one group of targets when Group is one. A model that recognises nothing is given to all
// those of its group.
type NextModel struct {
	Group string `json:"group,omitempty"`
}

func (d settingsDoc) nextModels() map[string]NextModel {
	out := map[string]NextModel{}
	field(d, &out, nextModelsField)
	return out
}

// NextModels are the models given to the devices added next, by their files.
func (l *Lifecycle) NextModels() map[string]NextModel { return l.a.loadSettings().nextModels() }

// GiveNext has models given to the devices added next, or to none of them any more when to
// is nil. Nothing is given to the devices there are.
func (l *Lifecycle) GiveNext(to *NextModel, files ...string) error {
	return l.a.next.knowing(func() error {
		return l.a.giveNext(to, files...)
	})
}

func (a *App) giveNext(to *NextModel, files ...string) error {
	return a.changeSettings(func(d settingsDoc) error {
		is := d.nextModels()
		for _, file := range files {
			if delete(is, file); to != nil {
				is[file] = *to
			}
		}
		return d.set(is, nextModelsField)
	})
}

// nextDevices is the document.
type nextDevices struct {
	// Known are the targets there were, nil before they are first looked at.
	Known   []string        `json:"known"`
	Waiting []waitingDevice `json:"waiting,omitempty"`
}

// waitingDevice is a target nobody has recognised yet: it may not have answered.
type waitingDevice struct {
	Address string    `json:"address"`
	Tries   int       `json:"tries,omitempty"`
	Next    time.Time `json:"next"`
}

// nextTries is how long one that does not answer is left before it is asked again: a switch
// may be added before it is plugged in. After the last of them it is given up.
var nextTries = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour, 48 * time.Hour}

// nextGiver gives them.
type nextGiver struct {
	a    *App
	loop *again.Loop

	// docs is held from what is read of the document to what is written of it.
	docs sync.Mutex
	// anew has the targets there are taken for known: they came from a backup.
	anew bool
}

func newNextGiver(a *App) *nextGiver {
	n := &nextGiver{a: a}
	n.loop = again.New(n.round, nil)
	return n
}

func (n *nextGiver) start() {
	if n != nil {
		n.loop.Start()
	}
}

func (n *nextGiver) close() {
	if n != nil {
		n.loop.Close()
	}
}

// wake has the targets looked at: the settings were written.
func (n *nextGiver) wake() {
	if n != nil {
		n.loop.Now()
	}
}

// knowing has do say what is given to whom, the targets there are being known before it
// does: one added right after is one that was added.
func (n *nextGiver) knowing(do func() error) error {
	if n == nil {
		return do()
	}
	n.docs.Lock()
	defer n.docs.Unlock()
	if is, was := n.read(); is.Known == nil {
		if settings, err := n.a.readSettings(); err == nil {
			is.Known = targetsIn(settings)
			n.write(was, is)
		}
	}
	return do()
}

// targetsIn are the targets there are, never nil.
func targetsIn(settings settingsDoc) []string {
	there, out := map[string]bool{}, []string{}
	for _, t := range readTargetBook(settings).List {
		if !there[t.Address] {
			there[t.Address], out = true, append(out, t.Address)
		}
	}
	return out
}

// restoring has the settings written by do, and none of the targets it brings taken for one
// that was added.
func (n *nextGiver) restoring(do func()) {
	if n == nil {
		do()
		return
	}
	n.docs.Lock()
	defer n.docs.Unlock()
	do()
	n.anew = true
}

func (n *nextGiver) read() (is nextDevices, was string) {
	was, _, err := n.a.documents().get(nextDevicesKey)
	if err == nil && was != "" {
		err = json.Unmarshal([]byte(was), &is)
	}
	if err != nil {
		logs.Warnf("which devices are to be recognised cannot be read: %v", err)
		is = nextDevices{}
	}
	return is, was
}

func (n *nextGiver) write(was string, is nextDevices) {
	raw, err := json.Marshal(is)
	if err == nil && string(raw) != was {
		if err = checkDocument(nextDevicesKey, string(raw)); err == nil {
			err = n.a.documents().save(nextDevicesKey, was, string(raw))
		}
	}
	if err != nil {
		logs.Warnf("which devices are to be recognised cannot be kept: %v", err)
	}
}

// look finds the targets that were added, and gives those to ask now, with the settings
// they are asked by and how long there is until the next.
func (n *nextGiver) look(now time.Time) (due []waitingDevice, settings settingsDoc, wait time.Duration) {
	n.docs.Lock()
	defer n.docs.Unlock()
	settings, err := n.a.readSettings()
	if err != nil {
		return nil, nil, 0 // it is said by whatever reads them for somebody
	}
	is, was := n.read()
	if len(settings.nextModels()) == 0 {
		if n.anew = false; was != "" {
			n.write(was, nextDevices{})
		}
		return nil, nil, 0
	}
	targets := targetsIn(settings)
	there, known := map[string]bool{}, map[string]bool{}
	for _, address := range targets {
		there[address] = true
	}
	for _, address := range is.Known {
		known[address] = true
	}
	is.Waiting = slices.DeleteFunc(is.Waiting, func(w waitingDevice) bool { return !there[w.Address] })
	if is.Known != nil && !n.anew {
		for _, address := range targets {
			if !known[address] {
				is.Waiting = append(is.Waiting, waitingDevice{Address: address, Next: now})
			}
		}
	}
	n.anew, is.Known = false, targets
	n.write(was, is)
	for _, w := range is.Waiting {
		if left := w.Next.Sub(now); left <= 0 {
			due = append(due, w)
		} else if wait == 0 || left < wait {
			wait = left
		}
	}
	return due, settings, wait
}

// round recognises the devices that are due, and gives them their models.
func (n *nextGiver) round(ctx context.Context) time.Duration {
	for ctx.Err() == nil {
		due, settings, wait := n.look(time.Now())
		if len(due) == 0 {
			return wait
		}
		n.give(ctx, due, settings)
	}
	return 0
}

func (n *nextGiver) give(ctx context.Context, due []waitingDevice, settings settingsDoc) {
	l := &Lifecycle{a: n.a}
	addresses := make([]string, len(due))
	for i, w := range due {
		addresses[i] = w.Address
	}
	book, rules := readTargetBook(settings), settings.nextModels()
	models := l.a.ListPresets()
	follows, err := n.follows()
	if err != nil {
		logs.Warnf("which devices follow a model cannot be read: %v", err)
	}
	given, again := map[string][]string{}, map[string]error{}
	var mu sync.Mutex
	l.Recognise(ctx, addresses, func(r Recognised) {
		failed := errors.Join(r.Err, err)
		if failed == nil {
			for _, file := range nextFor(r, models, rules, book.GroupOf(r.Target), follows[r.Target]) {
				d, no := l.DraftModel(ctx, file, r.Target)
				if no == nil {
					_, no = l.StartModel(d, false)
				}
				if no != nil {
					failed = errors.Join(failed, fmt.Errorf("%s: %w", file, no))
					continue
				}
				mu.Lock()
				given[file] = append(given[file], r.Target)
				mu.Unlock()
			}
		}
		if failed != nil {
			mu.Lock()
			again[r.Target] = failed
			mu.Unlock()
		}
	})
	if ctx.Err() == nil {
		n.settle(addresses, again)
	}
	name := func(file string) string {
		if i := slices.IndexFunc(models, func(in preset.Info) bool { return in.File == file }); i >= 0 {
			return models[i].Name
		}
		return file
	}
	for _, file := range slices.Sorted(maps.Keys(given)) {
		n.journal(events.KindSystemModelGiven, name(file), given[file], book)
	}
}

// settle writes down which are done with, and when the others are asked again.
func (n *nextGiver) settle(asked []string, again map[string]error) {
	n.docs.Lock()
	defer n.docs.Unlock()
	is, was := n.read()
	var given []string
	is.Waiting = slices.DeleteFunc(is.Waiting, func(w waitingDevice) bool {
		return slices.Contains(asked, w.Address) && again[w.Address] == nil
	})
	for i := range is.Waiting {
		w := &is.Waiting[i]
		failed := again[w.Address]
		if failed == nil {
			continue
		}
		if w.Tries >= len(nextTries) {
			given = append(given, w.Address)
			continue
		}
		logs.Debugf("%s is not recognised yet: %v", w.Address, failed)
		w.Next = time.Now().Add(nextTries[w.Tries])
		w.Tries++
	}
	is.Waiting = slices.DeleteFunc(is.Waiting, func(w waitingDevice) bool { return slices.Contains(given, w.Address) })
	n.write(was, is)
	if len(given) > 0 {
		n.journal(events.KindSystemModelNotGiven, "", given, n.a.targetBook())
	}
}

// follows are the models the devices follow, by the address of each.
func (n *nextGiver) follows() (map[string][]string, error) {
	if n.a.host == nil {
		return nil, errNoSupervision
	}
	list, err := n.a.host.MonitorLoadSessions()
	out := map[string][]string{}
	for i := range list {
		if s := &list[i]; s.Follows() {
			for _, t := range s.Targets {
				out[t] = append(out[t], s.Preset.File)
			}
		}
	}
	return out, err
}

// nextFor are the models a device that was added is given: of those that know it the best,
// the one that asks nothing else than an answer when none does, and what goes beside.
func nextFor(r Recognised, models []preset.Info, rules map[string]NextModel, group string, follows []string) (files []string) {
	given := func(file string) bool {
		rule, on := rules[file]
		return on && (rule.Group == "" || rule.Group == group) && !slices.Contains(follows, file)
	}
	known := map[string]preset.Info{}
	for _, in := range models {
		if in.Problems == 0 {
			known[in.File] = in
		}
	}
	one := slices.ContainsFunc(follows, func(file string) bool { return !known[file].Match.Addition })
	for _, m := range r.Models {
		if _, there := known[m.File]; there && given(m.File) && (m.Addition || !one) {
			files, one = append(files, m.File), one || !m.Addition
		}
	}
	for _, file := range slices.Sorted(maps.Keys(rules)) {
		in, there := known[file]
		if there && file != AvailabilityModel && in.Match.Nobody() && rules[file].Group != "" && given(file) {
			files, one = append(files, file), true
		}
	}
	if _, there := known[AvailabilityModel]; there && !one && given(AvailabilityModel) {
		files = append(files, AvailabilityModel)
	}
	return files
}

func (n *nextGiver) journal(kind, model string, devices []string, book *TargetBook) {
	if n.a.host == nil {
		return
	}
	const most = 10
	slices.Sort(devices)
	var names []string
	for _, address := range devices[:min(len(devices), most)] {
		if i := book.index(address); i >= 0 && book.List[i].Label != "" {
			address += " (" + book.List[i].Label + ")"
		}
		names = append(names, address)
	}
	list := strings.Join(names, ", ")
	if len(devices) > most {
		list += ", …"
	}
	e := events.Event{
		Category: events.CategorySystem, Kind: kind, Severity: events.SevInfo.String(), State: events.StateOneshot,
		TitleKey: "events.kind." + kind, Params: map[string]any{"count": len(devices), "devices": list}, DedupKey: "model|" + model,
	}
	if len(devices) == 1 {
		e.Source = devices[0]
	}
	what := "new devices"
	if len(devices) == 1 {
		what = "new device"
	}
	if kind == events.KindSystemModelGiven {
		e.Params["model"] = model
		e.Summary = fmt.Sprintf("Model %q was given to %d %s: %s", model, len(devices), what, list)
	} else {
		e.Summary = fmt.Sprintf("No model was given to %d %s, which could not be read: %s", len(devices), what, list)
	}
	n.a.host.Journal(e)
}
