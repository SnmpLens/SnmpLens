package native

import (
	"image"
	"maps"
	"math"
	"slices"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// This section of the settings has the backgrounds a map draws over, and says where the
// models are: what PresetSettings.svelte lists is a page of the Monitor here (models.go).

// presetSettingsSource is what the section and the page of the models ask of the library.
type presetSettingsSource interface {
	ImportPresetFiles(paths []string) []app.PresetImportResult
	DeletePreset(name string) error
	ListMapAssets() []app.AssetInfo
	ImportMapAssets(paths []string) []app.AssetImportResult
	DeleteMapAsset(name string) error
}

type presetsForm struct {
	gen           int
	read          bool
	backgrounds   []app.AssetInfo
	models, addBg widget.Clickable
	rows          map[string]*presetClicks
}

type presetClicks struct{ remove widget.Clickable }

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

// readBackgrounds reads what there is.
func (u *ui) readBackgrounds() {
	f := &u.settings.presets
	gen, src := f.gen, u.app
	go func() {
		bgs := src.ListMapAssets()
		u.m.post(func() {
			if f.gen == gen {
				f.backgrounds = bgs
			}
		})
	}()
}

func (u *ui) updatePresets(gtx C) {
	f := &u.settings.presets
	src := u.app
	if !f.read {
		f.read, f.rows = true, map[string]*presetClicks{}
		u.readBackgrounds()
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
	if f.models.Clicked(gtx) {
		u.settings.open = false
		u.tab.Selected = indexOf(tabMonitor)
		u.openModels("")
	}
	files := u.files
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

// backgroundsMoved reads them again, and has the maps on the dashboards
// look for their pictures again.
func (u *ui) backgroundsMoved() {
	clear(u.dash.pictures)
	u.readBackgrounds()
}

// presetsSection is the section.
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
	pictures := tr.T("native.models.pictures")
	if u.team.now.Joined {
		pictures = tr.T("native.files.pictures")
	}
	rows := []layout.Widget{head(tr.T("native.models.title"), tr.T("native.models.moved"),
		th.Button(&f.models, kit.Primary, tr.T("native.models.openPage")).WithIcon("layers").Layout)}
	rows = append(rows, func(gtx C) D { return D{Size: image.Pt(0, gtx.Dp(8))} },
		head(tr.T("preset.backgrounds"), pictures,
			u.forWhole(&f.addBg, th.Button(&f.addBg, kit.Secondary, tr.T("preset.addBackground")).WithIcon("image"))))
	if len(f.backgrounds) == 0 {
		rows = append(rows, u.sub(tr.T("preset.noBackgrounds")))
	}
	for _, b := range f.backgrounds {
		rows = append(rows, u.backgroundRow(b))
	}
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
					if !u.operatesAll() {
						return D{}
					}
					return th.Button(&cl.remove, kit.Danger, "").WithIcon("trash-2").Smaller().Layout(gtx)
				}),
			)
		})
	}
}
