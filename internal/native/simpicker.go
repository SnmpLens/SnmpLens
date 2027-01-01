package native

import (
	"image"
	"strings"
	"time"
	"unicode"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"golang.org/x/text/unicode/norm"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
)

// ModelPicker.svelte and RecordForm.svelte: the models searched, by
// category, one chosen, a custom one exported or deleted; models imported;
// a real device recorded into one.

type pickerForm struct {
	search                        widget.Editor
	category                      string
	all                           widget.Clickable
	chips, options                map[string]*widget.Clickable
	importIt, record, export, del widget.Clickable
	confirmDelete                 string
	busy, recordOpen              bool
	rec                           recordForm
	list                          kit.Rows
}

type recordForm struct {
	target, name, vendor widget.Editor
	category             kit.Select
	start, stop, cancel  widget.Clickable
	recording, stopping  bool
	targets              []string
}

func (p *pickerForm) init() {
	single(&p.search, "")
	p.chips, p.options = map[string]*widget.Clickable{}, map[string]*widget.Clickable{}
	p.list.Axis = layout.Vertical
}

func clickIn(m map[string]*widget.Clickable, key string) *widget.Clickable {
	c := m[key]
	if c == nil {
		c = new(widget.Clickable)
		m[key] = c
	}
	return c
}

// fold is fold: lower case, the accents taken off.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// filterModels is filterModels: every word of the query found in what the
// model is called, by whom, what it is, its category and what it sends.
func (u *ui) filterModels(query, category string) []simulator.ModelInfo {
	words := strings.Fields(fold(query))
	var out []simulator.ModelInfo
	for _, m := range u.sim.models {
		if category != "" && m.Category != category {
			continue
		}
		parts := []string{u.modelName(&m, m.ID), m.Vendor, u.modelDescription(&m), u.categoryName(m.Category), m.ID}
		for _, n := range m.Notifications {
			parts = append(parts, n.Name)
		}
		text := fold(strings.Join(parts, " "))
		ok := true
		for _, w := range words {
			if !strings.Contains(text, w) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, m)
		}
	}
	return out
}

func (u *ui) updatePicker(gtx C, news simNews) {
	d := &u.sim
	e := d.editor
	p := &e.picker
	src := u.app
	shown := u.filterModels(p.search.Text(), p.category)
	if p.all.Clicked(gtx) {
		p.category = ""
	}
	for _, c := range categoryOrder(d.models) {
		if clickIn(p.chips, c).Clicked(gtx) {
			if p.category == c {
				p.category = ""
			} else {
				p.category = c
			}
		}
	}
	for _, m := range shown {
		if clickIn(p.options, m.ID).Clicked(gtx) && m.ID != e.model {
			p.confirmDelete = ""
			u.chooseModel(m.ID)
		}
	}
	// The arrows move through the models found and Enter takes one, from the
	// search field, as onSearchKey does.
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &p.search, Name: key.NameDownArrow},
			key.Filter{Focus: &p.search, Name: key.NameUpArrow})
		if !ok {
			break
		}
		if k, ok := ev.(key.Event); ok && k.State == key.Press && len(shown) > 0 {
			at := -1
			for i, m := range shown {
				if m.ID == e.model {
					at = i
				}
			}
			next := 0
			if k.Name == key.NameDownArrow && at >= 0 {
				next = min(at+1, len(shown)-1)
			} else if k.Name == key.NameUpArrow {
				next = max(at-1, 0)
			}
			u.chooseModel(shown[next].ID)
			p.list.ScrollTo(next)
		}
	}
	for {
		ev, ok := p.search.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok && len(shown) > 0 && !slicesContainsModel(shown, e.model) {
			u.chooseModel(shown[0].ID)
		}
	}
	if p.importIt.Clicked(gtx) && !p.busy {
		p.busy = true
		gen := d.gen
		go func() {
			results, err := src.ImportSimulatorModelsDialog()
			if err != nil {
				u.m.tell(plainError(err), kit.StateBad)
			}
			u.report(modelImportReport(results))
			list, icons := src.ListSimulatorModels(), decodeIcons(src.ListSimulatorModelIcons())
			u.m.post(func() {
				if d.gen != gen {
					return
				}
				d.models, d.icons = list, icons
				p.busy = false
				for _, r := range results {
					if r.Success {
						u.chooseModel(r.ModelID)
						break
					}
				}
			})
		}()
	}
	if p.record.Clicked(gtx) && !p.rec.recording {
		p.recordOpen = !p.recordOpen
		if p.recordOpen {
			u.openRecord()
		}
	}
	if sel := u.modelOf(e.model); sel != nil && sel.Custom {
		name := u.modelName(sel, sel.ID)
		id := sel.ID
		if p.export.Clicked(gtx) && !p.busy {
			go func() {
				path, err := src.SimulatorExportModelDialog(id)
				switch {
				case err != nil:
					u.m.tell(plainError(err), kit.StateBad)
				case path != "":
					u.m.tell(message{key: "simulator.models.exported", args: []any{"name", name, "path", path}}, kit.StateGood)
				}
			}()
		}
		if p.del.Clicked(gtx) && !p.busy && devicesOfModel(d.devices, id) == 0 {
			if p.confirmDelete != id {
				p.confirmDelete = id
			} else {
				p.confirmDelete = ""
				gen := d.gen
				go func() {
					if err := src.SimulatorDeleteModel(id); err != nil {
						u.m.tell(plainError(err), kit.StateBad)
						return
					}
					list, icons := src.ListSimulatorModels(), decodeIcons(src.ListSimulatorModelIcons())
					u.m.tell(message{key: "simulator.models.deleted", args: []any{"name", name}}, kit.StateGood)
					u.m.post(func() {
						if d.gen != gen {
							return
						}
						d.models, d.icons = list, icons
						if d.editor != nil && d.editor.model == id {
							next := "linux-server"
							if len(list) > 0 {
								next = list[0].ID
							}
							u.chooseModel(next)
						}
					})
				}()
			}
		}
	}
	u.updateRecord(gtx, news)
}

func slicesContainsModel(list []simulator.ModelInfo, id string) bool {
	for _, m := range list {
		if m.ID == id {
			return true
		}
	}
	return false
}

func devicesOfModel(devices []app.SimulatedDevice, id string) int {
	n := 0
	for _, d := range devices {
		if d.Model == id {
			n++
		}
	}
	return n
}

// openRecord fills the recording's form: the first enabled target, and
// the network as its category.
func (u *ui) openRecord() {
	r := &u.sim.editor.picker.rec
	book := u.app.Targets()
	r.targets = nil
	for _, t := range book.List {
		if t.Enabled {
			r.targets = append(r.targets, t.Address)
		}
	}
	first := ""
	if len(r.targets) > 0 {
		first = r.targets[0]
	}
	single(&r.target, first)
	single(&r.name, "")
	single(&r.vendor, "")
	r.category = kit.Select{Selected: max(0, indexIn(simCategories, "network"))}
}

func (u *ui) updateRecord(gtx C, news simNews) {
	d := &u.sim
	p := &d.editor.picker
	r := &p.rec
	src, tr := u.app, u.tr
	r.category.Update(gtx, len(simCategories))
	if r.cancel.Clicked(gtx) {
		p.recordOpen = false
	}
	if r.stop.Clicked(gtx) && r.recording {
		r.stopping = true
		go src.SimulatorCancelRecording()
	}
	target, name := strings.TrimSpace(r.target.Text()), strings.TrimSpace(r.name.Text())
	if r.start.Clicked(gtx) && !r.recording && target != "" && name != "" {
		r.recording, r.stopping = true, false
		vendor, category := strings.TrimSpace(r.vendor.Text()), simCategories[r.category.Selected]
		description := tr.T("simulator.record.description", "target", target, "date", localDate(tr.Locale(), time.Now()))
		shown := u.anon.shownSecret(target)
		gen := d.gen
		go func() {
			result, err := src.RecordSimulatedDevice(target, name, description, vendor, category)
			var list []simulator.ModelInfo
			if err == nil {
				u.report(modelImportReport([]app.SimulatorModelImportResult{result}))
				list = src.ListSimulatorModels()
			}
			u.m.post(func() {
				if d.gen != gen {
					return
				}
				r.recording = false
				if err != nil {
					if r.stopping {
						u.m.tell(message{key: "simulator.record.stopped"}, kit.StateValue)
					} else {
						u.m.tell(message{key: "simulator.record.failed", args: []any{"target", shown, "error", u.reason(err)}}, kit.StateBad)
					}
					return
				}
				d.models = list
				if result.Success && d.editor != nil {
					d.editor.picker.recordOpen = false
					u.chooseModel(result.ModelID)
				}
			})
		}()
	}
}

// localDate is toLocaleDateString for the window's language: the day as
// each of the five writes it.
func localDate(locale string, t time.Time) string {
	switch locale {
	case "en":
		return t.Format("1/2/2006")
	case "de":
		return t.Format("2.1.2006")
	case "zh":
		return t.Format("2006/1/2")
	case "es":
		return t.Format("2/1/2006")
	}
	return t.Format("02/01/2006")
}

// pickerView is the model picker, on the Device tab of a new device.
func (u *ui) pickerView(gtx C) D {
	d := &u.sim
	e := d.editor
	p := &e.picker
	th, tr := u.th, u.tr
	c := th.C
	shown := u.filterModels(p.search.Text(), p.category)
	parts := []layout.Widget{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Field(&p.search, tr.T("simulator.picker.search")).WithIcon("search").Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&p.importIt, kit.Tertiary, tr.T("simulator.picker.import")).WithIcon("upload").Smaller().Off(p.busy).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Button(&p.record, kit.Tertiary, tr.T("simulator.picker.record")).WithIcon("circle-dot").Smaller().
					On(p.recordOpen || p.rec.recording).Off(p.busy && !p.rec.recording).Layout),
			)
		},
	}
	if p.recordOpen || p.rec.recording {
		parts = append(parts, u.recordView)
	}
	chips := []func(C) D{
		func(gtx C) D {
			return u.chip(gtx, &p.all, tr.T("simulator.picker.all"), p.category == "", c.Accent, false, nil)
		},
	}
	for _, cat := range categoryOrder(d.models) {
		click := clickIn(p.chips, cat)
		label := u.categoryName(cat)
		glyph := categoryIcon(cat)
		chips = append(chips, func(gtx C) D {
			return u.chip(gtx, click, label, p.category == cat, c.Accent, false, func(gtx C) D {
				return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 12, c.Muted) })
			})
		})
	}
	parts = append(parts, func(gtx C) D { return kit.Flow(gtx, 6, chips...) })
	parts = append(parts, func(gtx C) D {
		gtx.Constraints.Max.Y = gtx.Dp(260)
		gtx.Constraints.Min.Y = 0
		m := op.Record(gtx.Ops)
		dims := th.Rows(gtx, &p.list, len(shown), func(i int) event.Tag { return clickIn(p.options, shown[i].ID) }, func(gtx C, i int) D {
			return u.modelOption(gtx, shown[i], clickIn(p.options, shown[i].ID), shown[i].ID == e.model)
		})
		call := m.Stop()
		dims.Size.X = gtx.Constraints.Max.X
		r := image.Rectangle{Max: dims.Size}
		kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
		call.Add(gtx.Ops)
		return dims
	})
	if len(shown) == 0 {
		parts = append(parts, th.Label(13, c.Muted, tr.T("simulator.picker.noMatch", "query", p.search.Text())).Layout)
	}
	if sel := u.modelOf(e.model); sel != nil {
		parts = append(parts, func(gtx C) D { return u.modelDetail(gtx, sel) })
	}
	return u.rows(gtx, 10, parts...)
}

func (u *ui) modelOption(gtx C, m simulator.ModelInfo, click *widget.Clickable, selected bool) D {
	th, tr := u.th, u.tr
	c := th.C
	sub := u.categoryName(m.Category)
	if m.Vendor != "" {
		sub = m.Vendor + " · " + sub
	}
	return th.Among(gtx, nil, click, "", selected, func(gtx C) D {
		m2 := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return u.modelIcon(gtx, m.Category, m.ID, 34) }),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return u.rows(gtx, 2,
						th.Label(13, c.Text, u.modelName(&m, m.ID)).Medium().Layout,
						func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(th.Label(12, c.Muted, sub).Layout),
								layout.Rigid(func(gtx C) D {
									if !m.Custom {
										return D{}
									}
									return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D {
										return u.simChip(gtx, tr.T("simulator.picker.custom"), false)
									})
								}),
							)
						},
					)
				}),
			)
		})
		call := m2.Stop()
		r := image.Rectangle{Max: dims.Size}
		switch {
		case selected:
			kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.14), r, 0)
		case click.Hovered():
			kit.Fill(gtx, c.Hover(), r, 0)
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// modelDetail is .detail: the model chosen, what it is and what it sends,
// and for a custom one its export and its deletion.
func (u *ui) modelDetail(gtx C, m *simulator.ModelInfo) D {
	d := &u.sim
	p := &d.editor.picker
	th, tr := u.th, u.tr
	c := th.C
	var sends []string
	for _, n := range m.Notifications {
		sends = append(sends, n.Name)
	}
	inUse := devicesOfModel(d.devices, m.ID)
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.modelIcon(gtx, m.Category, m.ID, 56) }),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Flexed(1, func(gtx C) D {
			return u.rows(gtx, 4,
				th.Label(14, c.Text, u.modelName(m, m.ID)).Bold().Layout,
				th.Label(13, c.TextLight, u.modelDescription(m)).Wrapped(8).Layout,
				func(gtx C) D {
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: 2, Right: 4}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "radio", 12, c.Muted) })
						}),
						layout.Flexed(1, th.Label(12, c.Muted, strings.Join(sends, " · ")).Wrapped(6).Layout),
					)
				},
			)
		}),
		layout.Rigid(func(gtx C) D {
			if !m.Custom {
				return D{}
			}
			del := th.IconButton(&p.del, "trash-2").Off(inUse > 0 || p.busy)
			if p.confirmDelete == m.ID {
				del = th.Button(&p.del, kit.Danger, tr.T("simulator.confirmDelete")).Smaller()
			}
			return kit.Flow(gtx, 4, th.IconButton(&p.export, "download").Off(p.busy).Layout, del.Layout)
		}),
	)
}

// recordView is RecordForm.svelte.
func (u *ui) recordView(gtx C) D {
	r := &u.sim.editor.picker.rec
	th, tr := u.th, u.tr
	c := th.C
	off := r.recording
	cats := make([]string, len(simCategories))
	for i, cat := range simCategories {
		cats[i] = u.categoryName(cat)
	}
	ready := strings.TrimSpace(r.target.Text()) != "" && strings.TrimSpace(r.name.Text()) != ""
	var foot layout.Widget
	if r.recording {
		count := u.m.simNews().recorded
		foot = func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, c.TextLight, tr.T("simulator.record.progress", "count", count)).Layout),
				layout.Rigid(th.Button(&r.stop, kit.Secondary, tr.T("simulator.record.stop")).WithIcon("square").Smaller().Layout),
			)
		}
	} else {
		foot = func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&r.cancel, kit.Secondary, tr.T("common.cancel")).Smaller().Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&r.start, kit.Primary, tr.T("simulator.record.start")).WithIcon("circle-dot").Smaller().Off(!ready).Layout),
			)
		}
	}
	return th.Card(gtx, 12, func(gtx C) D {
		return u.rows(gtx, 10,
			u.iconNote("circle-dot", tr.T("simulator.record.hint")),
			func(gtx C) D {
				return u.formGrid(gtx,
					u.fld(tr.T("simulator.record.target"), th.Field(&r.target, "").Code().Off(off).Layout, ""),
					u.fld(tr.T("simulator.record.name"), th.Field(&r.name, "").Off(off).Layout, ""),
					u.fld(tr.T("simulator.record.vendor"), th.Field(&r.vendor, "").Off(off).Layout, ""),
					u.fld(tr.T("simulator.record.category"), th.Select(&r.category, cats...).Off(off).Layout, ""),
				)
			},
			foot,
		)
	})
}
