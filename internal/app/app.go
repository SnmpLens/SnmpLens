package app

import (
	"context"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/service"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/timewatch"
	"SnmpLens/pkg/tray"
	"SnmpLens/pkg/updater"
)

// App struct holds our services and application context.
type App struct {
	// Backend is the supervision this window drives — the sessions, the event
	// journal, the notifications, the trap listener: its own engine, or the
	// system service's (internal/remote). It is EMBEDDED, so every method of it
	// is a method of App, which Wails binds without a forwarding stub apiece.
	remote.Backend
	// host is the same, with what the application reaches and the renderer
	// must not; link is the switch both go through, so that the window can
	// move between its own engine and the service's while calls are made.
	host remote.Host
	link *remote.Switch
	// svc is which supervision the window drives: the service's, or its own
	// engine (systemservice.go).
	svc serviceLink
	// vitals reads the processes of SnmpLens, while somebody looks at what they cost.
	vitals vitalsReader

	// ctx is the application's: what runs as long as it does is made under
	// it. desk is the window it is shown in (desktop.go): never bound, so the
	// renderer cannot reach the window's own calls through App.
	ctx     context.Context
	desk    Desktop
	mibs    fs.FS
	presets fs.FS
	// dataDir is where everything is kept (pkg/datadir): the MIBs, the
	// interface's documents, the history, the secrets, each beside the others.
	dataDir string
	// files are the interface's documents as this computer keeps them, and
	// shared the ones of a server's window (documents.go).
	files  documentFiles
	shared documents
	// history writes what is kept of the operations, behind them (history.go).
	history historyWriter
	// settingsMu serialises a read, change and write of the settings by a
	// window drawn in Go, or by those of a server. The webview writes them
	// whole from the renderer, and the two windows are never open at once
	// (Lifecycle.Claim).
	settingsMu sync.Mutex
	// timeTold is what the supervision was last told to watch of the time, under timeMu
	// (timewatch.go).
	timeMu   sync.Mutex
	timeTold timewatch.Config
	// versions are those of SNMP that are off (snmpversions.go).
	versions versionRule
	// forms has what the forms of a window change made one save after another (forms.go).
	forms      sync.Mutex
	mibService *mib.Service
	// snmpClient sends what a person asks for. Polling and the trap listener
	// are the engine's, on a client of its own.
	snmpClient devices
	// team is the server several people share, when this window uses one
	// (teamwindow.go).
	team *teamWindow
	// teamFiles is this window's copy of the files it shares, nil for one that works on
	// its own (teamfiles.go).
	teamFiles *teamFiles
	// dialServer reaches a server, the network when nil: a test puts a distance
	// there.
	dialServer func(ctx context.Context, address string) (net.Conn, error)
	secrets    secrets.Store
	// db is a server's database, nil in a window.
	db *database.DB
	// names holds the addresses the targets a dashboard shows the events of
	// have (dashboards.go).
	names hostNames
	// known is the network the devices of the maps make (outage.go).
	known knownNetwork
	// mibStatuses holds what the last load did with each MIB and the analysis
	// of each, for the one verdict every screen shows (mibstatus.go).
	mibStatuses mibStatusCache
	// lastExternal is the file last opened from outside the MIB directory, kept
	// so it can be read again in another encoding without a path from the
	// renderer (MibEditorReopenExternalAs).
	externalMu   sync.Mutex
	lastExternal externalFile
	// settingsKeyCache holds the renderer's sealing key. Every secrets.Get is
	// a whole-file read and decrypt, and a settings save seals one value per
	// sensitive field plus three per target override.
	settingsKeyCache []byte
	// Guards settingsKeyCache. Wails dispatches every bound method on its own
	// goroutine, and a settings load issues KeyStatus, AdoptKey and Open while
	// a save issues Seal — concurrently, on the same field.
	settingsKeyMu sync.Mutex
	updater       *updater.Service

	// restores holds the backup read and not yet restored (backup.go).
	restores backupState
	// portMaps is the port map being made (portmap.go).
	portMaps portMapState
	// topologies is the network map being drawn (topology.go).
	topologies topologyState
	// workshop finds the module an OID is defined in and fetches it
	// (mibworkshop.go).
	workshop workshopState
	// symbols are the sources' full index, downloaded when asked
	// (mibsymbols.go).
	symbols symbolsState

	// Background-mode state.
	serviceCfg service.Config
	trayIcons  trayIcons
	tray       *tray.Controller
	trayLive   bool
	// backgroundPortal: with no tray, a Flatpak may keep running with no
	// window, the desktop having said so (initBackgroundMode).
	backgroundPortal bool

	// appearance follows the desktop's light or dark preference (appearance.go).
	appearance appearanceState

	// sim holds and runs the simulated devices (simulator.go).
	sim *simulatorService

	// repeater does the discoveries that are done again and again, nil in a window whose
	// server does them (repeats.go).
	repeater *repeater
	// next gives models to the targets that are added, where repeater is.
	next *nextGiver

	// serves says that this is a server several people share, and programs which ones a
	// notification may run (Options).
	serves   bool
	programs engine.Programs

	// window is which window runs and which the next start opens
	// (interfacechoice.go).
	window windowState
}

// NewApp creates a new App application struct.
func NewApp(mibs, presets fs.FS) *App {
	return &App{
		mibs:    mibs,
		presets: presets,
		updater: updater.NewService("SnmpLens", "SnmpLens"),
	}
}

// startup is called when the app starts, in the window desk.
func (a *App) startup(ctx context.Context, desk Desktop) {
	a.ctx = ctx
	a.desk = desk
	own := snmp.NewClient()
	own.SetDisabled(a.versionsOff)
	a.snmpClient = ownDevices{own, a}
	if a.team != nil {
		a.snmpClient = farDevices{Devices: team.Devices{Asker: a.team}, own: own}
	}
	if a.serves {
		a.serviceCfg = a.serverConfig()
	}
	if a.team == nil {
		a.repeater, a.next = newRepeater(a), newNextGiver(a)
	}
	a.updater.SetContext(ctx)
	a.updater.SetHooks(updater.Hooks{Emit: a.emit, OpenURL: a.OpenURL})
	// An update quits for real: the window's own close hides it to the tray.
	a.updater.SetQuit(a.QuitApp)

	// 1. The persistent MIB directory
	if a.dataDir == "" {
		log.Fatal("this account has no configuration directory")
	}
	if err := os.MkdirAll(a.mibDir(), 0755); err != nil {
		log.Fatalf("Failed to create persistent MIB directory: %v", err)
	}

	// Always make sure the bundled standard MIBs are present. They define the
	// base types (SNMPv2-SMI, SNMPv2-TC, ...) that nearly every other MIB
	// IMPORTS from, so without them user-supplied MIBs fail to load. Running
	// this on every startup (not just first run) self-heals an empty or
	// partially-populated MIB directory.
	switch {
	case a.serves:
		a.ensureStandardMibs() // its team's files are in its database
	case a.teamFiles == nil:
		a.ensureStandardMibs()
		a.ensureBundledPresets()
	case a.teamFiles.none():
		// Names until those of the team have come, which take their place.
		a.ensureStandardMibs()
	}

	// 2. The MIB service, and the folder the core modules load from
	logs.Debugf("Setting MIB search path to: %s", a.mibDir())
	mib.InitPath(a.mibDir())
	a.mibService = mib.NewService(a.mibDir())

	// The secret store, INDEPENDENT of the database: a corrupt monitoring.db
	// must not lock anyone out of their own community string. The engine
	// shares it — two stores over one file would each write the whole of it.
	if a.secrets == nil {
		if store, err := secrets.Open(a.dataDir); err != nil {
			logs.Errorf("secret storage unavailable, stored credentials cannot be read: %v", err)
		} else {
			a.secrets = store
		}
	}
	logs.Debugf("Secret storage backend: %s", a.SecretsBackend())

	// The simulated devices are read, and those set to start with the
	// application are started — after the secret store, which holds their
	// communities and passphrases, and BEFORE the supervision, which resumes
	// the sessions polling them: started after it, they were silent to the
	// first poll of each session, which journalled a device that stopped
	// responding, at every start, for the notification rules to route. A
	// notification a device sends as it starts goes out before the trap
	// listener is up, as on a network whose manager starts after its devices.
	// The others answer once someone starts them.
	a.sim = newSimulatorService(a.dataDir)
	// Which column is a RowStatus is in the MIBs, and the agents have none: a
	// row is created and destroyed as the loaded MIBs describe it.
	a.sim.fleet.RowStatus = a.mibService.RowStatusColumn
	a.startAutoSimulated()

	// 3. The supervision: the system service's when it runs and lets this
	// account in, else the window's own — the monitoring database, the
	// journal, the routes, the poll clock, the trap listener (systemservice.go).
	a.startLink()

	// 4. Load core MIBs
	coreMibs := []string{"SNMPv2-SMI", "SNMPv2-TC"}
	failed := mib.LoadCore(coreMibs...)
	for _, mibName := range coreMibs {
		if err, bad := failed[mibName]; bad {
			logs.Errorf("Failed to load core MIB '%s': %v.", mibName, err)
		} else {
			logs.Debugf("Successfully loaded core MIB: %s", mibName)
		}
	}

	if a.serves {
		return // no window, so no tray and no theme; what it does by itself is Serve's to start
	}
	if a.repeater != nil {
		a.repeater.start()
		a.next.start()
	}

	a.openWindowLine()

	// 5. Tray and hide-on-close: the tray decides whether closing the window
	// may merely hide it.
	a.initBackgroundMode()
	a.refreshTrayStatus()

	// 6. The desktop's light or dark preference, for GTK and the title bar.
	a.followDesktopAppearance()
}

// mibDir is the one MIB folder that is written into: the standard MIBs and
// those a person imported. What the folders added in the settings hold is read
// where it is (pkg/mib, library.go).
func (a *App) mibDir() string { return filepath.Join(a.filesDir(), folderOf[library.MIBs]) }

// useEngine makes eng the supervision this window runs and drives, with no
// service to follow: what a test wires.
func (a *App) useEngine(eng *engine.Engine) {
	a.svc.mu.Lock()
	a.svc.eng = eng
	a.svc.mu.Unlock()
	a.link = remote.NewSwitch(eng)
	a.host, a.Backend = a.link, a.link
}

// windowEmitter is the engine's Emitter: what the engine says reaches the
// window, if one is there.
type windowEmitter struct{ a *App }

func (w windowEmitter) Emit(name string, data ...interface{}) { w.a.emit(name, data...) }

// ensureStandardMibs copies any bundled standard MIB that is missing from the
// persistent directory. Files that already exist are left untouched so user
// edits and additions are preserved.
func (a *App) ensureStandardMibs() {
	mibFiles, err := bundledDir(a.mibs, "mibs")
	if err != nil {
		logs.Errorf("Failed to read embedded mibs directory: %v", err)
		return
	}

	var extracted []string
	for _, mibFile := range mibFiles {
		if mibFile.IsDir() {
			continue
		}
		fileName := mibFile.Name()
		destPath := filepath.Join(a.mibDir(), fileName)
		if _, err := os.Stat(destPath); err == nil {
			continue // already present
		}

		// An fs.FS always uses forward slashes, even on Windows — never filepath.Join here.
		content, err := bundledFile(a.mibs, "mibs/"+fileName)
		if err != nil {
			logs.Warnf("Failed to read embedded MIB file %s: %v", fileName, err)
			continue
		}
		if err := os.WriteFile(destPath, content, 0644); err != nil {
			logs.Warnf("Failed to write standard MIB file %s: %v", fileName, err)
			continue
		}
		extracted = append(extracted, fileName)
	}

	if len(extracted) > 0 {
		logs.Infof("Extracted %d standard MIB(s) to %s: %v", len(extracted), a.mibDir(), extracted)
	}
}

// --- Frontend Exposed Methods ---

// GetPersistentMibDirectory returns the path where users can store their MIBs.
func (a *App) GetPersistentMibDirectory() string {
	return a.mibDir()
}

// LoadAllMibs loads all MIBs from the persistent directory.
func (a *App) LoadAllMibs() ([]*mib.Node, error) {
	return a.mibService.LoadAll()
}

// LoadEnabledMibs loads only the specified (enabled) MIBs from the persistent directory.
func (a *App) LoadEnabledMibs(enabledFiles []string) ([]*mib.Node, error) {
	// Same rule as LoadMibsWithDiagnostics: the store returns everything when
	// nothing has been chosen, so an empty list is a deliberate "none".
	if len(enabledFiles) == 0 {
		logs.Debugf("Every MIB is disabled; loading none")
		return []*mib.Node{}, nil
	}
	return a.mibService.LoadSpecific(enabledFiles)
}

// LoadMibsWithDiagnostics loads MIBs and returns both tree and per-file load diagnostics.
func (a *App) LoadMibsWithDiagnostics(enabledFiles []string) mib.MibLoadResponse {
	// An empty list means empty, here as everywhere else.
	//
	// The store defaults an unknown MIB to ENABLED, so it returns the whole
	// directory when the user has expressed no preference; [] therefore only
	// arrives when every file was explicitly switched off. Treating that as
	// "load everything" turned Disable All into the maximal tree — the exact
	// opposite of what was asked.
	if len(enabledFiles) == 0 {
		logs.Debugf("Every MIB is disabled; loading none")
	}
	response := a.mibService.LoadWithDiagnostics(enabledFiles)
	a.mibStatuses.rememberLoads(response.Diagnostics)
	return response
}

// GetOidDetails translates a numeric OID into its MIB details.
func (a *App) GetOidDetails(oid string) mib.OidDetails {
	return a.mibService.Translate(oid)
}

// ResolveOid returns detailed MIB info for a single OID, including enum values.
func (a *App) ResolveOid(oid string) mib.OidInfo {
	return a.mibService.ResolveOid(oid)
}

// ResolveOids returns detailed MIB info for a batch of OIDs.
func (a *App) ResolveOids(oids []string) map[string]mib.OidInfo {
	return a.mibService.ResolveOids(oids)
}

// SnmpGet performs a concurrent SNMP GET operation.
func (a *App) SnmpGet(req snmp.SnmpRequest) []*snmp.BulkResult {
	return a.snmpClient.Get(req.Targets, req.OID, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)
}

// SnmpSet performs a concurrent SNMP SET operation.
func (a *App) SnmpSet(req snmp.SetRequest) []*snmp.BulkResult {
	v, err := a.meant(snmp.SetVar{Oid: req.OID, Value: req.Value, Type: req.ValueType}, "")
	if err != nil {
		return notWritten(req.Targets, err)
	}
	req.Value, req.ValueType, req.Octets = v.Value, v.Type, v.Octets
	return a.snmpClient.SetWatched(req, nil)
}

// SnmpGetNext performs a concurrent SNMP GETNEXT operation.
func (a *App) SnmpGetNext(req snmp.SnmpRequest) []*snmp.BulkResult {
	return a.snmpClient.GetNext(req.Targets, req.OID, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)
}

// SnmpGetBulk performs a concurrent SNMP GETBULK operation.
func (a *App) SnmpGetBulk(req snmp.GetBulkRequest) []*snmp.BulkResult {
	return a.snmpClient.GetBulk(req.Targets, req.OID, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.NonRepeaters, req.MaxRepetitions, req.V3)
}

// SnmpWalk performs a concurrent SNMP WALK operation.
func (a *App) SnmpWalk(req snmp.SnmpRequest) []*snmp.BulkResult {
	return a.snmpClient.Walk(req.Targets, req.OID, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)
}

// TestConnection tests the SNMP connection to a target by fetching sysDescr.0
func (a *App) TestConnection(req snmp.TestRequest) *snmp.BulkResult {
	results := a.snmpClient.Get([]string{req.Target}, "1.3.6.1.2.1.1.1.0", req.Community, req.Version, req.Port, req.Timeout, 1, req.V3)
	if len(results) > 0 {
		return results[0]
	}
	return &snmp.BulkResult{Target: req.Target, Error: "No response"}
}

// SnmpDiscover scans a CIDR range for SNMP-responsive devices.
func (a *App) SnmpDiscover(req snmp.DiscoverRequest) []snmp.DiscoveryResult {
	creds := []snmp.DiscoveryCredential{{Community: req.Community, Version: req.Version, V3: req.V3}}
	return a.snmpClient.DiscoverWith(context.Background(), req.CIDR, creds, req.Port, req.Timeout,
		func(s snmp.Scanned) { a.emit("discoveryProgress", s) })
}

// SnmpSetMultiple writes several varbinds in a single SET.
//
// Row creation needs this: RFC 3416 makes a SET atomic across its varbinds, so
// a row and its RowStatus arrive together or not at all. Setting the columns
// one at a time asks the agent to accept a row that is incomplete at every
// step, and leaves half of one behind when it refuses.
func (a *App) SnmpSetMultiple(req snmp.SetMultiRequest) []*snmp.BulkResult {
	vars, err := a.allMeant(req.Vars)
	if err != nil {
		return notWritten(req.Targets, err)
	}
	return a.snmpClient.SetMultiple(req.Targets, vars, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)
}

// MibDiagnose explains why a MIB file does or does not load.
//
// Separate from loading because it costs a re-read and a re-parse: it is what
// you ask for when something is wrong, and what the import dialog asks for on
// your behalf when a file has already failed.
func (a *App) MibDiagnose(fileName string) mib.LoadDiagnosis {
	return a.mibService.Diagnose(fileName)
}

// MibTable returns the conceptual table containing oid — the table itself, its
// row, or any column of it.
func (a *App) MibTable(oid string) (*mib.TableInfo, error) {
	return a.mibService.Table(oid)
}

// MibDecodeIndexes splits each row instance into the values the INDEX clause
// declares. Batched because a table has as many instances as it has rows, and
// one bridge call each would cost more than the walk did.
func (a *App) MibDecodeIndexes(tableOid string, instances []string) []mib.DecodedIndex {
	return a.mibService.DecodeIndexes(tableOid, instances)
}

// MibEncodeIndex builds a row's instance sub-OID from one value per INDEX
// object, which is how a new row gets its identity.
func (a *App) MibEncodeIndex(tableOid string, values []string) (string, error) {
	return a.mibService.EncodeIndex(tableOid, values)
}

// SendInform sends an acknowledged notification and reports the answer.
func (a *App) SendInform(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) snmp.InformResult {
	return a.snmpClient.SendInform(target, port, community, version, trapOid, variables)
}

// SendTrap sends an SNMP trap to a target.
func (a *App) SendTrap(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) error {
	return a.snmpClient.SendTrap(target, port, community, version, trapOid, variables)
}

// ListMibFiles returns a list of MIB file names in the specified directory.
func (a *App) ListMibFiles(dirPath string) ([]string, error) {
	return mib.ListMibFiles(dirPath)
}

// BrowseDialog opens a directory picker dialog and returns the selected path.
func (a *App) BrowseDialog() (string, error) {
	if a.desk == nil {
		return "", errNoWindow{}
	}
	selection, err := a.desk.OpenDirectory(FileDialog{
		Title: "Select MIB Directory",
	})
	if err != nil {
		return "", err
	}
	return selection, nil
}

// --- Network Tools ---

// NetworkPing executes a ping command against a target.
func (a *App) NetworkPing(target string, count int) (network.PingResult, error) {
	return network.Ping(target, count)
}

// NetworkTraceroute executes a traceroute command, emitting progress events per hop.
func (a *App) NetworkTraceroute(target string) ([]network.TracerouteHop, error) {
	return network.Traceroute(a.ctx, target, func(hop network.TracerouteHop) {
		a.emit("tracerouteProgress", hop)
	})
}

// --- SNMP Debug Methods ---

// SnmpSetDebug enables or disables SNMP packet debug logging.
func (a *App) SnmpSetDebug(enabled bool) {
	a.snmpClient.SetDebugMode(enabled)
}

// SnmpGetDebugLog returns the current SNMP debug log buffer.
func (a *App) SnmpGetDebugLog() []snmp.DebugEntry {
	return a.snmpClient.GetDebugLog()
}

// SnmpClearDebugLog clears the SNMP debug log buffer.
func (a *App) SnmpClearDebugLog() {
	a.snmpClient.ClearDebugLog()
}

// --- Auto-update Methods ---

// GetAppVersion returns the running application version (or "dev" for local builds).
func (a *App) GetAppVersion() string {
	return updater.Version
}

// CheckForUpdate queries GitHub Releases and reports whether a newer version exists.
func (a *App) CheckForUpdate() updater.UpdateInfo {
	info, err := a.updater.CheckForUpdate()
	if err != nil {
		logs.Warnf("Update check failed: %v", err)
	}
	return withCheckError(info, err)
}

// withCheckError puts the reason a check failed where the renderer can see it.
//
// Separate from the bridge method so it can be tested without a network: the
// Service holds its http.Client unexported, so there is no seam in package
// main, and the interesting part is not the HTTP call — it is that the error
// stops being dropped.
//
// Available is forced false as well. A check that failed cannot have found an
// update, and leaving whatever the zero value happened to be would let a
// failure offer a download.
func withCheckError(info updater.UpdateInfo, err error) updater.UpdateInfo {
	if err == nil {
		return info
	}
	info.Error = err.Error()
	info.Available = false
	return info
}

// DownloadAndApplyUpdate downloads, verifies and applies the pending update. On a
// successful self-apply the app relaunches and exits, so this may not return.
func (a *App) DownloadAndApplyUpdate() error {
	return a.updater.DownloadAndApply()
}

// OpenURL opens a URL in the user's default browser.
func (a *App) OpenURL(url string) {
	if a.desk != nil {
		a.desk.OpenURL(url)
	}
}

// shutdown is called when the app is closing.
func (a *App) shutdown() {
	a.closeWindowLine()
	a.repeater.close()
	a.next.close()
	// The simulated devices first. They touch nothing below, but they hold
	// sockets, and an application that is closing should stop answering.
	if a.sim != nil {
		a.sim.fleet.StopAll()
	}
	if err := a.files.settleAll(); err != nil {
		logs.Warnf("not everything was kept: %v", err)
	}
	a.stopAppearance()
	a.tray.Stop()
	a.history.settle()
	// Then the supervision: the service let go of, or the window's own engine
	// closed — its producers before its consumers.
	a.stopLink()
}

// SecretsBackend names the protection actually in use on this machine, so the
// settings UI can state what is true here rather than what was hoped for.
func (a *App) SecretsBackend() string {
	if a.secrets == nil {
		return "unavailable"
	}
	return a.secrets.Backend()
}
