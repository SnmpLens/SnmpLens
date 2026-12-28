package native

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// The page of the models, beside the Monitoring page: what each of them reads and what it
// holds it to, how many devices follow it, and what a change comes to before any of them is
// given it. A model is changed in its file at once, and its devices when somebody says so.

// modelSource is what it asks of the application.
type modelSource interface {
	Models() []app.ModelInfo
	ReadModel(file string) (app.ModelFile, error)
	ProvidedModel(file string) (preset.Preset, error)
	ChangeModel(file, read string, p preset.Preset) (app.ModelFile, error)
	DraftUpdate(ctx context.Context, s storage.Session, ask app.Asking) (app.ModelUpdate, error)
	FollowModel(u app.ModelUpdate) (storage.Session, error)
	NextModels() map[string]app.NextModel
	GiveNext(to *app.NextModel, files ...string) error
}

// modelsPage is its state.
type modelsPage struct {
	back, start, add, ask widget.Clickable

	search   widget.Editor
	typedAt  time.Time
	searched string

	list []app.ModelInfo
	// next says which are given to the devices added from now on.
	next    map[string]app.NextModel
	read    bool
	gen     int
	table   kit.Table
	rows    []modelsRow
	version int
	made    string

	open string
	pane *modelPane
	show string // the one to bring into view

	// news is what the devices of each model would change for it, as it was worked out for
	// asked; undo what each was before it was changed here.
	news    map[string]*modelNews
	asked   uint64
	looked  time.Time
	working bool
	undo    map[string][]preset.Preset

	naming   *modelNaming
	removing *modelRemoval
}

// modelsRow is a row of its list: a model, or the title of those after it.
type modelsRow struct {
	title   string
	info    *app.ModelInfo
	devices int
}

// modelNews is what the devices of a model would be watched otherwise for.
type modelNews struct {
	updates []app.ModelUpdate
	// ask are the sessions whose device has to be asked for something new.
	ask     []storage.Session
	changes []preset.Change
	// own is how many devices keep a limit of theirs, and more what would be in alert now
	// and is not.
	own  int
	more []alertToBe

	applying, applied int
	failed            []string
}

func (n *modelNews) devices() int {
	if n == nil {
		return 0
	}
	return len(n.updates) + len(n.ask)
}

type alertToBe struct {
	device *watchedDevice
	part   *watchedPart
	value  *watchedValue
}

// modelPane is the model chosen, beside the list.
type modelPane struct {
	file   string
	is     app.ModelFile
	ready  bool
	busy   bool
	why    string
	scroll widget.List
	lines  []modelLine

	devices, board                       widget.Clickable
	copy, edit, export, remove, close    widget.Clickable
	apply, see, undo, provided, addValue widget.Clickable
	seen                                 bool
	gives                                kit.Select // to which of the devices added next
	limits, drops, alerts, names         map[string]*widget.Clickable
	told                                 map[string]bool // the lines opened on what they read
}

// openModels shows the page, on a model when one is given.
func (u *ui) openModels(file string) {
	p := u.watching.library
	if p == nil {
		p = &modelsPage{news: map[string]*modelNews{}, undo: map[string][]preset.Preset{}}
		p.search.SingleLine = true
		u.watching.library = p
	}
	u.readModels()
	if file != "" {
		u.openModel(file)
	}
}

// readModels reads the library again, and the model open with it.
func (u *ui) readModels() {
	p := u.watching.library
	if p == nil {
		return
	}
	p.gen++
	gen, src := p.gen, u.app
	go func() {
		list, next := src.Models(), src.NextModels()
		u.m.post(func() {
			if u.watching.library != p || p.gen != gen {
				return
			}
			p.list, p.next, p.read = list, next, true
			p.version++
			if p.pane != nil && !slices.ContainsFunc(list, func(m app.ModelInfo) bool { return m.File == p.pane.file }) {
				p.pane, p.open = nil, ""
			}
		})
	}()
	if p.pane != nil {
		u.readModel(p.pane)
	}
}

func (u *ui) openModel(file string) {
	p := u.watching.library
	m := &modelPane{file: file, limits: map[string]*widget.Clickable{}, drops: map[string]*widget.Clickable{}, alerts: map[string]*widget.Clickable{},
		names: map[string]*widget.Clickable{}, told: map[string]bool{}}
	m.scroll.Axis = layout.Vertical
	p.open, p.pane, p.show = file, m, file
	u.readModel(m)
}

func (u *ui) readModel(m *modelPane) {
	src := u.app
	go func() {
		is, err := src.ReadModel(m.file)
		u.m.post(func() {
			if err != nil {
				m.why = u.reason(err)
				return
			}
			m.set(is)
		})
	}()
}

func (m *modelPane) set(is app.ModelFile) {
	m.is, m.ready, m.lines = is, true, modelLines(is.Preset)
}

// modelLine is one thing a model watches: a widget, or the several ways of reading what it is
// about, one of which suits each device.
type modelLine struct {
	title string
	ways  int
	each  bool // every one of those a device has
	of    []int
	// reads are the objects and the formulas it asks for, each once.
	reads []string
	parts []heldPart
}

// heldPart is what may be held to a limit: the widget, or a column of a table.
type heldPart struct {
	column string
	// at are the places of it: the widget and, of a table, the column.
	at    [][2]int
	limit *preset.Threshold
	unit  string
	place watch.Place
	// states are the words of a state, each its own value, and nil for a figure: the ways
	// of reading one thing number its states each in their own manner.
	states *preset.Widget
}

// modelLines are those of a model, in the order of its file.
func modelLines(p preset.Preset) (lines []modelLine) {
	line := func(w preset.Widget) *modelLine {
		for i := range lines {
			if lines[i].title == w.Title {
				return &lines[i]
			}
		}
		lines = append(lines, modelLine{title: w.Title})
		return &lines[len(lines)-1]
	}
	for i, w := range p.Widgets {
		if w.Kind == preset.KindText || w.Kind == preset.KindEvents {
			continue // which read nothing
		}
		l := line(w)
		l.ways, l.each, l.of = l.ways+1, l.each || w.Discover != nil, append(l.of, i)
		reads := readsOf(w.OIDs, w.Calcs)
		for _, col := range w.Columns {
			reads = append(reads, cmp.Or(col.OID, col.Formula))
		}
		for _, of := range reads {
			if !slices.Contains(l.reads, of) {
				l.reads = append(l.reads, of)
			}
		}
		held := func(column int, name, unit string, of []string, labels, states map[string]string, limit *preset.Threshold) {
			h := heldPart{column: name, at: [][2]int{{i, column}}, limit: limit, unit: unit, place: watch.Of(of, unit).Called(cmp.Or(name, w.Title))}
			if len(labels) > 0 {
				h.states, h.limit = statesByWord(labels, states, limit)
			}
			for k := range l.parts {
				o := &l.parts[k]
				if o.column != name || o.unit != unit || (o.states == nil) != (h.states == nil) {
					continue
				}
				if h.states != nil {
					o.at = append(o.at, h.at...)
					maps.Copy(o.states.Labels, h.states.Labels)
					o.limit = bothStates(o.limit, h.limit)
					return
				}
				if limitDigest(o.limit) == limitDigest(limit) {
					o.at = append(o.at, h.at...)
					return
				}
			}
			l.parts = append(l.parts, h)
		}
		if w.Kind != preset.KindTable {
			if preset.TakesThreshold(w.Kind) && w.Kind != preset.KindRate {
				held(-1, "", w.Unit, readsOf(w.OIDs, w.Calcs), w.Labels, w.States, w.Threshold)
			}
			continue
		}
		for c, col := range w.Columns {
			if col.Threshold != nil || len(col.Labels) > 0 || col.Unit != "" {
				held(c, columnOf(w.Title, col.Name), col.Unit, []string{cmp.Or(col.OID, col.Formula)}, col.Labels, col.States, col.Threshold)
			}
		}
	}
	return lines
}

// columnOf is what a column is told by under its table's title: nothing, when it is called
// the same.
func columnOf(title, column string) string {
	if column == title {
		return ""
	}
	return column
}

// statesByWord is a state and its limit by the words of the state, in the place of its values.
func statesByWord(labels, colours map[string]string, limit *preset.Threshold) (*preset.Widget, *preset.Threshold) {
	w := &preset.Widget{Kind: preset.KindStatus, Labels: map[string]string{}}
	for _, word := range labels {
		w.Labels[word] = word
	}
	if limit == nil {
		return w, nil
	}
	is := &preset.Threshold{ForSeconds: limit.ForSeconds, AlertEnabled: limit.AlertEnabled}
	band := &storage.Thresholds{Min: limit.Min, Max: limit.Max, Is: map[string]string{}}
	for _, value := range limit.Is {
		band.Is[value] = value
	}
	for _, value := range wrongStates(band, &preset.Widget{Labels: labels, States: colours}) {
		if !slices.Contains(is.Is, labels[value]) {
			is.Is = append(is.Is, labels[value])
		}
	}
	return w, is
}

// bothStates are the states wrong in either of two ways of reading one thing.
func bothStates(a, b *preset.Threshold) *preset.Threshold {
	if a == nil || b == nil {
		return cmp.Or(a, b)
	}
	both := *a
	both.Is = slices.Clone(a.Is)
	for _, word := range b.Is {
		if !slices.Contains(both.Is, word) {
			both.Is = append(both.Is, word)
		}
	}
	return &both
}

func limitDigest(t *preset.Threshold) string {
	raw, _ := json.Marshal(t)
	return string(raw)
}

func readsOf(oids []string, calcs []preset.Calc) []string {
	of := slices.Clone(oids)
	for _, c := range calcs {
		of = append(of, c.Formula)
	}
	return of
}

// asValue is a part as the limits' form and the words of the limits take one.
func (h heldPart) asValue(limit *preset.Threshold) *watchedValue {
	v := &watchedValue{session: &storage.Session{}, unit: h.unit, place: h.place, states: h.states, hand: true}
	if limit != nil {
		v.band = &storage.Thresholds{Min: limit.Min, Max: limit.Max, ForSeconds: limit.ForSeconds, AlertEnabled: limit.Alerts()}
		for _, state := range limit.Is {
			if v.band.Is == nil {
				v.band.Is = map[string]string{}
			}
			v.band.Is[state] = state
		}
	}
	return v
}

// thresholdOf is a limit as a model writes it, nil for none. The first level stays while it
// is still inside.
func thresholdOf(b *storage.Thresholds, was *preset.Threshold) *preset.Threshold {
	if b.Min == nil && b.Max == nil && len(b.Is) == 0 {
		return nil
	}
	t := &preset.Threshold{Min: b.Min, Max: b.Max, ForSeconds: b.ForSeconds}
	for state := range b.Is {
		t.Is = append(t.Is, state)
	}
	slices.SortFunc(t.Is, kit.NaturalCompare)
	if !b.AlertEnabled {
		t.AlertEnabled = new(bool)
	}
	if was != nil && len(t.Is) == 0 {
		inside := func(v *float64) *float64 {
			if v == nil || t.Min != nil && *v <= *t.Min || t.Max != nil && *v >= *t.Max {
				return nil
			}
			return v
		}
		t.WarnMin, t.WarnMax = inside(was.WarnMin), inside(was.WarnMax)
	}
	return t
}

// statesByValue is a limit on words by the values a device gives them, nil when it has none.
func statesByValue(t *preset.Threshold, labels map[string]string) *preset.Threshold {
	if t == nil {
		return nil
	}
	is := *t
	is.Is = nil
	for value, word := range labels {
		if slices.Contains(t.Is, word) {
			is.Is = append(is.Is, value)
		}
	}
	if len(is.Is) == 0 {
		return nil
	}
	slices.SortFunc(is.Is, kit.NaturalCompare)
	return &is
}

// changeModel writes the model open as change makes it, over what it was read as.
func (u *ui) changeModel(m *modelPane, change func(p *preset.Preset)) {
	if m.busy || !m.ready {
		return
	}
	p := u.watching.library
	was := m.is.Preset
	is := was
	is.Widgets = slices.Clone(was.Widgets)
	for i := range is.Widgets {
		is.Widgets[i].Columns = slices.Clone(is.Widgets[i].Columns)
	}
	change(&is)
	m.busy, m.why = true, ""
	src, read := u.app, m.is.Read
	go func() {
		now, err := src.ChangeModel(m.file, read, is)
		u.m.post(func() {
			m.busy = false
			if err != nil {
				m.why = u.presetProblem(err)
				if errors.Is(err, engine.ErrOvertaken) {
					u.readModel(m) // to be done again, on what it is
				}
				return
			}
			p.undo[m.file] = append(p.undo[m.file], was)
			m.set(now)
			u.readModels()
		})
	}()
}

// undoModel gives the model back what it was before its last change here.
func (u *ui) undoModel(m *modelPane) {
	p := u.watching.library
	list := p.undo[m.file]
	if len(list) == 0 || m.busy || !m.ready {
		return
	}
	was := list[len(list)-1]
	m.busy, m.why = true, ""
	src, read := u.app, m.is.Read
	go func() {
		now, err := src.ChangeModel(m.file, read, was)
		u.m.post(func() {
			if m.busy = false; err != nil {
				m.why = u.presetProblem(err)
				return
			}
			p.undo[m.file] = list[:len(list)-1]
			m.set(now)
			u.readModels()
		})
	}()
}

// limitOfModel opens the form of a limit on what a model holds.
func (u *ui) limitOfModel(m *modelPane, name string, h heldPart) {
	u.setLimits(name, []*watchedValue{h.asValue(h.limit)})
	u.watching.limits.keep = func(band *storage.Thresholds) {
		u.changeModel(m, func(p *preset.Preset) {
			for _, at := range h.at {
				w := &p.Widgets[at[0]]
				limit, labels := &w.Threshold, w.Labels
				if at[1] >= 0 {
					limit, labels = &w.Columns[at[1]].Threshold, w.Columns[at[1]].Labels
				}
				if *limit = thresholdOf(band, *limit); h.states != nil {
					*limit = statesByValue(*limit, labels)
				}
			}
		})
	}
}

// measureModels works out, now and then, what each model's devices would change: nothing is
// asked of any, and nothing written.
func (u *ui) measureModels(gtx C, f frame) {
	p := u.watching.library
	if !p.read || p.working || gtx.Now.Sub(p.looked) < time.Second {
		return
	}
	p.looked = gtx.Now
	sums := map[string]string{}
	for _, m := range p.list {
		if m.Problems == 0 {
			sums[m.File] = m.Sum
		}
	}
	var behind []storage.Session
	seen := fnv.New64a()
	for _, s := range f.monitor {
		if !s.Follows() || len(s.Targets) != 1 {
			continue
		}
		sum, there := sums[s.Preset.File]
		if !there || s.Preset.Model != nil && s.Preset.Model.Sum == sum {
			continue
		}
		behind = append(behind, s)
		raw, _ := json.Marshal(s.Thresholds)
		_, _ = seen.Write([]byte(s.ID + " " + sum + " " + time.Duration(s.Preset.Rev).String()))
		_, _ = seen.Write(raw)
	}
	if asked := seen.Sum64(); asked == p.asked && p.news != nil {
		u.alertsToBe(p)
		return
	} else {
		p.asked = asked
	}
	p.working = true
	src := u.app
	go func() {
		type answer struct {
			up  app.ModelUpdate
			err error
		}
		got := make([]answer, len(behind))
		var wg sync.WaitGroup
		slots := make(chan struct{}, 4)
		for i, s := range behind {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				got[i].up, got[i].err = src.DraftUpdate(context.Background(), s, app.AskNothing)
			})
		}
		wg.Wait()
		news := map[string]*modelNews{}
		for i, s := range behind {
			if got[i].err != nil && !errors.Is(got[i].err, app.ErrNotAsked) || got[i].err == nil && got[i].up.Same {
				continue
			}
			n := news[s.Preset.File]
			if n == nil {
				n = &modelNews{}
				news[s.Preset.File] = n
			}
			if got[i].err != nil {
				n.ask = append(n.ask, s)
				continue
			}
			n.updates = append(n.updates, got[i].up)
			for _, c := range preset.Changes(s.Preset.Widgets, got[i].up.Board.Widgets) {
				if !slices.ContainsFunc(n.changes, func(o preset.Change) bool { return sameChange(o, c) }) {
					n.changes = append(n.changes, c)
				}
			}
			if keepsOwn(s, got[i].up.Board.Widgets) {
				n.own++
			}
		}
		for _, n := range news {
			slices.SortStableFunc(n.changes, func(a, b preset.Change) int { return cmp.Compare(a.What, b.What) })
		}
		u.m.post(func() {
			p.working = false
			for file, n := range p.news { // what is being applied goes on being said
				if n.applying > 0 || len(n.failed) > 0 && news[file] != nil {
					if news[file] == nil {
						news[file] = &modelNews{}
					}
					news[file].applying, news[file].applied, news[file].failed = n.applying, n.applied, n.failed
				}
			}
			p.news = news
			p.version++
			u.alertsToBe(p)
		})
	}()
}

func sameChange(a, b preset.Change) bool {
	return a.What == b.What && a.Title == b.Title && a.Column == b.Column && limitDigest(a.Was) == limitDigest(b.Was) && limitDigest(a.Is) == limitDigest(b.Is)
}

// keepsOwn says that a device has a limit of its own where its model changes.
func keepsOwn(s storage.Session, is []preset.Widget) bool {
	was, now := engine.BandsOf(s.Preset.Widgets), engine.BandsOf(is)
	for reading, l := range s.Thresholds {
		if l != nil && l.Own {
			a, _ := json.Marshal(was[reading])
			b, _ := json.Marshal(now[reading])
			if string(a) != string(b) {
				return true
			}
		}
	}
	return false
}

// alertsToBe looks for what would be in alert at once, were the model open given to its
// devices, by what they were last found at.
func (u *ui) alertsToBe(p *modelsPage) {
	n := p.news[p.open]
	if n == nil {
		return
	}
	n.more = nil
	for _, up := range n.updates {
		d := u.watching.book.of[up.Target]
		if d == nil {
			continue
		}
		bands := engine.BandsOf(up.Board.Widgets)
		for _, part := range d.parts {
			for _, v := range part.values {
				b := bands[v.reading]
				if v.session.ID != up.Session || b == nil || !b.AlertEnabled || v.cond >= watch.Alert || v.band != nil && (v.band.Own || beyond(v.band, v.last)) || !beyond(b, v.last) {
					continue
				}
				n.more = append(n.more, alertToBe{d, part, v})
			}
		}
	}
}

// beyond says that a reading is not what a limit wants it to be.
func beyond(b *storage.Thresholds, last *point) bool {
	if b == nil || last == nil || last.value == nil {
		return false
	}
	_, wrong := b.Is[trim(*last.value)]
	return wrong || b.Max != nil && *last.value > *b.Max || b.Min != nil && *last.value < *b.Min
}

// applyModel gives the devices of a model what it is now: those that are asked nothing, then
// the others.
func (u *ui) applyModel(file string) {
	p := u.watching.library
	n := p.news[file]
	if n == nil || n.applying > 0 || n.devices() == 0 {
		return
	}
	n.applying, n.applied, n.failed = n.devices(), 0, nil
	updates, ask := n.updates, n.ask
	src := u.app
	done := func(target string, s storage.Session, err error) {
		if err == nil {
			u.m.putSession(s)
		}
		u.m.post(func() {
			n := p.news[file]
			if n == nil {
				return
			}
			if n.applied++; err != nil {
				n.failed = append(n.failed, u.deviceName(target)+" : "+u.presetProblem(err))
			}
		})
	}
	go func() {
		for _, up := range updates {
			s, err := src.FollowModel(up)
			done(up.Target, s, err)
		}
		var wg sync.WaitGroup
		slots := make(chan struct{}, draftsAtOnce)
		for _, s := range ask {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				up, err := src.DraftUpdate(context.Background(), s, app.AskIfNeeded)
				is := s
				if err == nil {
					is, err = src.FollowModel(up)
				}
				done(s.Targets[0], is, err)
			})
		}
		wg.Wait()
		u.m.post(func() {
			failed := 0
			if n := p.news[file]; n != nil {
				failed = len(n.failed)
				n.applying, n.applied = 0, 0
			}
			p.looked, p.asked = time.Time{}, 0
			delete(p.undo, file)
			if given := len(updates) + len(ask) - failed; given > 0 {
				u.m.tell(message{key: "native.models.applied", args: []any{"count", given}}, kit.StateGood)
			}
		})
	}()
}

// followers are the devices of each model.
func followers(sessions []storage.Session) map[string][]string {
	of := map[string][]string{}
	for _, s := range sessions {
		if s.Follows() {
			for _, t := range s.Targets {
				if !slices.Contains(of[s.Preset.File], t) {
					of[s.Preset.File] = append(of[s.Preset.File], t)
				}
			}
		}
	}
	return of
}

// modelsUpdate reads the page.
func (u *ui) modelsUpdate(gtx C, f frame) {
	p := u.watching.library
	if p.back.Clicked(gtx) {
		u.watching.library = nil
		return
	}
	if p.start.Clicked(gtx) {
		p.naming = newModelNaming(nil)
	}
	if p.ask.Clicked(gtx) {
		u.askToMakePreset()
	}
	if p.add.Clicked(gtx) {
		u.importPresets()
	}
	for {
		ev, ok := p.search.Update(gtx)
		if !ok {
			break
		}
		if _, changed := ev.(widget.ChangeEvent); changed {
			p.typedAt = gtx.Now
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(searchPause)})
		}
	}
	if !p.typedAt.IsZero() && gtx.Now.Sub(p.typedAt) >= searchPause {
		p.typedAt, p.searched = time.Time{}, strings.ToLower(strings.TrimSpace(p.search.Text()))
	}
	for _, ev := range p.table.Update(gtx) {
		if ev.Row < 0 || ev.Row >= len(p.rows) || p.rows[ev.Row].info == nil {
			continue
		}
		if ev.Kind == kit.TableClick || ev.Kind == kit.TableKey && ev.Name == "⏎" {
			if file := p.rows[ev.Row].info.File; file == p.open && ev.Kind == kit.TableClick {
				p.open, p.pane = "", nil
			} else {
				u.openModel(file)
			}
		}
	}
	if p.show != "" {
		for at, row := range p.table.Rows() {
			if row < len(p.rows) && p.rows[row].info != nil && p.rows[row].info.File == p.show {
				p.table.Show(at)
				p.show = ""
				gtx.Execute(op.InvalidateCmd{})
				break
			}
		}
	}
	u.targetsNow(gtx)
	u.measureModels(gtx, f)
	if p.pane != nil {
		if u.modelPaneUpdate(gtx, f, p.pane); u.watching.library != p {
			return // it led elsewhere
		}
	}
	u.makeModels(f)
}

// makeModels are the rows, made again when something they say has changed.
func (u *ui) makeModels(f frame) {
	p := u.watching.library
	of := followers(f.monitor)
	made := strings.Join([]string{time.Duration(p.version).String(), p.searched, u.tr.Locale(), time.Duration(u.watching.book.sessions).String()}, "\x00")
	if made == p.made {
		return
	}
	p.made = made
	p.rows = p.rows[:0]
	for _, own := range []bool{false, true} {
		title := u.tr.T("native.models.provided")
		if own {
			title = u.tr.T("native.models.yours")
		}
		var rows []modelsRow
		for i := range p.list {
			m := &p.list[i]
			if m.Provided == own || !u.modelMatches(m, p.searched) {
				continue
			}
			rows = append(rows, modelsRow{info: m, devices: len(of[m.File])})
		}
		if len(rows) == 0 {
			continue
		}
		slices.SortStableFunc(rows, func(a, b modelsRow) int {
			return cmp.Or(cmp.Compare(b.devices, a.devices), kit.NaturalCompare(presetName(u, a.info.Info), presetName(u, b.info.Info)))
		})
		p.rows = append(append(p.rows, modelsRow{title: title}), rows...)
	}
	p.table.Select(p.open)
}

// modelMatches says whether a search finds a model: by its name, by what it reads, or by
// whom it is for.
func (u *ui) modelMatches(m *app.ModelInfo, search string) bool {
	if search == "" {
		return true
	}
	texts := append([]string{presetName(u, m.Info), m.Name, m.File, m.Vendor, u.aboutModel(&m.Info)}, u.madeFor(m.Match)...)
	for _, s := range m.Shows {
		texts = append(texts, s.Title, u.word(s.Title))
		texts = append(texts, s.OIDs...)
	}
	return slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(strings.ToLower(t), search) })
}

// modelPaneUpdate reads the panel of the model open.
func (u *ui) modelPaneUpdate(gtx C, f frame, m *modelPane) {
	p := u.watching.library
	info := p.info(m.file)
	if m.close.Clicked(gtx) {
		p.open, p.pane = "", nil
		return
	}
	if info == nil {
		return
	}
	name := presetName(u, info.Info)
	if m.devices.Clicked(gtx) {
		u.watching.library = nil
		u.searchWatched(name)
		return
	}
	if m.board.Clicked(gtx) {
		for _, d := range u.watching.book.devices {
			for _, s := range d.sessions {
				if s.Follows() && s.Preset.File == m.file {
					u.dash.sel = u.dash.keyOf(s.Preset)
					u.tab.Selected = indexOf(tabDashboard)
					return
				}
			}
		}
	}
	if m.copy.Clicked(gtx) {
		p.naming = newModelNaming(nil)
		p.naming.from.Selected = 1 + slices.IndexFunc(p.bindable(), func(o app.ModelInfo) bool { return o.File == m.file })
		p.naming.name.SetText(u.tr.T("native.models.copyOf", "model", name))
	}
	if m.edit.Clicked(gtx) && m.ready {
		p.naming = newModelNaming(m)
		p.naming.name.SetText(name)
		p.naming.setEvery(m.is.Preset.IntervalSec)
	}
	if m.export.Clicked(gtx) && m.ready {
		if raw, err := json.MarshalIndent(m.is.Preset, "", "  "); err == nil {
			u.saveExport(export{name: m.file, filter: jsonFilter, data: append(raw, '\n')})
		}
	}
	if m.remove.Clicked(gtx) {
		p.removing = &modelRemoval{file: m.file, name: name, devices: len(followers(f.monitor)[m.file])}
	}
	if m.apply.Clicked(gtx) {
		u.applyModel(m.file)
	}
	if m.see.Clicked(gtx) {
		m.seen = !m.seen
	}
	if m.undo.Clicked(gtx) {
		u.undoModel(m)
	}
	if m.provided.Clicked(gtx) && m.ready {
		if was, err := u.app.ProvidedModel(m.file); err != nil {
			m.why = u.reason(err)
		} else {
			u.changeModel(m, func(p *preset.Preset) { *p = was })
		}
	}
	if m.ready {
		u.nextUpdate(gtx, m)
	}
	if m.addValue.Clicked(gtx) && m.ready {
		u.addValueTo(m.file, name)
	}
	said := u.saidBy(m.file)
	for i, l := range m.lines {
		for k, h := range l.parts {
			if clickFor(m.limits, held(i, k)).Clicked(gtx) {
				of := name + " · " + said(l.title)
				if h.column != "" {
					of += ", " + said(h.column)
				}
				u.limitOfModel(m, of, h)
			}
		}
		if clickFor(m.names, l.title).Clicked(gtx) {
			m.told[l.title] = !m.told[l.title]
		}
		if clickFor(m.drops, l.title).Clicked(gtx) && len(m.lines) > 1 {
			u.changeModel(m, func(p *preset.Preset) {
				kept := p.Widgets[:0]
				for i, w := range p.Widgets {
					if !slices.Contains(l.of, i) {
						kept = append(kept, w)
					}
				}
				p.Widgets = kept
			})
		}
	}
	if n := p.news[m.file]; n != nil && m.seen {
		for _, a := range n.more {
			if clickFor(m.alerts, a.device.address+" "+a.part.key).Clicked(gtx) {
				u.watching.library = nil
				u.watching.pane = nil
				u.openWatched(a.device.address, a.part)
				return
			}
		}
	}
}

// held names the button of a part of a line.
func held(line, part int) string { return time.Duration(line*1000 + part).String() }

func (p *modelsPage) info(file string) *app.ModelInfo {
	if i := slices.IndexFunc(p.list, func(m app.ModelInfo) bool { return m.File == file }); i >= 0 {
		return &p.list[i]
	}
	return nil
}

// bindable are the models nothing is wrong with.
func (p *modelsPage) bindable() (out []app.ModelInfo) {
	for _, m := range p.list {
		if m.Problems == 0 {
			out = append(out, m)
		}
	}
	return out
}

// saidBy is how the words of a model are said: in the window's language for those SnmpLens
// brings, and as they were written for the others.
func (u *ui) saidBy(file string) func(string) string {
	if _, ours := modelNames[file]; ours {
		return u.word
	}
	return func(word string) string { return word }
}

// searchWatched narrows the list of the devices.
func (u *ui) searchWatched(text string) {
	p := &u.watching
	p.ensure()
	p.pane = nil
	p.any = true
	p.search.SetText(text)
	p.typedAt, p.searched = time.Time{}, strings.ToLower(text)
	if p.grouping() == watchByWhat {
		p.by.Selected = 0
	}
}

// watchAgain asks a device again for what it has, and has it watched for that: a switch has
// had a module added since.
func (u *ui) watchAgain(d *watchedDevice) {
	var of []storage.Session
	for _, s := range d.sessions {
		if s.Follows() {
			of = append(of, *s)
		}
	}
	src, was, name := u.app, 0, u.deviceName(d.address)
	go func() {
		is := 0
		for _, s := range of {
			was += len(s.Series())
			up, err := src.DraftUpdate(context.Background(), s, app.AskAgain)
			if err == nil && !up.Same {
				if s, err = src.FollowModel(up); err == nil {
					u.m.putSession(s)
				}
			}
			if err != nil {
				u.m.tell(message{text: name + " : " + u.presetProblem(err)}, kit.StateBad)
				return
			}
			is += len(s.Series())
		}
		switch {
		case is > was:
			u.m.tell(message{key: "native.watch.againMore", args: []any{"device", name, "count", is - was}}, kit.StateGood)
		case is < was:
			u.m.tell(message{key: "native.watch.againFewer", args: []any{"device", name, "count", was - is}}, kit.StateGood)
		default:
			u.m.tell(message{key: "native.watch.againSame", args: []any{"device", name}}, kit.StateGood)
		}
	}()
}

// modal says that a dialog of the page is open.
func (p *modelsPage) modal() bool { return p != nil && (p.naming != nil || p.removing != nil) }
