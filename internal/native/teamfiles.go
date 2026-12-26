package native

import (
	"errors"
	"io/fs"
	"maps"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/internal/native/kit"
)

// The files a team shares, in this window (internal/app, teamfiles.go): its MIBs, the pictures
// under its maps and its presets. What a page reads is this computer's copy, which follows the
// server by itself; what the pages show follows the copy, here.

// sharedSource is what the window asks about them.
type sharedSource interface {
	SharedFiles() app.FilesState
	FollowSharedFiles()
	SharedFile(kind library.Kind, name string) (library.File, bool)
	MibsOfThisComputer() ([]string, error)
}

// mibsSettle is how long the MIBs are left as they are after a change, before all of them are
// loaded again: somebody who changes one often changes others.
const mibsSettle = time.Second

// sharedUI is what the window keeps of them.
type sharedUI struct {
	// mibsAt is when they are to be loaded again, zero when they are not.
	mibsAt time.Time
	// own are the MIBs of this computer that the team has not.
	own         []string
	give, retry widget.Clickable
}

// filesArrived follows the copy: kinds are those of the files that are not as they were.
func (u *ui) filesArrived(gtx C, kinds map[library.Kind]bool) {
	s := &u.shared
	if kinds[library.MIBs] {
		s.mibsAt = gtx.Now.Add(mibsSettle)
	}
	if kinds[library.Pictures] {
		maps.DeleteFunc(u.dash.pictures, func(name string, p *mapPicture) bool { return p.missing || p.sum != u.pictureSum(name) })
		if u.network.topo.open {
			u.listPictures("")
		}
	}
	if (kinds[library.Pictures] || kinds[library.Presets]) && u.settings.presets.read {
		u.readPresets()
	}
	switch {
	case s.mibsAt.IsZero():
	case gtx.Now.Before(s.mibsAt):
		gtx.Execute(op.InvalidateCmd{At: s.mibsAt})
	case !u.mib.loading && !u.imp.running && !u.editor.saving && u.lib.fetching == "":
		s.mibsAt = time.Time{}
		u.reloadMibs(func() {
			u.editorFollowTeam()
			if f := &u.settings.mibs; u.settings.open && f.read {
				u.readMibs()
			}
		})
	}
}

// pictureSum tells one content of a picture from another, "" where nobody else changes them.
func (u *ui) pictureSum(name string) string {
	f, _ := u.app.SharedFile(library.Pictures, name)
	return f.Sum
}

// writer is who wrote a MIB last, by their own name even when it is whoever is here: it is the
// subject of a sentence.
func (u *ui) writer(name string) (who string, at time.Time) {
	f, _ := u.app.SharedFile(library.MIBs, name)
	return cmpOr(u.anon.shownSecret(f.By), u.tr.T("native.files.somebody")), f.At
}

// overwriting is what saving over somebody's version of a MIB asks, as the copy knows it by the
// time it is read: the server may have said so before the copy followed.
func (u *ui) overwriting(name string) string {
	who, at := u.writer(name)
	return u.tr.T("native.files.conflict", "who", who, "when", u.backupWhen(at.Format(time.RFC3339Nano)))
}

// editorFollowTeam has the editor show the open file as it is once somebody else has changed
// it. What is being written in it stays, and whoever writes is told.
func (u *ui) editorFollowTeam() {
	e := &u.editor
	if !e.started {
		return
	}
	u.refreshSwitches()
	s := e.src
	if s == nil || s.External {
		return
	}
	src := u.app
	go func() {
		now, err := src.MibEditorRead(s.Name)
		gone := errors.Is(err, fs.ErrNotExist)
		u.m.post(func() {
			if e.src != s || e.saving || !gone && (err != nil || now.Sha256 == s.Sha256) {
				return
			}
			who, _ := u.writer(s.Name)
			say := func(key string, state kit.State) {
				u.m.tell(message{key: key, args: []any{"name", s.Name, "who", who}}, state)
			}
			switch {
			case gone && e.dirty():
				say("native.files.goneUnder", kit.StateWarn)
			case gone:
				u.editorClose()
				say("native.files.gone", kit.StateWarn)
			case e.dirty():
				say("native.files.changedUnder", kit.StateWarn)
			default:
				line, col := e.surface.ed.CaretPos()
				e.keepListFocus = true
				u.editorShow(&now, now.Content)
				e.afterLayout = append(e.afterLayout, func() { e.surface.jumpTo(line+1, col+1) })
				say("native.files.changed", kit.StateValue)
			}
		})
	}()
}

// mibsBarred is why this account may not change the MIBs, "" when it may.
func (u *ui) mibsBarred() string {
	if u.team.now.MayMibs() {
		return ""
	}
	return u.tr.T("native.team.only.mibs")
}

// forMibs is a button for whoever may change the MIBs, and for the others one that says so.
func (u *ui) forMibs(click *widget.Clickable, b kit.ButtonStyle) layout.Widget {
	if why := u.mibsBarred(); why != "" {
		return u.notFor(click, why, b.Off(true).Layout)
	}
	return b.Layout
}

// mayPictures says that whoever is here may change the pictures: a name that is taken by one
// they are not told of would be refused with no reason they could see.
func (u *ui) mayPictures() bool {
	return u.may(accounts.Operator) && !u.team.now.Scoped()
}

func (u *ui) forPictures(click *widget.Clickable, b kit.ButtonStyle) layout.Widget {
	switch {
	case !u.may(accounts.Operator):
		return u.forRole(click, accounts.Operator, b)
	case !u.mayPictures():
		return u.notFor(click, u.tr.T("native.team.only.whole"), b.Off(true).Layout)
	}
	return b.Layout
}

// updateTeamMibs reads what the section of the settings has of the team's.
func (u *ui) updateTeamMibs(gtx C) {
	s := &u.shared
	if s.retry.Clicked(gtx) {
		u.app.FollowSharedFiles()
	}
	if s.give.Clicked(gtx) && !u.imp.asking && !u.imp.running && !u.mib.loading {
		u.importPaths(s.own)
	}
}

// copyState says how this computer's copy is doing, and is drawn again while files come.
func (u *ui) copyState(gtx C) D {
	th, tr := u.th, u.tr
	st := u.app.SharedFiles()
	if st.Following {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(200 * time.Millisecond)})
	}
	switch {
	case st.Following && st.All > 0:
		return u.progressBar(gtx, float32(st.Coming)/float32(st.All), tr.T("native.files.coming", "coming", st.Coming, "all", st.All))
	case st.Following:
		return u.sub(tr.T("native.files.looking"))(gtx)
	case st.Failed != nil:
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.note(tr.T("native.files.failed", "why", u.reason(st.Failed)), true)),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Button(&u.shared.retry, kit.Secondary, tr.T("native.files.again")).WithIcon("refresh-cw").Smaller().Layout))
	case u.away():
		return D{} // the banner says it
	}
	return u.sub(tr.T("native.files.same"))(gtx)
}

// teamMibsView is the folders' fieldset in a window that works on a server: its MIBs, the copy
// this computer has, and the MIBs of this computer that it has not.
func (u *ui) teamMibsView(gtx C) D {
	f, s := &u.settings.mibs, &u.shared
	th, tr := u.th, u.tr
	c := th.C
	if f.folders == nil {
		return th.Label(13, c.Muted, tr.T("common.loading")).Layout(gtx)
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.sub(tr.T("native.files.hint", "server", u.teamName()))),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(u.importButton(&u.imp.settings, kit.Secondary)),
		)
	}}
	for _, d := range f.folders {
		rows = append(rows, u.folderCard(d))
	}
	if n := len(s.own); n > 0 {
		give := th.Button(&s.give, kit.Primary, tr.T("native.files.give")).WithIcon("upload").Off(u.imp.running || u.mib.loading)
		rows = append(rows, func(gtx C) D {
			return th.Card(gtx, 12, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return u.rows(gtx, 4, th.Label(13, c.Text, tr.T("native.files.own", "count", n)).Wrapped(3).Layout, u.sub(tr.T("native.files.ownHint")))
					}),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(u.forMibs(&s.give, give)))
			})
		})
	}
	return u.rows(gtx, 12, append(rows, u.reloadRows()...)...)
}

// refusedAlike is the code every file of an import was refused with, the server having refused
// the import: said once, and not for each.
func refusedAlike(results []app.MibImportResult) string {
	code := ""
	for i, r := range results {
		if r.Code == "" || i > 0 && r.Code != code || r.Code == library.ErrThere.ErrorCode() || r.Code == engine.ErrOvertaken.ErrorCode() {
			return ""
		}
		code = r.Code
	}
	return code
}
