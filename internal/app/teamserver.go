package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/service"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/timewatch"
)

// The server several people share (design/server.md): this same application with no
// window, which supervises, holds the identifiers and asks the devices, and answers
// the windows of those it let in. A window names a target; whom it is asked as is
// worked out here, and no identifiers ever leave.
//
// internal/server lets people in and says who may call what. What is answered to
// whom is decided here: somebody held to some groups of targets is answered of
// those and of nothing else, whatever they ask.

// TeamServer is the application as a server.
type TeamServer struct {
	a     *App
	docs  *served
	names keptNames
	say   func(event string, data ...any)
	stop  chan struct{}
	// relisted is sent to when the targets may not be the same.
	relisted chan struct{}
	// working are the goroutines Stop ends.
	working sync.WaitGroup
	// Held gives the groups each account that is held to some is held to.
	Held func() ([][]string, error)
	// People gives those who may be given something to see to.
	People func() ([]team.Person, error)

	mu sync.Mutex
	// library is the files the team shares, and revision the change to them that was told of
	// last (teamlibrary.go).
	library  *library.Library
	revision int64
	// sessions has the targets of each monitoring session, which never change.
	sessions map[string][]string
	scopes   scopes
	rounds   mapRounds
	// tools are those that leave from here now (teamtools.go).
	tools underWay
}

// ServerSettings are the fields of the settings that are the server's own.
type ServerSettings struct {
	// Name is what the administrators call it.
	Name string `json:"name,omitempty"`
	// Follow lets a map ask the neighbours that are no target, with the default
	// identifiers.
	Follow bool `json:"follow,omitempty"`
}

// MaxServerName is how long a server's name may be, in characters.
const MaxServerName = 60

func serverSettings(d settingsDoc) ServerSettings {
	var s ServerSettings
	field(d, &s, "server")
	s.Name = cutRunes(strings.TrimSpace(s.Name), MaxServerName)
	return s
}

func (t *TeamServer) settings() ServerSettings { return serverSettings(t.a.loadSettings()) }

// Name is what the administrators call the server, "" when they have not said.
func (t *TeamServer) Name() string { return t.settings().Name }

// Serve makes a server of an application started with Options.Database: its documents
// are the team's, its trap listener listens, and what is past its retention goes.
// say tells the windows of something.
func (l *Lifecycle) Serve(say func(event string, data ...any)) (*TeamServer, error) {
	a := l.a
	docs, ok := a.shared.(*served)
	if !ok {
		return nil, errors.New("this application was not started as a server")
	}
	a.svc.mu.Lock()
	failed := a.svc.failed
	a.svc.mu.Unlock()
	if failed != nil {
		return nil, fmt.Errorf("nothing can be supervised here: %w", failed)
	}
	names, err := a.keptNames()
	if err != nil {
		// Without it the identifiers cannot be read either, and nothing could be
		// asked of anything.
		return nil, fmt.Errorf("the identifiers cannot be kept here: %w", err)
	}
	if err := docs.adopt(); err != nil {
		return nil, fmt.Errorf("the server's documents cannot be used: %w", err)
	}
	t := &TeamServer{a: a, docs: docs, names: names, say: say, stop: make(chan struct{}), relisted: make(chan struct{}, 1), sessions: map[string][]string{}}
	if err := t.rounds.load(docs.tabled); err != nil {
		return nil, fmt.Errorf("what the devices of the maps said last cannot be read: %w", err)
	}
	docs.mu.Lock()
	docs.tell = func(r *rewritten) {
		say(team.EventEdited, r)
		if r.key == settingsKey {
			select {
			case t.relisted <- struct{}{}:
			default:
			}
		}
	}
	docs.mu.Unlock()
	// The listener has started with the users it was last given.
	ids, err := a.snmpIdentifiers()
	if err == nil {
		_, err = a.UpdateTrapUsers(trapUsers(ids))
	}
	if err != nil {
		logs.Warnf("server: the SNMPv3 users notifications are heard from could not be given: %v", err)
	}
	a.followTime(true)
	if err := a.followVersions(true); err != nil {
		return nil, fmt.Errorf("which versions of SNMP are allowed could not be followed: %w", err)
	}
	a.repeater.start()
	a.next.start()
	t.working.Go(t.cleanUp)
	t.working.Go(t.keep)
	return t, nil
}

// serverConfig is what a server supervises with: it is there for what nobody is
// there for.
func (a *App) serverConfig() service.Config {
	c := a.serviceCfg
	c.RunInBackground, c.StartHidden = false, false
	c.AutoStartTrapListener, c.AutoResumeMonitors, c.AuditFailedSets = true, true, true
	c.TrapPort = a.windowSettings().TrapPort
	return c
}

// Stop ends what it does by itself. The application is stopped as any other.
func (t *TeamServer) Stop() {
	t.a.repeater.close()
	t.a.next.close()
	close(t.stop)
	t.working.Wait()
	t.keepRounds()
}

// keep writes from time to time what the devices of the maps said last, and stops the
// sessions that have nothing left to ask.
func (t *TeamServer) keep() {
	often := time.NewTicker(mapKeepEvery)
	defer often.Stop()
	for t.stopUnlisted(); ; {
		select {
		case <-t.stop:
			return
		case <-t.relisted:
			t.stopUnlisted()
			t.a.followTime(false)
			_ = t.a.followVersions(false)
			t.a.next.wake()
		case <-often.C:
			t.keepRounds()
		}
	}
}

// stopUnlisted stops the sessions none of whose devices is a target any more. One that
// has some left goes on with those.
func (t *TeamServer) stopUnlisted() {
	for _, id := range t.a.host.MonitorRunning() {
		of := t.targetsOf(id)
		if len(of) == 0 || slices.ContainsFunc(of, t.docs.lists) {
			continue
		}
		if err := t.a.host.MonitorStop(id); err != nil {
			logs.Warnf("server: a session of devices that are no longer targets could not be stopped: %v", err)
			continue
		}
		t.a.host.RecordSystemEvent(events.KindSystemInfo, "info", t.SessionName(id)+" was stopped: none of its devices is a target any more.")
	}
}

// cleanUp deletes what is older than the settings keep, at start and then each day:
// a window does it when somebody asks, and a server runs for months.
func (t *TeamServer) cleanUp() {
	for {
		if days := t.a.generalSettings().RetentionDays; days > 0 {
			if n, err := t.a.host.MonitorCleanup(days); err != nil {
				logs.Warnf("server: what is older than %d days could not be deleted: %v", days, err)
			} else if n > 0 {
				logs.Infof("server: %d readings older than %d days were deleted", n, days)
			}
		}
		select {
		case <-t.stop:
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

// ServerEvents says which of the events of an application its windows are told:
// what a person at a server's own window would see of the supervision, and never how
// far a scan of somebody else is.
func ServerEvents(event string) bool {
	switch event {
	case eventNewTrap, eventTrapError:
		return true
	}
	return strings.HasPrefix(event, "monitor:") || strings.HasPrefix(event, "event:") || strings.HasPrefix(event, "incidents:") ||
		strings.HasPrefix(event, "maintenance:") || strings.HasPrefix(event, "team:")
}

const (
	eventNewTrap   = "newTrap"
	eventTrapError = "trapError"
	// eventsChanged says that events were acknowledged, taken in charge or
	// deleted, by whomever.
	eventsChanged = "event:changed"
)

// NoDesktop is the window of an application that has none: Say, when there is one, is
// told what the application would tell its window.
type NoDesktop struct {
	Say func(event string, data ...any)
}

func (d NoDesktop) Emit(event string, data ...any) {
	if d.Say != nil {
		d.Say(event, data...)
	}
}
func (NoDesktop) OpenFile(FileDialog) (string, error)      { return "", nil }
func (NoDesktop) OpenFiles(FileDialog) ([]string, error)   { return nil, nil }
func (NoDesktop) OpenDirectory(FileDialog) (string, error) { return "", nil }
func (NoDesktop) SaveFile(FileDialog) (string, error)      { return "", nil }
func (NoDesktop) OpenURL(string)                           {}
func (NoDesktop) Show()                                    {}
func (NoDesktop) Hide()                                    {}
func (NoDesktop) Quit()                                    {}
func (NoDesktop) PreferDark(bool)                          {}

// Hears says what of an event somebody is told, false for nothing of it.
func (t *TeamServer) Hears(p team.Person, event string, data []any) ([]any, bool) {
	if !ServerEvents(event) {
		return nil, false
	}
	if event == team.EventEdited {
		r, ok := data[0].(*rewritten)
		if !ok {
			return nil, false
		}
		return []any{t.told(r, sightOf(p))}, true
	}
	if !p.Scoped() || event == team.EventFiles {
		return nil, true
	}
	s := t.scope(p)
	if len(data) == 0 {
		return nil, true // that something changed, and not what
	}
	switch d := data[0].(type) {
	case monitor.Overrun:
		return nil, s.hasAll(t.targetsOf(d.SessionID))
	case events.Event:
		return nil, s.concerns(d.Category, d.Source)
	case timewatch.State:
		return nil, true // the settings everybody has name the servers
	case map[string]any:
		if event == eventNewTrap {
			source, _ := d["source"].(string)
			return nil, s.concerns(events.CategoryTrap, source)
		}
		session, _ := d["sessionId"].(string)
		return nil, session != "" && s.hasAll(t.targetsOf(session))
	}
	return nil, false
}

// targetsOf are the devices a session asks, nil for one there is not.
func (t *TeamServer) targetsOf(session string) []string {
	t.mu.Lock()
	of, ok := t.sessions[session]
	t.mu.Unlock()
	if ok {
		return of
	}
	list, err := t.a.host.MonitorLoadSessions()
	if err != nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range list {
		t.sessions[s.ID] = s.Targets
	}
	return t.sessions[session]
}

// SessionName is what a session is called, for whoever writes down what was done to
// it.
func (t *TeamServer) SessionName(id string) string {
	list, _ := t.a.host.MonitorLoadSessions()
	for _, s := range list {
		if s.ID == id {
			if s.Name != "" {
				return s.Name
			}
			return s.OID + " " + strings.Join(s.Targets, ", ")
		}
	}
	return id
}

// EventsNamed are the events something was done to, for the same: the one there is, as the
// journal says it, or how many and of which devices.
func (t *TeamServer) EventsNamed(ids []string) string {
	const looked, named = 200, 8
	p, err := t.a.host.EventsQuery(events.Filter{IDs: ids[:min(looked, len(ids))], Limit: looked})
	if err == nil && len(ids) == 1 && len(p.Items) == 1 {
		return p.Items[0].Summary
	}
	var of []string
	for _, e := range p.Items {
		if e.Source != "" && !slices.Contains(of, e.Source) && len(of) < named {
			of = append(of, e.Source)
		}
	}
	return strings.TrimSuffix(fmt.Sprintf("%d: %s", len(ids), strings.Join(of, ", ")), ": ")
}

// Destinations and Rules are the server's own, for the same.
func (t *TeamServer) Destinations() ([]notify.SinkConfig, error) { return t.a.host.NotifyListSinks() }
func (t *TeamServer) Rules() ([]notify.Route, error)             { return t.a.host.NotifyListRoutes() }

// For answers somebody: who says who they are and what they may do, at each call.
func (t *TeamServer) For(who func() team.Person) *Answerer {
	return &Answerer{Host: t.a.host, t: t, who: who}
}

// Answerer is what one person's window calls: the supervision's own methods, those it
// answers otherwise than the supervision would, and the team's. Whether somebody may
// call one is not asked here.
type Answerer struct {
	remote.Host
	t   *TeamServer
	who func() team.Person

	// made are the sessions this window made, and when.
	mu   sync.Mutex
	made map[string]time.Time
}

// ErrOneIdentity is a session over devices that are not asked alike.
var ErrOneIdentity = errors.New("a session is asked with one set of identifiers")

func (x *Answerer) scope() *scope {
	p := x.who()
	if !p.Scoped() {
		return nil
	}
	return x.t.scope(p)
}

// listed is the settings, when every one of these is a target of the server that
// this person sees. Any other address would be asked with the default identifiers,
// which is to give them to whoever answers there.
func (x *Answerer) listed(targets ...string) (settingsDoc, error) {
	if len(targets) == 0 {
		return nil, ErrNoTargets
	}
	d, err := x.t.a.readSettings()
	if err != nil {
		return nil, err
	}
	list := x.seesOf(d)
	for _, t := range targets {
		if !list[t] {
			return nil, team.NotListed
		}
	}
	return d, nil
}

// seesOf are the targets of the settings that this person sees.
func (x *Answerer) seesOf(d settingsDoc) map[string]bool {
	s := x.scope()
	list := map[string]bool{}
	for _, t := range readTargetBook(d).List {
		if s == nil || s.targets[t.Address] {
			list[t.Address] = true
		}
	}
	return list
}

// --- The sessions ---

// theirs refuses a session that asks a device this person does not see.
func (x *Answerer) theirs(session string) error {
	if s := x.scope(); s != nil && !s.hasAll(x.t.targetsOf(session)) {
		return team.NotYours
	}
	return nil
}

func (x *Answerer) MonitorLoadSessions() ([]storage.Session, error) {
	list, err := x.Host.MonitorLoadSessions()
	if err != nil {
		return nil, err
	}
	if s := x.scope(); s != nil {
		list = slices.DeleteFunc(list, func(one storage.Session) bool { return !s.hasAll(one.Targets) })
	}
	for i, s := range list {
		list[i] = x.shown(s)
	}
	return list, nil
}

// shown is a session as this person has it: whom its devices are asked as is an
// administrator's to know.
func (x *Answerer) shown(s storage.Session) storage.Session {
	if s.Conn != nil && x.who().Role != accounts.Admin {
		c := *s.Conn
		c.V3User, c.V3ContextName = "", ""
		s.Conn = &c
	}
	return s
}

func (x *Answerer) MonitorRunning() []string {
	ids := x.Host.MonitorRunning()
	if x.scope() == nil {
		return ids
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return x.theirs(id) != nil })
}

func (x *Answerer) MonitorLoadSessionData(session string, limit int) ([]storage.DataPoint, error) {
	if err := x.theirs(session); err != nil {
		return nil, err
	}
	return x.Host.MonitorLoadSessionData(session, limit)
}

// What is read of a session at once: each reading of two hours, or the steps of a longer
// time, which is more than a window asks for. A question that has no end would have the
// server read months of them into its memory.
const (
	maxEach  = 2*time.Hour + time.Minute
	maxSteps = 2000
)

// theirsOver is theirs, for a question about the readings of a time: one by one when
// step is 0, else in steps of so many seconds.
func (x *Answerer) theirsOver(session, from, to string, step int) error {
	if err := x.theirs(session); err != nil {
		return err
	}
	a, err := time.Parse(time.RFC3339, from)
	b, also := time.Parse(time.RFC3339, to)
	if err := errors.Join(err, also); err != nil {
		return err
	}
	most := maxEach
	if step > 0 {
		most = maxSteps * time.Duration(min(step, 1_000_000)) * time.Second
	}
	if b.Sub(a) > most {
		return errors.New("that is too much to read at once: ask for a shorter time, or longer steps")
	}
	return nil
}

func (x *Answerer) MonitorLoadHistoricalData(session, from, to string) ([]storage.DataPoint, error) {
	if err := x.theirsOver(session, from, to, 0); err != nil {
		return nil, err
	}
	return x.Host.MonitorLoadHistoricalData(session, from, to)
}

func (x *Answerer) MonitorGetStats(session string) (storage.SessionStats, error) {
	if err := x.theirs(session); err != nil {
		return storage.SessionStats{}, err
	}
	return x.Host.MonitorGetStats(session)
}

func (x *Answerer) MonitorLoadBuckets(session, from, to string, seconds int) ([]storage.Bucket, error) {
	if err := x.theirsOver(session, from, to, max(seconds, 1)); err != nil {
		return nil, err
	}
	return x.Host.MonitorLoadBuckets(session, from, to, seconds)
}

func (x *Answerer) MonitorLoadSeries(session string, oids []string, from, to string, seconds int) ([]storage.Bucket, error) {
	if err := x.theirsOver(session, from, to, max(seconds, 1)); err != nil {
		return nil, err
	}
	return x.Host.MonitorLoadSeries(session, oids, from, to, seconds)
}

func (x *Answerer) MonitorLoadStates(session string, oids []string, from, to string, seconds int, states bool) ([]storage.StateBucket, error) {
	if err := x.theirsOver(session, from, to, max(seconds, 1)); err != nil {
		return nil, err
	}
	return x.Host.MonitorLoadStates(session, oids, from, to, seconds, states)
}

func (x *Answerer) MonitorStart(session string) error {
	if err := x.theirs(session); err != nil {
		return err
	}
	// One of them is enough: those that are no longer targets are not asked.
	if of := x.t.targetsOf(session); len(of) > 0 && !slices.ContainsFunc(of, x.t.docs.lists) {
		return team.NotListed
	}
	return x.Host.MonitorStart(session)
}

func (x *Answerer) MonitorStop(session string) error {
	if err := x.theirs(session); err != nil {
		return err
	}
	return x.Host.MonitorStop(session)
}

func (x *Answerer) MonitorAcceptSlow(session string) {
	if x.theirs(session) == nil {
		x.Host.MonitorAcceptSlow(session)
	}
}

func (x *Answerer) MonitorSetBoard(session string, b engine.Board) (storage.Session, error) {
	if err := x.theirs(session); err != nil {
		return storage.Session{}, err
	}
	if err := x.wholeFrom(session, b.Format); err != nil {
		return storage.Session{}, err
	}
	b.By = x.who().Name
	s, err := x.Host.MonitorSetBoard(session, b)
	return x.shown(s), err
}

// MonitorStanding leaves out what is not theirs: an alert goes by its session, as its
// readings do.
func (x *Answerer) MonitorStanding() ([]monitor.Standing, error) {
	list, err := x.Host.MonitorStanding()
	if err != nil || x.scope() == nil {
		return list, err
	}
	return slices.DeleteFunc(list, func(o monitor.Standing) bool { return x.theirs(o.SessionID) != nil }), nil
}

func (x *Answerer) MonitorSetLimits(session string, limits map[string]*storage.Thresholds) (storage.Session, error) {
	if err := x.theirs(session); err != nil {
		return storage.Session{}, err
	}
	s, err := x.Host.MonitorSetLimits(session, limits)
	return x.shown(s), err
}

func (x *Answerer) MonitorForget(session string, readings []string) (storage.Session, error) {
	if err := x.theirs(session); err != nil {
		return storage.Session{}, err
	}
	s, err := x.Host.MonitorForget(session, readings)
	return x.shown(s), err
}

// identify gives a session that is about to be made the identifiers of its targets:
// those of the server, whatever the window says.
func (x *Answerer) identify(d *engine.SessionDraft) error {
	doc, err := x.listed(d.Targets...)
	if err != nil {
		return err
	}
	of := identitiesOf(doc)
	id := of(d.Targets[0])
	for _, t := range d.Targets[1:] {
		if other := of(t); other.Ref != id.Ref || id.Ref == "" {
			return ErrOneIdentity
		}
	}
	// The default identifiers are spoken in the version the person picks.
	if id.Ref == "default" && slices.Contains(ProfileVersions, d.SnmpVersion) {
		id.SnmpVersion = d.SnmpVersion
	}
	if id, err = x.t.a.open(id); err != nil {
		return err
	}
	d.SnmpVersion, d.Conn = id.connection()
	return nil
}

func (x *Answerer) MonitorCreate(d engine.SessionDraft) (string, error) {
	if err := x.identify(&d); err != nil {
		return "", err
	}
	id, err := x.Host.MonitorCreate(d)
	if err == nil {
		x.remember(id)
	}
	return id, err
}

func (x *Answerer) MonitorCreatePresetSession(d engine.SessionDraft) (storage.Session, error) {
	if err := x.identify(&d); err != nil {
		return storage.Session{}, err
	}
	s, err := x.Host.MonitorCreatePresetSession(d)
	if err == nil {
		x.remember(s.ID)
	}
	return x.shown(s), err
}

// unmadeWithin is how long somebody may delete a session they have just made: a
// dashboard over several devices is made of one session each, and those there are go
// again when another cannot be made. A session read for longer has a history, which is
// an administrator's to delete.
const unmadeWithin = time.Minute

// remember keeps a session this window made as one it may delete.
func (x *Answerer) remember(id string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	maps.DeleteFunc(x.made, func(_ string, at time.Time) bool { return time.Since(at) > unmadeWithin })
	if x.made == nil {
		x.made = map[string]time.Time{}
	}
	x.made[id] = time.Now()
}

func (x *Answerer) MonitorDeleteSession(session string) error {
	if err := x.theirs(session); err != nil {
		return err
	}
	x.mu.Lock()
	at, own := x.made[session]
	x.mu.Unlock()
	if x.who().Role != accounts.Admin && (!own || time.Since(at) > unmadeWithin) {
		return team.NotYours
	}
	return x.Host.MonitorDeleteSession(session)
}

// TeamReadings are the newest of some sessions, of those this person sees, no more than
// most of each curve, a session at a time.
func (x *Answerer) TeamReadings(ctx context.Context, most int, of []string, part func(team.SessionCurves)) error {
	return newestReadings(ctx, x, min(max(most, 1), maxReadings), of, part)
}

// maxReadings is how many of a curve a window may ask for at once.
const maxReadings = 2000

// --- The journal ---

// within holds a question about the journal to what this person sees. There is
// nothing to ask when it says false: a filter that names no source is no condition.
func (x *Answerer) within(f events.Filter) (events.Filter, bool) {
	s := x.scope()
	if s == nil {
		return f, true
	}
	of := func(address string) bool { return s.targets[address] }
	sends := s.sendersNow(context.Background())
	from := func(address string) bool { return s.targets[address] || slices.Contains(sends, address) }
	if len(f.Sources)+len(f.TrapSources) == 0 {
		f.Sources, f.TrapSources = s.list, sends
	} else {
		both := slices.Concat(f.Sources, f.TrapSources)
		f.Sources, f.TrapSources = only(f.Sources, of), only(both, from)
	}
	return f, len(f.Sources)+len(f.TrapSources) > 0
}

func only(list []string, keep func(string) bool) []string {
	out := []string{}
	for _, v := range list {
		if keep(v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (x *Answerer) EventsQuery(f events.Filter) (events.Page, error) {
	f, ok := x.within(f)
	if !ok {
		return events.Page{Items: []events.Event{}}, nil
	}
	return x.Host.EventsQuery(f)
}

func (x *Answerer) EventsPayload(id string) (string, error) {
	if x.scope() != nil {
		page, err := x.EventsQuery(events.Filter{IDs: []string{id}, Limit: 1})
		if err != nil {
			return "", err
		}
		if len(page.Items) == 0 {
			return "", team.NotYours
		}
	}
	return x.Host.EventsPayload(id)
}

func (x *Answerer) EventsCounts() (events.Counts, error) {
	f, ok := x.within(events.Filter{})
	if !ok {
		return events.Counts{UnackedBySev: map[string]int{}, UnackedByCatego: map[string]int{}}, nil
	}
	return x.EventsCountsOf(f)
}

// changed tells the windows that something was done to events.
func (x *Answerer) changed(err error) error {
	if err == nil {
		x.t.say(eventsChanged)
	}
	return err
}

func (x *Answerer) EventsAck(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return x.EventsAckAll(events.Filter{IDs: ids})
}

func (x *Answerer) EventsAckAll(f events.Filter) error {
	f, ok := x.within(f)
	if !ok {
		return nil
	}
	return x.changed(x.EventsAckBy(f, x.who().Name))
}

// EventsTake has this person see to the events, or nobody: by says which, and not
// who.
func (x *Answerer) EventsTake(f events.Filter, by string) (int, error) {
	f, ok := x.within(f)
	if !ok {
		return 0, nil
	}
	if by != "" {
		by = x.who().Name
	}
	n, err := x.Host.EventsTake(f, by)
	return n, x.changed(err)
}

func (x *Answerer) EventsDelete(ids []string) error { return x.changed(x.Host.EventsDelete(ids)) }
func (x *Answerer) EventsClear() error              { return x.changed(x.Host.EventsClear()) }

func (x *Answerer) OpenAlerts(sources []string) ([]storage.SourceAlerts, error) {
	if s := x.scope(); s != nil {
		sends := s.sendersNow(context.Background())
		sources = only(sources, func(a string) bool { return s.targets[a] || slices.Contains(sends, a) })
	}
	return x.Host.OpenAlerts(sources)
}

// --- The history of the operations ---

const (
	// historyBy is the field of an entry that says whose it is.
	historyBy = "by"
	// maxHistoryEntry bounds one, as the server keeps it: a walk of fifty thousand
	// objects is below it.
	maxHistoryEntry = 16 << 20
	// maxHistoryHead bounds what the list gives of one, which is sent to everybody who
	// opens it.
	maxHistoryHead = 64 << 10
)

var errHistoryLong = errors.New("this is too long for the history")

// SaveHistoryEntry keeps an operation under its author's name, which begins its ID as
// well: nobody writes over somebody else's.
func (x *Answerer) SaveHistoryEntry(entry map[string]any) error {
	id, _ := entry["id"].(string)
	if id == "" || len(id) > 200 {
		return errors.New("a history entry has an id")
	}
	raw, err := json.Marshal(entry)
	if err != nil || len(raw) > maxHistoryEntry {
		return errHistoryLong
	}
	if len(raw) > maxHistoryHead {
		// Listed without its results, once it says how many there are.
		if entry["totalResults"] == nil {
			results, _ := entry["results"].([]any)
			entry["totalResults"] = len(results)
		}
		head := maps.Clone(entry)
		delete(head, "results")
		if raw, err = json.Marshal(head); err != nil || len(raw) > maxHistoryHead {
			return errHistoryLong
		}
	}
	name := x.who().Name
	if !strings.HasPrefix(id, name+"/") {
		entry["id"] = name + "/" + id
	}
	entry[historyBy] = name
	return x.Host.SaveHistoryEntry(entry)
}

// seen leaves out the entries about a device this person does not see.
func (x *Answerer) seen(list []map[string]any, err error) ([]map[string]any, error) {
	s := x.scope()
	if err != nil || s == nil {
		return list, err
	}
	return slices.DeleteFunc(list, func(e map[string]any) bool {
		of, _ := e["targets"].([]any)
		targets := make([]string, len(of))
		for i, t := range of {
			targets[i], _ = t.(string)
		}
		return !s.hasAll(targets)
	}), nil
}

func (x *Answerer) RecentHistory(n int) ([]map[string]any, error) {
	if x.scope() == nil {
		return x.Host.RecentHistory(n)
	}
	list, err := x.seen(x.Host.RecentHistory(-1))
	if n >= 0 {
		list = list[:min(n, len(list))]
	}
	return list, err
}

func (x *Answerer) HistoryEntry(id string) (map[string]any, error) {
	e, err := x.Host.HistoryEntry(id)
	if err != nil || e == nil {
		return nil, err
	}
	list, err := x.seen([]map[string]any{e}, nil)
	if err != nil || len(list) == 0 {
		return nil, team.NotYours
	}
	return e, nil
}

func (x *Answerer) DeleteHistoryEntry(id string) error { return x.DeleteHistoryEntries([]string{id}) }

// DeleteHistoryEntries deletes anybody's for an administrator, and one's own.
func (x *Answerer) DeleteHistoryEntries(ids []string) error {
	p := x.who()
	if p.Role != accounts.Admin && slices.ContainsFunc(ids, func(id string) bool { return !strings.HasPrefix(id, p.Name+"/") }) {
		return team.NotYours
	}
	return x.Host.DeleteHistoryEntries(ids)
}

// --- The documents ---

// TeamDocuments are the documents the team shares, as this person sees them.
func (x *Answerer) TeamDocuments() (team.Documents, error) {
	version, docs, err := x.t.docs.all()
	if err != nil {
		return team.Documents{}, err
	}
	out := team.Documents{Version: version, Docs: map[string]string{}}
	for key, text := range docs {
		if out.Docs[key], err = x.t.see(key, text, docs[settingsKey], sightOf(x.who())); err != nil {
			return team.Documents{}, err
		}
	}
	return out, nil
}

// maxEdits is how many changes are made of a document at once: more than a window that
// adds as many targets as a team may have.
const maxEdits = 100_000

// TeamChange makes changes to a document, all of them or none, and gives the writing
// it made. Anybody who may call it may name and arrange; the rest is an
// administrator's, and somebody held to some groups arranges what is of theirs.
func (x *Answerer) TeamChange(key string, edits []team.Edit) (int, error) {
	d, shared := teamDocuments[key]
	if !shared {
		return 0, fmt.Errorf("%q is not a document a team shares", key)
	}
	if len(edits) > maxEdits {
		return 0, errors.New("that is too much to change at once")
	}
	t, p, s := x.t, x.who(), x.scope()
	t.a.settingsMu.Lock()
	defer t.a.settingsMu.Unlock()
	was, _, err := t.docs.get(key)
	if err != nil {
		return 0, err
	}
	settings, err := t.a.readSettings()
	if err != nil {
		return 0, err
	}
	book := readTargetBook(settings)
	listed := func(address string) bool { return book.index(address) >= 0 && (s == nil || s.targets[address]) }
	edits = slices.DeleteFunc(edits, func(e team.Edit) bool { return forgets(key, e) })
	for _, e := range edits {
		if personal(key, e) {
			return 0, fmt.Errorf("%q has something of a person's own", key)
		}
		if p.Role != accounts.Admin && !arranges(key, e, listed) || s != nil && !withinScope(key, e, s, book) {
			return 0, team.NotYours
		}
	}
	is, err := d.shape.Apply(was, edits)
	if err != nil {
		return 0, err
	}
	if key == settingsKey {
		if is, err = t.names.kept(was, is); err != nil {
			return 0, err
		}
		if p.Role != accounts.Admin {
			if changes, err := t.changesSight(was, is); err != nil {
				return 0, err
			} else if changes {
				return 0, team.HeldGroup
			}
		}
	}
	// What everybody reads from then on is read here first.
	_, unreadable := team.Read(is)
	if err := errors.Join(unreadable, checkDocument(key, is)); err != nil {
		return 0, err
	}
	return t.docs.write(key, is)
}

// kept is a document that was changed, holding the credentials it has the names of.
func (k keptNames) kept(was, is string) (string, error) {
	a, err := team.Read(was)
	if err != nil {
		return "", err
	}
	b, err := team.Read(is)
	if err != nil {
		return "", err
	}
	if err := k.keep(a, b); err != nil {
		return "", err
	}
	return team.Write(b)
}

// --- The identifiers, for whoever may choose whom the devices are asked as ---

// opened puts in the place of the names a window has the credentials they stand for,
// opened. What was typed there instead is left as it is.
func (x *Answerer) opened(slots secretSlots) error {
	text, _, err := x.t.docs.get(settingsKey)
	if err != nil {
		return err
	}
	sealed, err := x.t.names.sealed(text)
	if err != nil {
		return err
	}
	var at []*string
	var values []string
	for _, s := range slots {
		if !KeptByServer(*s.at) {
			continue
		}
		v, ok := sealed[s.kind()+" "+*s.at]
		if !ok {
			return errors.New("the server no longer has these identifiers: read them again")
		}
		at, values = append(at, s.at), append(values, v)
	}
	plain, err := x.t.a.SettingsOpen(values)
	if err != nil {
		return err
	}
	for i, p := range at {
		*p = plain[i]
	}
	return nil
}

func (o *TargetOverride) slots() secretSlots {
	var out secretSlots
	if o.Community != nil {
		out = append(out, secretSlot{"community", o.Community})
	}
	if o.V3 != nil {
		out = append(out, o.V3.slots()...)
	}
	return out
}

func (v *V3Block) slots() secretSlots {
	return secretSlots{{"authPass", &v.AuthPass}, {"privPass", &v.PrivPass}}
}

// TeamChangeIdentifiers, TeamChangeOverride, TeamChangeSink and TeamChangeRoute take
// what was changed in a form, and never what it holds (forms.go).
func (x *Answerer) TeamChangeIdentifiers(changes []team.Edit) (SnmpSaved, error) {
	return x.t.a.changeIdentifiers(changes, x.opened)
}

func (x *Answerer) TeamChangeOverride(address string, changes []team.Edit) error {
	if _, err := x.listed(address); err != nil {
		return err
	}
	return x.t.a.changeOverride(address, changes, x.opened)
}

func (x *Answerer) TeamChangeSink(id string, changes []team.Edit, secret string) (notify.SinkConfig, error) {
	return x.t.a.changeSink(id, changes, secret)
}

func (x *Answerer) TeamChangeRoute(id string, changes []team.Edit) (notify.Route, error) {
	return x.t.a.changeRoute(id, changes)
}

func (x *Answerer) TeamSaveAsProfile(address string, p CredentialProfile, transport TargetOverride) (SnmpSaved, error) {
	if _, err := x.listed(address); err != nil {
		return SnmpSaved{}, err
	}
	if err := x.opened(append(p.V3.slots(), secretSlot{"community", &p.Community})); err != nil {
		return SnmpSaved{}, err
	}
	return x.t.a.saveTargetAsProfile(address, p, transport)
}

func (x *Answerer) TeamKeyStatus() SettingsKeyState { return x.t.a.SettingsKeyStatus() }

// TeamTest asks an address who it is with identifiers that are not saved.
func (x *Answerer) TeamTest(ctx context.Context, i TestedIdentifiers) (team.DeviceAnswer, error) {
	if err := x.opened(append(i.V3.slots(), secretSlot{"community", &i.Community})); err != nil {
		return team.DeviceAnswer{}, err
	}
	return answerOf(x.t.a.place().test(ctx, i)), nil
}

// TeamFind and TeamDiscover ask addresses that are not targets yet.
func (x *Answerer) TeamFind(ctx context.Context, addresses, profiles []string, found func(snmp.DiscoveryResult)) error {
	return x.t.a.place().find(ctx, addresses, profiles, found)
}

func (x *Answerer) TeamDiscover(ctx context.Context, cidr string, profiles []string, timeout int, progress func(snmp.Scanned)) ([]snmp.DiscoveryResult, error) {
	return x.t.a.place().scan(ctx, cidr, profiles, timeout, progress)
}

// TeamListen starts the trap listener with the port and the users of the settings.
func (x *Answerer) TeamListen() (snmp.TrapListenerInfo, error) { return x.t.a.place().listen() }

// TeamAddresses are those the devices know the server by.
func (x *Answerer) TeamAddresses() []string {
	out := []string{}
	for _, a := range x.t.a.place().addresses() {
		out = append(out, a.String())
	}
	return out
}
