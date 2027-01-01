// Package remote lets a window drive a supervision engine that runs in another
// process — the system service — as if it ran in its own.
//
// The service owns the engine: the sessions, the journal, the destinations,
// the trap port. A window that connects gets a Client, which satisfies the
// same Backend the in-process engine does, so the renderer cannot tell the two
// apart. Calls travel as JSON over a stream the host provides — a named pipe on
// Windows, a Unix socket on Linux — and what the engine emits is broadcast to
// every connected window. The transport, and who may use it, are the host's
// business: this package speaks over a net.Conn it is given.
package remote

import (
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/timewatch"
	"SnmpLens/pkg/vitals"
)

//go:generate go run ./gen

// Backend is what a window drives: the sessions and their history, the event
// journal, the notification destinations and routes, and the trap listener —
// every engine method the renderer calls, by the name and signature it calls
// it with.
//
// The application embeds it, so each of these is a method Wails binds without
// a forwarding stub apiece. Anything a window must reach and the renderer must
// not — the engine's database, its secret store, journalling an event of the
// window's own — stays off it: Wails binds every exported method of App,
// promoted ones included.
type Backend interface {
	// Monitoring sessions
	MonitorCreateSession(oid string, targets []string, intervalMs int, snmpVersion string, thresholds map[string]*storage.Thresholds, name string, conn engine.MonitorConnection) (string, error)
	MonitorAcceptSlow(sessionID string)
	MonitorStart(sessionID string) error
	MonitorStop(sessionID string) error
	MonitorRunning() []string
	MonitorUpdateConnection(sessionID, snmpVersion string, conn engine.MonitorConnection) error
	MonitorSaveDataPoints(points []storage.DataPoint)
	MonitorLoadSessions() ([]storage.Session, error)
	MonitorLoadSessionData(sessionID string, limit int) ([]storage.DataPoint, error)
	MonitorLoadHistoricalData(sessionID, from, to string) ([]storage.DataPoint, error)
	MonitorDeleteSession(sessionID string) error
	MonitorGetStats(sessionID string) (storage.SessionStats, error)
	MonitorCleanup(daysToKeep int) (int64, error)
	MonitorLoadBuckets(sessionID, from, to string, bucketSec int) ([]storage.Bucket, error)
	MonitorImportLegacyData(sessions []storage.Session, points map[string][]storage.DataPoint) error
	MonitorUpdateSession(sessionID string, active bool, stoppedAt string) error

	// The operations' history
	SaveHistoryEntry(entry map[string]interface{}) error
	LoadHistory() ([]map[string]interface{}, error)
	DeleteHistoryEntry(id string) error
	DeleteHistoryEntries(ids []string) error
	ClearHistory() error
	CountHistory() (int, error)
	ImportHistoryEntries(entries []map[string]interface{}) error

	// The event journal
	EventsQuery(filter events.Filter) (events.Page, error)
	EventsPayload(id string) (string, error)
	EventsCounts() (events.Counts, error)
	EventsAck(ids []string) error
	EventsAckAll(filter events.Filter) error
	EventsDelete(ids []string) error
	EventsClear() error

	// Notifications
	NotifyListSinks() ([]notify.SinkConfig, error)
	NotifySaveSink(cfg notify.SinkConfig) (notify.SinkConfig, error)
	NotifyClearSinkSecret(sinkID string) error
	NotifyDeleteSink(id string) error
	NotifyTestSink(cfg notify.SinkConfig) error
	NotifyTemplateVariables() []notify.VariableDoc
	NotifyValidateTemplate(tpl notify.MessageTemplate) []notify.TemplateError
	NotifyPreviewTemplate(cfg notify.SinkConfig, kind string) engine.TemplatePreview
	NotifyListRoutes() ([]notify.Route, error)
	NotifySaveRoute(r notify.Route) (notify.Route, error)
	NotifyDeleteRoute(id string) error
	NotifyListDeliveries(state string, limit int) ([]storage.Delivery, error)
	NotifyRetryDelivery(id int64) error
	NotifyDefaultBody(format string) string

	// The trap listener
	StartTrapListener(req snmp.TrapListenerRequest) (snmp.TrapListenerInfo, error)
	UpdateTrapUsers(users []snmp.V3Params) (snmp.TrapListenerInfo, error)
	TrapListenerEngineID() string
	StopTrapListener()
}

// Host is a Backend and what the application reaches that the renderer must
// not: the application holds one, and embeds only its Backend.
type Host interface {
	Backend
	// MonitorCreate creates a session that computes values, and does not start
	// it: MonitorCreateSession, which the renderer calls, takes OIDs alone.
	MonitorCreate(d engine.SessionDraft) (string, error)
	// MonitorCreatePresetSession creates and starts the session a preset is
	// bound as, its OIDs and bands materialised and its snapshot kept.
	MonitorCreatePresetSession(d engine.SessionDraft) (storage.Session, error)
	// MonitorSetBoard writes a dashboard into the session it is drawn from, and
	// MonitorLoadSeries reads its series over a time: the native window's
	// Dashboard, which the renderer has no part of.
	MonitorSetBoard(sessionID string, b engine.Board) (storage.Session, error)
	MonitorLoadSeries(sessionID string, oids []string, from, to string, bucketSec int) ([]storage.Bucket, error)
	// MonitorLoadStates is MonitorLoadSeries for what is a state, or, without
	// states, for whether the device answered.
	MonitorLoadStates(sessionID string, oids []string, from, to string, bucketSec int, states bool) ([]storage.StateBucket, error)
	// MonitorStanding is what is in alert now, MonitorSetLimits gives readings limits of
	// their own, and MonitorForget has a session made by hand read less: the native
	// window's Monitor tab.
	MonitorStanding() ([]monitor.Standing, error)
	MonitorSetLimits(sessionID string, limits map[string]*storage.Thresholds) (storage.Session, error)
	MonitorForget(sessionID string, readings []string) (storage.Session, error)
	// OpenAlerts are what is wrong with some devices and nobody acknowledged,
	// by the source their events have: the native window's map.
	OpenAlerts(sources []string) ([]storage.SourceAlerts, error)
	// EventsAckBy, EventsTake and EventsCountsOf are what several people who share
	// a server do: acknowledge under their name, say who sees to an event, and
	// count what one of them sees.
	EventsAckBy(filter events.Filter, by string) error
	EventsTake(filter events.Filter, by string) (int, error)
	EventsCountsOf(filter events.Filter) (events.Counts, error)
	// The incidents (design/incidents.md), which people open over the journal, change and
	// annotate; by is who does, "" where one person has the application to themselves.
	IncidentsQuery(f incidents.Filter) (incidents.Page, error)
	IncidentRead(number int64) (incidents.Detail, error)
	IncidentOpen(d incidents.Draft, by string) (incidents.Incident, error)
	IncidentJoin(number int64, ids []string, by string) (int, error)
	IncidentLeave(number int64, ids []string, by string) (int, error)
	IncidentChange(number int64, edits []incidents.Edit, text, by string) error
	IncidentNote(number int64, text, by string) error
	IncidentDelete(number int64) error
	// The maintenances, during which the alerts of some devices do not leave
	// (design/maintenance.md): the native window's. by is who does, "" where one person
	// has the application to themselves.
	MaintenanceQuery(f maintenance.Filter) (maintenance.Page, error)
	MaintenanceSave(w maintenance.Window, by string) (maintenance.Window, error)
	MaintenanceEnd(number int64, by string) error
	MaintenanceExtend(number int64, until time.Time, by string) error
	MaintenanceDelete(number int64) error
	// MonitorAvailability is how much of a time some devices answered
	// (design/availability.md): the native window's.
	MonitorAvailability(q availability.Query) (availability.Answer, error)
	// Journal records an event of the window's own: a refused SET.
	Journal(e events.Event)
	// RecordSystemEvent journals a system event: a MIB that did not load.
	RecordSystemEvent(kind, severity, summary string)
	// SetTimeWatch has time servers asked the time regularly, by the computer that
	// supervises, whose clock dates the events. TimeWatch is how that stands.
	SetTimeWatch(watch timewatch.Config) error
	TimeWatch() (timewatch.State, error)
	// SetDisabledVersions says which versions of SNMP the supervision neither speaks nor
	// hears, and DisabledVersions which it does not: another account of this computer may
	// have told a service so.
	SetDisabledVersions(versions []string) error
	DisabledVersions() ([]string, error)
	// TrapListenerRunning reports whether the trap listener is listening.
	TrapListenerRunning() bool
	// NotifyProgramRules, NotifySaveProgram, NotifyRestoreProgram and
	// NotifyTestProgram are the destinations that run a program: what decides
	// that something is run on this computer is never the renderer.
	NotifyProgramRules() engine.ProgramRules
	NotifySaveProgram(cfg notify.SinkConfig) (notify.SinkConfig, error)
	NotifyRestoreProgram(cfg notify.SinkConfig) (bool, error)
	NotifyTestProgram(cfg notify.SinkConfig) (engine.ProgramRun, error)
	// NotifyTryRules and NotifySendTrial try the rules on an alert that did not
	// happen, and send it marked as a test: the native window's, and a message
	// to somebody else is never the renderer's to write.
	NotifyTryRules(t engine.RuleTrial) (engine.TrialOutcome, error)
	NotifySendTrial(t engine.RuleTrial, sinkID string) (engine.ProgramRun, error)
	// RecentHistory lists the newest n entries of the query history, all of them
	// when n is negative, the long ones without their results: every walk ever kept
	// would otherwise cross to show how many objects each found. HistoryEntry is one
	// of them, whole.
	RecentHistory(n int) ([]map[string]interface{}, error)
	HistoryEntry(id string) (map[string]interface{}, error)
	// SupervisionVitals is what the process the supervision runs in costs the computer, and
	// SupervisionWork what it does and keeps: the Diagnostic of the native window.
	SupervisionVitals() (vitals.Process, error)
	SupervisionWork() (engine.Work, error)
}
