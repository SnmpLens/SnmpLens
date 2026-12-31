package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/again"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/scanplan"
	"SnmpLens/pkg/snmp"
)

// The discoveries that are done again and again (pkg/scanplan) are done where the settings
// and the identifiers are: by this window while SnmpLens runs, in the background as well,
// or by the server its team works on. Never by the system service, which has neither the
// targets nor the profiles.

const (
	// repeatsKey is the document of the plans and of what they found, which a backup
	// carries, and repeatRunsKey the one of what was done of them, which it does not.
	repeatsKey    = "snmplens_native_repeats"
	repeatRunsKey = "snmplens_native_repeat_runs"
)

// Repeats is where they stand, as a window shows it.
type Repeats struct {
	// Rev is what Plans and Found are the state of: they are left out for whoever has
	// that one already.
	Rev   uint64           `json:"rev"`
	Plans []RepeatPlan     `json:"plans,omitempty"`
	Found []scanplan.Found `json:"found,omitempty"`
	// Now is the time where they are done, in the zone their times are in, and Zone the
	// name of it.
	Now  time.Time `json:"now"`
	Zone string    `json:"zone"`
	// Going is the scan under way, and Queued the plans that wait for its end.
	Going  *RepeatGoing `json:"going,omitempty"`
	Queued []string     `json:"queued,omitempty"`
}

// RepeatPlan is one of them, with what was done of it.
type RepeatPlan struct {
	scanplan.Plan
	Next time.Time      `json:"next"`
	Runs []scanplan.Run `json:"runs"`
	// Invalid is why it cannot be done as it is, one of the codes below, and Gone the
	// name of what is missing when it is known.
	Invalid string `json:"invalid,omitempty"`
	Gone    string `json:"gone,omitempty"`
}

// Why a plan cannot be done: it is not done with other identifiers, nor for another group.
const (
	RepeatNoProfile = "profile"
	RepeatNoGroup   = "group"
	RepeatNoTime    = "when"
)

// RepeatGoing is how far a scan has got.
type RepeatGoing struct {
	Plan  string    `json:"plan"`
	Since time.Time `json:"since"`
	Done  int       `json:"done"`
	Total int       `json:"total"`
}

// repeats is what a window asks of them, wherever they are done.
type repeats interface {
	state(ctx context.Context, seen uint64) (Repeats, error)
	change(id string, changes []team.Edit) (scanplan.Plan, error)
	remove(id string) error
	run(id string) error
	halt(id string) error
	ignore(of []scanplan.Key, ignored bool) error
}

var errNoRepeats = errors.New("no discovery is repeated here")

func (a *App) repeats() (repeats, error) {
	switch {
	case a.team != nil:
		return serverRepeats{a.team}, nil
	case a.repeater != nil:
		return a.repeater, nil
	}
	return nil, errNoRepeats
}

// --- What a window drawn in Go asks ---

// Repeats is where the repeated discoveries stand; seen is the Rev it has already.
func (l *Lifecycle) Repeats(ctx context.Context, seen uint64) (Repeats, error) {
	r, err := l.a.repeats()
	if err != nil {
		return Repeats{}, err
	}
	return r.state(ctx, seen)
}

// SaveRepeat writes one: what its form showed when it was opened, and what it shows now;
// a new one when was has no ID.
func (l *Lifecycle) SaveRepeat(was, is scanplan.Plan) (scanplan.Plan, error) {
	r, err := l.a.repeats()
	if err != nil {
		return is, err
	}
	if was.ID == "" {
		was = scanplan.Plan{}
	}
	// A time is one thing: half of one and half of another is neither.
	changes, err := team.Changes(was, is, "when", "profiles")
	if err != nil || len(changes) == 0 && was.ID != "" {
		return was, err
	}
	return r.change(was.ID, changes)
}

// RemoveRepeat takes one away, with what it found and what was done of it.
func (l *Lifecycle) RemoveRepeat(id string) error {
	return l.repeated(func(r repeats) error { return r.remove(id) })
}

// RunRepeat has one done now, or once the one under way is over.
func (l *Lifecycle) RunRepeat(id string) error {
	return l.repeated(func(r repeats) error { return r.run(id) })
}

// StopRepeat ends one that is under way. What it found until then is kept.
func (l *Lifecycle) StopRepeat(id string) error {
	return l.repeated(func(r repeats) error { return r.halt(id) })
}

// IgnoreFound has devices found ignored by the plan that found them, or wait again.
func (l *Lifecycle) IgnoreFound(of []scanplan.Key, ignored bool) error {
	return l.repeated(func(r repeats) error { return r.ignore(of, ignored) })
}

func (l *Lifecycle) repeated(do func(repeats) error) error {
	r, err := l.a.repeats()
	if err != nil {
		return err
	}
	return do(r)
}

// --- Where they are done ---

type repeater struct {
	a    *App
	loop *again.Loop

	// docs is held from what is read of the two documents to what is written of them.
	docs sync.Mutex

	mu sync.Mutex
	// since is when this program was last there: started, or awake again.
	since time.Time
	// asked are the plans somebody wants done now, the first first.
	asked []string
	going *RepeatGoing
	stop  context.CancelFunc
}

func newRepeater(a *App) *repeater {
	r := &repeater{a: a}
	r.loop = again.New(r.round, r.here)
	return r
}

func (r *repeater) start() {
	r.here()
	r.loop.Start()
}

// close ends the scan under way, of which nothing is kept: its time is one that was missed.
func (r *repeater) close() {
	if r != nil {
		r.loop.Close()
	}
}

// wake has the plans looked at again: one was changed, or came back from a backup.
func (r *repeater) wake() {
	if r != nil {
		r.loop.Now()
	}
}

func (r *repeater) here() {
	r.mu.Lock()
	r.since = time.Now()
	r.mu.Unlock()
}

// round does all that is due, one scan after the other, and says when the next one is.
func (r *repeater) round(ctx context.Context) time.Duration {
	for {
		plan, asked, wait := r.next(time.Now())
		if plan == nil || ctx.Err() != nil {
			return wait
		}
		r.scan(ctx, *plan, asked)
	}
}

// histories are what was done of each plan, by its ID.
type histories map[string]*scanplan.History

func (h histories) of(id string) *scanplan.History {
	if h[id] == nil {
		h[id] = &scanplan.History{}
	}
	return h[id]
}

func (r *repeater) plans() (p scanplan.Plans, was string, err error) {
	was, _, err = r.a.documents().get(repeatsKey)
	if err == nil && was != "" {
		err = json.Unmarshal([]byte(was), &p)
	}
	if err != nil {
		return p, was, fmt.Errorf("the repeated discoveries cannot be read: %w", err)
	}
	p.Plans = slices.DeleteFunc(p.Plans, func(x scanplan.Plan) bool { return x.ID == "" })
	return p, was, nil
}

// histories are nothing where they cannot be read: they are no reason not to scan.
func (r *repeater) histories() (h histories, was string) {
	was, _, err := r.a.documents().get(repeatRunsKey)
	if err == nil && was != "" {
		err = json.Unmarshal([]byte(was), &h)
	}
	if err != nil {
		logs.Warnf("what was done of the repeated discoveries cannot be read: %v", err)
	}
	if h == nil {
		h = histories{}
	}
	return h, was
}

func (r *repeater) write(key, was string, v any) error {
	is, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := checkDocument(key, string(is)); err != nil {
		return err
	}
	return r.a.documents().save(key, was, string(is))
}

// next is the plan to do now, nil when there is none, and then how long there is until
// one is due. What was missed is written down.
func (r *repeater) next(now time.Time) (plan *scanplan.Plan, asked bool, wait time.Duration) {
	r.docs.Lock()
	defer r.docs.Unlock()
	p, _, err := r.plans()
	if err != nil {
		logs.Errorf("%v", err)
		return nil, false, 0
	}
	r.mu.Lock()
	since := r.since
	for len(r.asked) > 0 && plan == nil {
		plan, asked = p.Plan(r.asked[0]), true
		r.asked = r.asked[1:]
	}
	r.mu.Unlock()

	runs, was := r.histories()
	changed := false
	var dueAt, soonest time.Time
	for i := range p.Plans {
		x := &p.Plans[i]
		h := runs.of(x.ID)
		if !x.On || x.When.Check() != nil {
			// The times of one that is paused are not missed.
			changed = changed || !h.Next.IsZero()
			h.Next = time.Time{}
			continue
		}
		before, when := h.Next, h.When
		due, missed := h.Due(x.When, now, since)
		if missed.Times > 0 {
			h.Note(missed)
			r.a.journalMissed(*x, missed)
		}
		changed = changed || missed.Times > 0 || when != h.When || !before.Equal(h.Next)
		switch {
		case due && !asked && (plan == nil || h.Next.Before(dueAt)):
			plan, dueAt = x, h.Next
		case !due && (soonest.IsZero() || h.Next.Before(soonest)):
			soonest = h.Next
		}
	}
	for id := range runs {
		if p.Plan(id) == nil {
			delete(runs, id)
			changed = true
		}
	}
	if changed {
		if err := r.write(repeatRunsKey, was, runs); err != nil {
			logs.Warnf("what was done of the repeated discoveries cannot be kept: %v", err)
		}
	}
	if plan == nil && !soonest.IsZero() {
		wait = max(soonest.Sub(now), time.Second)
	}
	return plan, asked, wait
}

// scan does one, and writes down what came of it.
func (r *repeater) scan(ctx context.Context, plan scanplan.Plan, asked bool) {
	run := scanplan.Run{At: time.Now(), How: scanplan.Done, Asked: asked}
	scan, stop := context.WithCancel(ctx)
	defer stop()
	r.mu.Lock()
	r.going, r.stop = &RepeatGoing{Plan: plan.ID, Since: run.At}, stop
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.going, r.stop = nil, nil
		r.mu.Unlock()
	}()

	found, err := r.ask(scan, plan)
	run.Addresses, run.Refused = found.addresses, found.refused
	if ctx.Err() != nil {
		return
	}
	if scan.Err() != nil {
		run.How = scanplan.Stopped
	}
	var out scanplan.Outcome
	if err == nil {
		out, err = r.take(ctx, &plan, found)
		if errors.Is(err, engine.ErrGone) {
			return
		}
		out.Addresses, out.Refused = run.Addresses, run.Refused
		run.Counts = out.Counts
	}
	if err != nil {
		run.How, run.Why = scanplan.Failed, err.Error()
	}
	run.Took = time.Since(run.At).Round(time.Millisecond)

	r.docs.Lock()
	runs, was := r.histories()
	h := runs.of(plan.ID)
	last, _ := h.Last()
	h.Keep(run, time.Now())
	if err := r.write(repeatRunsKey, was, runs); err != nil {
		logs.Warnf("what was done of the discovery %q cannot be kept: %v", plan.Name, err)
	}
	r.docs.Unlock()

	if out.New > 0 {
		r.a.journalFound(plan, out)
	}
	if run.How == scanplan.Failed {
		logs.Warnf("discovery %q of %s: %v", plan.Name, plan.CIDR, err)
		if last.How != scanplan.Failed || last.Why != run.Why {
			r.a.journalFailed(plan, err)
		}
		return
	}
	logs.Infof("discovery %q of %s: %d answered, %d of them new and %d added", plan.Name, plan.CIDR, run.Answered, run.New, run.Added)
}

// repeatRefused is why a plan is not done, which its history has by the code alone.
type repeatRefused struct{ code, gone string }

func (e *repeatRefused) Error() string { return e.code }

// refused says what a plan needs that is no longer there.
func refused(d settingsDoc, plan scanplan.Plan) *repeatRefused {
	profiles := profilesOf(d)
	for _, id := range plan.Profiles {
		if id != "" && !slices.ContainsFunc(profiles, func(p profile) bool { return p.ID == id }) {
			return &repeatRefused{RepeatNoProfile, plan.Names[id]}
		}
	}
	if plan.Group != "" && !readTargetBook(d).hasGroup(plan.Group) {
		return &repeatRefused{RepeatNoGroup, plan.Names[plan.Group]}
	}
	if plan.When.Check() != nil {
		return &repeatRefused{RepeatNoTime, ""}
	}
	return nil
}

// scannedDevices is what a scan gave.
type scannedDevices struct {
	answers            []scanplan.Answer
	addresses, refused int
	creds              []snmp.DiscoveryCredential
	port               int
}

// ask scans the network of a plan, with its own identifiers and no others.
func (r *repeater) ask(ctx context.Context, plan scanplan.Plan) (out scannedDevices, err error) {
	d, err := r.a.readSettings()
	if err != nil {
		return out, err
	}
	if no := refused(d, plan); no != nil {
		return out, no
	}
	total, err := snmp.ScanSize(plan.CIDR)
	if err != nil {
		return out, err
	}
	if out.creds, out.port, err = r.a.discoverCredentials(plan.CIDR, plan.Profiles, plan.Timeout); err != nil {
		return out, err
	}
	said := func(done int) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.going != nil {
			r.going.Done, r.going.Total = max(r.going.Done, done), total
		}
	}
	said(0)
	results := r.a.snmpClient.DiscoverWith(ctx, plan.CIDR, out.creds, out.port, plan.Timeout, func(s snmp.Scanned) { said(s.Current) })
	out.addresses = len(results)
	for _, x := range results {
		if x.AnswersV3 {
			out.refused++
		}
		if !x.Reachable {
			continue
		}
		out.answers = append(out.answers, scanplan.Answer{
			Address: x.IP, Credential: x.Credential, Started: x.Started,
			Name: x.SysName, ObjectID: x.SysObjectID, Vendor: x.Vendor, Description: x.SysDescr,
		})
	}
	return out, nil
}

// take puts what was found where the plan says, as it is by now.
func (r *repeater) take(ctx context.Context, plan *scanplan.Plan, found scannedDevices) (out scanplan.Outcome, err error) {
	targets := r.targets(ctx)
	r.docs.Lock()
	p, _, err := r.plans()
	r.docs.Unlock()
	if err != nil {
		return out, err
	}
	fresh := p.Fresh(plan.ID, found.answers, targets)
	r.addressesOf(ctx, found, fresh[:min(len(fresh), 2*scanplan.MostAdded)], plan.Timeout)
	if ctx.Err() != nil {
		return out, ctx.Err()
	}

	r.docs.Lock()
	defer r.docs.Unlock()
	p, was, err := r.plans()
	if err != nil {
		return out, err
	}
	is := p.Plan(plan.ID)
	if is == nil {
		return out, engine.ErrGone
	}
	*plan = *is
	p.Settle(targets)
	out = p.Take(*plan, found.answers, targets, time.Now())
	var failed error
	if len(out.Add) > 0 {
		if out.Add, failed = r.add(*plan, out.Add); failed != nil {
			// They are not lost for that: they wait for somebody.
			p.Found = append(p.Found, out.Add...)
			out.Wait = append(out.Wait, out.Add...)
			out.Add = nil
		}
		out.Added = len(out.Add)
		p.Added(plan.ID, out.Add)
	}
	return out, errors.Join(failed, r.write(repeatsKey, was, p))
}

// foundTarget is a device found as it is added to the targets: called as it calls itself, and
// asked with what it answered to.
func foundTarget(f scanplan.Found) NewTarget {
	return NewTarget{Address: f.Address, Label: f.Name, Profile: f.Credential}
}

// add adds devices to the targets, and gives those it added, or all of them when it could
// add none.
func (r *repeater) add(plan scanplan.Plan, found []scanplan.Found) ([]scanplan.Found, error) {
	list := make([]NewTarget, len(found))
	for i, f := range found {
		list[i] = foundTarget(f)
	}
	var added []string
	err := r.a.changeTargets(func(b *TargetBook) error {
		if plan.Group != "" && !b.hasGroup(plan.Group) {
			return &repeatRefused{RepeatNoGroup, plan.Names[plan.Group]}
		}
		b.From = FromDiscovery
		added = b.AddAll(list, plan.Group, TargetPlace{})
		return nil
	})
	if err != nil {
		return found, err
	}
	return slices.DeleteFunc(found, func(f scanplan.Found) bool { return !slices.Contains(added, f.Address) }), nil
}

// targets are the addresses the targets have, those that are names looked up.
func (r *repeater) targets(ctx context.Context) scanplan.Targets {
	out := scanplan.Targets{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	few := make(chan struct{}, 16)
	for _, t := range r.a.targetBook().List {
		if ip := literalHost(t.Address); ip != "" {
			mu.Lock()
			out[ip] = true
			mu.Unlock()
			continue
		}
		few <- struct{}{}
		wg.Go(func() {
			defer func() { <-few }()
			ips := r.a.names.of(ctx, t.Address)
			mu.Lock()
			defer mu.Unlock()
			for _, ip := range ips {
				out[ip] = true
			}
		})
	}
	wg.Wait()
	return out
}

// addressesOf asks some of the devices found which addresses they have: a router answers
// on each of its own, and is one device all the same.
func (r *repeater) addressesOf(ctx context.Context, found scannedDevices, which []int, timeout int) {
	const (
		ipAdEntAddr = "1.3.6.1.2.1.4.20.1.1"
		most        = 1024
	)
	var wg sync.WaitGroup
	few := make(chan struct{}, 16)
	for _, i := range which {
		a := &found.answers[i]
		c := slices.IndexFunc(found.creds, func(c snmp.DiscoveryCredential) bool { return c.ID == a.Credential })
		if c < 0 {
			continue
		}
		few <- struct{}{}
		wg.Go(func() {
			defer func() { <-few }()
			cr, read := found.creds[c], 0
			_ = r.a.snmpClient.Record(ctx, snmp.SnmpRequest{
				Targets: []string{a.Address}, Community: cr.Community, Version: cr.Version, V3: cr.V3,
				Port: found.port, Timeout: timeout,
			}, []string{ipAdEntAddr}, func(v gosnmp.SnmpPDU) error {
				if read++; read > most {
					return snmp.ErrNextRoot
				}
				text, _ := v.Value.(string)
				// What every device has alike tells none from another.
				if ip, err := netip.ParseAddr(text); err == nil && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast() && !ip.IsMulticast() {
					a.Own = append(a.Own, ip.String())
				}
				return nil
			}) // one that does not say is known by what else it says
		})
	}
	wg.Wait()
}

// --- What a window asks of them here ---

// revSeed is this run's: a window that comes back to another one is told it all again.
var revSeed = maphash.MakeSeed()

func (r *repeater) state(_ context.Context, seen uint64) (Repeats, error) {
	now := time.Now()
	out := Repeats{Now: now}
	out.Zone = zoneName(now)
	var h maphash.Hash
	h.SetSeed(revSeed)
	for _, key := range []string{repeatsKey, repeatRunsKey, settingsKey} {
		text, _, err := r.a.documents().get(key)
		if err != nil {
			return out, err
		}
		_, _ = h.WriteString(text)
		_ = h.WriteByte(0)
	}
	out.Rev = h.Sum64()
	r.mu.Lock()
	if r.going != nil {
		going := *r.going
		out.Going = &going
	}
	out.Queued = slices.Clone(r.asked)
	r.mu.Unlock()
	if out.Rev == seen {
		return out, nil
	}

	p, _, err := r.plans()
	if err != nil {
		return out, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return out, err
	}
	runs, _ := r.histories()
	for _, x := range p.Plans {
		s := RepeatPlan{Plan: x}
		if h := runs[x.ID]; h != nil {
			s.Runs = h.Runs
			if x.On {
				s.Next = h.Next
			}
		}
		if no := refused(d, x); no != nil {
			s.Invalid, s.Gone = no.code, no.gone
		}
		out.Plans = append(out.Plans, s)
	}
	// Those that somebody has added to the targets wait no longer.
	targets := scanplan.Targets{}
	for _, t := range readTargetBook(d).List {
		targets[literalHost(t.Address)] = true
	}
	p.Settle(targets)
	out.Found = p.Found
	return out, nil
}

func (r *repeater) change(id string, changes []team.Edit) (scanplan.Plan, error) {
	d, err := r.a.readSettings()
	if err != nil {
		return scanplan.Plan{}, err
	}
	var is scanplan.Plan
	err = r.rewrite(func(p *scanplan.Plans) error {
		at := slices.IndexFunc(p.Plans, func(x scanplan.Plan) bool { return x.ID == id && id != "" })
		switch {
		case at >= 0:
			is = p.Plans[at]
		case id != "":
			return engine.ErrGone
		case len(p.Plans) >= scanplan.MostPlans:
			return scanplan.ErrTooMany
		}
		if is, err = team.With(is, changes); err != nil {
			return err
		}
		if is, err = is.Check(); err != nil {
			return err
		}
		if _, err := snmp.ScanSize(is.CIDR); err != nil {
			return err
		}
		is.ID, is.Names = id, namesOf(d, is)
		if at >= 0 {
			p.Plans[at] = is
			return nil
		}
		is.ID = newRepeatID(p)
		p.Plans = append(p.Plans, is)
		return nil
	})
	return is, err
}

// namesOf are what the profiles and the group of a plan are called; one that is gone keeps
// the name it had.
func namesOf(d settingsDoc, plan scanplan.Plan) map[string]string {
	known := map[string]string{}
	maps.Copy(known, plan.Names)
	for _, p := range profilesOf(d) {
		known[p.ID] = p.Name
	}
	for _, g := range readTargetBook(d).Groups {
		known[g.ID] = g.Name
	}
	out := map[string]string{}
	for _, id := range append(slices.Clone(plan.Profiles), plan.Group) {
		if id != "" && known[id] != "" {
			out[id] = known[id]
		}
	}
	return out
}

func newRepeatID(p *scanplan.Plans) string {
	for {
		if id := "r-" + strings.ToLower(rand.Text()[:10]); p.Plan(id) == nil {
			return id
		}
	}
}

// rewrite changes the plans, and has them looked at again.
func (r *repeater) rewrite(change func(*scanplan.Plans) error) error {
	r.docs.Lock()
	defer r.docs.Unlock()
	p, was, err := r.plans()
	if err != nil {
		return err
	}
	if err := change(&p); err != nil {
		return err
	}
	if err := r.write(repeatsKey, was, p); err != nil {
		return err
	}
	r.wake()
	return nil
}

func (r *repeater) remove(id string) error {
	err := r.rewrite(func(p *scanplan.Plans) error {
		if p.Plan(id) == nil {
			return engine.ErrGone
		}
		p.Remove(id)
		return nil
	})
	if err != nil {
		return err
	}
	return r.halt(id)
}

// zoneName is a zone by the name it has at a time, with how far from UTC it is: a system
// may have no name for it but that.
func zoneName(at time.Time) string {
	name, off := at.Zone()
	if off == 0 {
		return "UTC"
	}
	utc := "UTC" + at.Format("-07:00")
	if name == "" || strings.ContainsAny(name[:1], "+-0123456789") {
		return utc
	}
	return name + " (" + utc + ")"
}

func (r *repeater) run(id string) error {
	r.docs.Lock()
	p, _, err := r.plans()
	r.docs.Unlock()
	if err != nil {
		return err
	}
	if p.Plan(id) == nil {
		return engine.ErrGone
	}
	r.mu.Lock()
	if (r.going == nil || r.going.Plan != id) && !slices.Contains(r.asked, id) {
		r.asked = append(r.asked, id)
	}
	r.mu.Unlock()
	r.wake()
	return nil
}

func (r *repeater) halt(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = slices.DeleteFunc(r.asked, func(x string) bool { return x == id })
	if r.going != nil && r.going.Plan == id {
		r.stop()
	}
	return nil
}

func (r *repeater) ignore(of []scanplan.Key, ignored bool) error {
	return r.rewrite(func(p *scanplan.Plans) error {
		p.Ignore(of, ignored)
		return nil
	})
}

// --- What the journal has of them ---

// repeatEvent is one about a plan: the title in the window's language, by its key, and the
// summary in English, which is what is sent.
func (a *App) journalRepeat(plan scanplan.Plan, kind, key string, severity events.Severity, params map[string]any, summary string) {
	if a.host == nil {
		return
	}
	if key == "" {
		key = "kind." + kind
	}
	params["name"], params["network"] = plan.Name, plan.CIDR
	a.host.Journal(events.Event{
		Category: events.CategorySystem, Kind: kind, Severity: severity.String(), State: events.StateOneshot,
		Source: plan.CIDR, TitleKey: "events." + key, Params: params, Summary: summary, DedupKey: "scan|" + plan.ID,
	})
}

// journalFound says which devices are new, those that wait for somebody being what there
// is something to do about.
func (a *App) journalFound(plan scanplan.Plan, out scanplan.Outcome) {
	const most = 10
	all := append(slices.Clone(out.Add), out.Wait...)
	var names []string
	for _, f := range all[:min(len(all), most)] {
		if f.Name != "" {
			names = append(names, f.Address+" ("+f.Name+")")
			continue
		}
		names = append(names, f.Address)
	}
	devices := strings.Join(names, ", ")
	if out.New > len(names) {
		devices += ", …"
	}
	params := map[string]any{"count": out.New, "devices": devices}
	what := "new devices"
	if out.New == 1 {
		what = "new device"
	}
	summary := fmt.Sprintf("Discovery %q found %d %s on %s", plan.Name, out.New, what, plan.CIDR)
	key, severity := "", events.SevWarning
	if out.Added > 0 {
		params["added"] = out.Added
		key, summary = "scanAdded", summary+fmt.Sprintf(" and added %d to the targets", out.Added)
		if out.Added == out.New {
			severity = events.SevInfo
		}
	}
	a.journalRepeat(plan, events.KindSystemScanFound, key, severity, params, summary+": "+devices)
}

func (a *App) journalFailed(plan scanplan.Plan, err error) {
	params, key, why := map[string]any{}, "", err.Error()
	if no := (*repeatRefused)(nil); errors.As(err, &no) {
		switch no.code {
		case RepeatNoProfile:
			key, why = "scanNoProfile", "a credential profile it uses no longer exists"
		case RepeatNoGroup:
			key, why = "scanNoGroup", "the group of targets it adds to no longer exists"
		}
	}
	params["error"] = why
	a.journalRepeat(plan, events.KindSystemScanFailed, key, events.SevWarning, params,
		fmt.Sprintf("Discovery %q of %s failed: %s", plan.Name, plan.CIDR, why))
}

func (a *App) journalMissed(plan scanplan.Plan, missed scanplan.Run) {
	what := "was missed"
	if missed.Times > 1 {
		what = fmt.Sprintf("was missed %d times", missed.Times)
	}
	a.journalRepeat(plan, events.KindSystemScanMissed, "", events.SevInfo, map[string]any{"count": missed.Times},
		fmt.Sprintf("Discovery %q of %s %s: SnmpLens was not running", plan.Name, plan.CIDR, what))
}
