package native

import (
	"context"
	"errors"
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

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/updater"
)

// The update banner (UpdateBanner.svelte, stores/updateStore.js): a release
// newer than this copy, announced under the header, installed from it — or,
// for a copy a package manager owns, what updates it instead.
//
// In a team the version is the server's, which gives its windows their packages; where no
// network reaches either, a file has them (design/updates.md). What takes an administrator
// is put where the person looks for what they download, with the command that installs it.

// updateSource is what the banner asks of the application.
type updateSource interface {
	FindUpdate(online bool) updater.UpdateInfo
	FindUpdateOf(other *team.VersionError, online bool) updater.UpdateInfo
	LetGo(other *team.VersionError)
	FindUpdateIn(path string) (updater.UpdateInfo, error)
	InstallUpdate(info updater.UpdateInfo) (updater.ByHand, error)
	ServerPackages(ctx context.Context) (team.Update, error)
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
	failed                              string
	toggle, install, later, again, copy widget.Clickable
	// find looks for the release shown once more, while it had nothing for this computer.
	find    func(online bool) updater.UpdateInfo
	looking bool
	look    int // which one is under way: the last that was asked for is the one that counts
	// byHand is the package that is there for them to install.
	byHand updater.ByHand
	// away is the version somebody put away, and asked the server's that was asked about.
	away, asked string
	notesList   widget.List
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
	b.info, b.byHand = info, updater.ByHand{}
	b.failed = info.Error
	b.shown = info.Available && info.LatestVersion != b.away
}

// checkForUpdate is the check at start, when the settings ask for it:
// silent, it shows the banner and says nothing else.
func (u *ui) checkForUpdate() { u.lookFor(u.app.FindUpdate, true) }

// lookFor looks for a release by find, silently.
func (u *ui) lookFor(find func(online bool) updater.UpdateInfo, online bool) {
	b := &u.upd
	if b.downloading {
		return
	}
	b.looking, b.find = true, find
	b.look++
	look := b.look
	go func() {
		info := find(online)
		u.m.post(func() {
			if b.look == look {
				b.looking = false
				b.checked(info)
			}
		})
	}()
}

// notOfThem forgets the update of a server this window did not come to.
func (b *updateBanner) notOfThem() {
	b.look++
	b.looking, b.find = false, nil
	b.checked(updater.UpdateInfo{})
}

// updateOfServer looks once for the update of a window whose server is of another version, as
// soon as that is known: a server that was updated has started again.
func (u *ui) updateOfServer() {
	s, b := u.team.now, &u.upd
	runs := ""
	var other *team.VersionError
	switch {
	case !s.Joined:
		return
	case s.Connected:
		runs = s.Version
	case errors.As(s.Err, &other):
		runs = other.Server
	}
	if runs == "" || runs == b.asked || b.looking || b.downloading {
		return
	}
	b.asked = runs
	u.lookFor(u.app.FindUpdate, u.app.GeneralSettings().AutoCheckUpdates)
}

// updateUpdate reads the banner's buttons and the download's progress.
func (u *ui) updateUpdate(gtx C) {
	b := &u.upd
	u.updateOfServer()
	if p, ok := u.m.takeProgress(); ok && b.downloading {
		b.progress = p
	}
	if b.toggle.Clicked(gtx) {
		b.notes = !b.notes
	}
	if b.later.Clicked(gtx) && !b.downloading {
		b.shown, b.away = false, b.info.LatestVersion
	}
	if b.copy.Clicked(gtx) {
		_, command := u.updateSays()
		u.copyAs(gtx, command, u.tr.T("native.update.command"))
	}
	if b.again.Clicked(gtx) && b.find != nil {
		u.lookFor(b.find, true)
	}
	if b.install.Clicked(gtx) && b.updateable() && !b.downloading {
		b.downloading, b.progress, b.failed = true, 0, ""
		src, info := u.app, b.info
		go func() {
			by, err := src.InstallUpdate(info)
			u.m.post(func() {
				b.downloading, b.byHand = false, by
				if err != nil {
					b.failed = sentence(u.reason(err))
				} else if by.Path == "" {
					b.shown = false
				}
			})
		}()
	}
}

// updateable says that there is a package for this window to install, or to fetch.
func (b *updateBanner) updateable() bool {
	return b.info.Available && !b.info.NoPackage && !b.info.ServerFirst && !b.info.Managed && b.byHand.Path == ""
}

// serverUpdate is the command that updates a server.
const serverUpdate = "sudo snmplens server update"

// updateSays is what there is to know of the release, "" for nothing, and the command that
// goes with it.
func (u *ui) updateSays() (says, command string) {
	b, tr := &u.upd, u.tr
	if msg, command, ok := managedNotice(b.info); ok {
		return u.say(msg), command
	}
	switch {
	case !b.info.Available:
	case b.byHand.Command != "":
		return tr.T("native.update.byHand", "path", u.anon.shownText(b.byHand.Path)), b.byHand.Command
	case b.byHand.Path != "":
		return tr.T("native.update.opened"), ""
	case b.info.ServerFirst:
		return tr.T("native.update.serverFirst"), serverUpdate
	case b.info.NoPackage && u.team.now.Joined && u.may(accounts.Admin):
		return tr.T("native.update.noPackageAdmin"), serverUpdate
	case b.info.NoPackage:
		return tr.T("native.update.noPackage"), ""
	}
	return "", ""
}

// updateStatus is what is said under the release: what there is to do, how far the download
// is, what failed.
func (u *ui) updateStatus() (rows []layout.Widget) {
	b, th := &u.upd, u.th
	c := th.C
	if says, command := u.updateSays(); says != "" {
		rows = append(rows, th.Label(13, c.Text, says).Wrapped(5).Layout)
		if command != "" {
			rows = append(rows, u.toCopy(&b.copy, command))
		}
	}
	if b.downloading {
		rows = append(rows, func(gtx C) D {
			h, w := gtx.Dp(4), gtx.Constraints.Max.X
			kit.Fill(gtx, c.Cell, image.Rect(0, 0, w, h), h/2)
			kit.Fill(gtx, c.Fill, image.Rect(0, 0, w*min(max(b.progress, 0), 100)/100, h), h/2)
			return D{Size: image.Pt(w, h)}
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
	return rows
}

// updateButton is what there is to press for it, nil for nothing.
func (u *ui) updateButton() layout.Widget {
	b, th, tr := &u.upd, u.th, u.tr
	switch {
	case b.downloading:
		return th.Label(13, th.C.TextLight, tr.T("update.downloading")+" "+strconv.Itoa(b.progress)+"%").Layout
	case b.looking:
		return th.Button(&b.again, kit.Primary, tr.T("update.checking")).WithIcon("loader-circle").Off(true).Layout
	case b.updateable():
		label := tr.T("update.download")
		if b.info.CanSelfApply {
			label = tr.T("update.install")
		}
		return th.Button(&b.install, kit.Primary, label).WithIcon("download").Layout
	case b.info.Available && b.info.NoPackage && !b.info.Managed:
		return th.Button(&b.again, kit.Secondary, tr.T("native.update.again")).WithIcon("refresh-cw").Layout
	}
	return nil
}

// updateElsewhere says that the page has the release where somebody is held up by it.
func (u *ui) updateElsewhere() bool {
	var other *team.VersionError
	return u.settings.open && u.settings.server.join.version != nil || !u.team.now.Connected && errors.As(u.team.now.Err, &other)
}

// updateBannerView is UpdateBanner.svelte: drawn while a release is shown,
// on the accent's tint with its line under it.
func (u *ui) updateBannerView(gtx C) D {
	b := &u.upd
	if !b.shown || u.updateElsewhere() {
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
	title := tr.T("update.available", "version", strings.TrimPrefix(b.info.LatestVersion, "v"))
	if b.info.From == updater.FromServer {
		title = tr.T("native.update.server", "version", strings.TrimPrefix(b.info.LatestVersion, "v"))
	}
	text := []layout.Widget{
		th.Label(14, c.Text, title).Bold().Layout,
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
						return th.Folding(gtx, &b.toggle, b.notes, func(gtx C) D {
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
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "arrow-up-circle", 22, c.Accent) }),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, func(gtx C) D { return u.rows(gtx, 3, text...) }),
			layout.Rigid(func(gtx C) D { return u.updateActions(gtx) }),
		)
	}}
	rows = append(rows, u.updateStatus()...)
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
	return u.rows(gtx, 8, rows...)
}

// updateActions are the banner's buttons: what there is to press, and Later.
func (u *ui) updateActions(gtx C) D {
	b := &u.upd
	var children []layout.FlexChild
	if button := u.updateButton(); button != nil {
		children = append(children, layout.Rigid(button))
	}
	if !b.downloading {
		later := u.tr.T("update.later")
		if b.byHand.Path != "" {
			later = u.tr.T("common.close")
		}
		children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(u.th.Button(&b.later, kit.Tertiary, later).Layout))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// openUpdate asks for the file of a release that has everything in it.
func (u *ui) openUpdate() {
	g := &u.settings.general
	if g.opening || u.upd.downloading {
		return
	}
	g.opening = true
	ask := app.FileDialog{Title: u.tr.T("native.update.choose"),
		Filters: []app.FileFilter{{DisplayName: updater.BundleFile, Pattern: "*.tar.gz;*.tgz;*.gz"}, {DisplayName: "*", Pattern: "*"}}}
	files, src := u.files, u.app
	go func() {
		path, err := files.OpenFile(ask)
		var info updater.UpdateInfo
		if err == nil && path != "" {
			info, err = src.FindUpdateIn(path)
		}
		switch {
		case err == nil && path == "":
		case errors.Is(err, updater.ErrNotBundle):
			u.m.tell(message{key: "native.update.notOne", args: []any{"name", updater.BundleFile}}, kit.StateBad)
		case errors.Is(err, updater.ErrNoPackage):
			u.m.tell(message{key: "native.update.fileLacks", args: []any{"version", info.LatestVersion}}, kit.StateBad)
		case err != nil:
			u.failed(err)
		case info.Available:
			u.m.tell(message{key: "update.available", args: []any{"version", strings.TrimPrefix(info.LatestVersion, "v")}}, kit.StateValue)
		case info.LatestVersion != "":
			u.m.tell(message{key: "native.update.notLater", args: []any{"version", info.LatestVersion, "current", info.CurrentVersion}}, kit.StateValue)
		default:
			u.m.tell(message{key: "update.upToDate"}, kit.StateGood)
		}
		u.m.post(func() {
			if g.opening = false; path == "" || err != nil || !info.Available {
				return
			}
			b := &u.upd
			b.look++
			b.looking, b.away = false, ""
			b.checked(info)
		})
	}()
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
