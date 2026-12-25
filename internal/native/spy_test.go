// Written by TestGenerateSpy. DO NOT EDIT.

package native

import (
	"SnmpLens/internal/agent"
	"SnmpLens/internal/agentcli"
	"SnmpLens/internal/app"
	"SnmpLens/internal/assistant"
	"SnmpLens/internal/engine"
	"SnmpLens/pkg/autostart"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/service"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/traffic"
	"SnmpLens/pkg/updater"
	"SnmpLens/pkg/vpn"
	"context"
	"net/netip"
)

type spySource struct {
	src windowSource
	spy *spy
}

func (s spySource) AcknowledgeDevice(p0 []string, p1 string) error {
	defer s.spy.call("AcknowledgeDevice")()
	return s.src.AcknowledgeDevice(p0, p1)
}

func (s spySource) AddMibFolder(p0 string) error {
	defer s.spy.call("AddMibFolder")()
	return s.src.AddMibFolder(p0)
}

func (s spySource) AddPreset(p0 preset.Preset) (string, error) {
	defer s.spy.call("AddPreset")()
	return s.src.AddPreset(p0)
}

func (s spySource) AddSimulatedTarget(p0 string) (app.SimulatedTarget, error) {
	defer s.spy.call("AddSimulatedTarget")()
	return s.src.AddSimulatedTarget(p0)
}

func (s spySource) AgentPrograms(p0 context.Context) ([]agentcli.Program, bool) {
	defer s.spy.call("AgentPrograms")()
	return s.src.AgentPrograms(p0)
}

func (s spySource) AgentSettings() app.AgentSettings {
	defer s.spy.call("AgentSettings")()
	return s.src.AgentSettings()
}

func (s spySource) AllowAgent(p0 bool) error {
	defer s.spy.call("AllowAgent")()
	return s.src.AllowAgent(p0)
}

func (s spySource) AllowWrites(p0 bool) error {
	defer s.spy.call("AllowWrites")()
	return s.src.AllowWrites(p0)
}

func (s spySource) AutostartGet() autostart.Status {
	defer s.spy.call("AutostartGet")()
	return s.src.AutostartGet()
}

func (s spySource) AutostartSet(p0 bool) (autostart.Status, error) {
	defer s.spy.call("AutostartSet")()
	return s.src.AutostartSet(p0)
}

func (s spySource) BackupInspect() (app.BackupSummary, error) {
	defer s.spy.call("BackupInspect")()
	return s.src.BackupInspect()
}

func (s spySource) BackupInspectAutomatic(p0 string) (app.BackupSummary, error) {
	defer s.spy.call("BackupInspectAutomatic")()
	return s.src.BackupInspectAutomatic(p0)
}

func (s spySource) BindPreset(p0 string, p1 string) (storage.Session, error) {
	defer s.spy.call("BindPreset")()
	return s.src.BindPreset(p0, p1)
}

func (s spySource) ChangeTargets(p0 func(*app.TargetBook) error) error {
	defer s.spy.call("ChangeTargets")()
	return s.src.ChangeTargets(p0)
}

func (s spySource) CheckForUpdate() updater.UpdateInfo {
	defer s.spy.call("CheckForUpdate")()
	return s.src.CheckForUpdate()
}

func (s spySource) CheckPreset(p0 preset.Preset) app.PresetDetail {
	defer s.spy.call("CheckPreset")()
	return s.src.CheckPreset(p0)
}

func (s spySource) CheckTarget(p0 context.Context, p1 string) app.TargetCheck {
	defer s.spy.call("CheckTarget")()
	return s.src.CheckTarget(p0, p1)
}

func (s spySource) ClearHistory() error {
	defer s.spy.call("ClearHistory")()
	return s.src.ClearHistory()
}

func (s spySource) ConnectAgent(p0 context.Context, p1 string) error {
	defer s.spy.call("ConnectAgent")()
	return s.src.ConnectAgent(p0, p1)
}

func (s spySource) CreateBoard(p0 string, p1 engine.Board) (storage.Session, error) {
	defer s.spy.call("CreateBoard")()
	return s.src.CreateBoard(p0, p1)
}

func (s spySource) CreateSimulatedNetwork(p0 context.Context, p1 app.SimulatedNetworkSpec, p2 func(app.SimulatedNetworkProgress)) (app.SimulatedNetworkMade, error) {
	defer s.spy.call("CreateSimulatedNetwork")()
	return s.src.CreateSimulatedNetwork(p0, p1, p2)
}

func (s spySource) DeleteHistoryEntries(p0 []string) error {
	defer s.spy.call("DeleteHistoryEntries")()
	return s.src.DeleteHistoryEntries(p0)
}

func (s spySource) DeleteHistoryEntry(p0 string) error {
	defer s.spy.call("DeleteHistoryEntry")()
	return s.src.DeleteHistoryEntry(p0)
}

func (s spySource) DeleteMapAsset(p0 string) error {
	defer s.spy.call("DeleteMapAsset")()
	return s.src.DeleteMapAsset(p0)
}

func (s spySource) DeletePreset(p0 string) error {
	defer s.spy.call("DeletePreset")()
	return s.src.DeletePreset(p0)
}

func (s spySource) DeleteSimulatedNetwork(p0 string) error {
	defer s.spy.call("DeleteSimulatedNetwork")()
	return s.src.DeleteSimulatedNetwork(p0)
}

func (s spySource) DescribeObject(p0 string) (mib.ObjectInfo, error) {
	defer s.spy.call("DescribeObject")()
	return s.src.DescribeObject(p0)
}

func (s spySource) DetectMibFolder(p0 string) error {
	defer s.spy.call("DetectMibFolder")()
	return s.src.DetectMibFolder(p0)
}

func (s spySource) DetectTargets(p0 context.Context, p1 []string, p2 *string, p3 func(app.FoundTarget)) error {
	defer s.spy.call("DetectTargets")()
	return s.src.DetectTargets(p0, p1, p2, p3)
}

func (s spySource) DeviceAlerts(p0 map[string][]string) (map[string]storage.SourceAlerts, error) {
	defer s.spy.call("DeviceAlerts")()
	return s.src.DeviceAlerts(p0)
}

func (s spySource) DeviceEvents(p0 []string, p1 events.Filter) (events.Page, error) {
	defer s.spy.call("DeviceEvents")()
	return s.src.DeviceEvents(p0, p1)
}

func (s spySource) DisconnectAgent(p0 context.Context, p1 string) error {
	defer s.spy.call("DisconnectAgent")()
	return s.src.DisconnectAgent(p0, p1)
}

func (s spySource) Discover(p0 string, p1 []string, p2 int) ([]snmp.DiscoveryResult, error) {
	defer s.spy.call("Discover")()
	return s.src.Discover(p0, p1, p2)
}

func (s spySource) DownloadAndApplyUpdate() error {
	defer s.spy.call("DownloadAndApplyUpdate")()
	return s.src.DownloadAndApplyUpdate()
}

func (s spySource) DraftPreset(p0 string, p1 string) (engine.Board, error) {
	defer s.spy.call("DraftPreset")()
	return s.src.DraftPreset(p0, p1)
}

func (s spySource) EventsAck(p0 []string) error {
	defer s.spy.call("EventsAck")()
	return s.src.EventsAck(p0)
}

func (s spySource) EventsAckAll(p0 events.Filter) error {
	defer s.spy.call("EventsAckAll")()
	return s.src.EventsAckAll(p0)
}

func (s spySource) EventsClear() error {
	defer s.spy.call("EventsClear")()
	return s.src.EventsClear()
}

func (s spySource) EventsCounts() (events.Counts, error) {
	defer s.spy.call("EventsCounts")()
	return s.src.EventsCounts()
}

func (s spySource) EventsDelete(p0 []string) error {
	defer s.spy.call("EventsDelete")()
	return s.src.EventsDelete(p0)
}

func (s spySource) EventsPayload(p0 string) (string, error) {
	defer s.spy.call("EventsPayload")()
	return s.src.EventsPayload(p0)
}

func (s spySource) EventsQuery(p0 events.Filter) (events.Page, error) {
	defer s.spy.call("EventsQuery")()
	return s.src.EventsQuery(p0)
}

func (s spySource) ExportBackup(p0 bool, p1 string, p2 bool) (app.BackupExportResult, error) {
	defer s.spy.call("ExportBackup")()
	return s.src.ExportBackup(p0, p1, p2)
}

func (s spySource) FindAssistant(p0 context.Context) (agentcli.Program, bool) {
	defer s.spy.call("FindAssistant")()
	return s.src.FindAssistant(p0)
}

func (s spySource) FindObjects(p0 string, p1 int) []mib.ObjectInfo {
	defer s.spy.call("FindObjects")()
	return s.src.FindObjects(p0, p1)
}

func (s spySource) GeneralSettings() app.GeneralSettings {
	defer s.spy.call("GeneralSettings")()
	return s.src.GeneralSettings()
}

func (s spySource) GetOidDetails(p0 string) mib.OidDetails {
	defer s.spy.call("GetOidDetails")()
	return s.src.GetOidDetails(p0)
}

func (s spySource) GetPersistentMibDirectory() string {
	defer s.spy.call("GetPersistentMibDirectory")()
	return s.src.GetPersistentMibDirectory()
}

func (s spySource) GoOnWithout() error {
	defer s.spy.call("GoOnWithout")()
	return s.src.GoOnWithout()
}

func (s spySource) GrantAgent(p0 []string, p1 bool) error {
	defer s.spy.call("GrantAgent")()
	return s.src.GrantAgent(p0, p1)
}

func (s spySource) ImportMapAssets(p0 []string) []app.AssetImportResult {
	defer s.spy.call("ImportMapAssets")()
	return s.src.ImportMapAssets(p0)
}

func (s spySource) ImportMibFiles(p0 []string) []app.MibImportResult {
	defer s.spy.call("ImportMibFiles")()
	return s.src.ImportMibFiles(p0)
}

func (s spySource) ImportPresetFiles(p0 []string) []app.PresetImportResult {
	defer s.spy.call("ImportPresetFiles")()
	return s.src.ImportPresetFiles(p0)
}

func (s spySource) ImportSimulatedDevicesDialog() ([]app.SimulatorDeviceImportResult, error) {
	defer s.spy.call("ImportSimulatedDevicesDialog")()
	return s.src.ImportSimulatedDevicesDialog()
}

func (s spySource) ImportSimulatorModelsDialog() ([]app.SimulatorModelImportResult, error) {
	defer s.spy.call("ImportSimulatorModelsDialog")()
	return s.src.ImportSimulatorModelsDialog()
}

func (s spySource) InterfaceGet() app.InterfaceChoice {
	defer s.spy.call("InterfaceGet")()
	return s.src.InterfaceGet()
}

func (s spySource) InterfaceRestart() error {
	defer s.spy.call("InterfaceRestart")()
	return s.src.InterfaceRestart()
}

func (s spySource) InterfaceSet(p0 string) (app.InterfaceChoice, error) {
	defer s.spy.call("InterfaceSet")()
	return s.src.InterfaceSet(p0)
}

func (s spySource) ListAutomaticBackups() []app.BackupPoint {
	defer s.spy.call("ListAutomaticBackups")()
	return s.src.ListAutomaticBackups()
}

func (s spySource) ListMapAssets() []app.AssetInfo {
	defer s.spy.call("ListMapAssets")()
	return s.src.ListMapAssets()
}

func (s spySource) ListMibOrigins() ([]app.MibOrigin, error) {
	defer s.spy.call("ListMibOrigins")()
	return s.src.ListMibOrigins()
}

func (s spySource) ListPresets() []preset.Info {
	defer s.spy.call("ListPresets")()
	return s.src.ListPresets()
}

func (s spySource) ListSimulatedDevices() []app.SimulatedDevice {
	defer s.spy.call("ListSimulatedDevices")()
	return s.src.ListSimulatedDevices()
}

func (s spySource) ListSimulatorLinks() []simulator.Link {
	defer s.spy.call("ListSimulatorLinks")()
	return s.src.ListSimulatorLinks()
}

func (s spySource) ListSimulatorModelIcons() []app.SimulatorModelIcon {
	defer s.spy.call("ListSimulatorModelIcons")()
	return s.src.ListSimulatorModelIcons()
}

func (s spySource) ListSimulatorModels() []simulator.ModelInfo {
	defer s.spy.call("ListSimulatorModels")()
	return s.src.ListSimulatorModels()
}

func (s spySource) ListSystemMibDirectories() []app.SystemMibDirectory {
	defer s.spy.call("ListSystemMibDirectories")()
	return s.src.ListSystemMibDirectories()
}

func (s spySource) ListenForTraps() (snmp.TrapListenerInfo, error) {
	defer s.spy.call("ListenForTraps")()
	return s.src.ListenForTraps()
}

func (s spySource) LoadHistory() ([]map[string]interface{}, error) {
	defer s.spy.call("LoadHistory")()
	return s.src.LoadHistory()
}

func (s spySource) LoadMibs() mib.MibLoadResponse {
	defer s.spy.call("LoadMibs")()
	return s.src.LoadMibs()
}

func (s spySource) LoadSeries(p0 string, p1 []string, p2 string, p3 string, p4 int) ([]storage.Bucket, error) {
	defer s.spy.call("LoadSeries")()
	return s.src.LoadSeries(p0, p1, p2, p3, p4)
}

func (s spySource) LoadStates(p0 string, p1 []string, p2 string, p3 string, p4 int, p5 bool) ([]storage.StateBucket, error) {
	defer s.spy.call("LoadStates")()
	return s.src.LoadStates(p0, p1, p2, p3, p4, p5)
}

func (s spySource) LocalNetwork() string {
	defer s.spy.call("LocalNetwork")()
	return s.src.LocalNetwork()
}

func (s spySource) LookupDNS(p0 context.Context, p1 network.DNSQuery) (network.DNSAnswer, error) {
	defer s.spy.call("LookupDNS")()
	return s.src.LookupDNS(p0, p1)
}

func (s spySource) MapPicture(p0 string) ([]uint8, error) {
	defer s.spy.call("MapPicture")()
	return s.src.MapPicture(p0)
}

func (s spySource) MapPorts(p0 string, p1 []string, p2 bool) (portmap.Map, error) {
	defer s.spy.call("MapPorts")()
	return s.src.MapPorts(p0, p1, p2)
}

func (s spySource) MibDecodeIndexes(p0 string, p1 []string) []mib.DecodedIndex {
	defer s.spy.call("MibDecodeIndexes")()
	return s.src.MibDecodeIndexes(p0, p1)
}

func (s spySource) MibDependencyGraph() ([]mib.GraphNode, error) {
	defer s.spy.call("MibDependencyGraph")()
	return s.src.MibDependencyGraph()
}

func (s spySource) MibDiagnose(p0 string) mib.LoadDiagnosis {
	defer s.spy.call("MibDiagnose")()
	return s.src.MibDiagnose(p0)
}

func (s spySource) MibEditorAnalyse(p0 string, p1 string) mib.Analysis {
	defer s.spy.call("MibEditorAnalyse")()
	return s.src.MibEditorAnalyse(p0, p1)
}

func (s spySource) MibEditorBackups(p0 string) ([]app.MibBackup, error) {
	defer s.spy.call("MibEditorBackups")()
	return s.src.MibEditorBackups(p0)
}

func (s spySource) MibEditorBundledContent(p0 string) (string, error) {
	defer s.spy.call("MibEditorBundledContent")()
	return s.src.MibEditorBundledContent(p0)
}

func (s spySource) MibEditorDeleteFiles(p0 []string) ([]string, error) {
	defer s.spy.call("MibEditorDeleteFiles")()
	return s.src.MibEditorDeleteFiles(p0)
}

func (s spySource) MibEditorDeletedFiles() ([]app.MibBackup, error) {
	defer s.spy.call("MibEditorDeletedFiles")()
	return s.src.MibEditorDeletedFiles()
}

func (s spySource) MibEditorDiscardDraft(p0 string) error {
	defer s.spy.call("MibEditorDiscardDraft")()
	return s.src.MibEditorDiscardDraft(p0)
}

func (s spySource) MibEditorDuplicateFile(p0 string, p1 string) error {
	defer s.spy.call("MibEditorDuplicateFile")()
	return s.src.MibEditorDuplicateFile(p0, p1)
}

func (s spySource) MibEditorEncodings() []string {
	defer s.spy.call("MibEditorEncodings")()
	return s.src.MibEditorEncodings()
}

func (s spySource) MibEditorExportWithDependencies(p0 []string) (app.MibExportResult, error) {
	defer s.spy.call("MibEditorExportWithDependencies")()
	return s.src.MibEditorExportWithDependencies(p0)
}

func (s spySource) MibEditorFixImports(p0 string) mib.ImportFix {
	defer s.spy.call("MibEditorFixImports")()
	return s.src.MibEditorFixImports(p0)
}

func (s spySource) MibEditorList() ([]mib.FileInfo, error) {
	defer s.spy.call("MibEditorList")()
	return s.src.MibEditorList()
}

func (s spySource) MibEditorModuleRoot(p0 string) string {
	defer s.spy.call("MibEditorModuleRoot")()
	return s.src.MibEditorModuleRoot(p0)
}

func (s spySource) MibEditorOpenExternal() (mib.Source, error) {
	defer s.spy.call("MibEditorOpenExternal")()
	return s.src.MibEditorOpenExternal()
}

func (s spySource) MibEditorQuickFix(p0 string, p1 string, p2 []string) mib.QuickFixResult {
	defer s.spy.call("MibEditorQuickFix")()
	return s.src.MibEditorQuickFix(p0, p1, p2)
}

func (s spySource) MibEditorRead(p0 string) (mib.Source, error) {
	defer s.spy.call("MibEditorRead")()
	return s.src.MibEditorRead(p0)
}

func (s spySource) MibEditorReadAs(p0 string, p1 string) (mib.Source, error) {
	defer s.spy.call("MibEditorReadAs")()
	return s.src.MibEditorReadAs(p0, p1)
}

func (s spySource) MibEditorReadBackup(p0 string) (string, error) {
	defer s.spy.call("MibEditorReadBackup")()
	return s.src.MibEditorReadBackup(p0)
}

func (s spySource) MibEditorReadDraft(p0 string) (string, error) {
	defer s.spy.call("MibEditorReadDraft")()
	return s.src.MibEditorReadDraft(p0)
}

func (s spySource) MibEditorReopenExternalAs(p0 string) (mib.Source, error) {
	defer s.spy.call("MibEditorReopenExternalAs")()
	return s.src.MibEditorReopenExternalAs(p0)
}

func (s spySource) MibEditorRepair(p0 string) mib.RepairResult {
	defer s.spy.call("MibEditorRepair")()
	return s.src.MibEditorRepair(p0)
}

func (s spySource) MibEditorRestoreBundled(p0 string) (mib.Source, error) {
	defer s.spy.call("MibEditorRestoreBundled")()
	return s.src.MibEditorRestoreBundled(p0)
}

func (s spySource) MibEditorRestoreDeleted(p0 string) (string, error) {
	defer s.spy.call("MibEditorRestoreDeleted")()
	return s.src.MibEditorRestoreDeleted(p0)
}

func (s spySource) MibEditorRevealFile(p0 string) error {
	defer s.spy.call("MibEditorRevealFile")()
	return s.src.MibEditorRevealFile(p0)
}

func (s spySource) MibEditorSave(p0 string, p1 string, p2 string, p3 bool) (mib.SaveResult, error) {
	defer s.spy.call("MibEditorSave")()
	return s.src.MibEditorSave(p0, p1, p2, p3)
}

func (s spySource) MibEditorSaveDraft(p0 string, p1 string) error {
	defer s.spy.call("MibEditorSaveDraft")()
	return s.src.MibEditorSaveDraft(p0, p1)
}

func (s spySource) MibEditorSetMutedRules(p0 []string) []string {
	defer s.spy.call("MibEditorSetMutedRules")()
	return s.src.MibEditorSetMutedRules(p0)
}

func (s spySource) MibEditorSymbols() mib.Catalogue {
	defer s.spy.call("MibEditorSymbols")()
	return s.src.MibEditorSymbols()
}

func (s spySource) MibEncodeIndex(p0 string, p1 []string) (string, error) {
	defer s.spy.call("MibEncodeIndex")()
	return s.src.MibEncodeIndex(p0, p1)
}

func (s spySource) MibFileStatuses() []app.MibFileStatus {
	defer s.spy.call("MibFileStatuses")()
	return s.src.MibFileStatuses()
}

func (s spySource) MibFilesOff() map[string]bool {
	defer s.spy.call("MibFilesOff")()
	return s.src.MibFilesOff()
}

func (s spySource) MibFolders() ([]app.MibFolder, error) {
	defer s.spy.call("MibFolders")()
	return s.src.MibFolders()
}

func (s spySource) MibIndexFetch(p0 string, p1 string, p2 app.MibSourcePrefs) (app.MibFetchResult, error) {
	defer s.spy.call("MibIndexFetch")()
	return s.src.MibIndexFetch(p0, p1, p2)
}

func (s spySource) MibIndexFind(p0 string, p1 app.MibSourcePrefs) (app.MibFinding, error) {
	defer s.spy.call("MibIndexFind")()
	return s.src.MibIndexFind(p0, p1)
}

func (s spySource) MibIndexSources() (app.MibIndexInfo, error) {
	defer s.spy.call("MibIndexSources")()
	return s.src.MibIndexSources()
}

func (s spySource) MibIndexUpdate() (app.MibIndexUpdateResult, error) {
	defer s.spy.call("MibIndexUpdate")()
	return s.src.MibIndexUpdate()
}

func (s spySource) MibLibrarySearch(p0 app.MibLibraryQuery, p1 app.MibSourcePrefs) (app.MibLibraryPage, error) {
	defer s.spy.call("MibLibrarySearch")()
	return s.src.MibLibrarySearch(p0, p1)
}

func (s spySource) MibModuleInfo(p0 string, p1 app.MibSourcePrefs) (app.MibModuleInfo, error) {
	defer s.spy.call("MibModuleInfo")()
	return s.src.MibModuleInfo(p0, p1)
}

func (s spySource) MibSources() app.MibSourcePrefs {
	defer s.spy.call("MibSources")()
	return s.src.MibSources()
}

func (s spySource) MibSymbolsFetch(p0 string) (app.MibSymbolsState, error) {
	defer s.spy.call("MibSymbolsFetch")()
	return s.src.MibSymbolsFetch(p0)
}

func (s spySource) MibSymbolsOffers() (map[string]int64, error) {
	defer s.spy.call("MibSymbolsOffers")()
	return s.src.MibSymbolsOffers()
}

func (s spySource) MibSymbolsRemove(p0 string) (app.MibSymbolsState, error) {
	defer s.spy.call("MibSymbolsRemove")()
	return s.src.MibSymbolsRemove(p0)
}

func (s spySource) MibSymbolsSources() ([]app.MibSymbolsState, error) {
	defer s.spy.call("MibSymbolsSources")()
	return s.src.MibSymbolsSources()
}

func (s spySource) MibTable(p0 string) (*mib.TableInfo, error) {
	defer s.spy.call("MibTable")()
	return s.src.MibTable(p0)
}

func (s spySource) MonitorAcceptSlow(p0 string) {
	defer s.spy.call("MonitorAcceptSlow")()
	s.src.MonitorAcceptSlow(p0)
}

func (s spySource) MonitorCleanup(p0 int) (int64, error) {
	defer s.spy.call("MonitorCleanup")()
	return s.src.MonitorCleanup(p0)
}

func (s spySource) MonitorDeleteSession(p0 string) error {
	defer s.spy.call("MonitorDeleteSession")()
	return s.src.MonitorDeleteSession(p0)
}

func (s spySource) MonitorGetStats(p0 string) (storage.SessionStats, error) {
	defer s.spy.call("MonitorGetStats")()
	return s.src.MonitorGetStats(p0)
}

func (s spySource) MonitorLoadBuckets(p0 string, p1 string, p2 string, p3 int) ([]storage.Bucket, error) {
	defer s.spy.call("MonitorLoadBuckets")()
	return s.src.MonitorLoadBuckets(p0, p1, p2, p3)
}

func (s spySource) MonitorLoadHistoricalData(p0 string, p1 string, p2 string) ([]storage.DataPoint, error) {
	defer s.spy.call("MonitorLoadHistoricalData")()
	return s.src.MonitorLoadHistoricalData(p0, p1, p2)
}

func (s spySource) MonitorLoadSessions() ([]storage.Session, error) {
	defer s.spy.call("MonitorLoadSessions")()
	return s.src.MonitorLoadSessions()
}

func (s spySource) MonitorStart(p0 string) error {
	defer s.spy.call("MonitorStart")()
	return s.src.MonitorStart(p0)
}

func (s spySource) MonitorStop(p0 string) error {
	defer s.spy.call("MonitorStop")()
	return s.src.MonitorStop(p0)
}

func (s spySource) NameMachines(p0 context.Context, p1 []netip.Addr) map[netip.Addr]string {
	defer s.spy.call("NameMachines")()
	return s.src.NameMachines(p0, p1)
}

func (s spySource) NetworkTraceroute(p0 string) ([]network.TracerouteHop, error) {
	defer s.spy.call("NetworkTraceroute")()
	return s.src.NetworkTraceroute(p0)
}

func (s spySource) NotifyClearSinkSecret(p0 string) error {
	defer s.spy.call("NotifyClearSinkSecret")()
	return s.src.NotifyClearSinkSecret(p0)
}

func (s spySource) NotifyDefaultBody(p0 string) string {
	defer s.spy.call("NotifyDefaultBody")()
	return s.src.NotifyDefaultBody(p0)
}

func (s spySource) NotifyDeleteRoute(p0 string) error {
	defer s.spy.call("NotifyDeleteRoute")()
	return s.src.NotifyDeleteRoute(p0)
}

func (s spySource) NotifyDeleteSink(p0 string) error {
	defer s.spy.call("NotifyDeleteSink")()
	return s.src.NotifyDeleteSink(p0)
}

func (s spySource) NotifyListDeliveries(p0 string, p1 int) ([]storage.Delivery, error) {
	defer s.spy.call("NotifyListDeliveries")()
	return s.src.NotifyListDeliveries(p0, p1)
}

func (s spySource) NotifyListRoutes() ([]notify.Route, error) {
	defer s.spy.call("NotifyListRoutes")()
	return s.src.NotifyListRoutes()
}

func (s spySource) NotifyListSinks() ([]notify.SinkConfig, error) {
	defer s.spy.call("NotifyListSinks")()
	return s.src.NotifyListSinks()
}

func (s spySource) NotifyPreviewTemplate(p0 notify.SinkConfig, p1 string) engine.TemplatePreview {
	defer s.spy.call("NotifyPreviewTemplate")()
	return s.src.NotifyPreviewTemplate(p0, p1)
}

func (s spySource) NotifyRetryDelivery(p0 int64) error {
	defer s.spy.call("NotifyRetryDelivery")()
	return s.src.NotifyRetryDelivery(p0)
}

func (s spySource) NotifySaveRoute(p0 notify.Route) (notify.Route, error) {
	defer s.spy.call("NotifySaveRoute")()
	return s.src.NotifySaveRoute(p0)
}

func (s spySource) NotifySaveSink(p0 notify.SinkConfig) (notify.SinkConfig, error) {
	defer s.spy.call("NotifySaveSink")()
	return s.src.NotifySaveSink(p0)
}

func (s spySource) NotifyTemplateVariables() []notify.VariableDoc {
	defer s.spy.call("NotifyTemplateVariables")()
	return s.src.NotifyTemplateVariables()
}

func (s spySource) NotifyTestSink(p0 notify.SinkConfig) error {
	defer s.spy.call("NotifyTestSink")()
	return s.src.NotifyTestSink(p0)
}

func (s spySource) OpenFolder(p0 string) error {
	defer s.spy.call("OpenFolder")()
	return s.src.OpenFolder(p0)
}

func (s spySource) OpenWalk(p0 string) (app.OpenedWalk, error) {
	defer s.spy.call("OpenWalk")()
	return s.src.OpenWalk(p0)
}

func (s spySource) OwnAddresses() []netip.Addr {
	defer s.spy.call("OwnAddresses")()
	return s.src.OwnAddresses()
}

func (s spySource) Ping(p0 context.Context, p1 network.PingOptions, p2 func(network.PingReply)) (network.PingResult, error) {
	defer s.spy.call("Ping")()
	return s.src.Ping(p0, p1, p2)
}

func (s spySource) PlanSet(p0 agent.SetProposal) (app.SetPlan, error) {
	defer s.spy.call("PlanSet")()
	return s.src.PlanSet(p0)
}

func (s spySource) PortMapCancel() {
	defer s.spy.call("PortMapCancel")()
	s.src.PortMapCancel()
}

func (s spySource) ProgramRules() engine.ProgramRules {
	defer s.spy.call("ProgramRules")()
	return s.src.ProgramRules()
}

func (s spySource) ReadDevice(p0 context.Context, p1 string, p2 string, p3 devicesheet.Section) (devicesheet.Sheet, error) {
	defer s.spy.call("ReadDevice")()
	return s.src.ReadDevice(p0, p1, p2, p3)
}

func (s spySource) ReadLayers(p0 context.Context, p1 app.LayerRound, p2 func(int, int)) (map[string]app.LayerReading, error) {
	defer s.spy.call("ReadLayers")()
	return s.src.ReadLayers(p0, p1, p2)
}

func (s spySource) ReadMap(p0 context.Context, p1 app.MapRound, p2 func(app.TopologyProgress)) (app.MapReading, error) {
	defer s.spy.call("ReadMap")()
	return s.src.ReadMap(p0, p1, p2)
}

func (s spySource) ReadPorts(p0 context.Context, p1 map[string][]int, p2 map[string]*traffic.Reading) (map[string]*traffic.Reading, error) {
	defer s.spy.call("ReadPorts")()
	return s.src.ReadPorts(p0, p1, p2)
}

func (s spySource) ReadPreset(p0 string) (app.PresetDetail, error) {
	defer s.spy.call("ReadPreset")()
	return s.src.ReadPreset(p0)
}

func (s spySource) ReadRoutes(p0 context.Context, p1 string, p2 func(int)) (*routes.Table, error) {
	defer s.spy.call("ReadRoutes")()
	return s.src.ReadRoutes(p0, p1, p2)
}

func (s spySource) ReadTraffic(p0 context.Context, p1 string, p2 *traffic.Reading) (*traffic.Reading, error) {
	defer s.spy.call("ReadTraffic")()
	return s.src.ReadTraffic(p0, p1, p2)
}

func (s spySource) ReadVPN(p0 context.Context, p1 string, p2 func(int)) (*vpn.Table, error) {
	defer s.spy.call("ReadVPN")()
	return s.src.ReadVPN(p0, p1, p2)
}

func (s spySource) ReadWidget(p0 context.Context, p1 string, p2 preset.Widget) (app.WidgetRead, error) {
	defer s.spy.call("ReadWidget")()
	return s.src.ReadWidget(p0, p1, p2)
}

func (s spySource) RebuildMibs() mib.Reloaded {
	defer s.spy.call("RebuildMibs")()
	return s.src.RebuildMibs()
}

func (s spySource) RecentHistory(p0 int) ([]map[string]interface{}, error) {
	defer s.spy.call("RecentHistory")()
	return s.src.RecentHistory(p0)
}

func (s spySource) RecordSimulatedDevice(p0 string, p1 string, p2 string, p3 string, p4 string) (app.SimulatorModelImportResult, error) {
	defer s.spy.call("RecordSimulatedDevice")()
	return s.src.RecordSimulatedDevice(p0, p1, p2, p3, p4)
}

func (s spySource) RemoveMibFolder(p0 string) error {
	defer s.spy.call("RemoveMibFolder")()
	return s.src.RemoveMibFolder(p0)
}

func (s spySource) RenameMibFile(p0 string, p1 string) error {
	defer s.spy.call("RenameMibFile")()
	return s.src.RenameMibFile(p0, p1)
}

func (s spySource) ResolveOids(p0 []string) map[string]mib.OidInfo {
	defer s.spy.call("ResolveOids")()
	return s.src.ResolveOids(p0)
}

func (s spySource) RestoreBackup(p0 string, p1 string) (app.RestoreReport, error) {
	defer s.spy.call("RestoreBackup")()
	return s.src.RestoreBackup(p0, p1)
}

func (s spySource) RouteTo(p0 context.Context, p1 string, p2 netip.Addr) ([]routes.Route, bool, error) {
	defer s.spy.call("RouteTo")()
	return s.src.RouteTo(p0, p1, p2)
}

func (s spySource) RunOperation(p0 app.Operation, p1 *app.OpRun) (app.Ran, error) {
	defer s.spy.call("RunOperation")()
	return s.src.RunOperation(p0, p1)
}

func (s spySource) SaveGeneralSettings(p0 app.GeneralSettings) error {
	defer s.spy.call("SaveGeneralSettings")()
	return s.src.SaveGeneralSettings(p0)
}

func (s spySource) SaveProgram(p0 notify.SinkConfig) (notify.SinkConfig, error) {
	defer s.spy.call("SaveProgram")()
	return s.src.SaveProgram(p0)
}

func (s spySource) SaveSnmpIdentifiers(p0 app.SnmpIdentifiers) (app.SnmpSaved, error) {
	defer s.spy.call("SaveSnmpIdentifiers")()
	return s.src.SaveSnmpIdentifiers(p0)
}

func (s spySource) SaveTargetAsProfile(p0 string, p1 app.CredentialProfile, p2 app.TargetOverride) (app.SnmpSaved, error) {
	defer s.spy.call("SaveTargetAsProfile")()
	return s.src.SaveTargetAsProfile(p0, p1, p2)
}

func (s spySource) ScanIPs(p0 context.Context, p1 app.IPScanRequest, p2 func(ipscan.Host), p3 func(int, int)) (ipscan.Report, error) {
	defer s.spy.call("ScanIPs")()
	return s.src.ScanIPs(p0, p1, p2, p3)
}

func (s spySource) SecretsBackend() string {
	defer s.spy.call("SecretsBackend")()
	return s.src.SecretsBackend()
}

func (s spySource) SendInform(p0 string, p1 int, p2 string, p3 string, p4 string, p5 []snmp.TrapVariable) snmp.InformResult {
	defer s.spy.call("SendInform")()
	return s.src.SendInform(p0, p1, p2, p3, p4, p5)
}

func (s spySource) SendSet(p0 app.SetPlan) error {
	defer s.spy.call("SendSet")()
	return s.src.SendSet(p0)
}

func (s spySource) SendTrap(p0 string, p1 int, p2 string, p3 string, p4 string, p5 []snmp.TrapVariable) error {
	defer s.spy.call("SendTrap")()
	return s.src.SendTrap(p0, p1, p2, p3, p4, p5)
}

func (s spySource) SendTrial(p0 engine.RuleTrial, p1 string) (engine.ProgramRun, error) {
	defer s.spy.call("SendTrial")()
	return s.src.SendTrial(p0, p1)
}

func (s spySource) ServiceGetStatus() app.ServiceStatus {
	defer s.spy.call("ServiceGetStatus")()
	return s.src.ServiceGetStatus()
}

func (s spySource) ServiceSetConfig(p0 service.Config) (app.ServiceStatus, error) {
	defer s.spy.call("ServiceSetConfig")()
	return s.src.ServiceSetConfig(p0)
}

func (s spySource) SetAlertSound(p0 bool) error {
	defer s.spy.call("SetAlertSound")()
	return s.src.SetAlertSound(p0)
}

func (s spySource) SetAutoFillSet(p0 bool) error {
	defer s.spy.call("SetAutoFillSet")()
	return s.src.SetAutoFillSet(p0)
}

func (s spySource) SetAutoGet(p0 bool) error {
	defer s.spy.call("SetAutoGet")()
	return s.src.SetAutoGet(p0)
}

func (s spySource) SetBoard(p0 string, p1 engine.Board) (storage.Session, error) {
	defer s.spy.call("SetBoard")()
	return s.src.SetBoard(p0, p1)
}

func (s spySource) SetMibSources(p0 app.MibSourcePrefs) error {
	defer s.spy.call("SetMibSources")()
	return s.src.SetMibSources(p0)
}

func (s spySource) SetMonitorNotifications(p0 bool) error {
	defer s.spy.call("SetMonitorNotifications")()
	return s.src.SetMonitorNotifications(p0)
}

func (s spySource) SetSnmpVersion(p0 string) error {
	defer s.spy.call("SetSnmpVersion")()
	return s.src.SetSnmpVersion(p0)
}

func (s spySource) SetTargetOverride(p0 string, p1 app.TargetOverride) error {
	defer s.spy.call("SetTargetOverride")()
	return s.src.SetTargetOverride(p0, p1)
}

func (s spySource) SetWelcomed() error {
	defer s.spy.call("SetWelcomed")()
	return s.src.SetWelcomed()
}

func (s spySource) SettingsForgetKey() error {
	defer s.spy.call("SettingsForgetKey")()
	return s.src.SettingsForgetKey()
}

func (s spySource) SettingsKeyStatus() app.SettingsKeyState {
	defer s.spy.call("SettingsKeyStatus")()
	return s.src.SettingsKeyStatus()
}

func (s spySource) SimulatorCancelRecording() {
	defer s.spy.call("SimulatorCancelRecording")()
	s.src.SimulatorCancelRecording()
}

func (s spySource) SimulatorConnect(p0 simulator.Link) (simulator.Link, error) {
	defer s.spy.call("SimulatorConnect")()
	return s.src.SimulatorConnect(p0)
}

func (s spySource) SimulatorDeleteDevice(p0 string) error {
	defer s.spy.call("SimulatorDeleteDevice")()
	return s.src.SimulatorDeleteDevice(p0)
}

func (s spySource) SimulatorDeleteModel(p0 string) error {
	defer s.spy.call("SimulatorDeleteModel")()
	return s.src.SimulatorDeleteModel(p0)
}

func (s spySource) SimulatorDeviceCredentials(p0 string) (simulator.DeviceSecrets, error) {
	defer s.spy.call("SimulatorDeviceCredentials")()
	return s.src.SimulatorDeviceCredentials(p0)
}

func (s spySource) SimulatorDisconnect(p0 string) error {
	defer s.spy.call("SimulatorDisconnect")()
	return s.src.SimulatorDisconnect(p0)
}

func (s spySource) SimulatorDuplicateDevice(p0 string, p1 string) (app.SimulatedDevice, error) {
	defer s.spy.call("SimulatorDuplicateDevice")()
	return s.src.SimulatorDuplicateDevice(p0, p1)
}

func (s spySource) SimulatorExportDevicesDialog(p0 []string, p1 bool) (string, error) {
	defer s.spy.call("SimulatorExportDevicesDialog")()
	return s.src.SimulatorExportDevicesDialog(p0, p1)
}

func (s spySource) SimulatorExportModelDialog(p0 string) (string, error) {
	defer s.spy.call("SimulatorExportModelDialog")()
	return s.src.SimulatorExportModelDialog(p0)
}

func (s spySource) SimulatorPorts(p0 string) ([]simulator.Port, error) {
	defer s.spy.call("SimulatorPorts")()
	return s.src.SimulatorPorts(p0)
}

func (s spySource) SimulatorPreview(p0 simulator.Device, p1 app.SimulatorPreviewQuery) (app.SimulatorPreviewPage, error) {
	defer s.spy.call("SimulatorPreview")()
	return s.src.SimulatorPreview(p0, p1)
}

func (s spySource) SimulatorRestartDevice(p0 string) error {
	defer s.spy.call("SimulatorRestartDevice")()
	return s.src.SimulatorRestartDevice(p0)
}

func (s spySource) SimulatorSaveDevice(p0 simulator.Device) (app.SimulatedDevice, error) {
	defer s.spy.call("SimulatorSaveDevice")()
	return s.src.SimulatorSaveDevice(p0)
}

func (s spySource) SimulatorSendTrap(p0 string, p1 string) ([]simulator.Delivery, error) {
	defer s.spy.call("SimulatorSendTrap")()
	return s.src.SimulatorSendTrap(p0, p1)
}

func (s spySource) SimulatorSetFaults(p0 string, p1 simulator.Faults) error {
	defer s.spy.call("SimulatorSetFaults")()
	return s.src.SimulatorSetFaults(p0, p1)
}

func (s spySource) SimulatorStartDevice(p0 string) error {
	defer s.spy.call("SimulatorStartDevice")()
	return s.src.SimulatorStartDevice(p0)
}

func (s spySource) SimulatorStopDevice(p0 string) error {
	defer s.spy.call("SimulatorStopDevice")()
	return s.src.SimulatorStopDevice(p0)
}

func (s spySource) SimulatorSuggestAddress() app.SimulatorAddress {
	defer s.spy.call("SimulatorSuggestAddress")()
	return s.src.SimulatorSuggestAddress()
}

func (s spySource) SkipSetConfirm() error {
	defer s.spy.call("SkipSetConfirm")()
	return s.src.SkipSetConfirm()
}

func (s spySource) SnmpClearDebugLog() {
	defer s.spy.call("SnmpClearDebugLog")()
	s.src.SnmpClearDebugLog()
}

func (s spySource) SnmpGetDebugLog() []snmp.DebugEntry {
	defer s.spy.call("SnmpGetDebugLog")()
	return s.src.SnmpGetDebugLog()
}

func (s spySource) SnmpIdentifiers() (app.SnmpIdentifiers, error) {
	defer s.spy.call("SnmpIdentifiers")()
	return s.src.SnmpIdentifiers()
}

func (s spySource) SnmpSetDebug(p0 bool) {
	defer s.spy.call("SnmpSetDebug")()
	s.src.SnmpSetDebug(p0)
}

func (s spySource) StartAssistant(p0 string, p1 string, p2 func(assistant.Event)) (app.AssistantSession, error) {
	defer s.spy.call("StartAssistant")()
	return s.src.StartAssistant(p0, p1, p2)
}

func (s spySource) StartPolling(p0 app.PollForm) (app.Polling, error) {
	defer s.spy.call("StartPolling")()
	return s.src.StartPolling(p0)
}

func (s spySource) StartSimulatedNetwork(p0 context.Context, p1 string, p2 func(app.SimulatedNetworkProgress)) error {
	defer s.spy.call("StartSimulatedNetwork")()
	return s.src.StartSimulatedNetwork(p0, p1, p2)
}

func (s spySource) StateLoad() (map[string]string, error) {
	defer s.spy.call("StateLoad")()
	return s.src.StateLoad()
}

func (s spySource) StateRemove(p0 string) error {
	defer s.spy.call("StateRemove")()
	return s.src.StateRemove(p0)
}

func (s spySource) StateSave(p0 string, p1 string) error {
	defer s.spy.call("StateSave")()
	return s.src.StateSave(p0, p1)
}

func (s spySource) StopSimulatedNetwork(p0 string) error {
	defer s.spy.call("StopSimulatedNetwork")()
	return s.src.StopSimulatedNetwork(p0)
}

func (s spySource) StopTrapListener() {
	defer s.spy.call("StopTrapListener")()
	s.src.StopTrapListener()
}

func (s spySource) SwitchMibFiles(p0 []app.MibSwitch) ([]string, error) {
	defer s.spy.call("SwitchMibFiles")()
	return s.src.SwitchMibFiles(p0)
}

func (s spySource) SwitchMibFolder(p0 string, p1 bool) error {
	defer s.spy.call("SwitchMibFolder")()
	return s.src.SwitchMibFolder(p0, p1)
}

func (s spySource) SystemServiceAllow() (app.SystemServiceLink, error) {
	defer s.spy.call("SystemServiceAllow")()
	return s.src.SystemServiceAllow()
}

func (s spySource) SystemServiceHandOver() (app.SystemServiceLink, error) {
	defer s.spy.call("SystemServiceHandOver")()
	return s.src.SystemServiceHandOver()
}

func (s spySource) SystemServiceInstall() (app.SystemServiceLink, error) {
	defer s.spy.call("SystemServiceInstall")()
	return s.src.SystemServiceInstall()
}

func (s spySource) SystemServiceStart() (app.SystemServiceLink, error) {
	defer s.spy.call("SystemServiceStart")()
	return s.src.SystemServiceStart()
}

func (s spySource) SystemServiceStatus() app.SystemServiceLink {
	defer s.spy.call("SystemServiceStatus")()
	return s.src.SystemServiceStatus()
}

func (s spySource) SystemServiceStop() (app.SystemServiceLink, error) {
	defer s.spy.call("SystemServiceStop")()
	return s.src.SystemServiceStop()
}

func (s spySource) SystemServiceUninstall(p0 bool, p1 bool) (app.SystemServiceLink, error) {
	defer s.spy.call("SystemServiceUninstall")()
	return s.src.SystemServiceUninstall(p0, p1)
}

func (s spySource) TableOf(p0 string) (*mib.TableInfo, error) {
	defer s.spy.call("TableOf")()
	return s.src.TableOf(p0)
}

func (s spySource) TargetOverrides(p0 string) (app.TargetOverrides, error) {
	defer s.spy.call("TargetOverrides")()
	return s.src.TargetOverrides(p0)
}

func (s spySource) TargetSimulatedNetwork(p0 string) ([]string, error) {
	defer s.spy.call("TargetSimulatedNetwork")()
	return s.src.TargetSimulatedNetwork(p0)
}

func (s spySource) Targets() *app.TargetBook {
	defer s.spy.call("Targets")()
	return s.src.Targets()
}

func (s spySource) TestConnection(p0 snmp.TestRequest) *snmp.BulkResult {
	defer s.spy.call("TestConnection")()
	return s.src.TestConnection(p0)
}

func (s spySource) TestProgram(p0 notify.SinkConfig) (engine.ProgramRun, error) {
	defer s.spy.call("TestProgram")()
	return s.src.TestProgram(p0)
}

func (s spySource) TestRequestWith(p0 string, p1 string, p2 string, p3 app.V3Block, p4 bool) snmp.TestRequest {
	defer s.spy.call("TestRequestWith")()
	return s.src.TestRequestWith(p0, p1, p2, p3, p4)
}

func (s spySource) TrapListenerEngineID() string {
	defer s.spy.call("TrapListenerEngineID")()
	return s.src.TrapListenerEngineID()
}

func (s spySource) TraySetLabels(p0 string, p1 string) {
	defer s.spy.call("TraySetLabels")()
	s.src.TraySetLabels(p0, p1)
}

func (s spySource) TryClassicAgain() error {
	defer s.spy.call("TryClassicAgain")()
	return s.src.TryClassicAgain()
}

func (s spySource) TryMachines(p0 context.Context, p1 []netip.Addr, p2 func(ipscan.Host)) (ipscan.Report, error) {
	defer s.spy.call("TryMachines")()
	return s.src.TryMachines(p0, p1, p2)
}

func (s spySource) TryRules(p0 engine.RuleTrial) (engine.TrialOutcome, error) {
	defer s.spy.call("TryRules")()
	return s.src.TryRules(p0)
}

func (s spySource) UsesOwnIdentifiers(p0 []string) bool {
	defer s.spy.call("UsesOwnIdentifiers")()
	return s.src.UsesOwnIdentifiers(p0)
}

func (s spySource) Wake(p0 string, p1 string) ([]string, error) {
	defer s.spy.call("Wake")()
	return s.src.Wake(p0, p1)
}

func (s spySource) Welcomed() bool {
	defer s.spy.call("Welcomed")()
	return s.src.Welcomed()
}

func (s spySource) WriteRow(p0 string, p1 []snmp.SetVar) (*snmp.BulkResult, error) {
	defer s.spy.call("WriteRow")()
	return s.src.WriteRow(p0, p1)
}
