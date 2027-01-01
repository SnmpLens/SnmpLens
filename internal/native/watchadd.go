package native

import (
	"cmp"
	"context"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"sync"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// "Watch…" is the one way anything comes to be watched: the devices are chosen, and either
// SnmpLens says which model suits each, what it would read there and how much that is, or
// one object is looked for and tried (watchobject.go).

// watchSource is what it asks of the application.
type watchSource interface {
	Recognise(ctx context.Context, targets []string, each func(app.Recognised))
	DraftModel(ctx context.Context, file, target string) (app.ModelDraft, error)
	StartModel(d app.ModelDraft, quiet bool) (storage.Session, error)
	WatchMore(target string, b engine.Board) (storage.Session, error)
}

// watchAdd is the dialog.
type watchAdd struct {
	dlg    kit.Dialog
	list   widget.List
	object bool // which of its two ways it is on
	ways   [2]widget.Clickable
	of     devicePick

	ok, cancel widget.Clickable
	// ctx is what is asked for it: closing it gives that up.
	ctx  context.Context
	stop context.CancelFunc

	models []preset.Info
	listed bool
	// known is what each device said it is, and asked those that were.
	known map[string]app.Recognised
	asked map[string]bool
	again widget.Clickable
	// given is the model a person chose for a device, in the place of the one proposed,
	// and others those they want for them all.
	given  map[string]string
	others []string
	other  kit.Select
	ticks  map[string]*widget.Bool
	opened map[string]bool
	opens  map[string]*widget.Clickable
	picks  map[string]*kit.Select

	drafts map[modelOn]*modelTry
	slots  chan struct{}
	every  kit.Select
	alerts kit.Select

	// next are the models given already to the devices added from now on, and also the tick
	// that has those started here given to them too (modelsnext.go).
	next map[string]app.NextModel
	also widget.Bool

	starting, started int
	failed            []string

	form *watchObject
	// into is the model it adds a value to, in the place of having devices watched.
	into *modelInto
}

// modelInto is the model something is added to: one of the library by its file, or a new
// one by its name.
type modelInto struct{ file, name string }

// modelOn is a model on a device, and modelTry what it would watch there.
type modelOn struct{ file, device string }

type modelTry struct {
	done    bool
	draft   app.ModelDraft
	values  int
	problem string
}

// draftsAtOnce is how many devices are asked for what a model finds there at a time.
const draftsAtOnce = 8

// watchEvery are the cadences offered: the model's own, then these.
var watchEvery = []int{0, 30_000, 60_000, 300_000, 900_000, 3_600_000}

// empty says that it is open and that nothing was chosen in it yet.
func (a *watchAdd) empty() bool {
	return a != nil && len(a.of.chosen) == 0 && a.form == nil && a.into == nil
}

// openWatch opens it, on some devices when they are known.
func (u *ui) openWatch(devices ...string) *watchAdd {
	u.closeWatch()
	a := &watchAdd{known: map[string]app.Recognised{}, asked: map[string]bool{}, given: map[string]string{}, ticks: map[string]*widget.Bool{},
		opened: map[string]bool{}, opens: map[string]*widget.Clickable{}, picks: map[string]*kit.Select{}, drafts: map[modelOn]*modelTry{}, slots: make(chan struct{}, draftsAtOnce)}
	a.list.Axis = layout.Vertical
	a.ctx, a.stop = context.WithCancel(context.Background())
	for _, d := range devices {
		a.of.chosen = append(a.of.chosen, u.oneDevice(d))
	}
	u.watching.adding = a
	src := u.app
	go func() {
		list, next := bindable(src.ListPresets()), src.NextModels()
		u.m.post(func() { a.models, a.next, a.listed = list, next, true })
	}()
	return a
}

func (u *ui) closeWatch() {
	if a := u.watching.adding; a != nil {
		a.stop()
		if a.form != nil {
			a.form.close()
		}
	}
	u.watching.adding = nil
}

func (a *watchAdd) model(file string) *preset.Info {
	i := slices.IndexFunc(a.models, func(in preset.Info) bool { return in.File == file })
	if i < 0 {
		return nil
	}
	return &a.models[i]
}

// modelRow is a model proposed, and the devices it is for.
type modelRow struct {
	*preset.Info
	devices []string
	vendors []string
	// ready are the devices it would watch, once each said what it finds there: how many
	// values, and how many requests a minute.
	ready    []*modelTry
	pending  int
	failed   int
	values   int
	requests float64
}

// modelRows are the models proposed for the devices chosen. asking is how many have not
// said yet what they are, silent those that did not answer, and followed how many are
// watched by a model already.
func (a *watchAdd) modelRows(follows map[string][]string) (rows []*modelRow, asking int, silent []string, followed int) {
	by := map[string]*modelRow{}
	add := func(file, device, vendor string) {
		if slices.Contains(follows[device], file) {
			return
		}
		r := by[file]
		if r == nil {
			in := a.model(file)
			if in == nil {
				return
			}
			r = &modelRow{Info: in}
			by[file], rows = r, append(rows, r)
		}
		r.devices = append(r.devices, device)
		if vendor != "" && !slices.Contains(r.vendors, vendor) {
			r.vendors = append(r.vendors, vendor)
			slices.Sort(r.vendors) // and not as they happen to answer
		}
	}
	for _, d := range a.of.devices() {
		r, ok := a.known[d]
		switch {
		case !ok:
			asking++
			continue
		case r.Err != nil:
			silent = append(silent, d)
			continue
		}
		own := a.given[d]
		has := slices.ContainsFunc(follows[d], func(file string) bool {
			in := a.model(file)
			return in == nil || !in.Match.Addition
		})
		if own == "" && has {
			followed++
		} else {
			add(cmp.Or(own, r.Own()), d, r.Vendor)
		}
		for _, m := range r.Models {
			if m.Addition {
				add(m.File, d, r.Vendor)
			}
		}
		for _, file := range a.others {
			add(file, d, r.Vendor)
		}
	}
	last := func(r *modelRow) int {
		switch {
		case slices.Contains(a.others, r.File):
			return 0
		case r.Match.Addition:
			return 2
		case r.File == app.AvailabilityModel:
			return 1
		}
		return 0
	}
	slices.SortStableFunc(rows, func(x, y *modelRow) int {
		return cmp.Or(cmp.Compare(last(x), last(y)), cmp.Compare(len(y.devices), len(x.devices)), strings.Compare(x.Name, y.Name))
	})
	return rows, asking, silent, followed
}

// tick says whether a model is wanted: those proposed are, and what goes beside them is
// for whoever asks.
func (a *watchAdd) tick(r *modelRow) *widget.Bool {
	b := a.ticks[r.File]
	if b == nil {
		b = &widget.Bool{Value: !r.Match.Addition || slices.Contains(a.others, r.File)}
		a.ticks[r.File] = b
	}
	return b
}

// interval is the cadence chosen, or the model's.
func (a *watchAdd) interval(models int) int {
	if i := a.every.Selected; i > 0 && i < len(watchEvery) {
		return watchEvery[i]
	}
	return models
}

// count adds up what the devices of a row said of it.
func (a *watchAdd) count(r *modelRow) {
	for _, d := range r.devices {
		t := a.drafts[modelOn{r.File, d}]
		switch {
		case t == nil || !t.done:
			r.pending++
		case t.problem != "":
			r.failed++
		default:
			r.ready = append(r.ready, t)
			r.values += t.values
			r.requests += float64(t.draft.Requests) * 60_000 / float64(a.interval(t.draft.Board.IntervalMs))
		}
	}
}

// followsNow are the models each device follows, by file.
func followsNow(sessions []storage.Session) map[string][]string {
	out := map[string][]string{}
	for _, s := range sessions {
		if s.Drawn() && s.Preset.File != "" {
			for _, t := range s.Targets {
				out[t] = append(out[t], s.Preset.File)
			}
		}
	}
	return out
}

// askWhat asks the devices chosen what they are, those that were not yet.
func (u *ui) askWhat(a *watchAdd) {
	var ask []string
	for _, d := range a.of.devices() {
		if !a.asked[d] {
			a.asked[d], ask = true, append(ask, d)
		}
	}
	if len(ask) == 0 {
		return
	}
	src := u.app
	go src.Recognise(a.ctx, ask, func(r app.Recognised) {
		u.m.post(func() { a.known[r.Target] = r })
	})
}

// tryModels works out what the models ticked would watch on their devices.
func (u *ui) tryModels(a *watchAdd, r *modelRow) {
	src := u.app
	for _, d := range r.devices {
		on := modelOn{r.File, d}
		if a.drafts[on] != nil {
			continue
		}
		t := &modelTry{}
		a.drafts[on] = t
		go func() {
			select {
			case a.slots <- struct{}{}:
				defer func() { <-a.slots }()
			case <-a.ctx.Done():
				return
			}
			draft, err := src.DraftModel(a.ctx, on.file, on.device)
			if a.ctx.Err() != nil {
				return
			}
			seen := map[string]bool{}
			for _, w := range draft.Board.Widgets {
				for _, reading := range preset.ReadBy(w) {
					seen[reading] = true
				}
			}
			u.m.post(func() {
				if t.done, t.draft, t.values = true, draft, len(seen); err != nil {
					t.problem = u.reason(err)
				}
			})
		}()
	}
}

// watchAddUpdate reads the dialog, and says what is proposed.
func (u *ui) watchAddUpdate(gtx C, a *watchAdd, f frame) (rows []*modelRow, asking int, silent []string, followed int) {
	for i := range a.ways {
		if a.ways[i].Clicked(gtx) && a.starting == 0 && a.into == nil {
			a.object = i == 1
		}
	}
	if a.object {
		return nil, 0, nil, 0
	}
	if a.again.Clicked(gtx) {
		for d, r := range a.known {
			if r.Err != nil {
				delete(a.known, d)
				delete(a.asked, d)
			}
		}
		for on, t := range a.drafts {
			if t.problem != "" {
				delete(a.drafts, on)
			}
		}
	}
	u.askWhat(a)
	rows, asking, silent, followed = a.modelRows(followsNow(f.monitor))
	if a.other.Update(gtx, len(a.models)+1) {
		if i := a.other.Selected - 1; i >= 0 && i < len(a.models) && !slices.Contains(a.others, a.models[i].File) {
			a.others = append(a.others, a.models[i].File)
			a.ticks[a.models[i].File] = &widget.Bool{Value: true}
		}
		a.other.Selected = 0
	}
	a.every.Update(gtx, len(watchEvery))
	a.alerts.Update(gtx, 2)
	for _, r := range rows {
		if clickFor(a.opens, r.File).Clicked(gtx) {
			a.opened[r.File] = !a.opened[r.File]
		}
		if a.tick(r).Value {
			u.tryModels(a, r)
		}
		a.count(r)
		if !a.opened[r.File] {
			continue
		}
		for _, d := range r.devices {
			s := a.picks[d]
			if s == nil {
				continue
			}
			if s.Update(gtx, len(a.models)) && s.Selected < len(a.models) {
				a.given[d] = a.models[s.Selected].File
			}
		}
	}
	if a.ok.Clicked(gtx) && a.starting == 0 {
		u.startModels(a, rows)
	}
	return rows, asking, silent, followed
}

// startModels has the devices watched as the rows ticked say.
func (u *ui) startModels(a *watchAdd, rows []*modelRow) {
	var drafts []app.ModelDraft
	devices := map[string]bool{}
	for _, r := range rows {
		if !a.tick(r).Value {
			continue
		}
		for _, t := range r.ready {
			d := t.draft
			d.Board.IntervalMs = a.interval(d.Board.IntervalMs)
			drafts = append(drafts, d)
			devices[d.Target] = true
		}
	}
	if len(drafts) == 0 {
		return
	}
	a.starting, a.started, a.failed = len(drafts), 0, nil
	if files, to, _ := u.nextOf(a, rows); a.also.Value && len(files) > 0 {
		u.giveNext(&to, files...)
	}
	src, quiet := u.app, a.alerts.Selected == 1
	go func() {
		var wg sync.WaitGroup
		slots := make(chan struct{}, draftsAtOnce)
		for _, d := range drafts {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				_, err := src.StartModel(d, quiet)
				u.m.post(func() {
					if a.started++; err != nil {
						a.failed = append(a.failed, u.deviceName(d.Target)+" : "+u.reason(err))
					}
				})
			})
		}
		wg.Wait()
		u.m.post(func() {
			a.starting = 0
			u.m.reloadSoon(false)
			if len(a.failed) > 0 {
				return // it says so, and what is left is still proposed
			}
			if u.watching.adding == a {
				u.closeWatch()
			}
			u.m.tell(message{key: "native.watch.new.done", args: []any{"count", len(devices)}}, kit.StateGood)
		})
	}()
}

// watchAddView draws the dialog.
func (u *ui) watchAddView(gtx C, a *watchAdd, f frame) {
	th, tr := u.th, u.tr
	c := th.C
	over := a.form != nil && a.form.calc != nil
	if !over && (a.dlg.Dismissed(gtx) || a.cancel.Clicked(gtx)) {
		u.closeWatch()
		return
	}
	u.targetsNow(gtx)
	u.watchPlaces(gtx)
	rows, asking, silent, followed := u.watchAddUpdate(gtx, a, f)
	watched := watchedNow(f.monitor)
	devices := a.of.devices()
	if a.object {
		if a.form == nil {
			a.form = u.newWatchObject()
		}
		u.watchObjectUpdate(gtx, a.form, devices)
	}
	way := func(i int, mark, title, hint string) layout.Widget {
		on := a.object == (i == 1)
		return func(gtx C) D {
			return th.Among(gtx, &a.ways, &a.ways[i], "", on, func(gtx C) D {
				pointer.CursorPointer.Add(gtx.Ops)
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				edge, bg := c.Border, c.Cell
				if on {
					edge, bg = c.Accent, kit.Mix(c.Accent, c.Cell, 0.10)
				}
				return u.boxed(gtx, bg, edge, 12, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, mark, 20, c.Accent) }),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(th.Label(14, c.Text, title).Bold().Layout),
								layout.Rigid(th.Label(12, c.Muted, hint).Wrapped(2).Layout))
						}))
				})
			})
		}
	}
	body := func(gtx C) D {
		return material.List(th.Material(), &a.list).Layout(gtx, 1, func(gtx C, _ int) D {
			return layout.UniformInset(18).Layout(gtx, func(gtx C) D {
				head, hint := tr.T("native.watch.new.devices"), tr.T("native.watch.new.devicesHint")
				if a.into != nil {
					head, hint = tr.T("native.models.example"), tr.T("native.models.exampleHint")
				}
				parts := []layout.Widget{
					func(gtx C) D {
						return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
							layout.Rigid(u.grpHead(head)),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Flexed(1, th.Label(12, c.Muted, hint).Layout))
					},
					func(gtx C) D { return u.devicePickView(gtx, &a.of, watched) },
				}
				if a.into == nil {
					parts = append([]layout.Widget{side(way(0, "layers", tr.T("native.watch.new.model"), tr.T("native.watch.new.modelHint")),
						way(1, "search", tr.T("native.watch.new.object"), tr.T("native.watch.new.objectHint")))}, parts...)
				}
				if a.object {
					parts = append(parts, func(gtx C) D { return u.watchObjectView(gtx, a.form) })
				} else if len(devices) > 0 {
					parts = append(parts, func(gtx C) D { return u.proposalsView(gtx, a, rows, len(devices), asking, silent, followed) })
				}
				return u.rows(gtx, 14, parts...)
			})
		})
	}
	foot := func(gtx C) D {
		if a.object {
			return u.watchObjectFoot(gtx, a)
		}
		return u.watchAddFoot(gtx, a, rows)
	}
	title, mark := tr.T("native.watch.new.title"), "activity"
	if a.into != nil {
		title, mark = tr.T("native.models.addTo", "model", a.into.name), "layers"
	}
	th.Dialog(&a.dlg, title).WithIcon(mark).Wide(1000).Layout(gtx, body, foot)
	if a.form != nil {
		u.calcView(gtx, a.form.calc)
	}
}

// proposalsView is what SnmpLens proposes for the devices chosen.
func (u *ui) proposalsView(gtx C, a *watchAdd, rows []*modelRow, of, asking int, silent []string, followed int) D {
	th, tr := u.th, u.tr
	c := th.C
	parts := []layout.Widget{func(gtx C) D {
		said := tr.T("native.watch.new.answered", "count", of-asking-len(silent), "of", of)
		children := []layout.FlexChild{
			layout.Rigid(u.grpHead(tr.T("native.watch.new.proposed"))),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(12, c.Muted, tr.T("native.watch.new.proposedHint")).Layout),
			layout.Rigid(th.Label(12, c.TextLight, said).Layout),
		}
		if len(silent) > 0 && asking == 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(func(gtx C) D { return u.smallIcon(gtx, &a.again, "refresh-cw", c.Muted) }))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	}}
	if len(rows) > 0 {
		parts = append(parts, func(gtx C) D { return u.modelTable(gtx, a, rows) })
	}
	var notes []string
	if len(silent) > 0 {
		names := make([]string, 0, 3)
		for _, d := range silent[:min(3, len(silent))] {
			names = append(names, u.deviceName(d))
		}
		notes = append(notes, tr.T("native.watch.new.silent", "count", len(silent), "names", strings.Join(names, ", ")))
	}
	if followed > 0 {
		notes = append(notes, tr.T("native.watch.new.followed", "count", followed))
	}
	for _, r := range rows {
		if r.File == app.AvailabilityModel && !slices.Contains(a.others, r.File) {
			notes = append(notes, tr.T("native.watch.new.unknown", "count", len(r.devices)))
		}
	}
	for _, n := range notes {
		parts = append(parts, u.sub(n))
	}
	if len(rows) > 0 || followed > 0 {
		cadences := []string{tr.T("native.watch.new.asModel")}
		for _, ms := range watchEvery[1:] {
			cadences = append(cadences, tr.T("native.watch.new.every", "time", cadence(ms)))
		}
		models := []string{tr.T("native.watch.new.other")}
		for _, m := range a.models {
			models = append(models, presetName(u, m))
		}
		parts = append(parts, side(
			u.fld(tr.T("native.watch.new.read"), th.Select(&a.every, cadences...).Layout, ""),
			u.fld(tr.T("native.watch.new.limits"), th.Select(&a.alerts, tr.T("native.watch.new.limitsModel"), tr.T("native.watch.new.limitsQuiet")).Layout, ""),
			u.fld(tr.T("native.watch.new.more"), th.Select(&a.other, models...).Layout, "")))
	}
	if tick := u.nextTick(a, rows); tick != nil {
		parts = append(parts, tick)
	}
	for i, why := range a.failed {
		if i == 5 {
			break
		}
		parts = append(parts, th.Label(12, c.Bad, u.whyNot(why)).Wrapped(2).Layout)
	}
	return u.rows(gtx, 10, parts...)
}

// aboutModel is what a model reads, by the parts of a device.
func (u *ui) aboutModel(in *preset.Info) string {
	var of []watch.Family
	for _, s := range in.Shows {
		if f := watch.Of(s.OIDs, s.Unit).Called(s.Title).Family; f != watch.System && !slices.Contains(of, f) {
			of = append(of, f)
		}
	}
	if len(of) == 0 {
		return u.tr.T("native.watch.new.answersOrNot")
	}
	slices.SortFunc(of, func(a, b watch.Family) int { return cmp.Compare(familyAt(a), familyAt(b)) })
	words := make([]string, len(of))
	for i, f := range of {
		if words[i] = u.tr.T(familyNames[f]); i > 0 && f != watch.Wireless && u.tr.Locale() != "de" {
			words[i] = strings.ToLower(words[i])
		}
	}
	return strings.Join(words, ", ")
}

// The widths of the table of the models: those the names and what they read share, and
// what the others take.
const (
	modelDevicesW unit.Dp = 110
	modelByW      unit.Dp = 170
	modelValuesW  unit.Dp = 90
	// modelDevicesShown is how many devices a model that is opened lists.
	modelDevicesShown = 60
)

func (u *ui) modelTable(gtx C, a *watchAdd, rows []*modelRow) D {
	th, tr := u.th, u.tr
	c := th.C
	narrow := gtx.Constraints.Max.X < gtx.Dp(760)
	line := func(gtx C, cells [5]layout.Widget, last layout.Widget) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		full := cells[1]
		cells[1] = func(gtx C) D { gtx.Constraints.Min.X = gtx.Constraints.Max.X; return full(gtx) }
		first := cells[0]
		cells[0] = func(gtx C) D { gtx.Constraints.Min.X = gtx.Constraints.Max.X; return first(gtx) }
		children := []layout.FlexChild{layout.Flexed(0.36, cells[0]), layout.Rigid(layout.Spacer{Width: 10}.Layout)}
		if !narrow {
			children = append(children, layout.Flexed(0.64, cells[1]), layout.Rigid(layout.Spacer{Width: 10}.Layout))
		}
		children = append(children, column(gtx.Dp(modelDevicesW), cells[2]), layout.Rigid(layout.Spacer{Width: 10}.Layout))
		if !narrow {
			children = append(children, column(gtx.Dp(modelByW), cells[3]), layout.Rigid(layout.Spacer{Width: 10}.Layout))
		}
		children = append(children, column(gtx.Dp(modelValuesW), func(gtx C) D { return layout.E.Layout(gtx, cells[4]) }), layout.Rigid(layout.Spacer{Width: 6}.Layout), column(gtx.Dp(24), last))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	}
	head := func(key string) layout.Widget { return th.Label(12, c.Muted, tr.T(key)).Layout }
	return u.boxed(gtx, c.Card, c.Border, 0, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		parts := []layout.FlexChild{layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 7, Bottom: 7, Left: 12, Right: 8}.Layout(gtx, func(gtx C) D {
				return line(gtx, [5]layout.Widget{head("native.watch.new.col.model"), head("native.watch.new.col.reads"), head("native.watch.new.col.devices"),
					head("native.watch.new.col.by"), head("native.watch.new.col.values")}, func(gtx C) D { return D{Size: gtx.Constraints.Min} })
			})
		})}
		for _, r := range rows {
			tick := a.tick(r)
			ink := c.TextLight
			if !tick.Value {
				ink = c.Muted
			}
			values := "—"
			switch {
			case !tick.Value:
			case r.pending > 0:
				values = tr.T("native.watch.new.counting")
			default:
				if values = counted(r.values, tr.Locale()); r.Match.Addition {
					values = "+ " + values
				}
			}
			slices.Sort(r.vendors)
			by := strings.Join(r.vendors, ", ")
			if u.anon.on && by != "" {
				by = "—" // a make names a device as plainly as its name
			}
			mark := "chevron-right"
			if a.opened[r.File] {
				mark = "chevron-down"
			}
			parts = append(parts, layout.Rigid(th.Rule), layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 8}.Layout(gtx, func(gtx C) D {
					return line(gtx, [5]layout.Widget{
						th.Checkbox(tick, presetName(u, *r.Info)).Layout,
						th.Label(13, ink, u.aboutModel(r.Info)).Wrapped(2).Layout,
						th.Label(13, ink, tr.T("native.watch.devices", "count", len(r.devices))).Layout,
						th.Label(12, c.Muted, by).Layout,
						th.Code(13, ink, values).Layout,
					}, func(gtx C) D {
						open := a11y.Said{Role: a11y.Button, Name: presetName(u, *r.Info), State: a11y.Opens | a11y.Open.When(a.opened[r.File])}
						return th.As(gtx, open, func(gtx C) D { return u.smallIconLaid(gtx, clickFor(a.opens, r.File), mark, c.Muted) })
					})
				})
			}))
			if a.opened[r.File] {
				parts = append(parts, layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 34, Right: 12, Bottom: 10}.Layout(gtx, func(gtx C) D { return u.modelDevices(gtx, a, r) })
				}))
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	})
}

// modelDevices are the devices a model is proposed for, each with what it said it is, and
// another model for it when that was understood wrong.
func (u *ui) modelDevices(gtx C, a *watchAdd, r *modelRow) D {
	th, tr := u.th, u.tr
	c := th.C
	names := make([]string, len(a.models))
	at := 0
	for i, m := range a.models {
		if names[i] = presetName(u, m); m.File == r.File {
			at = i
		}
	}
	var rows []layout.Widget
	for i, d := range r.devices {
		if i == modelDevicesShown {
			rows = append(rows, u.sub(tr.T("native.pick.more", "count", len(r.devices)-i)))
			break
		}
		about := a.known[d].Describe
		if u.anon.on {
			about = ""
		}
		ink := c.Muted
		if t := a.drafts[modelOn{r.File, d}]; t != nil && t.done {
			if t.problem != "" {
				about, ink = u.whyNot(t.problem), c.Bad
			} else {
				about = tr.T("native.watch.values", "count", t.values) + " · " + about
			}
		}
		rows = append(rows, func(gtx C) D {
			children := []layout.FlexChild{
				layout.Flexed(0.3, th.Label(13, c.Text, u.deviceName(d)).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(0.7, th.Label(12, ink, strings.Join(strings.Fields(about), " ")).Layout),
			}
			if !r.Match.Addition && !slices.Contains(a.others, r.File) {
				s := a.picks[d]
				if s == nil {
					s = &kit.Select{}
					a.picks[d] = s
				}
				if !s.Open() {
					s.Selected = at
				}
				children = append(children, layout.Rigid(layout.Spacer{Width: 10}.Layout), layout.Rigid(th.Select(s, names...).Wide(220).Layout))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		})
	}
	return u.rows(gtx, 6, rows...)
}

// watchAddFoot is what all that is ticked comes to, and the button that has it watched.
func (u *ui) watchAddFoot(gtx C, a *watchAdd, rows []*modelRow) D {
	th, tr := u.th, u.tr
	devices := map[string]bool{}
	values, pending := 0, 0
	requests := 0.0
	for _, r := range rows {
		if !a.tick(r).Value {
			continue
		}
		pending += r.pending
		values += r.values
		requests += r.requests
		for _, t := range r.ready {
			devices[t.draft.Target] = true
		}
	}
	said := ""
	switch {
	case a.starting > 0:
		said = tr.T("native.watch.new.starting", "count", a.started, "of", a.starting)
	case pending > 0:
		said = tr.T("native.watch.new.reading", "count", pending)
	case values > 0:
		said = tr.T("native.watch.new.sum", "values", values, "requests", max(1, int(math.Round(requests))))
	}
	go1 := tr.T("native.watch.new.go", "count", len(devices))
	return u.saidFoot(gtx, said, &a.cancel, th.Button(&a.ok, kit.Primary, go1).WithIcon("play").Off(a.starting > 0 || pending > 0 || len(devices) == 0))
}

// saidFoot is a dialog's foot: what it comes to, then its buttons.
func (u *ui) saidFoot(gtx C, said string, cancel *widget.Clickable, ok kit.ButtonStyle) D {
	th := u.th
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			return th.Label(12, th.C.TextLight, said).Wrapped(2).Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(th.Button(cancel, kit.Secondary, u.tr.T("common.cancel")).Layout),
		layout.Rigid(layout.Spacer{Width: 10}.Layout),
		layout.Rigid(ok.Layout))
}

// boxed is something in a frame of its own colour.
func (u *ui) boxed(gtx C, bg, edge color.NRGBA, pad unit.Dp, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, w)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, bg, r, gtx.Dp(6))
	kit.Outline(gtx, edge, r, gtx.Dp(6), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}
