package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/dnscheck"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/radius"
	"SnmpLens/pkg/scanplan"
	"SnmpLens/pkg/syslog"
	"SnmpLens/pkg/tlscheck"
)

// right is who may call a method, and what is written down of it. A method that is
// not in the table is refused to everybody (rights_test.go).
type right struct {
	// least is the role it takes; writes asks for the right to write to devices
	// instead, which no role has, and mibs for that to change the MIBs.
	least        accounts.Role
	writes, mibs bool
	// has asks for the right to have an AI agent, and agent says that one may call it. An
	// agent's connection calls nothing else, whatever the role of whoever it is the agent of.
	has, agent bool
	// plain says that nothing in it is of a target. Every other one below an
	// administrator's is answered by the application's Answerer, of the targets that
	// this person sees.
	plain bool
	// did is what is written down of it, by the name a window has words for, "" for
	// what changes nothing; about says what it was done to.
	did   string
	about func(s *Server, params []json.RawMessage) string
	// heavy says that a person has a few of them under way at once and no more: each reads,
	// or answers, megabytes. things is how many things what it is given may hold, when it is
	// more than of the others.
	heavy  bool
	things int
	// sure asks somebody who they are again when it has been a while: whoever finds a window
	// open is not to take the accounts with it.
	sure bool
}

func boundsOf(method string) remote.Bounds {
	r := rights[method]
	return remote.Bounds{Things: r.things, Heavy: r.heavy}
}

func (r right) allows(p team.Person) error {
	may := p.Role.Covers(r.least)
	switch {
	case r.writes:
		may = p.Writes
	case r.mibs:
		may = p.Mibs
	case r.has:
		may = p.Agent
	}
	if !may {
		return team.NotYours
	}
	return nil
}

// What is written down that no window calls: coming in, and what is done at the server
// itself (Place.Wrote).
const (
	didSignIn = "signIn"
	didLock   = "account.lock"
	// Another password, chosen by whose it is.
	didOwnPassword = "account.ownPassword"
	// A computer somebody never came from any more, by them or by an administrator.
	didForgetComputer = "account.forget"
	// A second factor that is added, a code somebody had written down, and a window that was
	// locked and is open again.
	didAddFactor = "factor.add"
	didRecover   = "factor.recover"
	didOpen      = "window.open"
	// Somebody of the directory, or of a provider, whose account is made, who is called something else there now,
	// who may do something else since their groups say so, and whom it no longer answers for.
	didArrive   = "account.arrive"
	didRename   = "account.rename"
	didFollow   = "account.follow"
	didLeave    = "account.leave"
	didBackup   = "server.backup"
	didRestore  = "server.restore"
	didDatabase = "server.database"
	// Another version of it runs, and somebody's window takes that one.
	didUpdate     = "server.update"
	didTakeUpdate = "update.take"
	didKey        = "server.key"
	didForget     = "server.forget"
	// An AI agent that is let in, that comes from another place than it was last seen at,
	// and what it asks.
	didAgentOn   = "agent.on"
	didAgentCome = "agent.come"
	didAgentAsk  = "agent.ask"
	saysAsked    = "AgentAsks"
)

const (
	reader   = accounts.Reader
	operator = accounts.Operator
	admin    = accounts.Admin
)

var rights = map[string]right{
	// What there is to see.
	"MonitorRunning":            {least: reader, agent: true},
	"MonitorLoadSessions":       {least: reader, agent: true},
	"MonitorLoadHistoricalData": {least: reader, heavy: true},
	"MonitorGetStats":           {least: reader},
	"MonitorLoadBuckets":        {least: reader, agent: true},
	"MonitorLoadSeries":         {least: reader, heavy: true},
	"MonitorLoadStates":         {least: reader, heavy: true},
	"MonitorStanding":           {least: reader, agent: true},
	"MonitorAvailability":       {least: reader, agent: true, heavy: true},
	"OpenAlerts":                {least: reader, agent: true},
	"EventsQuery":               {least: reader, agent: true},
	"EventsPayload":             {least: reader, agent: true},
	"EventsCounts":              {least: reader},
	"IncidentsQuery":            {least: reader, agent: true},
	"IncidentRead":              {least: reader, agent: true},
	"MaintenanceQuery":          {least: reader, agent: true},
	"SaveHistoryEntry":          {least: reader, heavy: true, things: 2_000_000}, // what they did themselves: a walk may be long
	"RecentHistory":             {least: reader, heavy: true},
	"HistoryEntry":              {least: reader, heavy: true},
	"TrapListenerRunning":       {least: reader, agent: true, plain: true},
	"TrapListenerEngineID":      {least: reader, plain: true},
	"TimeWatch":                 {least: reader, agent: true, plain: true},
	"TeamDocuments":             {least: reader, agent: true},
	"TeamReadings":              {least: reader, agent: true},
	"TeamMap":                   {least: reader, agent: true},
	"TeamLayers":                {least: reader, agent: true},
	"TeamOutage":                {least: reader, agent: true},
	"TeamAddresses":             {least: reader, agent: true},
	"TeamFiles":                 {least: reader},
	"TeamFileContents":          {least: reader, heavy: true}, // by the sums TeamFiles gives
	"TeamMibVersions":           {least: reader},
	"TeamMibsGone":              {least: reader},
	"TeamMibVersion":            {least: reader, heavy: true},
	"DeviceMany":                {least: reader, agent: true},
	"DeviceRows":                {least: reader, agent: true},
	"DevicePage":                {least: reader, agent: true},
	"DeviceNext":                {least: reader, agent: true},
	"DeviceRecord":              {least: reader, agent: true},
	"DeviceAsk":                 {least: reader},
	"DevicePing":                {least: reader},
	"DeviceTrace":               {least: reader},
	"DevicePath":                {least: reader},
	"DeviceLargest":             {least: reader},
	"TeamNames":                 {least: reader, agent: true},
	"TeamTools":                 {least: reader},
	"UpdateOffer":               {least: reader, plain: true}, // these two never change (giver)
	"UpdatePart":                {least: reader, plain: true, heavy: true},
	// One's own, which the application holds them to.
	"DeleteHistoryEntry":   {least: reader, did: "history.delete", about: count("")},
	"DeleteHistoryEntries": {least: reader, did: "history.delete", about: count("")},
	"SignOut":              {least: reader, plain: true, did: "signOut"},
	"OwnPassword":          {least: reader, plain: true, did: didOwnPassword},
	"Own":                  {least: reader, plain: true},
	"OwnForget":            {least: reader, plain: true, did: didForgetComputer, about: aboutOwnComputer},
	"SignInRules":          {least: reader, plain: true},
	"OwnFactor":            {least: reader, plain: true, sure: true},
	"OwnFactorAdd":         {least: reader, plain: true, sure: true, did: didAddFactor, about: aboutFactor},
	"OwnFactorRemove":      {least: reader, plain: true, sure: true, did: "factor.remove", about: aboutOwnFactor},
	"OwnRecovery":          {least: reader, plain: true, sure: true, did: "factor.codes"},
	"Prove":                {least: reader, plain: true},
	"Touched":              {least: reader, plain: true},
	"AgentCome":            {least: reader, has: true, plain: true, did: didAgentOn},
	"AgentStays":           {least: reader, has: true, plain: true},
	"AgentGo":              {least: reader, plain: true, did: "agent.off"},
	saysAsked:              {least: reader, plain: true, agent: true},

	// What is done of an evening.
	"EventsAck":                  {least: operator, did: "events.ack", about: aboutEvents},
	"EventsAckAll":               {least: operator, did: "events.ack", about: aboutFilter},
	"EventsTake":                 {least: operator, did: "events.take", about: aboutFilter},
	"IncidentOpen":               {least: operator, did: "incident.open", about: aboutNewIncident},
	"IncidentJoin":               {least: operator, did: "incident.events", about: aboutIncident},
	"IncidentLeave":              {least: operator, did: "incident.events", about: aboutIncident},
	"IncidentChange":             {least: operator, did: "incident.change", about: aboutIncidentChange},
	"IncidentNote":               {least: operator, did: "incident.note", about: aboutIncident},
	"MaintenanceSave":            {least: operator, did: "maintenance.save", about: aboutPlanned},
	"MaintenanceEnd":             {least: operator, did: "maintenance.end", about: aboutMaintenance},
	"MaintenanceExtend":          {least: operator, did: "maintenance.extend", about: aboutExtended},
	"People":                     {least: operator},
	"MonitorCreate":              {least: operator, did: "session.make", about: aboutDraft},
	"MonitorCreatePresetSession": {least: operator, did: "session.make", about: aboutDraft},
	"MonitorStart":               {least: operator, did: "session.start", about: aboutSession},
	"MonitorStop":                {least: operator, did: "session.stop", about: aboutSession},
	"MonitorSetBoard":            {least: operator, did: "session.board", about: aboutSession},
	"MonitorSetLimits":           {least: operator, did: "session.limits", about: aboutSession},
	"MonitorForget":              {least: operator, did: "session.forget", about: aboutSession},
	"MonitorAcceptSlow":          {least: operator, did: "session.slow", about: aboutSession},
	"MonitorDeleteSession":       {least: operator, did: "session.delete", about: aboutSession}, // what they have just made
	"TeamChange":                 {least: operator, did: "change", about: aboutChange, things: 1_000_000},
	"TeamChangePictures":         {least: operator, did: "picture.change", about: aboutFiles, heavy: true},
	"TeamChangePresets":          {least: operator, did: "preset.change", about: aboutFiles, heavy: true},
	// What leaves from the server for an address that is no target.
	"TeamPing":      {least: operator, did: "tool.ping", about: aboutPing},
	"TeamTrace":     {least: operator, did: "tool.trace", about: given(0)},
	"TeamScan":      {least: operator, did: "tool.scan", about: aboutScan},
	"TeamTry":       {least: operator, did: "tool.scan", about: list(0)},
	"TeamLookUp":    {least: operator, did: "tool.lookUp", about: aboutLookUp},
	"TeamWake":      {least: operator, did: "tool.wake", about: aboutWake},
	"TeamAskTime":   {least: operator, did: "tool.time", about: aboutTime},
	"TeamCheckNTS":  {least: operator, did: "tool.nts", about: aboutNTS},
	"TeamTrySyslog": {least: operator, did: "tool.syslog", about: aboutSyslog},
	"TeamFindDHCP":  {least: operator, did: "tool.dhcp"},
	"TeamLoadTime":  {least: admin, did: "tool.load", about: aboutLoad},
	"TeamCheckDNS":  {least: operator, did: "tool.lookUp", about: aboutDNS},

	// A target is asked with its own identifiers, which stay here; naming others, or another
	// address, is an administrator's.
	"DeviceDiagnose": {least: operator, agent: true, did: "tool.snmp", about: given(0)},
	"TeamDiagnose":   {least: admin, did: "tool.snmp", about: aboutDiagnosis},
	"TeamCheckTLS":   {least: operator, did: "tool.tls", about: aboutTLS},
	"TeamPath":       {least: operator, did: "tool.trace", about: aboutPath},
	"TeamLargest":    {least: operator, did: "tool.ping", about: given(0)},
	"TeamTryRADIUS":  {least: operator, did: "tool.radius", about: aboutRADIUS},

	"DeviceSet":      {writes: true, did: "device.set", about: aboutSet},
	"TeamChangeMibs": {mibs: true, did: "mib.change", about: aboutFiles, heavy: true},
	"TeamMibsOn":     {mibs: true, did: "mib.on", about: list(0)},
	"TeamMibsOff":    {mibs: true, did: "mib.off", about: list(0)},

	// What it is made of.
	"MonitorCleanup":          {least: admin, did: "history.clean", about: given(0)},
	"EventsDelete":            {least: admin, did: "events.delete", about: aboutEvents},
	"EventsClear":             {least: admin, did: "events.clear"},
	"IncidentDelete":          {least: admin, did: "incident.delete", about: aboutIncident},
	"MaintenanceDelete":       {least: admin, did: "maintenance.delete", about: aboutMaintenance},
	"ClearHistory":            {least: admin, did: "history.clear"},
	"NotifyListSinks":         {least: admin},
	"NotifyClearSinkSecret":   {least: admin, did: "destination.save", about: aboutSinkID},
	"NotifyDeleteSink":        {least: admin, did: "destination.delete", about: aboutSinkID},
	"NotifyTestSink":          {least: admin, did: "destination.test", about: aboutSink},
	"NotifyPreviewTemplate":   {least: admin},
	"NotifyTemplateVariables": {least: admin},
	"NotifyDefaultBody":       {least: admin},
	"NotifyListRoutes":        {least: admin},
	"NotifyDeleteRoute":       {least: admin, did: "rule.delete", about: aboutRouteID},
	"NotifyListDeliveries":    {least: admin},
	"NotifyRetryDelivery":     {least: admin, did: "destination.retry", about: given(0)},
	"NotifyProgramRules":      {least: admin},
	"NotifyTestProgram":       {least: admin, did: "destination.test", about: aboutSink},
	"NotifyTryRules":          {least: admin},
	"NotifySendTrial":         {least: admin, did: "destination.test", about: aboutTrial},
	"StopTrapListener":        {least: admin, did: "listener.stop"},
	"TeamListen":              {least: admin, did: "listener.start"},
	"TeamKeyStatus":           {least: admin},
	"TeamChangeSink":          {least: admin, did: "destination.save", about: orNew(aboutSinkID)},
	"TeamChangeRoute":         {least: admin, did: "rule.save", about: orNew(aboutRouteID)},
	"TeamChangeIdentifiers":   {least: admin, did: "identifiers.save", about: aboutIdentifiers},
	"TeamChangeOverride":      {least: admin, did: "target.identifiers", about: given(0)},
	"TeamSaveAsProfile":       {least: admin, did: "target.identifiers", about: given(0)},
	"TeamTest":                {least: admin, did: "device.test", about: aboutTest},
	"TeamFind":                {least: admin, did: "device.find", about: list(0)},
	"TeamDiscover":            {least: admin, did: "network.scan", about: given(0)},
	"TeamRepeats":             {least: admin, agent: true},
	"TeamAlerting":            {least: admin, agent: true},
	"TeamChangeRepeat":        {least: admin, did: "scan.save", about: orNew(aboutRepeat)},
	"TeamRemoveRepeat":        {least: admin, did: "scan.delete", about: aboutRepeat},
	"TeamRunRepeat":           {least: admin, did: "scan.start", about: aboutRepeat},
	"TeamStopRepeat":          {least: admin, did: "scan.stop", about: aboutRepeat},
	"TeamIgnoreFound":         {least: admin, did: "scan.ignore", about: aboutFound},

	// Who comes in.
	"Accounts":           {least: admin},
	"AccountsHere":       {least: admin},
	"AccountAdd":         {least: admin, did: "account.add", about: aboutNewAccount, sure: true},
	"AccountSetRights":   {least: admin, did: "account.rights", about: aboutRights, sure: true},
	"AccountSetPassword": {least: admin, did: "account.password", about: given(0), sure: true},
	"AccountRemove":      {least: admin, did: "account.remove", about: given(0), sure: true},
	"AccountInvite":      {least: admin, did: "account.invite", about: given(0), sure: true},
	"AccountUnfactor":    {least: admin, did: "account.unfactor", about: given(0), sure: true},
	"AccountUnlock":      {least: admin, did: "account.unlock", about: given(0)},
	"AccountForget":      {least: admin, did: didForgetComputer, about: aboutComputer},
	"SetSignInRules":     {least: admin, did: "server.signIn", about: aboutRules, sure: true},
	"Record":             {least: admin},
	"Log":                {least: admin},
	"Directory":          {least: admin},
	"SetDirectory":       {least: admin, did: "directory.change", about: aboutDirectory, sure: true},
	"TryDirectory":       {least: admin, did: "directory.try", about: aboutDirectory, sure: true},
	"DirectoryGroups":    {least: admin, did: "directory.try", about: aboutDirectory, sure: true},
	"AccountFrom":        {least: admin, did: "account.from", about: given(0), sure: true},
	"Provider":           {least: admin},
	"SetProvider":        {least: admin, did: "provider.change", about: aboutProvider, sure: true},
	"TryProvider":        {least: admin, did: "provider.try", about: aboutProvider, sure: true},
	"SignInAtProvider":   {least: admin, did: "provider.try", about: aboutProvider, sure: true},
	"ProviderSaysOf":     {least: admin},
}

// refused are the methods of the supervision that no window calls: what is written in
// the journal is the server's to say, whom a session is asked as as well, and the rest
// goes by another name here.
var refused = map[string]string{
	"Journal":                 "the journal is the server's to write",
	"RecordSystemEvent":       "the journal is the server's to write",
	"EventsAckBy":             "EventsAckAll says who",
	"EventsCountsOf":          "EventsCounts says of what",
	"StartTrapListener":       "TeamListen: its users are the server's",
	"UpdateTrapUsers":         "TeamChangeIdentifiers has them follow",
	"SetTimeWatch":            "the server follows its settings",
	"SetDisabledVersions":     "the server follows its settings",
	"DisabledVersions":        "the settings say it",
	"MonitorCreateSession":    "MonitorCreate: the identifiers are the server's",
	"MonitorUpdateConnection": "TeamChangeIdentifiers has the sessions follow",
	"MonitorUpdateSession":    "MonitorStart and MonitorStop",
	"MonitorSaveDataPoints":   "the server polls",
	"MonitorLoadSessionData":  "TeamReadings gives the newest, and no more than a window shows",
	"MonitorImportLegacyData": "the classic window's",
	"ImportHistoryEntries":    "the classic window's",
	"CountHistory":            "asked by nothing",
	"LoadHistory":             "RecentHistory lists it, and HistoryEntry gives one whole",
	"NotifyValidateTemplate":  "NotifyPreviewTemplate says what is wrong with one",
	"NotifySaveSink":          "TeamChangeSink: saved whole, one undoes what somebody else changed of it",
	"NotifySaveProgram":       "TeamChangeSink",
	"NotifySaveRoute":         "TeamChangeRoute",
	"NotifyRestoreProgram":    "a backup is restored on the server itself",
	"SupervisionVitals":       "the Diagnostic is of the computer the window is on",
	"SupervisionWork":         "the Diagnostic is of the computer the window is on",
}

// --- What a call is about, never with a value ---

// param is a parameter of a call, as nothing when it cannot be read: the call itself
// says why.
func param[T any](params []json.RawMessage, i int) (v T) {
	if i < len(params) {
		_ = json.Unmarshal(params[i], &v)
	}
	return v
}

// some names a few of a list, and how many more there are.
func some(list []string) string {
	const shown = 8
	if len(list) <= shown {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(list[:shown], ", "), len(list)-shown)
}

func given(i int) func(*Server, []json.RawMessage) string {
	return func(_ *Server, p []json.RawMessage) string { return fmt.Sprint(param[any](p, i)) }
}

func list(i int) func(*Server, []json.RawMessage) string {
	return func(_ *Server, p []json.RawMessage) string { return some(param[[]string](p, i)) }
}

// count is how many are named, or the one that is.
func count(of string) func(*Server, []json.RawMessage) string {
	return func(_ *Server, p []json.RawMessage) string {
		if n := len(param[[]string](p, 0)); n > 1 {
			return strings.TrimSpace(fmt.Sprintf("%d %s", n, of))
		}
		return ""
	}
}

func aboutSession(s *Server, p []json.RawMessage) string {
	return s.team.SessionName(param[string](p, 0))
}

func aboutDraft(_ *Server, p []json.RawMessage) string {
	d := param[engine.SessionDraft](p, 0)
	return strings.TrimSpace(d.Name + " " + some(d.Targets))
}

func aboutEvents(s *Server, p []json.RawMessage) string {
	return s.team.EventsNamed(param[[]string](p, 0))
}

func aboutIncident(s *Server, p []json.RawMessage) string {
	return s.team.IncidentName(param[int64](p, 0))
}

func aboutNewIncident(_ *Server, p []json.RawMessage) string {
	return param[incidents.Draft](p, 0).Title
}

// aboutIncidentChange says what of an incident was changed, and not what it became: its
// history does.
func aboutIncidentChange(s *Server, p []json.RawMessage) string {
	var fields []string
	for _, e := range param[[]incidents.Edit](p, 1) {
		fields = append(fields, e.Field)
	}
	return aboutIncident(s, p) + ": " + some(fields)
}

func aboutMaintenance(s *Server, p []json.RawMessage) string {
	return s.team.MaintenanceName(param[int64](p, 0))
}

func aboutExtended(s *Server, p []json.RawMessage) string {
	return aboutMaintenance(s, p) + ": " + param[time.Time](p, 1).UTC().Format(time.RFC3339)
}

// aboutPlanned says which work, on what, and when it is.
func aboutPlanned(_ *Server, p []json.RawMessage) string {
	w := param[maintenance.Window](p, 0)
	var devices []string
	for _, d := range w.Devices {
		devices = append(devices, d.Address)
	}
	when := w.Start.UTC().Format(time.RFC3339) + " - " + w.End.UTC().Format(time.RFC3339)
	if w.Again != maintenance.Once {
		when += " " + w.Again
	}
	if w.Off {
		when += " (off)"
	}
	return w.Reason + ": " + some(devices) + ", " + when
}

func aboutFilter(s *Server, p []json.RawMessage) string {
	f := param[events.Filter](p, 0)
	switch {
	case len(f.IDs) > 0:
		return s.team.EventsNamed(f.IDs)
	case len(f.Sources) > 0:
		return some(f.Sources)
	}
	return f.Source
}

// aboutChange says what of a document an edit is of, by the way to it.
func aboutChange(_ *Server, p []json.RawMessage) string {
	var ways []string
	edits := param[[]team.Edit](p, 1)
	for _, e := range edits {
		if len(edits) > 1 && len(e.Path) > 0 && e.Path[0].Field == app.TargetSinceField {
			continue // the date of what the others change
		}
		way := make([]string, len(e.Path))
		for i, s := range e.Path {
			if way[i] = s.Field; s.Element != "" {
				way[i] = s.Element
			}
		}
		ways = append(ways, strings.Join(way, "/"))
	}
	return param[string](p, 0) + ": " + some(ways)
}

func aboutSet(_ *Server, p []json.RawMessage) string {
	w := param[team.DeviceWrite](p, 1)
	oids := make([]string, len(w.Vars))
	for i, v := range w.Vars {
		oids[i] = v.Oid
	}
	return param[team.DeviceQuestion](p, 0).Target + " " + some(oids)
}

func aboutPing(_ *Server, p []json.RawMessage) string {
	o := param[network.PingOptions](p, 0)
	if o.Port > 0 {
		return o.Target + ", TCP " + strconv.Itoa(o.Port)
	}
	return o.Target
}

func aboutScan(_ *Server, p []json.RawMessage) string {
	r := param[app.IPScanRequest](p, 0)
	if r.Ports == "" {
		return r.Addresses
	}
	return r.Addresses + ", TCP " + r.Ports
}

func aboutLookUp(_ *Server, p []json.RawMessage) string {
	q := param[network.DNSQuery](p, 0)
	if q.Server == "" {
		return q.Name + " " + q.Type
	}
	return q.Name + " " + q.Type + " @" + q.Server
}

// aboutDNS says as much of the rest: a zone asked for whole, and that a server was looked into,
// are what somebody will want to find there.
func aboutDNS(_ *Server, p []json.RawMessage) string {
	q := param[dnscheck.Request](p, 0)
	about := q.Name + " " + q.Type
	if len(q.Servers) > 0 {
		servers := slices.Clone(q.Servers)
		for i, text := range servers {
			// The path of a provider's page may be a customer's own.
			if s, err := dnscheck.ParseServer(text); err == nil {
				s.Path = ""
				servers[i] = s.String()
				continue
			}
			// It is refused, and may be a page pasted with a password in it.
			text = text[strings.LastIndex(text, "@")+1:]
			servers[i], _, _ = strings.Cut(text, "/")
		}
		about += " @" + some(servers)
	}
	for _, w := range []struct {
		on   bool
		what string
	}{{q.Compare, "compared"}, {q.Walk, "from the root"}, {q.Secure, "DNSSEC"}, {q.Examine, "server examined"}, {q.Examine && q.Zone != "", "zone " + q.Zone}} {
		if w.on {
			about += ", " + w.what
		}
	}
	return about
}

// aboutTime and its like name the server, and the number of the key at the most.
func aboutTime(_ *Server, p []json.RawMessage) string {
	q := param[ntp.Request](p, 0)
	about := atPort(q.Server, q.Port)
	if q.Key != nil {
		about += fmt.Sprintf(", %s key %d", q.Key.Kind, q.Key.ID)
	}
	return about
}

func aboutNTS(_ *Server, p []json.RawMessage) string {
	q := param[ntp.NTSRequest](p, 0)
	return atPort(q.Server, q.Port)
}

func aboutSyslog(_ *Server, p []json.RawMessage) string {
	t := param[syslog.Try](p, 0)
	return fmt.Sprintf("%s, %d", t.To, t.Lines)
}

func aboutTLS(_ *Server, p []json.RawMessage) string {
	host, port, _ := param[tlscheck.Request](p, 0).Target()
	return atPort(host, port)
}

func aboutLoad(_ *Server, p []json.RawMessage) string {
	l := param[ntp.Load](p, 0)
	if l.Climb {
		return fmt.Sprintf("%s, %s, up to %d a second", atPort(l.Server, l.Port), l.What, l.Rate)
	}
	return fmt.Sprintf("%s, %s, %d a second for %d s", atPort(l.Server, l.Port), l.What, l.Rate, l.Seconds)
}

func aboutPath(_ *Server, p []json.RawMessage) string {
	q := param[network.PathRequest](p, 0)
	if q.Over == network.PathTCP {
		return q.Target + ", TCP " + strconv.Itoa(q.Port)
	}
	return q.Target
}

// aboutRADIUS says who was tried, and never with what.
func aboutRADIUS(_ *Server, p []json.RawMessage) string {
	q := param[radius.Request](p, 0)
	port := q.Port
	if port == 0 && q.TLS {
		port = radius.PortTLS
	}
	return strings.TrimSuffix(fmt.Sprintf("%s, %s, %s", atPort(q.Server, port), q.Method, q.User), ", ")
}

func atPort(server string, port int) string {
	if port == 0 {
		return server
	}
	return server + " port " + strconv.Itoa(port)
}

func aboutDiagnosis(_ *Server, p []json.RawMessage) string {
	return param[app.SNMPDiagnosis](p, 0).Target
}

func aboutWake(_ *Server, p []json.RawMessage) string {
	mac, to := param[string](p, 0), param[string](p, 1)
	if to == "" {
		return mac
	}
	return mac + " → " + to
}

func sinkName(c notify.SinkConfig) string {
	if c.Name != "" {
		return c.Name
	}
	return c.ID
}

func aboutSink(_ *Server, p []json.RawMessage) string {
	return sinkName(param[notify.SinkConfig](p, 0))
}

func aboutSinkID(s *Server, p []json.RawMessage) string {
	id := param[string](p, 0)
	list, _ := s.team.Destinations()
	for _, c := range list {
		if c.ID == id {
			return sinkName(c)
		}
	}
	return id
}

func aboutTrial(s *Server, p []json.RawMessage) string { return aboutSinkID(s, p[min(1, len(p)):]) }

func aboutRouteID(s *Server, p []json.RawMessage) string {
	id := param[string](p, 0)
	list, _ := s.team.Rules()
	for _, r := range list {
		if r.ID == id && r.Name != "" {
			return r.Name
		}
	}
	return id
}

func aboutRepeat(s *Server, p []json.RawMessage) string {
	return s.team.RepeatName(param[string](p, 0))
}

func aboutFound(_ *Server, p []json.RawMessage) string {
	var out []string
	for _, k := range param[[]scanplan.Key](p, 0) {
		out = append(out, k.Address)
	}
	return some(out)
}

// orNew is about what has an ID, by it, or about one that is new, by the name it is
// given.
func orNew(kept func(*Server, []json.RawMessage) string) func(*Server, []json.RawMessage) string {
	return func(s *Server, p []json.RawMessage) string {
		if param[string](p, 0) != "" {
			return kept(s, p)
		}
		is, _ := team.With(struct {
			Name string `json:"name"`
		}{}, param[[]team.Edit](p, 1))
		return is.Name
	}
}

// aboutIdentifiers says which of them, and whose they are is not said.
func aboutIdentifiers(s *Server, p []json.RawMessage) string {
	return some(s.team.ChangedIdentifiers(param[[]team.Edit](p, 0)))
}

// aboutFiles names the files a change is of: one taken away has a minus before it.
func aboutFiles(_ *Server, p []json.RawMessage) string {
	list := param[[]struct {
		Name    string          `json:"name"`
		To      string          `json:"to"`
		Body    json.RawMessage `json:"body"`
		Instead []string        `json:"instead"`
	}](p, 0)
	names := make([]string, 0, len(list))
	for _, c := range list {
		switch {
		case len(c.Body) > 0:
			names = append(names, c.Name)
		case c.To != "":
			names = append(names, c.Name+" → "+c.To)
		default:
			names = append(names, "− "+c.Name)
		}
		for _, name := range c.Instead {
			names = append(names, "− "+name)
		}
	}
	return some(names)
}

func aboutTest(_ *Server, p []json.RawMessage) string {
	return param[app.TestedIdentifiers](p, 0).Target
}

func aboutNewAccount(_ *Server, p []json.RawMessage) string {
	return AboutAccount(param[string](p, 0), param[accounts.Rights](p, 2))
}

func aboutRights(s *Server, p []json.RawMessage) string {
	a, _ := s.book.Get(param[string](p, 0))
	r, _ := team.With(a.Rights(), param[[]team.Edit](p, 1))
	return AboutAccount(param[string](p, 0), r)
}

// aboutComputer names the computer of somebody that is forgotten, and aboutOwnComputer that
// of whoever forgets it.
func aboutComputer(s *Server, p []json.RawMessage) string {
	name := param[string](p, 0)
	a, _ := s.book.Get(name)
	return strings.TrimSuffix(name+": "+computerOf(a, param[string](p, 1)), ": ")
}

func aboutOwnComputer(s *Server, p []json.RawMessage) string {
	key := param[string](p, 0)
	list, _ := s.book.List()
	for _, a := range list {
		if a.Knows(key) {
			return computerOf(a, key)
		}
	}
	return ""
}

func computerOf(a accounts.Account, key string) string {
	for _, c := range a.Computers {
		if c.Key == key {
			return strings.TrimSpace(c.Name + " " + accounts.ShortKey(key))
		}
	}
	return ""
}

// aboutFactor is what somebody calls a second factor, and aboutOwnFactor one there is.
func aboutFactor(_ *Server, p []json.RawMessage) string { return param[team.Answer](p, 1).Name }

func aboutOwnFactor(s *Server, p []json.RawMessage) string {
	id := param[string](p, 0)
	list, _ := s.book.List()
	for _, a := range list {
		for _, f := range a.Factors {
			if f.ID == id {
				return f.Name
			}
		}
	}
	return ""
}

// aboutRules is what was changed of what coming in takes.
func aboutRules(_ *Server, p []json.RawMessage) string {
	var what []string
	for _, e := range param[[]team.Edit](p, 0) {
		if n := len(e.Path); n > 0 {
			what = append(what, e.Path[n-1].Field+" "+strings.Trim(string(e.Value), `"`))
		}
	}
	return some(what)
}

// AboutAccount is how the record says what an account may do.
func AboutAccount(name string, r accounts.Rights) string {
	what := []string{string(r.Role)}
	if r.Writes {
		what = append(what, "writes")
	}
	if r.Mibs {
		what = append(what, "MIBs")
	}
	if r.Agent {
		what = append(what, "AI agent")
	}
	if r.Disabled {
		what = append(what, "off")
	}
	if len(r.Groups) > 0 {
		what = append(what, "groups "+some(r.Groups))
	}
	return name + ": " + strings.Join(what, ", ")
}
