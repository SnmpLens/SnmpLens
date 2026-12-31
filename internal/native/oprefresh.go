package native

import (
	"time"

	"image"

	"gioui.org/layout"
	"gioui.org/op"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// A table that reads itself again, and a GET that does: this window's own
// (design/network-tools.md, step 2). The operation that found what is shown is
// sent again a period after the last one ENDED, so that a slow device is never
// asked twice at once; only while the results are on screen, since nothing
// else runs operationsUpdate; and never into the history, which it would fill.
// What changed since the time before is marked.

// refreshPeriods are how often, the first being never.
var refreshPeriods = []time.Duration{0, 5 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}

// opRefresh is the refreshing of one operation's results.
type opRefresh struct {
	every kit.Select
	// period is the one chosen as it was last read, next when the operation
	// is sent again, and at when what is shown was read.
	period  time.Duration
	next    time.Time
	at      time.Time
	running bool
	// run is the one under way, stopped once nobody looks at it.
	run *app.OpRun
	tip kit.Tip
}

// refreshable says the results can be read again by themselves: a GET's, or
// a table's. A walk of a whole device is not a thing to repeat every five
// seconds, and a file has no device behind it.
func (s *opShown) refreshable() bool {
	return s.file == "" && s.op.Kind != "" && (s.kind == opGet || s.table != nil)
}

// menuOpen says a row's or a cell's menu is open.
func (o *operations) menuOpen() bool { return o.menu.IsOpen() || o.cellMenu.IsOpen() }

// refreshUpdate sends the operation again when it is due.
func (u *ui) refreshUpdate(gtx C) {
	s := u.ops.shown
	if s == nil || !s.refreshable() {
		return
	}
	r := &s.refresh
	if p := refreshPeriods[r.every.Selected]; p != r.period {
		r.period, r.next = p, gtx.Now
		if p == 0 && r.run != nil {
			r.run.Stop("")
		}
	}
	if r.period == 0 || r.running || u.ops.busy || u.ops.menuOpen() || u.away() {
		return
	}
	if gtx.Now.Before(r.next) {
		gtx.Execute(op.InvalidateCmd{At: r.next})
		return
	}
	u.refresh(s)
}

// refresh reads s again, in place: its tables keep their order, their search
// and their selection. What a person asked for meanwhile replaces it.
func (u *ui) refresh(s *opShown) {
	o := &u.ops
	run := app.NewOpRun()
	s.refresh.running, s.refresh.run = true, run
	src, locale, loads := u.app, u.tr.Locale(), u.mib.loads
	again := s.op
	again.Quiet = true
	go func() {
		ran, err := src.RunOperation(again, run)
		var next *opShown
		if err == nil {
			next = shownOf(src, s.kind, again, s.node, ran, locale)
		}
		u.m.post(func() {
			r := &s.refresh
			r.running, r.run, r.at = false, nil, time.Now()
			r.next = r.at.Add(r.period)
			if o.shown != s || o.menuOpen() || r.period == 0 {
				// A menu is about a row by its place, which what was just read
				// may have given to another: a row is destroyed from there.
				return
			}
			if err != nil {
				// No target left, or credentials that no longer open: it
				// would be the same the next time.
				r.every.Selected, r.period = 0, 0
				msg, state := u.opMessage(s.kind, ran, err)
				u.m.tell(msg, state)
				return
			}
			s.take(next)
			s.loads = loads
		})
	}()
}

// shownOf is what operation k found, as the page shows it.
func shownOf(src windowSource, k int, sent app.Operation, node *mib.Node, ran app.Ran, locale string) *opShown {
	shown := resultCards(k, ran.Results, src.ResolveOids(oidsOf(ran.Results)), targetLabels(src.Targets()), locale)
	if k == opWalk || k == opGetBulk {
		asked := ""
		if k == opWalk {
			asked = sent.OID // a GETBULK goes on past the column it was asked for
		}
		shown.table = conceptTable(src, node, asked, shown)
	}
	sent.Resume = nil
	shown.op, shown.node, shown.ran = sent, node, ran
	shown.refresh.at = time.Now()
	return shown
}

// take puts what was read again in the place of what was there, card by card,
// and marks what changed.
func (s *opShown) take(next *opShown) {
	was := map[string]*resultCard{}
	for _, c := range s.cards {
		was[c.res.Target] = c
	}
	for i, n := range next.cards {
		if c := was[n.res.Target]; c != nil {
			c.take(n)
			next.cards[i] = c
		}
	}
	s.cards = next.cards
	// A device that missed one round has no table for it, and the one drawn
	// is still the walk's.
	if next.table != nil {
		next.table.noNarrower(s.table)
		s.table = next.table
	}
	if s.cmp != nil && next.cmp != nil {
		s.cmp.targets, s.cmp.labels, s.cmp.rows = next.cmp.targets, next.cmp.labels, next.cmp.rows
		s.cmp.version++
	} else {
		s.cmp = next.cmp
	}
	if s.mx != nil && next.mx != nil {
		m, n := s.mx, next.mx
		m.targets, m.labels, m.oids, m.names = n.targets, n.labels, n.oids, n.names
		m.cells, m.present, m.differ = n.cells, n.present, n.differ
		m.version++
	} else {
		s.mx = next.mx
	}
}

// take is a target's answer read again.
func (c *resultCard) take(n *resultCard) {
	if n.res.Error != "" && c.res.Error == "" {
		// What it last answered stays on screen, with why there is nothing
		// newer: a device that misses a round has not lost its table.
		c.missed = n.res.Error
		return
	}
	c.missed = ""
	if n.res.Error == "" && c.res.Error == "" {
		before := c.values()
		c.changed = map[string]bool{}
		for oid, v := range n.values() {
			if old, ok := before[oid]; !ok || old != v {
				c.changed[oid] = true
			}
		}
	}
	c.res, c.label, c.walk, c.walked, c.rows = n.res, n.label, n.walk, n.walked, n.rows
	c.name, c.value, c.short = n.name, n.value, n.short
	c.longName, c.longOID = n.longName, n.longOID
	c.version++
}

// values is what the card holds, by OID, as it was read.
func (c *resultCard) values() map[string]string {
	out := make(map[string]string, len(c.walked)+1)
	for _, r := range c.walked {
		out[r.oid] = r.raw
	}
	if !c.walk && c.res.Result != nil {
		out[c.res.Result.Oid] = rawText(c.res.Result.Value)
	}
	return out
}

// marked draws w washed when what it shows changed since the time before.
func (u *ui) marked(gtx C, on bool, w layout.Widget) D {
	if !on {
		return w(gtx)
	}
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	c := u.th.C
	kit.Fill(gtx, kit.Mix(c.Warn, c.Cell, 0.22), image.Rectangle{Max: dims.Size}, gtx.Dp(2))
	call.Add(gtx.Ops)
	return dims
}

// refreshView is the period, and when what is shown was read.
func (u *ui) refreshView(gtx C) D {
	th, tr := u.th, u.tr
	r := &u.ops.shown.refresh
	words := append([]string{tr.T("native.operations.refreshOff")}, durations(refreshPeriods[1:])...)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if r.period == 0 || r.at.IsZero() {
				return D{}
			}
			return layout.Inset{Right: 10}.Layout(gtx, th.Label(12, th.C.Muted, tr.T("native.operations.readAt", "time", r.at.Format("15:04:05"))).Layout)
		}),
		layout.Rigid(func(gtx C) D {
			return th.Tip(&r.tip, tr.T("native.operations.refreshHint")).Layout(gtx, u.toolSelect(tr.T("native.operations.refresh"), &r.every, 90, words...))
		}),
	)
}
