package simulator

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"time"

	"github.com/gosnmp/gosnmp"
)

// A running device whose tables are made again: a port of it went down, or a
// cable was plugged into it. A real one goes through both without restarting, and
// what a manager watches says so — its counters carry on from where they were,
// ifLastChange is the moment a link changed, linkDown and linkUp are sent, and
// what somebody wrote to it with a SET is still there.

const (
	oidIfAdminStatus = ".1.3.6.1.2.1.2.2.1.7"
	oidIfOperStatus  = ".1.3.6.1.2.1.2.2.1.8"
	oidIfLastChange  = ".1.3.6.1.2.1.2.2.1.9"
)

var adminColumn, operColumn, lastChangeColumn = mustOID(oidIfAdminStatus), mustOID(oidIfOperStatus), mustOID(oidIfLastChange)

func mustOID(s string) oid {
	o, err := parseOID(s)
	if err != nil {
		panic(err)
	}
	return o
}

// linkChange is an interface that is no longer as it was.
type linkChange struct {
	column   string // which of the two states
	index    uint32
	was, now int
}

var linkStates = map[int]string{1: "up", 2: "down", 3: "testing", 4: "unknown", 5: "dormant", 6: "notPresent", 7: "lowerLayerDown"}

func linkState(v int) string { return fmt.Sprintf("%s(%d)", linkStates[v], v) }

// trees are the views the agent would answer from.
func (a *Agent) trees(objects []Object, contexts map[string][]Object) (*tree, map[string]*tree, error) {
	t, err := newTree(slices.Concat(objects, a.agentObjects))
	if err != nil {
		return nil, nil, err
	}
	views := make(map[string]*tree, len(contexts))
	for name, objs := range contexts {
		if name == "" {
			return nil, nil, errors.New("a context has a name; the default view is Objects")
		}
		if views[name], err = newTree(slices.Concat(objs, a.agentObjects)); err != nil {
			return nil, nil, fmt.Errorf("context %q: %w", name, err)
		}
	}
	return t, views, nil
}

// retreed is what differs once the views were made again: the interfaces that
// changed, and the objects that are no longer there or are there again.
type retreed struct {
	links      []linkChange
	gone, back []rowChange
}

type rowChange struct{ oid, name, says string }

// tcpConnState is the column of tcpConnTable that says a connection is there, as
// tcpStates names what it says.
var (
	tcpConnState = mustOID("1.3.6.1.2.1.6.13.1.1")
	tcpStates    = map[int]string{2: "listen(2)", 5: "established(5)"}
)

// went are the objects of from that only a notification reads in to, those of rows
// that are not there any more, and the connections there are no more.
func went(from, to *tree, c clock) (out []rowChange) {
	for i, _ := from.find(tcpConnState); i < len(from.entries) && from.entries[i].oid.hasPrefix(tcpConnState); i++ {
		if e := &from.entries[i]; to.get(e.oid) == nil {
			state, _ := e.val.read(c).(int)
			out = append(out, rowChange{oid: e.name, name: "tcpConnState" + e.oid[len(tcpConnState):].String(), says: tcpStates[state]})
		}
	}
	for i := range from.entries {
		e := &from.entries[i]
		if _, gone := to.notifyOnly[e.name]; gone {
			out = append(out, rowChange{oid: e.name, name: e.called, says: shown(e.typ, e.val.read(c))})
		}
	}
	// One a person can read stands for them all.
	slices.SortStableFunc(out, func(a, b rowChange) int {
		return cmp.Compare(rowRank(a), rowRank(b))
	})
	return out
}

// rowRank puts first what is best to know a row by: a name over a number.
func rowRank(c rowChange) int {
	switch _, err := strconv.ParseFloat(c.says, 64); {
	case c.name == "":
		return 2
	case err == nil:
		return 1
	}
	return 0
}

// retree replaces the views of an agent that has answered since started, and
// returns what changed. was and is are what the device is set to
// before and after, nil for one that has nothing to set; then is done just before
// the new views are answered from.
func (a *Agent) retree(objects []Object, contexts map[string][]Object, started time.Time, was, is *liveView, then func()) (retreed, error) {
	next, views, err := a.trees(objects, contexts)
	if err != nil {
		return retreed{}, fmt.Errorf("simulator: %w", err)
	}
	a.swap.Lock()
	defer a.swap.Unlock()
	before := clock{started: started, now: time.Now(), stats: &a.stats, live: was}
	if fs := a.faults.Load(); fs != nil {
		before.warp = fs.warp
	}
	after := before
	after.live = is
	old := a.tree.Load()
	changed := retreed{links: next.carry(old, before, after), gone: went(old, next, before), back: went(next, old, after)}
	for _, ch := range old.written {
		// One that no longer fits is dropped alone: the port it was written to has
		// gone, or the row.
		if next.notifyOnly[ch.id.String()] != nil {
			continue
		}
		if with, err := next.with([]change{ch}); err == nil {
			next = with
		}
	}
	if olds := a.contexts.Load(); olds != nil {
		for name, view := range views {
			if o := (*olds)[name]; o != nil {
				view.carry(o, before, after)
			}
		}
	}
	if then != nil {
		then()
	}
	a.tree.Store(next)
	a.contexts.Store(&views)
	return changed, nil
}

// carry has the counters of t go on from where they are in old, those of a row that is
// not there included, and returns the interfaces that are in another state than they
// were there.
func (t *tree) carry(old *tree, before, after clock) []linkChange {
	for _, e := range t.notifyOnly {
		if o := old.get(e.oid); o != nil {
			e.goOn(o, before, after)
		} else if o := old.notifyOnly[e.name]; o != nil {
			e.goOn(o, before, after)
		}
	}
	var links []linkChange
	changed := map[uint32]bool{}
	i := 0
	for k := range t.entries {
		e := &t.entries[k]
		for i < len(old.entries) && slices.Compare(old.entries[i].oid, e.oid) < 0 {
			i++
		}
		if i == len(old.entries) || !slices.Equal(old.entries[i].oid, e.oid) {
			if o := old.notifyOnly[e.name]; o != nil { // back
				e.goOn(o, before, after)
			}
			continue
		}
		o := &old.entries[i]
		if o.typ != e.typ {
			continue
		}
		index := e.oid[len(e.oid)-1]
		switch {
		case e.isCount():
			e.goOn(o, before, after)
		case e.oid.hasPrefix(adminColumn), e.oid.hasPrefix(operColumn):
			was, _ := o.val.read(before).(int)
			now, _ := e.val.read(after).(int)
			if was != now {
				column := "ifAdminStatus"
				if e.oid.hasPrefix(operColumn) {
					column = "ifOperStatus"
					changed[index] = true
				}
				links = append(links, linkChange{column: column, index: index, was: was, now: now})
			}
		case e.oid.hasPrefix(lastChangeColumn):
			if e.val = o.val; changed[index] {
				e.val = Const(after.uptime())
			}
		}
	}
	return links
}

// isCount says that e counts, and so never goes back.
func (e *entry) isCount() bool {
	return e.typ == gosnmp.Counter32 || e.typ == gosnmp.Counter64 || counts(e.val)
}

// goOn has e, when it counts, go on from where o is. The agent counts its own itself.
func (e *entry) goOn(o *entry, before, after clock) {
	if !e.isCount() || o.typ != e.typ || slices.ContainsFunc(agentSubtrees, e.oid.hasPrefix) {
		return
	}
	if by := countOf(o.val.read(before)) - countOf(e.val.read(after)); by != 0 {
		e.val = carried{e.val, by}
	}
}

// counts says that r is an INTEGER that counts what a formula says.
func counts(r Reading) bool {
	n, ok := r.(*rateReading)
	return ok && n.whole
}

func countOf(v any) uint64 {
	switch n := v.(type) {
	case int:
		return uint64(n)
	case uint32:
		return uint64(n)
	case uint64:
		return n
	}
	return 0
}

// carried is a counter that goes on from where another was.
type carried struct {
	Reading
	by uint64
}

func (r carried) read(c clock) any {
	switch n := r.Reading.read(c).(type) {
	case int:
		return int(uint64(n)+r.by) & math.MaxInt32
	case uint32:
		return n + uint32(r.by)
	case uint64:
		return n + r.by
	default:
		return n
	}
}

// linked sends linkDown or linkUp for each of the interfaces that went one way or
// the other, and says where to. A device whose model never sends one sends none.
func (a *Agent) linked(links []linkChange) (sent []string) {
	if a.notify == nil {
		return nil
	}
	for _, l := range links {
		if l.column != "ifOperStatus" {
			continue
		}
		up := l.now == 1
		if !up && l.was != 1 {
			continue
		}
		n := linkNotification(up, l.index)
		if _, ok := a.notify.find(n.Name); !ok {
			continue
		}
		a.notify.fire(n)
		sent = a.notify.receivers()
	}
	return sent
}

// receivers are where the device sends its notifications.
func (nt *notifier) receivers() []string {
	to := make([]string, len(nt.out))
	for i, o := range nt.out {
		to[i] = net.JoinHostPort(o.Host, strconv.Itoa(o.Port))
	}
	return to
}

// Rewire has a running agent answer from objects and contexts instead: a device
// recabled on the bench, which a real one is without restarting — its uptime,
// its counters, its engine's boots and what a SET wrote to it carry on.
func (a *Agent) Rewire(objects []Object, contexts map[string][]Object) error {
	a.mu.Lock()
	started := a.started
	a.mu.Unlock()
	changed, err := a.retree(objects, contexts, started, nil, nil, nil)
	if err != nil {
		return err
	}
	a.linked(changed.links)
	return nil
}

// tables makes a device's objects again: cabled as w says, in the shape s, which
// is set as at says.
type tables func(w *Wiring, s *liveShape, at *liveView) ([]Object, map[string][]Object, error)

// rewire has a running device answer as it is cabled now.
func (l *live) rewire(w *Wiring, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.wiring = w
	if err := l.retable(now); err != nil {
		return err
	}
	l.notice(now, true)
	l.stir()
	return nil
}

// relink makes the device's tables again when what it is set to has put a port of
// it up or down, or has rows of it come or go. l.mu is held.
func (l *live) relink(now time.Time) {
	b := l.shape.m.box
	if l.agent == nil || b == nil {
		return
	}
	v := l.state.Load().view(now)
	links, there := b.links(v), l.shape.m.there(v)
	moved := !slices.Equal(links, l.links)
	if !moved && slices.Equal(there, l.there) {
		return
	}
	if err := l.retable(now); err != nil {
		// Every state a file's formulas may give was not tried when it was read: the
		// device goes on as it was, and says so.
		l.say(Change{At: now, Kind: ChangeRefused, Name: err.Error()})
		l.links, l.there = links, there
		return
	}
	if l.onLinks != nil && moved {
		go l.onLinks()
	}
}

func (l *live) retable(now time.Time) error {
	shape := l.shape.again(l.wiring)
	base := make([][]motion, len(l.base))
	for i, rows := range l.base {
		base[i] = slices.Clone(rows)
		for k := range base[i] {
			// What was where it starts is where it starts now.
			if m := &base[i][k]; m.to == l.shape.start(i, k+1) {
				if to := shape.start(i, k+1); to != m.to {
					*m = motion{from: to, to: to, start: now}
				}
			}
		}
	}
	prev := l.state.Load()
	was := l.base
	l.base = base
	next := prev.next(now, l.effective(), prev.speed)
	objs, contexts, err := l.make(l.wiring, shape, next.view(now))
	if err == nil {
		next = next.over(shape, now)
		var links retreed
		links, err = l.agent.retree(objs, contexts, next.started, prev.view(now), next.view(now), func() { l.state.Store(next) })
		if err == nil {
			l.shape, l.links, l.there = shape, shape.m.box.links(next.view(now)), shape.m.there(next.view(now))
			l.watches(objs, next.view(now))
			l.sayLinks(links.links, l.agent.linked(links.links), now)
			if n := len(links.gone); n > 0 {
				l.say(Change{At: now, Kind: ChangeGone, OID: links.gone[0].oid, Object: links.gone[0].name, From: links.gone[0].says, Others: n - 1})
			}
			if n := len(links.back); n > 0 {
				l.say(Change{At: now, Kind: ChangeBack, OID: links.back[0].oid, Object: links.back[0].name, To: links.back[0].says, Others: n - 1})
			}
			return nil
		}
	}
	l.base = was
	return err
}

// sayLinks says which interfaces changed: those that went the same way at once,
// in one line.
func (l *live) sayLinks(links []linkChange, sent []string, now time.Time) {
	type way struct {
		column   string
		was, now int
	}
	var ways []way
	first, count := map[way]uint32{}, map[way]int{}
	for _, c := range links {
		w := way{c.column, c.was, c.now}
		if count[w]++; count[w] == 1 {
			ways, first[w] = append(ways, w), c.index
		}
	}
	for _, w := range ways {
		index := strconv.FormatUint(uint64(first[w]), 10)
		l.say(Change{At: now, Kind: ChangeValue, OID: map[bool]string{true: oidIfOperStatus, false: oidIfAdminStatus}[w.column == "ifOperStatus"] + "." + index,
			Object: w.column + "." + index, From: linkState(w.was), To: linkState(w.now), Others: count[w] - 1})
	}
	for _, w := range ways {
		if w.column != "ifOperStatus" || w.was != 1 && w.now != 1 || !l.agent.sends(linkNotification(w.now == 1, 1).Name) {
			continue
		}
		l.say(Change{At: now, Kind: ChangeNotification, Name: linkNotification(w.now == 1, 1).Name, Sent: sent, Others: count[w] - 1})
	}
}

// sends says that the device's model sends the notification of that name.
func (a *Agent) sends(name string) bool {
	return slices.ContainsFunc(a.catalogue, func(n Notification) bool { return n.Name == name })
}
