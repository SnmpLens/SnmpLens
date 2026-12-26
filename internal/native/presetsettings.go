package native

import (
	"image"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
)

// The Presets section of the settings is PresetSettings.svelte: the library
// of dashboard presets, each opened on what it polls, how often, what it draws
// and what that costs before anything is bound, and the backgrounds a map
// draws over. Nothing here starts a poll.

// presetSettingsSource is what the section asks of the application, beside
// ListPresets, which the Targets dialog asks too.
type presetSettingsSource interface {
	ReadPreset(name string) (app.PresetDetail, error)
	ImportPresetFiles(paths []string) []app.PresetImportResult
	DeletePreset(name string) error
	ListMapAssets() []app.AssetInfo
	ImportMapAssets(paths []string) []app.AssetImportResult
	DeleteMapAsset(name string) error
}

type presetsForm struct {
	gen         int
	read        bool
	presets     []preset.Info
	backgrounds []app.AssetInfo
	open        string
	detail      *app.PresetDetail
	loading     bool
	add, addBg  widget.Clickable
	make        widget.Clickable
	rows        map[string]*presetClicks
	// widgets is the open preset's table of widgets, version its detail's.
	widgets kit.Table
	version int
}

type presetClicks struct{ head, remove widget.Clickable }

// presetKey is a key of the preset vocabulary Go serves, which
// frontend/tests/presetkeys.test.mjs holds to en.json, as it holds the
// problems Validate reports: a widget's kind.
func presetKey(prefix, s string) string { return prefix + s }

// presetArgs are a problem's values as the translator takes them.
func presetArgs(m map[string]string) []any {
	var out []any
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, k, m[k])
	}
	return out
}

// readPresets reads the library and the backgrounds.
func (u *ui) readPresets() {
	f := &u.settings.presets
	gen, src := f.gen, u.app
	go func() {
		list, bgs := src.ListPresets(), src.ListMapAssets()
		u.m.post(func() {
			if f.gen == gen {
				f.presets, f.backgrounds = list, bgs
			}
		})
	}()
}

func (u *ui) updatePresets(gtx C) {
	f := &u.settings.presets
	src := u.app
	if !f.read {
		f.read, f.rows = true, map[string]*presetClicks{}
		u.readPresets()
	}
	gen := f.gen
	for _, p := range f.presets {
		c := f.rows[p.File]
		if c == nil {
			c = new(presetClicks)
			f.rows[p.File] = c
		}
		name := p.File
		if c.head.Clicked(gtx) {
			if f.open == name {
				f.open, f.detail = "", nil
			} else {
				f.open, f.detail, f.loading = name, nil, true
				go func() {
					d, err := src.ReadPreset(name)
					u.m.post(func() {
						if f.gen != gen || f.open != name {
							return
						}
						f.loading = false
						if err != nil {
							f.open = ""
							u.failed(err)
							return
						}
						f.detail = &d
						f.version++
					})
				}()
			}
		}
		if c.remove.Clicked(gtx) {
			if f.open == name {
				f.open, f.detail = "", nil
			}
			go func() {
				if err := src.DeletePreset(name); err != nil {
					u.failed(err)
				}
				u.m.post(u.readPresets)
			}()
		}
	}
	for _, b := range f.backgrounds {
		c := f.rows["bg:"+b.Name]
		if c == nil {
			c = new(presetClicks)
			f.rows["bg:"+b.Name] = c
		}
		name := b.Name
		if c.remove.Clicked(gtx) {
			go func() {
				if err := src.DeleteMapAsset(name); err != nil {
					u.failed(err)
				}
				u.m.post(u.backgroundsMoved)
			}()
		}
	}
	if f.make.Clicked(gtx) {
		u.settings.open = false
		u.askToMakePreset()
	}
	files := u.files
	if f.add.Clicked(gtx) {
		go func() {
			paths, err := files.OpenFiles(app.FileDialog{Title: "Add dashboard presets",
				Filters: []app.FileFilter{{DisplayName: "Preset files", Pattern: "*.json;*"}}})
			if err != nil {
				u.failed(err)
				return
			}
			// One line per file: an import nobody reads unless something went
			// wrong, which is when it must say which file and why.
			for _, r := range src.ImportPresetFiles(paths) {
				switch {
				case !r.Success:
					u.m.tell(message{text: r.FileName + ": " + cmpOr(u.refusal(r.Code), r.Error)}, kit.StateBad)
				case r.Problems > 0:
					u.m.tell(message{key: "preset.importedWithProblems", args: []any{"file", r.FileName, "count", r.Problems}}, kit.StateWarn)
				case !r.Skipped:
					u.m.tell(message{key: "preset.imported", args: []any{"file", r.FileName}}, kit.StateGood)
				}
			}
			u.m.post(u.readPresets)
		}()
	}
	if f.addBg.Clicked(gtx) {
		go func() {
			paths, err := files.OpenFiles(app.FileDialog{Title: "Add map backgrounds",
				Filters: []app.FileFilter{{DisplayName: "Images", Pattern: "*.png;*.jpg;*.jpeg;*.gif"}}})
			if err != nil {
				u.failed(err)
				return
			}
			for _, r := range src.ImportMapAssets(paths) {
				if r.Success {
					u.m.tell(message{key: "preset.imported", args: []any{"file", r.FileName}}, kit.StateGood)
				} else {
					u.m.tell(message{text: r.FileName + ": " + cmpOr(u.refusal(r.Code), r.Error)}, kit.StateBad)
				}
			}
			u.m.post(u.backgroundsMoved)
		}()
	}
}

// backgroundsMoved reads the library again, and has the maps on the dashboards
// look for their pictures again.
func (u *ui) backgroundsMoved() {
	clear(u.dash.pictures)
	u.readPresets()
}

// presetsSection is the section: the library, then the backgrounds.
func (u *ui) presetsSection(gtx C) D {
	f := &u.settings.presets
	th, tr := u.th, u.tr
	c := th.C
	head := func(title, intro string, btn layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return u.rows(gtx, 4, th.Label(16, c.Text, title).Bold().Layout, u.sub(intro))
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(btn),
			)
		}
	}
	rows := []layout.Widget{head(tr.T("preset.title"), tr.T("preset.intro"),
		func(gtx C) D {
			add := u.forRole(&f.add, accounts.Operator, th.Button(&f.add, kit.Primary, tr.T("preset.add")).WithIcon("file-plus"))
			if !u.m.assist.found {
				return add(gtx)
			}
			return kit.Flow(gtx, 8, th.Button(&f.make, kit.Secondary, tr.T("native.assistant.makeButton")).WithIcon("message-square").Layout, add)
		})}
	pictures := tr.T("preset.backgroundsIntro")
	if u.team.now.Joined {
		pictures = tr.T("native.files.pictures")
		rows = append(rows, u.note(tr.T("native.files.presets"), false))
	}
	if len(f.presets) == 0 {
		rows = append(rows, func(gtx C) D {
			return th.Card(gtx, 20, func(gtx C) D {
				return u.rows(gtx, 6, th.Label(13, c.Text, tr.T("preset.empty")).Layout, u.sub(tr.T("preset.emptyAdd")))
			})
		})
	}
	for _, p := range f.presets {
		rows = append(rows, u.presetRow(p))
	}
	rows = append(rows, func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(8))} },
		head(tr.T("preset.backgrounds"), pictures,
			u.forPictures(&f.addBg, th.Button(&f.addBg, kit.Secondary, tr.T("preset.addBackground")).WithIcon("image"))))
	if len(f.backgrounds) == 0 {
		rows = append(rows, u.sub(tr.T("preset.noBackgrounds")))
	}
	for _, b := range f.backgrounds {
		rows = append(rows, u.backgroundRow(b))
	}
	return u.rows(gtx, 10, rows...)
}

// presetRow is .preset-row and, opened, its .detail.
func (u *ui) presetRow(p preset.Info) layout.Widget {
	f := &u.settings.presets
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		cl := f.rows[p.File]
		if cl == nil {
			return D{}
		}
		open := f.open == p.File
		chevron := "chevron-right"
		if open {
			chevron = "chevron-down"
		}
		line := []func(C) D{
			func(gtx C) D { return icon.Layout(gtx, chevron, 13, c.Muted) },
			th.Label(13, c.Text, cmpOr(p.Name, p.File)).Medium().Layout,
		}
		if p.Vendor != "" {
			line = append(line, th.Badge(p.Vendor).Layout)
		}
		line = append(line, th.Label(12, c.Muted, tr.T("preset.summaryLine",
			"widgets", p.Widgets, "oids", p.OIDs, "cadence", cadence(p.IntervalSec*1000))).Layout)
		if p.Problems > 0 {
			line = append(line, th.Badge(strconv.Itoa(p.Problems)).WithState(kit.StateWarn).Layout)
		}
		body := []layout.Widget{func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return cl.head.Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return kit.Flow(gtx, 8, line...)
					})
				}),
				layout.Rigid(func(gtx C) D {
					if !u.may(accounts.Operator) {
						return D{}
					}
					return th.Button(&cl.remove, kit.Danger, "").WithIcon("trash-2").Smaller().Layout(gtx)
				}),
			)
		}}
		if open {
			body = append(body, u.presetDetail)
		}
		return th.Card(gtx, 10, func(gtx C) D { return u.rows(gtx, 10, body...) })
	}
}

// presetDetail is .detail: its description, its cost, its problems and its
// widgets.
func (u *ui) presetDetail(gtx C) D {
	f := &u.settings.presets
	th, tr := u.th, u.tr
	c := th.C
	d := f.detail
	if f.loading || d == nil {
		return u.sub(tr.T("common.loading"))(gtx)
	}
	var rows []layout.Widget
	if d.Preset.Description != "" {
		rows = append(rows, th.Label(13, c.Text, d.Preset.Description).Wrapped(8).Layout)
	}
	cost := d.Cost
	cell := func(k, v string) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(150)
			return u.rows(gtx, 2, th.Label(11, c.Muted, k).Layout, th.Label(15, c.Text, v).Bold().Layout)
		}
	}
	cells := []func(C) D{
		cell(tr.T("preset.costOids"), strconv.Itoa(cost.OIDs)),
		cell(tr.T("preset.costCadence"), cadence(cost.IntervalSec*1000)),
		cell(tr.T("preset.costRequests"), strconv.Itoa(cost.RequestsPerDay)),
		cell(tr.T("preset.costVarbinds"), strconv.Itoa(cost.VarbindsPerDay)),
	}
	if cost.Watched > 0 {
		cells = append(cells, cell(tr.T("preset.costWatched"), strconv.Itoa(cost.Watched)))
	}
	costRows := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 16, cells...) }}
	if cost.Alerting > 0 {
		costRows = append(costRows, th.Label(12, c.Warn, tr.T("preset.costAlerts", "alerting", cost.Alerting)).Wrapped(4).Layout)
	}
	if cost.Discovered > 0 {
		costRows = append(costRows, th.Label(12, c.Warn, tr.T("preset.costAtMost", "discovered", cost.Discovered)).Wrapped(4).Layout)
	}
	costRows = append(costRows, u.sub(tr.T("preset.costPerTarget", "chunk", cost.VarbindsPerRequest)), u.sub(tr.T("preset.costNotAPrediction")))
	rows = append(rows, func(gtx C) D {
		return th.Card(gtx, 12, func(gtx C) D { return u.rows(gtx, 8, costRows...) })
	})
	if n := len(d.Errors); n > 0 {
		title := tr.T("preset.problems", "count", n)
		problems := []layout.Widget{th.Label(13, c.Warn, title).Bold().Layout}
		for _, e := range d.Errors {
			field, text := cmpOr(e.Field, "—"), tr.T(e.Message, presetArgs(e.Args)...)
			problems = append(problems, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(th.Code(12, c.Text, field).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, th.Label(12, c.Text, text).Wrapped(4).Layout),
				)
			})
		}
		rows = append(rows, func(gtx C) D { return u.rows(gtx, 6, problems...) })
	}
	widgets := d.Preset.Widgets
	m := kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("preset.widgetTitle"), Width: 180, Grow: 1, NoSort: true},
			{Title: tr.T("preset.widgetKind"), Width: 120, NoSort: true},
			{Title: tr.T("preset.widgetOids"), Width: 260, Grow: 2, Mono: true, NoSort: true},
		},
		Rows:    len(widgets),
		Version: f.version,
		Key:     func(i int) any { return i },
		Text: func(i, col int) string {
			w := widgets[i]
			switch col {
			case 0:
				return cmpOr(w.Title, "—")
			case 1:
				return tr.T(presetKey("preset.widget.", w.Kind))
			}
			shown := slices.Clone(w.OIDs)
			for _, c := range w.Calcs {
				shown = append(shown, u.formulaShown(c.Formula))
			}
			for _, c := range w.Columns {
				if c.Formula != "" {
					shown = append(shown, u.formulaShown(c.Formula))
				} else {
					shown = append(shown, c.OID)
				}
			}
			return strings.Join(shown, ", ")
		},
	}
	rows = append(rows, func(gtx C) D {
		gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(36)+gtx.Dp(30)*len(widgets)+gtx.Dp(4))
		return th.Table(&f.widgets, m).Layout(gtx)
	})
	return u.rows(gtx, 10, rows...)
}

// backgroundRow is .asset-row: the file, its size or its problem, Delete.
func (u *ui) backgroundRow(b app.AssetInfo) layout.Widget {
	f := &u.settings.presets
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		cl := f.rows["bg:"+b.Name]
		if cl == nil {
			return D{}
		}
		meta := th.Label(12, c.Muted, tr.T("preset.backgroundMeta", "width", b.Width, "height", b.Height,
			"kb", max(1, int(math.Round(float64(b.Bytes)/1024))))).Layout
		if b.Error != "" {
			meta = th.Label(12, c.Warn, b.Error).Wrapped(3).Layout
		}
		return th.Card(gtx, 10, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Code(12, c.Text, b.Name).Layout),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, meta),
				layout.Rigid(func(gtx C) D {
					if !u.mayPictures() {
						return D{}
					}
					return th.Button(&cl.remove, kit.Danger, "").WithIcon("trash-2").Smaller().Layout(gtx)
				}),
			)
		})
	}
}
