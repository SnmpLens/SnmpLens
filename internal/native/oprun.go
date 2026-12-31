package native

import (
	"image"
	"slices"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// An operation under way: what each device is doing, and a way to stop one or
// all of them (design/operations.md). This window's own.

// opPatience is how long an operation runs before anything is said of it: most
// are over by then, and a button that turns into Stop under a double click
// would stop what the first one asked. opTick is how often it is looked at.
const (
	opPatience = 400 * time.Millisecond
	opTick     = 250 * time.Millisecond
)

// liveShown bounds the devices listed while an operation runs.
const liveShown = 8

// liveOp is an operation under way.
type liveOp struct {
	run  *app.OpRun
	kind int
	oid  string
	// resumes says it goes on with a walk that was cut.
	resumes bool
	// seen is what was last seen of it, nil until it is worth showing.
	seen *opSeen
	// stopping is once everything was asked to stop.
	stopping bool
	stops    map[string]*liveStop
}

type liveStop struct {
	click widget.Clickable
	tip   kit.Tip
}

// asking says a device is still asked, and so that there is something to stop:
// what a large walk read is then kept in the history and named, which takes a
// while of its own.
func (l *liveOp) asking() bool { return l.seen.done < len(l.seen.targets) }

// opSeen is an operation as it was at one moment.
type opSeen struct {
	took    time.Duration
	targets []liveTarget
	// objects is what a walk read of every device, rate how many a second.
	objects, rate int
	// done and failed count the devices nothing more is asked of.
	done, failed int
	last         []liveRead
}

type liveTarget struct {
	app.OpTarget
	label string
	// at names where a walk is, took is how long the device has been asked.
	at   string
	took time.Duration
}

type liveRead struct{ target, label, name, value string }

// look is an operation as it is now, the names asked of the MIBs.
func (l *liveOp) look(src windowSource, locale string, now time.Time) *opSeen {
	began, targets, last := l.run.Progress()
	oids := make([]string, 0, len(targets)+len(last))
	for _, t := range targets {
		if t.At != "" {
			oids = append(oids, t.At)
		}
	}
	for _, r := range last {
		oids = append(oids, r.Oid)
	}
	names, labels := src.ResolveOids(oids), targetLabels(src.Targets())
	name := func(oid string) string {
		n, _ := nameOf(names[oid])
		return cmpOr(n, oid)
	}
	s := &opSeen{took: now.Sub(began)}
	fresh := 0
	for _, t := range targets {
		end := t.Ended
		if end.IsZero() {
			end = now
		}
		lt := liveTarget{OpTarget: t, label: cmpOr(labels[t.Target], t.Target), took: end.Sub(t.Began)}
		if t.At != "" {
			lt.at = name(t.At)
		}
		s.targets = append(s.targets, lt)
		s.objects += t.Objects
		fresh += t.Objects - t.Before
		if t.State != app.OpAsking {
			s.done++
		}
		if t.State == app.OpFailed {
			s.failed++
		}
	}
	if sec := s.took.Seconds(); sec > 0 {
		s.rate = int(float64(fresh) / sec)
	}
	for _, r := range slices.Backward(last) {
		s.last = append(s.last, liveRead{target: r.Target, label: cmpOr(labels[r.Target], r.Target), name: name(r.Oid),
			value: valueText(r.Value, names[r.Oid], r.Type, locale)})
	}
	// Those still asked first: they are what is waited for.
	slices.SortStableFunc(s.targets, func(a, b liveTarget) int {
		rank := func(t liveTarget) int {
			if t.State == app.OpAsking {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	return s
}

// watch looks at l until done is closed.
func (u *ui) watch(l *liveOp, done <-chan struct{}) {
	src, locale := u.app, u.tr.Locale()
	wait := time.NewTimer(opPatience)
	defer wait.Stop()
	for {
		select {
		case <-done:
			return
		case <-wait.C:
		}
		seen := l.look(src, locale, time.Now())
		u.m.post(func() {
			if u.ops.live == l {
				l.seen = seen
			}
		})
		wait.Reset(opTick)
	}
}

// liveUpdate reads the stop of one device.
func (u *ui) liveUpdate(gtx C) {
	l := u.ops.live
	if l == nil || l.seen == nil {
		return
	}
	for target, b := range l.stops {
		if b.click.Clicked(gtx) {
			l.run.Stop(target)
		}
	}
}

// stopRun stops all of it: what was read is shown as soon as the devices are
// let go.
func (u *ui) stopRun() {
	if l := u.ops.live; l != nil {
		l.stopping = true
		l.run.Stop("")
	}
}

// liveView is what the operation under way is doing.
func (u *ui) liveView(gtx C) D {
	l := u.ops.live
	th, tr := u.th, u.tr
	s := l.seen
	walk := l.kind == opWalk
	head := tr.T("native.operations.running", "operation", opKinds[l.kind], "time", u.lasted(s.took))
	switch {
	case walk && !l.asking():
		head = tr.T("native.operations.preparing", "count", s.objects)
	case l.stopping:
		head = tr.T("native.operations.stopping")
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 15, th.C.Accent) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Label(14, th.C.Text, head).Bold().Layout),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, th.Code(12, th.C.Muted, l.oid).Layout),
			layout.Rigid(func(gtx C) D {
				if !walk {
					return D{}
				}
				return th.Label(13, th.C.TextLight, tr.T("native.operations.objectsRead", "count", s.objects, "rate", s.rate)).Layout(gtx)
			}),
		)
	}}
	if len(s.targets) > 1 {
		rows = append(rows, func(gtx C) D {
			said := tr.T("native.operations.devicesDone", "done", s.done, "total", len(s.targets))
			if s.failed > 0 {
				said += " · " + tr.T("native.operations.devicesFailed", "count", s.failed)
			}
			return u.progressBar(gtx, float32(s.done)/float32(len(s.targets)), said)
		})
	}
	for _, t := range s.targets[:min(len(s.targets), liveShown)] {
		rows = append(rows, func(gtx C) D { return u.liveTargetRow(gtx, l, t) })
	}
	if more := len(s.targets) - liveShown; more > 0 {
		rows = append(rows, th.Label(12, th.C.Muted, tr.T("native.operations.moreDevices", "count", more)).Layout)
	}
	if len(s.last) > 0 {
		rows = append(rows, func(gtx C) D { return u.lastRead(gtx, s) })
	}
	return th.Card(gtx, 14, func(gtx C) D { return u.rows(gtx, 9, rows...) })
}

// liveTargetRow is one device: what it is doing, and its stop.
func (u *ui) liveTargetRow(gtx C, l *liveOp, t liveTarget) D {
	th, tr := u.th, u.tr
	glyph, col, said := "loader-circle", th.C.Accent, tr.T("native.operations.waiting")
	switch {
	case t.State == app.OpDone:
		glyph, col, said = "circle-check", th.C.Good, tr.T("native.operations.done")
	case t.State == app.OpCut:
		glyph, col, said = "square", th.C.Warn, u.whyCut(l.kind, t.Why)
	case t.State == app.OpFailed:
		glyph, col, said = "circle-x", th.C.Bad, t.Why
	case t.Attempt > 1:
		glyph, col = "triangle-alert", th.C.Warn
		said = tr.T("native.operations.attempt", "attempt", t.Attempt, "attempts", t.Attempts)
	case t.at != "":
		said = tr.T("native.operations.at", "name", t.at)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, col) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(150)
			gtx.Constraints.Max.X = max(gtx.Constraints.Min.X, gtx.Constraints.Max.X/3)
			return th.Label(13, th.C.Text, u.anon.shownAs(t.Target, t.label)).Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Flexed(1, th.Label(12, th.C.Muted, said).Layout),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			figures := tr.T("native.operations.requests", "count", t.Requests) + " · " + u.lasted(t.took)
			if l.kind == opWalk {
				figures = tr.T("native.operations.objects", "count", t.Objects) + " · " + figures
			}
			return th.Label(12, th.C.TextLight, figures).Layout(gtx)
		}),
		layout.Rigid(func(gtx C) D {
			if t.State != app.OpAsking || l.stopping || len(l.seen.targets) < 2 {
				return D{Size: image.Pt(0, gtx.Dp(22))}
			}
			b := l.stops[t.Target]
			if b == nil {
				b = new(liveStop)
				l.stops[t.Target] = b
			}
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
				return th.Tip(&b.tip, tr.T("native.operations.stopOne")).Layout(gtx, th.IconButton(&b.click, "square").Smaller().Layout)
			})
		}),
	)
}

// lastRead is the last objects a walk read, the newest first.
func (u *ui) lastRead(gtx C, s *opSeen) D {
	th := u.th
	rows := []layout.Widget{th.Label(12, th.C.Muted, u.tr.T("native.operations.lastRead")).Bold().Layout}
	for _, r := range s.last {
		rows = append(rows, func(gtx C) D {
			kids := []layout.FlexChild{
				layout.Flexed(0.45, th.Code(12, th.C.Accent, r.name).Layout),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(0.55, th.Code(12, th.C.Text, r.value).Layout),
			}
			if len(s.targets) > 1 {
				kids = append(kids, layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(th.Label(12, th.C.Muted, u.anon.shownAs(r.target, r.label)).Layout))
			}
			return layout.Flex{}.Layout(gtx, kids...)
		})
	}
	return u.rows(gtx, 3, rows...)
}

// lasted is how long something has taken, to the second.
func (u *ui) lasted(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return u.tr.T("native.operations.seconds", "s", s)
	}
	return u.tr.T("native.operations.minutes", "m", s/60, "s", s%60)
}

// whyCut is what ended an operation, in words: a SET that was let go of may
// have been taken all the same, which no answer will say.
func (u *ui) whyCut(kind int, why string) string {
	switch {
	case why == snmp.Stopped && kind == opSet:
		return u.tr.T("native.operations.setStopped")
	case why == snmp.Stopped:
		return u.tr.T("native.operations.stopped")
	case why == snmp.OutOfTime:
		return u.tr.T("native.operations.outOfTime")
	case snmp.DisabledVersion(why) != "":
		return u.whyNot(why)
	}
	return why
}

// cutBar says that a walk did not end, and what may be done of its part. A walk
// read from a file or from the history has no device to go on with.
type cutBar struct{ goOn, discard widget.Clickable }

func (u *ui) cutUpdate(gtx C) {
	o := &u.ops
	s := o.shown
	if s == nil || !s.ran.Cut() {
		return
	}
	if o.cut.goOn.Clicked(gtx) && !o.busy {
		op := s.op
		op.Resume = &s.ran
		u.send(s.kind, op)
		return
	}
	if o.cut.discard.Clicked(gtx) {
		id, src := s.ran.Entry, u.app
		o.shown = nil
		if id == "" {
			return
		}
		go func() {
			if err := src.DeleteHistoryEntry(id); err != nil {
				u.failed(err)
			}
			u.loadRecent()
		}()
	}
}

func (u *ui) cutView(gtx C) D {
	o := &u.ops
	th, tr := u.th, u.tr
	return th.Card(gtx, 12, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 16, th.C.Warn) }),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Label(13, th.C.Text, tr.T("native.operations.cut", "count", o.shown.ran.Total)).Wrapped(3).Layout),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(th.Button(&o.cut.goOn, kit.Primary, tr.T("native.operations.goOn")).WithIcon("play").Smaller().Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Button(&o.cut.discard, kit.Secondary, tr.T("native.operations.discard")).WithIcon("trash-2").Smaller().Layout),
		)
	})
}
