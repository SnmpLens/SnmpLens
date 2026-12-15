package native

import (
	"slices"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
)

// fakeBackup is the application's backups, and what the Backup section asked.
type fakeBackup struct {
	bkMu     sync.Mutex
	bkAsked  []string
	bkReport app.RestoreReport
}

func (f *fakeBackup) noteBk(s string) {
	f.bkMu.Lock()
	defer f.bkMu.Unlock()
	f.bkAsked = append(f.bkAsked, s)
}

func (f *fakeBackup) bkCalls() []string {
	f.bkMu.Lock()
	defer f.bkMu.Unlock()
	return slices.Clone(f.bkAsked)
}

func (f *fakeBackup) ExportBackup(secrets bool, pass string, mibs bool) (app.BackupExportResult, error) {
	f.noteBk("export " + map[bool]string{true: "secrets", false: "bare"}[secrets] + " " + pass)
	return app.BackupExportResult{Path: "/home/x/SnmpLens.snmplens"}, nil
}

func (f *fakeBackup) RestoreBackup(token, pass string) (app.RestoreReport, error) {
	f.noteBk("restore " + token + " " + pass)
	return f.bkReport, nil
}

func (f *fakeBackup) BackupInspect() (app.BackupSummary, error) {
	return app.BackupSummary{Token: "t1", FileName: "a.snmplens", CreatedAt: "2026-12-15T10:00:00Z", Secrets: true,
		Contents: app.BackupContents{Settings: true, Sinks: 2, Mibs: 3, TrapEngine: true}}, nil
}

func (f *fakeBackup) BackupInspectAutomatic(name string) (app.BackupSummary, error) {
	f.noteBk("inspect " + name)
	return app.BackupSummary{Token: "t2", FileName: name, Secrets: true, Automatic: true}, nil
}

func (f *fakeBackup) ListAutomaticBackups() []app.BackupPoint {
	return []app.BackupPoint{{Name: "before-restore-1.snmplens", CreatedAt: "2026-12-14T09:00:00Z", Size: 5000}}
}

// A backup is exported only with a passphrase long enough and confirmed;
// one chosen is restored, and the window reads again what it keeps, says
// what was found, and closes the settings, as the webview reloads.
func TestABackupIsExportedAndRestored(t *testing.T) {
	s := newShell(t, 1400)
	s.app.bkReport = app.RestoreReport{Renderer: []string{"notSealed"}, Problems: []string{"a model was refused"}}
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = slices.IndexFunc(settingsSections, func(x struct{ id, key, icon string }) bool { return x.id == "backup" })
	s.frame()
	f := &st.backup
	s.settle("the backups kept", func() bool { return len(f.automatic) == 1 })

	f.pass.SetText("short")
	s.push(&f.export)
	f.pass.SetText("a long enough one")
	f.confirm.SetText("a long enough on")
	s.push(&f.export)
	f.confirm.SetText("a long enough one")
	s.push(&f.export)
	s.settle("exported", func() bool { return f.pass.Text() == "" && !f.exporting })
	if got := s.app.bkCalls(); !slices.Equal(got, []string{"export secrets a long enough one"}) {
		t.Errorf("exported %q", got)
	}

	s.push(f.undo["before-restore-1.snmplens"])
	s.settle("the automatic one", func() bool { return f.summary != nil && f.summary.Automatic })
	s.push(&f.cancel)
	s.push(&f.choose)
	s.settle("a file", func() bool { return f.summary != nil && f.summary.Token == "t1" })
	f.restorePass.SetText("pass")
	s.frame()
	s.push(&f.restore)
	said := s.settle("restored", func() bool { return !st.open && len(s.said) >= 3 })
	if !slices.Contains(said, s.u.tr.T("backup.problem.notSealed")) || !slices.Contains(said, "a model was refused") {
		t.Errorf("said %q", said)
	}
	if got := s.app.bkCalls(); !slices.Contains(got, "restore t1 pass") {
		t.Errorf("asked %q", got)
	}
}
