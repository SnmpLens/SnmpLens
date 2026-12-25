package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path/filepath"
	"strings"

	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/dirlock"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/service"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// Options is what package main hands over: the files embedded in the binary.
// They are embedded there because //go:embed cannot reach above the directory
// of the file it sits in, and mibs/, presets/ and build/ are all at the root.
type Options struct {
	// MIBs holds mibs/, the standard MIBs restored on every startup.
	MIBs fs.FS
	// Presets holds presets/, the example presets written out on first run.
	Presets fs.FS
	// DataDir is where everything is kept, the account's own when empty.
	DataDir string
	// TrayPNG and TrayICO are the tray artwork: Windows needs an .ico, the
	// other desktops want a .png.
	TrayPNG, TrayICO []byte
	// Window is the window this process draws, "native" or "webview".
	Window string
	// Webview says whether this build carries the webview window: one tagged
	// nowebview offers the native window alone.
	Webview bool
	// WebviewReady says whether this computer has what the webview window is
	// drawn by. nil says it does.
	WebviewReady func() bool
	// Server is the server this window is one of several of, nil for an
	// application of its own; Serves says that this one is that server, and
	// has no window.
	Server *ServerAddress
	Serves bool
	// Instead is why the native window opens where the webview's was to.
	Instead windowpref.Instead
	// Started, when given, runs once the application has started and before
	// the window reads anything of it: the browser demo makes its devices,
	// targets and sessions there (internal/demo).
	Started func(*App, *Lifecycle)
	// HandOver says this start opens the classic window, hidden, only for it
	// to hand to Go what an earlier version kept in its localStorage, and then
	// starts again in the native window (HandOverDue, InterfaceHandedOver).
	HandOver bool
}

// New makes the application, and the Lifecycle the window running it drives
// it through.
//
// Two values, on purpose. Every EXPORTED method of App is bound to the
// renderer, so App cannot carry its own lifecycle — starting, stopping, the
// close decision — as methods the window could call; a renderer able to call
// Shutdown is a page able to end the supervision. Lifecycle is never bound.
func New(opts Options) (*App, *Lifecycle) {
	// The background-mode preferences have to be read before the window
	// exists, so they live in a small JSON file rather than localStorage.
	dir := opts.DataDir
	if dir == "" {
		var err error
		if dir, err = datadir.Default(); err != nil {
			log.Printf("WARNING: no configuration directory: %v", err)
		}
	}
	svcCfg, err := service.Load(dir)
	if err != nil {
		log.Printf("WARNING: could not read %s, using defaults: %v", service.Path(dir), err)
	}

	a := NewApp(opts.MIBs, opts.Presets)
	a.dataDir = dir
	a.serviceCfg = svcCfg
	a.trayIcons = trayIcons{png: opts.TrayPNG, ico: opts.TrayICO}
	a.window.running, a.window.webview = windowpref.Window(opts.Window), opts.Webview
	a.window.ready, a.window.instead = opts.WebviewReady, opts.Instead
	a.window.handOver = opts.HandOver && opts.Webview
	a.server, a.serves = opts.Server, opts.Serves
	return a, &Lifecycle{a: a, started: opts.Started}
}

// Lifecycle is the application as the window running it sees it: started in
// it, asked what a close means, stopped.
type Lifecycle struct {
	a       *App
	started func(*App, *Lifecycle)
}

// StartHidden says whether the window should open hidden, for a login item
// that starts to the tray. If no tray materialises, Start shows the window
// anyway rather than leaving a process nobody can reach.
func (l *Lifecycle) StartHidden() bool { return l.a.serviceCfg.StartHidden || l.a.window.handOver }

// Start runs the application in the window desk: the MIBs, the secret store,
// the supervision, the simulated devices, the tray. ctx is the application's
// for as long as it runs.
func (l *Lifecycle) Start(ctx context.Context, desk Desktop) {
	l.a.startup(ctx, desk)
	if l.started != nil {
		l.started(l.a, l)
	}
	l.a.awaitHandOver(handOverPatience)
}

// HideOnClose says whether closing the window should merely hide it: true while
// background mode is on and the window can be found again, by a tray or, in a
// Flatpak, the desktop's list of background applications.
func (l *Lifecycle) HideOnClose() bool { return l.a.hideInsteadOfClosing() }

// SecondInstance is a second launch of the application, which shows the first
// one's window: relaunching is how a hidden window is found again on a desktop
// with no usable tray.
func (l *Lifecycle) SecondInstance() { l.a.RevealWindow() }

// Stop ends the application: the simulated devices, the tray, then the
// supervision, its producers before its consumers.
func (l *Lifecycle) Stop() { l.a.shutdown() }

// MibFolders lists the MIB folder and every folder added again, as the MIB
// settings do when they open, and says how many files each holds.
func (l *Lifecycle) MibFolders() ([]MibFolder, error) { return l.a.mibFolders() }

// AddMibFolder adds a folder the MIBs load from, its files switched on.
func (l *Lifecycle) AddMibFolder(dir string) error { return l.a.addMibFolder(dir) }

// RemoveMibFolder removes a folder added.
func (l *Lifecycle) RemoveMibFolder(dir string) error { return l.a.removeMibFolder(dir) }

// SwitchMibFolder switches every file found in a folder on or off.
func (l *Lifecycle) SwitchMibFolder(dir string, on bool) error { return l.a.switchMibFolder(dir, on) }

// SwitchMibFiles switches modules' files on or off, as the Library does, and
// returns the files no folder of the settings holds.
func (l *Lifecycle) SwitchMibFiles(list []MibSwitch) ([]string, error) {
	return l.a.switchMibFiles(list)
}

// MibFilesOff are the MIB folder's files the settings switched off, for the
// MIB editor's file list.
func (l *Lifecycle) MibFilesOff() map[string]bool { return l.a.mibFilesOff() }

// RenameMibFile renames a file of the MIB folder as the editor does: its
// draft goes with it, and so does whether it loads.
func (l *Lifecycle) RenameMibFile(from, to string) error { return l.a.renameMibFile(from, to) }

// DetectMibFolder lists a folder again, what it newly holds switched on: what
// the Library does after a fetch wrote into the MIB folder.
func (l *Lifecycle) DetectMibFolder(dir string) error { return l.a.detectMibFolder(dir) }

// MibSources are the index's sources asked and their order, as the renderer
// keeps them.
func (l *Lifecycle) MibSources() MibSourcePrefs { return l.a.keptMibSources() }

// SetMibSources writes them.
func (l *Lifecycle) SetMibSources(p MibSourcePrefs) error { return l.a.keepMibSources(p) }

// LoadMibs loads the MIBs the person switched on, from the folders they added
// (the interface's snmplens_paths document): what the webview's mibStore loads,
// for a window drawn in Go, which has no mibStore.
func (l *Lifecycle) LoadMibs() mib.MibLoadResponse { return l.a.loadKeptMibs() }

// RebuildMibs is the MIB editor's reload for a window drawn in Go, after a
// save or a restore: the MIBs LoadMibs loads, rebuilt as MibEditorReload
// rebuilds them, so a tree that no longer resolves is said and journalled.
func (l *Lifecycle) RebuildMibs() mib.Reloaded { return l.a.rebuildKeptMibs() }

// NameOIDs names OIDs by the loaded MIBs — module, object, instance — for a
// window drawn in Go. The renderer asks ResolveOids instead.
func (l *Lifecycle) NameOIDs(oids []string) map[string]mib.OidName {
	return l.a.mibService.NameOIDs(oids)
}

// Theme is the theme the settings name — "system", "dark" or "light" — for a
// window drawn in Go, which has no settingsStore to read it from. It can be
// asked before Start, so the window opens in it.
func (l *Lifecycle) Theme() string { return l.a.keptTheme() }

// Locale is the language the settings name ("fr"), empty when they name none
// and the window is to speak the system's, as setupI18n reads it. It can be
// asked before Start.
func (l *Lifecycle) Locale() string { return l.a.windowSettings().Locale }

// Settings is what a window drawn in Go shows of the settings: the targets,
// the SNMP version, the trap port, with the webview's defaults.
func (l *Lifecycle) Settings() WindowSettings { return l.a.windowSettings() }

// SetAutoGet is the Operations tab's Auto GET: a GET each time a scalar or
// a column is chosen in the tree, kept in the settings document.
func (l *Lifecycle) SetAutoGet(on bool) error { return l.a.setSetting(on, "autoGetEnabled") }

// SetAutoFillSet writes whether a GET of a writable object fills the SET
// form with what it read, the Operations tab's Auto-fill SET.
func (l *Lifecycle) SetAutoFillSet(on bool) error { return l.a.setSetting(on, "autoFillSetEnabled") }

// SkipSetConfirm writes the confirmation's "don't ask again": a SET is then
// sent without asking, until General's "Confirm before sending a SET" is
// ticked again.
func (l *Lifecycle) SkipSetConfirm() error { return l.a.setSetting(true, "skipSetConfirm") }

// SetMonitorNotifications is the Monitor form's "system notifications":
// whether a major or critical event is said on the desktop.
func (l *Lifecycle) SetMonitorNotifications(on bool) error {
	return l.a.setSetting(on, "monitor", "systemNotifications")
}

// SetAlertSound is the Monitor form's "play sound on alert".
func (l *Lifecycle) SetAlertSound(on bool) error { return l.a.setSetting(on, "monitor", "alertSound") }

// RunOperation sends a GET, GETNEXT, GETBULK or WALK to every enabled
// target with its own identifiers, as the Operations tab does, and keeps it
// in the history. run follows it and stops it, nil for nobody. ErrNoTargets and
// ErrBulkInV1 say why nothing was sent.
func (l *Lifecycle) RunOperation(op Operation, run *OpRun) (Ran, error) {
	return l.a.runOperation(op, run)
}

// SetSnmpVersion is the header's version switch: the default SNMP version,
// written into the settings document with everything else in it kept.
func (l *Lifecycle) SetSnmpVersion(v string) error {
	switch v {
	case "v1", "v2c", "v3":
		return l.a.setSetting(v, "snmpVersion")
	}
	return fmt.Errorf("no SNMP version %q", v)
}

// GeneralSettings is the settings dialog's General section as the document
// holds it, with the webview's defaults.
func (l *Lifecycle) GeneralSettings() GeneralSettings { return l.a.generalSettings() }

// SaveGeneralSettings writes the General section into the settings document
// with every other field kept, and refuses what is out of its limits.
func (l *Lifecycle) SaveGeneralSettings(g GeneralSettings) error { return l.a.saveGeneralSettings(g) }

// Targets is the targets, their groups and the credential profiles they may
// be given, as the settings document holds them.
func (l *Lifecycle) Targets() *TargetBook { return l.a.targetBook() }

// ChangeTargets applies change to the targets and writes them into the
// settings document with every other field kept; nothing is written when
// change fails.
func (l *Lifecycle) ChangeTargets(change func(*TargetBook) error) error {
	return l.a.changeTargets(change)
}

// CheckTarget asks a target whether it answers, with its own identifiers, and
// what it is called and where it says it is.
func (l *Lifecycle) CheckTarget(ctx context.Context, address string) TargetCheck {
	return l.a.checkTarget(ctx, address)
}

// DetectTargets asks addresses what they are, each told as its fate is known:
// with the identifiers profile names ("" for the defaults), or with every one
// the person keeps when it is nil.
func (l *Lifecycle) DetectTargets(ctx context.Context, addresses []string, profile *string, found func(FoundTarget)) error {
	return l.a.detectTargets(ctx, addresses, profile, found)
}

// BindPreset binds a preset to a target with the target's identifiers, as
// pollingStore.bindPreset does.
func (l *Lifecycle) BindPreset(file, target string) (storage.Session, error) {
	version, conn, err := l.a.targetConnection(target)
	if err != nil {
		return storage.Session{}, err
	}
	return l.a.PresetBind(file, target, version, conn)
}

// SnmpIdentifiers is the SNMP section of the settings, opened: the default
// identifiers, the credential profiles and which targets each is given. An
// error when the stored credentials cannot be opened, and the window then
// edits none of them: saving blanks would overwrite what is sealed.
func (l *Lifecycle) SnmpIdentifiers() (SnmpIdentifiers, error) { return l.a.snmpIdentifiers() }

// SaveSnmpIdentifiers writes them sealed, every profile held to CheckProfile,
// and has the sessions and the trap listener follow them.
func (l *Lifecycle) SaveSnmpIdentifiers(ids SnmpIdentifiers) (SnmpSaved, error) {
	return l.a.saveSnmpIdentifiers(ids)
}

// TestRequestWith is the request testing target is sent as with identifiers
// not saved yet, given opened: over the defaults' transport, or the
// target's own when ownTransport.
func (l *Lifecycle) TestRequestWith(target, version, community string, v3 V3Block, ownTransport bool) snmp.TestRequest {
	return l.a.testRequestWith(target, version, community, v3, ownTransport)
}

// StartPolling starts what the Monitor tab's form asks for, as the webview's
// pollingStore does: a session per set of identifiers its targets use.
func (l *Lifecycle) StartPolling(f PollForm) (Polling, error) { return l.a.startPolling(f) }

// UsesOwnIdentifiers says whether any of addresses is polled with
// identifiers other than the defaults: a profile or overrides of its own.
func (l *Lifecycle) UsesOwnIdentifiers(addresses []string) bool {
	return l.a.usesOwnIdentifiers(addresses)
}

// RecentHistory is the newest n entries of the query history, from the
// supervision this window drives: nothing when there is none.
func (l *Lifecycle) RecentHistory(n int) ([]map[string]any, error) {
	if l.a.host == nil {
		return nil, nil
	}
	return l.a.host.RecentHistory(n)
}

// TrapListenerRunning says whether the supervision this window drives is
// listening for notifications, which the header shows.
func (l *Lifecycle) TrapListenerRunning() bool {
	return l.a.host != nil && l.a.host.TrapListenerRunning()
}

// ListenForTraps starts the trap listener of the supervision this window
// drives, as the Traps tab's button does: on the settings' port, hearing the
// SNMPv3 users they accept (trapUsers), opened. Identifiers that cannot be
// opened refuse it, rather than starting a listener deaf to every v3 device.
func (l *Lifecycle) ListenForTraps() (snmp.TrapListenerInfo, error) {
	ids, err := l.a.snmpIdentifiers()
	if err != nil {
		return snmp.TrapListenerInfo{}, err
	}
	return l.a.StartTrapListener(snmp.TrapListenerRequest{Port: l.a.windowSettings().TrapPort, Users: trapUsers(ids)})
}

// Discover scans a network with the identifiers chosen, each profile by its ID
// and "" for the default ones, and says which each device answered to.
func (l *Lifecycle) Discover(cidr string, profiles []string, timeout int) ([]snmp.DiscoveryResult, error) {
	creds, port, err := l.a.discoverCredentials(cidr, profiles, timeout)
	if err != nil {
		return nil, err
	}
	return l.a.snmpClient.DiscoverWith(strings.TrimSpace(cidr), creds, port, timeout), nil
}

// MapPorts maps a switch's ports, with the ARP caches of the gateways named,
// each device asked with its own identifiers.
func (l *Lifecycle) MapPorts(sw string, gateways []string, resolveNames bool) (portmap.Map, error) {
	req, err := l.a.portMapRequest(sw, gateways, resolveNames)
	if err != nil {
		return portmap.Map{}, err
	}
	return l.a.PortMapScan(req)
}

// ErrOtherWindow is Claim's answer while another window of this application
// is open for the same account.
var ErrOtherWindow = errors.New("SnmpLens is already open in another window: close it first")

// windowLock is the file Claim locks, beside the engine's own.
const windowLock = windowpref.LockName

// Claim makes this window the application's one window for this account,
// until release; a window that cannot claim it must not Start.
//
// Two windows would each start the simulated devices set to start with the
// application, each write simulator.json, and each put up a tray icon. The
// webview window has Wails's single-instance lock, which brings the first one
// forward, but a window drawn without the webview has none, and neither sees
// the other: so both claim this. The lock is the operating system's (pkg/dirlock),
// released when the process ends however it ends.
func (l *Lifecycle) Claim() (release func(), err error) {
	release, err = dirlock.LockFile(filepath.Join(l.a.dataDir, windowLock))
	if errors.Is(err, dirlock.ErrInUse) {
		return nil, ErrOtherWindow
	}
	return release, err
}

// TargetOverrides is what a target's overrides form shows, its credentials
// opened; refused when they cannot be.
func (l *Lifecycle) TargetOverrides(address string) (TargetOverrides, error) {
	return l.a.targetOverrides(address)
}

// AddSimulatedTarget makes a simulated device a target, as the webview's
// "Add as target" does (addDeviceAsTarget).
func (l *Lifecycle) AddSimulatedTarget(id string) (SimulatedTarget, error) {
	return l.a.addSimulatedTarget(id)
}

// CreateSimulatedNetwork makes a network of simulated devices, cabled to each
// other, and starts it. Cancelled, it is kept with the devices started so far.
func (l *Lifecycle) CreateSimulatedNetwork(ctx context.Context, spec SimulatedNetworkSpec, progress func(SimulatedNetworkProgress)) (SimulatedNetworkMade, error) {
	return l.a.createSimulatedNetwork(ctx, spec, progress)
}

// StartSimulatedNetwork, StopSimulatedNetwork and DeleteSimulatedNetwork act on
// every device of a network.
func (l *Lifecycle) StartSimulatedNetwork(ctx context.Context, name string, progress func(SimulatedNetworkProgress)) error {
	return l.a.startSimulatedNetwork(ctx, name, progress)
}

func (l *Lifecycle) StopSimulatedNetwork(name string) error { return l.a.stopSimulatedNetwork(name) }
func (l *Lifecycle) DeleteSimulatedNetwork(name string) error {
	return l.a.deleteSimulatedNetwork(name)
}

// TargetSimulatedNetwork makes the devices of a network targets, those that are
// not, and returns them all.
func (l *Lifecycle) TargetSimulatedNetwork(name string) ([]string, error) {
	return l.a.targetSimulatedNetwork(name)
}

// RecordSimulatedDevice walks a target with its own identifiers into a
// simulator model, as the webview's recordRequest asks it.
func (l *Lifecycle) RecordSimulatedDevice(target, name, description, vendor, category string) (SimulatorModelImportResult, error) {
	return l.a.recordSimulatedDevice(target, name, description, vendor, category)
}

// SetTargetOverride replaces a target's overrides, its credentials sealed
// before anything is written.
func (l *Lifecycle) SetTargetOverride(address string, o TargetOverride) error {
	return l.a.setTargetOverride(address, o)
}

// SaveTargetAsProfile makes a credential profile of what a target
// authenticates with and gives it the target, with transport as its own.
func (l *Lifecycle) SaveTargetAsProfile(address string, p CredentialProfile, transport TargetOverride) (SnmpSaved, error) {
	return l.a.saveTargetAsProfile(address, p, transport)
}

// WriteRow writes a conceptual row's varbinds in one SET to the one target
// whose table it is, with its identifiers.
func (l *Lifecycle) WriteRow(target string, vars []snmp.SetVar) (*snmp.BulkResult, error) {
	return l.a.writeRow(target, vars)
}
