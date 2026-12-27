package native

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/updater"
)

// The update banner (UpdateBanner.svelte, stores/updateStore.js): a release
// newer than this copy, announced under the header, installed from it — or,
// for a copy a package manager owns, what updates it instead.

// updateSource is what the banner asks of the application.
type updateSource interface {
	CheckForUpdate() updater.UpdateInfo
	DownloadAndApplyUpdate() error
}

// updateBanner is updateStore's state, and the banner's buttons.
type updateBanner struct {
	info updater.UpdateInfo
	// shown is updateStore's available: a check found a release, and
	// neither Later nor an install has put it away.
	shown       bool
	notes       bool
	downloading bool
	progress    int
	// failed is why the last check or install failed, "" for neither.
	failed                 string
	toggle, install, later widget.Clickable
	notesList              widget.List
	// noteBlocks are the notes read, and noteSource what they were read
	// from: a check may bring another release's.
	noteBlocks []noteBlock
	noteSource string
}

// managerNames are the package managers' names as they write them, the
// renderer's (utils/updateManager.js): proper nouns, in no locale.
var managerNames = map[string]string{
	"scoop":   "Scoop",
	"choco":   "Chocolatey",
	"brew":    "Homebrew",
	"pacman":  "pacman",
	"flathub": "Flathub",
}

// managerName is the name a manager Go names is shown under: a Channel the
// updater does not know is shown as it was set.
func managerName(id string) string {
	if n, ok := managerNames[id]; ok {
		return n
	}
	return id
}

// managedNotice is what the banner says of a copy a package manager owns,
// managedNotice's: a message, and the command to show beside it ("" for
// none). ok is false for a copy the updater updates itself.
func managedNotice(info updater.UpdateInfo) (msg message, command string, ok bool) {
	if !info.Managed {
		return message{}, "", false
	}
	manager := managerName(info.Manager)
	switch {
	case manager == "":
		return message{key: "update.managed.system"}, "", true
	case info.UpdateCommand != "":
		return message{key: "update.managed.command", args: []any{"manager", manager}}, info.UpdateCommand, true
	case info.Package != "":
		return message{key: "update.managed.package", args: []any{"manager", manager, "package", info.Package}}, "", true
	}
	return message{key: "update.managed.named", args: []any{"manager", manager}}, "", true
}

// checked takes what a check found, as updateStore.check does: a check that
// could not be answered is an error, never "up to date".
func (b *updateBanner) checked(info updater.UpdateInfo) {
	b.info = info
	b.failed = info.Error
	b.shown = info.Available
}

// checkForUpdate is the check at start, when the settings ask for it:
// silent, it shows the banner and says nothing else.
func (u *ui) checkForUpdate() {
	src := u.app
	go func() {
		info := src.CheckForUpdate()
		u.m.post(func() { u.upd.checked(info) })
	}()
}

// updateUpdate reads the banner's buttons and the download's progress.
func (u *ui) updateUpdate(gtx C) {
	b := &u.upd
	if p, ok := u.m.takeProgress(); ok && b.downloading {
		b.progress = p
	}
	if !b.shown {
		return
	}
	if b.toggle.Clicked(gtx) {
		b.notes = !b.notes
	}
	if b.later.Clicked(gtx) && !b.downloading {
		b.shown = false
	}
	if _, _, managed := managedNotice(b.info); b.install.Clicked(gtx) && !managed && !b.downloading {
		b.downloading, b.progress, b.failed = true, 0, ""
		src := u.app
		go func() {
			err := src.DownloadAndApplyUpdate()
			u.m.post(func() {
				b.downloading = false
				if err != nil {
					b.failed = err.Error()
					return
				}
				b.shown = false
			})
		}()
	}
}

// updateBannerView is UpdateBanner.svelte: drawn while a release is shown,
// on the accent's tint with its line under it.
func (u *ui) updateBannerView(gtx C) D {
	b := &u.upd
	if !b.shown {
		return D{}
	}
	c := u.th.C
	rec := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 10}.Layout(gtx, u.updateBody)
	call := rec.Stop()
	size := image.Pt(gtx.Constraints.Max.X, dims.Size.Y)
	paint.FillShape(gtx.Ops, kit.Wash(c.Accent, 0.06), clip.Rect{Max: size}.Op())
	line := gtx.Dp(1)
	paint.FillShape(gtx.Ops, kit.Wash(c.Accent, 0.3), clip.Rect{Min: image.Pt(0, size.Y-line), Max: size}.Op())
	call.Add(gtx.Ops)
	return D{Size: size}
}

// updateBody is the banner's rows: the release and what to do with it, the
// download's bar, the notes, what failed.
func (u *ui) updateBody(gtx C) D {
	b := &u.upd
	th, tr := u.th, u.tr
	c := th.C
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	notice, command, managed := managedNotice(b.info)
	text := []layout.Widget{
		th.Label(14, c.Text, tr.T("update.available", "version", strings.TrimPrefix(b.info.LatestVersion, "v"))).Bold().Layout,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.TextLight, tr.T("update.currentVersion", "version", strings.TrimPrefix(b.info.CurrentVersion, "v"))).Layout),
				layout.Rigid(func(gtx C) D {
					if b.info.ReleaseNotes == "" {
						return D{}
					}
					chevron := "chevron-right"
					if b.notes {
						chevron = "chevron-down"
					}
					return layout.Inset{Left: 12}.Layout(gtx, func(gtx C) D {
						return b.toggle.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(th.Label(13, c.Accent, tr.T("update.releaseNotes")).Layout),
								layout.Rigid(layout.Spacer{Width: 3}.Layout),
								layout.Rigid(func(gtx C) D { return icon.Layout(gtx, chevron, 12, c.Accent) }),
							)
						})
					})
				}),
			)
		},
	}
	if managed {
		text = append(text, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.Text, u.say(notice)).Wrapped(3).Layout),
				layout.Rigid(func(gtx C) D {
					if command == "" {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx, th.Code(13, c.Text, command).Layout)
				}),
			)
		})
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "arrow-up-circle", 22, c.Accent) }),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, func(gtx C) D { return u.rows(gtx, 3, text...) }),
			layout.Rigid(func(gtx C) D { return u.updateActions(gtx, managed) }),
		)
	}}
	if b.downloading {
		rows = append(rows, func(gtx C) D {
			h, w := gtx.Dp(4), gtx.Constraints.Max.X
			kit.Fill(gtx, c.Cell, image.Rect(0, 0, w, h), h/2)
			kit.Fill(gtx, c.Fill, image.Rect(0, 0, w*min(max(b.progress, 0), 100)/100, h), h/2)
			return D{Size: image.Pt(w, h)}
		})
	}
	if b.notes && b.info.ReleaseNotes != "" {
		rows = append(rows, func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(240))
			return th.Card(gtx, 10, func(gtx C) D {
				if b.noteSource != b.info.ReleaseNotes {
					b.noteBlocks, b.noteSource = parseNotes(b.info.ReleaseNotes), b.info.ReleaseNotes
				}
				blocks := b.noteBlocks
				b.notesList.Axis = layout.Vertical
				return material.List(th.Material(), &b.notesList).Layout(gtx, len(blocks), func(gtx C, i int) D {
					return u.noteView(gtx, blocks, i)
				})
			})
		})
	}
	if b.failed != "" {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, c.Warn) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Flexed(1, th.Label(13, c.Warn, b.failed).Wrapped(4).Layout),
			)
		})
	}
	return u.rows(gtx, 8, rows...)
}

// updateActions are the banner's buttons: Install or Download, unless a
// package manager owns the copy, and Later; while downloading, how far.
func (u *ui) updateActions(gtx C, managed bool) D {
	b := &u.upd
	th, tr := u.th, u.tr
	if b.downloading {
		return th.Label(13, th.C.TextLight, tr.T("update.downloading")+" "+strconv.Itoa(b.progress)+"%").Layout(gtx)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if managed {
				return D{}
			}
			label := tr.T("update.download")
			if b.info.CanSelfApply {
				label = tr.T("update.install")
			}
			return layout.Inset{Right: 8}.Layout(gtx, th.Button(&b.install, kit.Primary, label).WithIcon("download").Layout)
		}),
		layout.Rigid(th.Button(&b.later, kit.Tertiary, tr.T("update.later")).Layout),
	)
}

// noteView draws a block of the notes: a heading in bold with room above it,
// an item behind its mark and indented by its depth, a paragraph, a line of
// code, a rule.
func (u *ui) noteView(gtx C, blocks []noteBlock, i int) D {
	th := u.th
	c := th.C
	b := blocks[i]
	top := unit.Dp(0)
	if i > 0 {
		switch {
		case b.kind == noteHeading:
			top = 10
		case b.kind == noteCode && blocks[i-1].kind == noteCode:
		case b.kind == noteItem && blocks[i-1].kind == noteItem:
			top = 3
		default:
			top = 6
		}
	}
	return layout.Inset{Top: top}.Layout(gtx, func(gtx C) D {
		switch b.kind {
		case noteHeading:
			size := unit.Sp(15)
			if b.level >= 3 {
				size = 13.5
			}
			spans := make([]kit.Span, len(b.spans))
			for j, sp := range b.spans {
				sp.Bold = !sp.Code
				spans[j] = sp
			}
			return th.Rich(size, c.Text, spans...).Layout(gtx)
		case noteItem:
			return layout.Inset{Left: unit.Dp(16 * b.level)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := th.Label(13, c.TextLight, itemMark(b)).Layout(gtx)
						d.Size.X = max(d.Size.X+gtx.Dp(6), gtx.Dp(16))
						return d
					}),
					layout.Flexed(1, th.Rich(13, c.Text, b.spans...).Layout),
				)
			})
		case noteCode:
			return th.Code(12, c.TextLight, b.code).Wrapped(8).Layout(gtx)
		case noteTable:
			return u.spanTable(gtx, 12, b.rows, true, nil)
		case noteRule:
			return th.Rule(gtx)
		}
		return th.Rich(13, c.Text, b.spans...).Layout(gtx)
	})
}

// spanTable draws a table's rows, each column as wide as what it holds
// asks for among the others.
func (u *ui) spanTable(gtx C, size unit.Sp, rows [][][]kit.Span, head bool, lit func(string) bool) D {
	th, c := u.th, u.th.C
	var widths []float32
	for _, r := range rows {
		for i, cell := range r {
			n := 0
			for _, sp := range cell {
				n += len([]rune(sp.Text))
				if sp.Code {
					// The monospace is wider, and a name is not broken.
					n += 2 + len([]rune(sp.Text))/4
				}
			}
			if i == len(widths) {
				widths = append(widths, 4)
			}
			widths[i] = max(widths[i], float32(min(n, 32)))
		}
	}
	lines := make([]layout.FlexChild, 0, 2*len(rows))
	for i, r := range rows {
		lines = append(lines, layout.Rigid(func(gtx C) D {
			cells := make([]layout.FlexChild, len(widths))
			for j := range widths {
				cells[j] = layout.Flexed(widths[j], func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					if j >= len(r) {
						return D{Size: image.Pt(gtx.Constraints.Max.X, 0)}
					}
					spans, col := r[j], c.Text
					if i == 0 && head {
						col = c.Muted
						spans = slices.Clone(spans)
						for k := range spans {
							spans[k].Bold = !spans[k].Code
						}
					}
					return layout.Inset{Top: 4, Bottom: 4, Right: 8}.Layout(gtx, func(gtx C) D {
						d := th.Rich(size, col, spans...).Seeing(lit).Layout(gtx)
						d.Size.X = gtx.Constraints.Max.X
						return d
					})
				})
			}
			return layout.Flex{}.Layout(gtx, cells...)
		}))
		if i < len(rows)-1 {
			lines = append(lines, layout.Rigid(th.Rule))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
}
