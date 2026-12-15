package native

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"gioui.org/io/key"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/autostart"
	"SnmpLens/pkg/service"
)

// fakeService is the application's service.json, login entry and system
// service, as the Service section reads and writes them.
type fakeService struct {
	svcMu   sync.Mutex
	cfg     service.Config
	tray    bool
	login   autostart.Status
	link    app.SystemServiceLink
	steps   []string
	refused error
}

func (f *fakeService) status() app.ServiceStatus {
	return app.ServiceStatus{Config: f.cfg, TrayAvailable: f.tray, Platform: "linux", TrayHint: "gnome-extension-off", TrayExtension: "AppIndicator"}
}

func (f *fakeService) ServiceGetStatus() app.ServiceStatus {
	f.svcMu.Lock()
	defer f.svcMu.Unlock()
	return f.status()
}

func (f *fakeService) ServiceSetConfig(c service.Config) (app.ServiceStatus, error) {
	f.svcMu.Lock()
	defer f.svcMu.Unlock()
	if f.refused != nil {
		return f.status(), f.refused
	}
	f.cfg = c
	f.steps = append(f.steps, "config")
	return f.status(), nil
}

func (f *fakeService) AutostartGet() autostart.Status {
	f.svcMu.Lock()
	defer f.svcMu.Unlock()
	return f.login
}

func (f *fakeService) AutostartSet(enabled bool) (autostart.Status, error) {
	f.svcMu.Lock()
	defer f.svcMu.Unlock()
	f.login.Enabled = enabled
	return f.login, nil
}

func (f *fakeService) SystemServiceStatus() app.SystemServiceLink {
	f.svcMu.Lock()
	defer f.svcMu.Unlock()
	return f.link
}

func (f *fakeService) step(name string, change func(*app.SystemServiceLink)) (app.SystemServiceLink, error) {
	f.svcMu.Lock()
	defer f.svcMu.Unlock()
	f.steps = append(f.steps, name)
	change(&f.link)
	return f.link, nil
}

func (f *fakeService) SystemServiceInstall() (app.SystemServiceLink, error) {
	return f.step("install", func(l *app.SystemServiceLink) { l.Installed, l.State, l.Driving = true, "running", true })
}

func (f *fakeService) SystemServiceUninstall(bringBack, purge bool) (app.SystemServiceLink, error) {
	return f.step(fmt.Sprintf("uninstall back=%v purge=%v", bringBack, purge), func(l *app.SystemServiceLink) {
		l.Installed, l.State, l.Driving = false, "", false
	})
}

func (f *fakeService) SystemServiceStart() (app.SystemServiceLink, error) {
	return f.step("start", func(l *app.SystemServiceLink) { l.State = "running" })
}

func (f *fakeService) SystemServiceStop() (app.SystemServiceLink, error) {
	return f.step("stop", func(l *app.SystemServiceLink) { l.State = "stopped" })
}

func (f *fakeService) SystemServiceAllow() (app.SystemServiceLink, error) {
	return f.step("allow", func(l *app.SystemServiceLink) { l.Reason = "" })
}

func (f *fakeService) SystemServiceHandOver() (app.SystemServiceLink, error) {
	return f.step("handover", func(l *app.SystemServiceLink) { l.CanHandOver = false })
}

func (f *fakeService) took() []string {
	f.svcMu.Lock()
	defer f.svcMu.Unlock()
	return slices.Clone(f.steps)
}

// openService opens the settings on the Service section of an application
// that has started, and waits for the section to have read it.
func (s *shell) openService() *serviceForm {
	s.t.Helper()
	s.u.m.mu.Lock()
	s.u.m.started = true
	s.u.m.mu.Unlock()
	s.u.openSettings()
	s.u.settings.nav.Selected = slices.IndexFunc(settingsSections, func(sec struct{ id, key, icon string }) bool { return sec.id == "service" })
	v := &s.u.settings.service
	s.settle("the service's state", func() bool { return v.status != nil })
	return v
}

// tick ticks or unticks a box of the section as a person does from the
// keyboard: the focus, then Return.
func (s *shell) tick(b *widget.Bool) {
	s.gtx.Execute(key.FocusCmd{Tag: b})
	s.frame()
	s.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	s.frame()
}

// Each box is written as it is ticked, with the rest of service.json as it
// was; the port when the field is left; and a refusal shows what is.
func TestTheServiceSectionWritesWhatIsTicked(t *testing.T) {
	s := newShell(t, 1400)
	s.app.cfg = service.Config{TrapPort: 162, AutoResumeMonitors: true}
	s.app.login = autostart.Status{Supported: true, Location: "~/.config/autostart/snmplens.desktop"}
	v := s.openService()
	if !v.resume.Value || v.background.Value || v.trapPort.Text() != "162" {
		t.Fatalf("shown %+v, port %q", v.status.Config, v.trapPort.Text())
	}

	s.tick(&v.background)
	said := s.settle("the preference", func() bool { return !v.saving && v.status.Config.RunInBackground })
	if !slices.Contains(said, "Service settings saved.") {
		t.Errorf("said %q", said)
	}
	if c := s.app.cfg; !c.RunInBackground || !c.AutoResumeMonitors || c.TrapPort != 162 {
		t.Errorf("written %+v", c)
	}

	s.tick(&v.traps)
	s.settle("the listener", func() bool { return !v.saving && v.status.Config.AutoStartTrapListener })
	s.gtx.Execute(key.FocusCmd{Tag: &v.trapPort})
	s.frame()
	v.trapPort.SetText("1162")
	s.press(key.NameReturn, 0)
	s.settle("the port", func() bool { return !v.saving && v.status.Config.TrapPort == 1162 })
	if s.app.cfg.TrapPort != 1162 || !s.app.cfg.AutoStartTrapListener {
		t.Errorf("written %+v", s.app.cfg)
	}
	// A port outside the range is put back rather than written.
	v.trapPort.SetText("70000")
	s.press(key.NameReturn, 0)
	if v.trapPort.Text() != "1162" || len(s.app.took()) != 3 {
		t.Errorf("field %q, steps %v", v.trapPort.Text(), s.app.took())
	}

	s.app.refused = errors.New("service.json: read-only file system")
	s.tick(&v.audit)
	said = s.settle("the refusal", func() bool { return !v.saving })
	if v.audit.Value || !slices.Contains(said, "service.json: read-only file system") {
		t.Errorf("audit %v, said %q", v.audit.Value, said)
	}

	s.tick(&v.atLogin)
	said = s.settle("the login entry", func() bool { return !v.saving && v.login.Enabled })
	if !slices.Contains(said, "SnmpLens will now start at login.") {
		t.Errorf("said %q", said)
	}
}

// The system service's steps are offered by its state, and removing it asks
// what to bring back first.
func TestTheSystemServiceIsDrivenFromTheSection(t *testing.T) {
	s := newShell(t, 1400)
	s.app.cfg = service.Config{TrapPort: 162}
	s.app.link = app.SystemServiceLink{Supported: true, Platform: "linux"}
	v := s.openService()
	s.settle("the link", func() bool { return v.link != nil })

	v.install.Click()
	said := s.settle("the install", func() bool { return !v.busy && v.link.Installed })
	if !slices.Contains(said, "The service is installed and running.") {
		t.Errorf("said %q", said)
	}
	v.stop.Click()
	s.settle("the stop", func() bool { return !v.busy && v.link.State == "stopped" })
	v.remove.Click()
	s.frame()
	if !v.removing || !v.bringBack.Value || v.purge.Value {
		t.Fatalf("removing %v, bring back %v, purge %v", v.removing, v.bringBack.Value, v.purge.Value)
	}
	s.tick(&v.purge)
	v.confirm.Click()
	s.settle("the removal", func() bool { return !v.busy && !v.link.Installed })
	if want := []string{"install", "stop", "uninstall back=true purge=true"}; !slices.Equal(s.app.took(), want) || v.removing {
		t.Errorf("steps %v, removing %v", s.app.took(), v.removing)
	}
}

// What stands between the window and the service is said, and the tray's
// absence while background mode is asked for.
func TestTheSectionSaysWhatStandsInTheWay(t *testing.T) {
	s := newShell(t, 1400)
	s.app.cfg = service.Config{TrapPort: 162, RunInBackground: true}
	s.app.link = app.SystemServiceLink{Supported: true, Platform: "linux", Installed: true, State: "running", Reason: "denied"}
	v := s.openService()
	s.settle("the link", func() bool { return v.link != nil })
	if got := s.u.reasonText(v.link.Reason); got != s.u.tr.T("service.system.reason.denied") {
		t.Errorf("reason %q", got)
	}
	// Drawn at a narrow width too, the section lays out.
	s.size.X = 700
	s.frame()
	v.allow.Click()
	s.settle("the permission", func() bool { return !v.busy && v.link.Reason == "" })
	if !slices.Equal(s.app.took(), []string{"allow"}) {
		t.Errorf("steps %v", s.app.took())
	}
}
