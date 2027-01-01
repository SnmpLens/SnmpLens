package native

import (
	"math"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/backup"
	"SnmpLens/pkg/snmp"
)

// The Backup section of the settings is BackupSettings.svelte: the
// configuration written to one file and read back, and the backups a restore
// made first, each undoable. It acts at once, like the presets.

// backupSettingsSource is what the section asks of the application.
type backupSettingsSource interface {
	ExportBackup(includeSecrets bool, passphrase string, includeMibs bool) (app.BackupExportResult, error)
	RestoreBackup(token, passphrase string) (app.RestoreReport, error)
	BackupInspect() (app.BackupSummary, error)
	BackupInspectAutomatic(name string) (app.BackupSummary, error)
	ListAutomaticBackups() []app.BackupPoint
	StateLoad() (map[string]string, error)
}

// automaticKept is KEEP: how many backups made before a restore are kept,
// internal/app's automaticKept.
const automaticKept = 5

type backupForm struct {
	gen                        int
	read                       bool
	secrets, mibs              widget.Bool
	pass, confirm, restorePass widget.Editor
	export, choose, cancel     widget.Clickable
	restore                    widget.Clickable
	exporting, restoring       bool
	summary                    *app.BackupSummary
	automatic                  []app.BackupPoint
	undo                       map[string]*widget.Clickable
}

// backupItems are ITEMS, each with its key: what a backup holds, counted.
var backupItems = []struct{ item, key string }{
	{item: "sinks", key: "backup.c.sinks"},
	{item: "routes", key: "backup.c.routes"},
	{item: "maintenances", key: "native.maint.kept"},
	{item: "sessions", key: "backup.c.sessions"},
	{item: "devices", key: "backup.c.devices"},
	{item: "models", key: "backup.c.models"},
	{item: "presets", key: "native.models.count"},
	{item: "assets", key: "backup.c.assets"},
	{item: "mibs", key: "backup.c.mibs"},
	{item: "themes", key: "native.themes.count"},
}

func countOf(c app.BackupContents, item string) int {
	return map[string]int{"sinks": c.Sinks, "routes": c.Routes, "maintenances": c.Maintenances, "sessions": c.Sessions, "devices": c.Devices,
		"models": c.Models, "presets": c.Presets, "assets": c.Assets, "mibs": c.Mibs, "themes": c.Themes}[item]
}

// restoreProblemKeys are the renderer's problems, backup.problem.<key>.
var restoreProblemKeys = map[string]string{
	"notSealed":          "backup.problem.notSealed",
	"rendererUnreadable": "backup.problem.rendererUnreadable",
}

func (f *backupForm) passphraseChecks() (short, mismatch bool) {
	if !f.secrets.Value {
		return false, false
	}
	return len([]rune(f.pass.Text())) < backup.MinPassphrase, f.pass.Text() != f.confirm.Text()
}

func (u *ui) readAutomatic() {
	f := &u.settings.backup
	gen, src := f.gen, u.app
	go func() {
		points := src.ListAutomaticBackups()
		u.m.post(func() {
			if f.gen == gen {
				f.automatic = points
			}
		})
	}()
}

func (u *ui) updateBackup(gtx C) {
	f := &u.settings.backup
	src := u.app
	if !f.read {
		f.read = true
		f.secrets.Value, f.mibs.Value = true, true
		for _, ed := range []*widget.Editor{&f.pass, &f.confirm, &f.restorePass} {
			ed.Mask = '•'
		}
		f.undo = map[string]*widget.Clickable{}
		u.readAutomatic()
	}
	gen := f.gen
	short, mismatch := f.passphraseChecks()
	if f.export.Clicked(gtx) && !f.exporting && !short && !mismatch {
		f.exporting = true
		secrets, pass, mibs := f.secrets.Value, f.pass.Text(), f.mibs.Value
		go func() {
			res, err := src.ExportBackup(secrets, pass, mibs)
			u.m.post(func() {
				if f.gen != gen {
					return
				}
				f.exporting = false
				if err != nil {
					u.m.tell(message{text: err.Error()}, kit.StateBad)
					return
				}
				if res.Path != "" {
					u.m.tell(message{key: "backup.exported", args: []any{"path", res.Path}}, kit.StateGood)
					f.pass.SetText("")
					f.confirm.SetText("")
				}
			})
		}()
	}
	inspect := func(get func() (app.BackupSummary, error)) {
		go func() {
			sum, err := get()
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
				return
			}
			u.m.post(func() {
				if f.gen == gen && sum.Token != "" {
					f.summary = &sum
					f.restorePass.SetText("")
				}
			})
		}()
	}
	if f.choose.Clicked(gtx) {
		inspect(src.BackupInspect)
	}
	for _, p := range f.automatic {
		click := f.undo[p.Name]
		if click == nil {
			click = new(widget.Clickable)
			f.undo[p.Name] = click
		}
		if name := p.Name; click.Clicked(gtx) && !f.restoring {
			inspect(func() (app.BackupSummary, error) { return src.BackupInspectAutomatic(name) })
		}
	}
	if f.cancel.Clicked(gtx) && !f.restoring {
		f.summary = nil
	}
	if f.restore.Clicked(gtx) && f.summary != nil && !f.restoring {
		f.restoring = true
		token, pass := f.summary.Token, f.restorePass.Text()
		go func() {
			report, err := src.RestoreBackup(token, pass)
			u.m.post(func() {
				if err != nil {
					if f.gen == gen {
						f.restoring = false
					}
					u.m.tell(message{text: err.Error()}, kit.StateBad)
					return
				}
				u.afterRestore(report)
			})
		}()
	}
}

// afterRestore is what the webview's reload does after a restore: the
// settings dialog closed, so that nothing holding the old settings can save
// them over the new, everything the window keeps read again, and what was
// found said, as App.svelte's reportRestore says it.
func (u *ui) afterRestore(r app.RestoreReport) {
	u.settings.open = false
	u.settings.backup = backupForm{gen: u.settings.backup.gen + 1}
	u.network.bookAt, u.known.bookAt = time.Time{}, time.Time{}
	u.network.book, u.known.book = nil, nil
	src := u.app
	go func() {
		g := src.GeneralSettings()
		u.m.post(func() {
			u.wear(g)
			u.speak(g.Locale)
		})
		if docs, err := src.StateLoad(); err == nil {
			u.adoptDocuments(docs)
		}
		u.loadRecent()
		u.reloadMibs(nil)
		u.m.refreshHead()
		var problems []message
		var versions *message
		for _, k := range r.Renderer {
			if k == app.VersionsStay { // no problem, and worth being told
				versions = &message{key: "native.versions.restored", args: []any{"versions", refusedAs(snmp.VersionsOf(src.SnmpVersionsOff()))}}
				continue
			}
			if key, ok := restoreProblemKeys[k]; ok {
				problems = append(problems, message{key: key})
			} else {
				problems = append(problems, message{text: k})
			}
		}
		for _, p := range r.Problems {
			problems = append(problems, message{text: p})
		}
		// Once the language is the one that was restored.
		u.m.post(func() {
			if versions != nil {
				u.m.tell(*versions, kit.StateWarn)
			}
			if len(problems) == 0 {
				u.m.tell(message{key: "backup.restored"}, kit.StateGood)
				return
			}
			u.m.tell(message{key: "backup.restoredWith", args: []any{"count", len(problems)}}, kit.StateWarn)
			for _, p := range problems[:min(6, len(problems))] {
				u.m.tell(p, kit.StateBad)
			}
		})
	}()
}

// speak reads the translations of the language the settings choose, when
// it is not the one the window speaks, and tells the desktop and the tray.
func (u *ui) speak(locale string) {
	want := i18n.Choose(locale, i18n.System())
	if want == u.tr.Locale() {
		return
	}
	tr, err := i18n.Load(u.locales, want)
	if err != nil {
		u.m.tell(message{text: err.Error()}, kit.StateBad)
		return
	}
	u.speaks(tr)
	u.app.TraySetLabels(tr.T("tray.show"), tr.T("tray.quit"))
}

// backupSection draws the section: export, restore, and the backups made
// before a restore.
func (u *ui) backupSection(gtx C) D {
	f := &u.settings.backup
	th, tr := u.th, u.tr
	c := th.C
	h4 := func(glyph, s string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 15, c.Text) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(15, c.Text, s).Bold().Layout),
			)
		}
	}
	short, mismatch := f.passphraseChecks()
	export := []layout.Widget{h4("download", tr.T("backup.exportTitle")), u.sub(tr.T("native.models.exported")),
		th.Checkbox(&f.secrets, tr.T("backup.includeSecrets")).Layout}
	if f.secrets.Value {
		export = append(export, u.sub(tr.T("backup.secretsHint", "min", backup.MinPassphrase)),
			side(u.fld(tr.T("backup.passphrase"), th.Field(&f.pass, "").Layout, ""),
				u.fld(tr.T("backup.passphraseConfirm"), th.Field(&f.confirm, "").Layout, "")))
		switch {
		case f.pass.Text() != "" && short:
			export = append(export, u.note(tr.T("backup.passphraseShort", "min", backup.MinPassphrase), true))
		case f.confirm.Text() != "" && mismatch:
			export = append(export, u.note(tr.T("backup.passphraseMismatch"), true))
		}
	}
	export = append(export, th.Checkbox(&f.mibs, tr.T("backup.includeMibs")).Layout,
		th.Button(&f.export, kit.Primary, tr.T("backup.export")).WithIcon("archive").Off(f.exporting || short || mismatch).Layout)

	restore := []layout.Widget{h4("upload", tr.T("backup.restoreTitle")), u.sub(tr.T("backup.restoreHint"))}
	if s := f.summary; s == nil {
		restore = append(restore, th.Button(&f.choose, kit.Secondary, tr.T("backup.choose")).Layout)
	} else {
		contents := []layout.Widget{}
		line := func(s string) { contents = append(contents, th.Label(13, c.Text, "• "+s).Wrapped(2).Layout) }
		if s.Contents.Settings {
			line(tr.T("backup.c.settings"))
		}
		for _, it := range backupItems {
			if n := countOf(s.Contents, it.item); n > 0 {
				line(tr.T(it.key, "count", n))
			}
		}
		if s.Contents.Service {
			line(tr.T("backup.c.service"))
		}
		if s.Contents.TrapEngine {
			line(tr.T("backup.c.trapEngine"))
		}
		card := []layout.Widget{
			th.Label(13, c.Text, s.FileName).Bold().Layout,
			u.sub(tr.T("backup.from", "date", eventTime(s.CreatedAt), "version", cmpOr(s.AppVersion, "?"))),
			func(gtx C) D { return u.rows(gtx, 3, contents...) },
		}
		switch {
		case !s.Secrets:
			card = append(card, u.note(tr.T("backup.noSecrets"), false))
		case s.Automatic:
			card = append(card, u.iconNote("shield-check", tr.T("backup.automaticSecrets")))
		default:
			card = append(card, u.iconNote("key-round", tr.T("backup.hasSecrets")),
				u.fld(tr.T("backup.passphraseOptional"), th.Field(&f.restorePass, "").Layout, ""))
		}
		label := tr.T("backup.restore")
		if f.restoring {
			label = tr.T("backup.restoring")
		}
		card = append(card, u.note(tr.T("backup.restoreWarning"), true), func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&f.cancel, kit.Secondary, tr.T("common.cancel")).Off(f.restoring).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&f.restore, kit.Primary, label).Off(f.restoring).Layout),
			)
		})
		restore = append(restore, func(gtx C) D {
			return th.Card(gtx, 12, func(gtx C) D { return u.rows(gtx, 8, card...) })
		})
	}

	automatic := []layout.Widget{h4("history", tr.T("backup.automaticTitle")),
		u.sub(tr.T("backup.automaticHint", "count", automaticKept))}
	if len(f.automatic) == 0 {
		automatic = append(automatic, u.note(tr.T("backup.automaticEmpty"), false))
	}
	for _, p := range f.automatic {
		click := f.undo[p.Name]
		if click == nil {
			continue
		}
		kb := max(1, int(math.Round(float64(p.Size)/1024)))
		automatic = append(automatic, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(13, c.Text, eventTime(p.CreatedAt)).Layout),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, th.Label(12, c.Muted, strconv.Itoa(kb)+" KB").Layout),
				layout.Rigid(th.Button(click, kit.Tertiary, tr.T("backup.undo")).Smaller().Off(f.restoring).Layout),
			)
		})
	}
	gap := layout.Rigid(layout.Spacer{Height: 24}.Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.rows(gtx, 10, export...) }),
		gap,
		layout.Rigid(func(gtx C) D { return u.rows(gtx, 10, restore...) }),
		gap,
		layout.Rigid(func(gtx C) D { return u.rows(gtx, 8, automatic...) }),
	)
}

// iconNote is a .note led by an icon of its own.
func (u *ui) iconNote(glyph, s string) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 2, Right: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 14, th.C.TextLight) })
			}),
			layout.Flexed(1, th.Label(12, th.C.TextLight, s).Wrapped(6).Layout),
		)
	}
}
