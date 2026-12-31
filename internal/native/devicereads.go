package native

import (
	"context"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// readsAtOnce is how many devices are read side by side.
const readsAtOnce = 8

// reads is what a page of the Network tab reads of the devices chosen when it is
// asked, whole and kept nowhere: their routes, their tunnels.
type reads[T any] struct {
	init            bool
	book            *app.TargetBook
	targets         []string
	labels          map[string]string
	pick            targetPick
	run, again, csv widget.Clickable
	// isolated is the isolation the targets were last chosen for.
	isolated int

	// devices are those read or being read, in the targets' order; left is how
	// many are, and cancel gives them up.
	devices []*readOf[T]
	left    int
	cancel  context.CancelFunc
	// only is the device shown alone, "" for all of them.
	only  string
	chips map[string]*widget.Clickable
	// changed says that what was read did, and round which reading is the last.
	changed, round int
}

// readOf is what a device gave, and where its reading is.
type readOf[T any] struct {
	device  string
	reading bool
	// count is how many rows are read so far.
	count int
	table *T
	// failed is why the last reading did not end, stopped that it was given up.
	failed  string
	stopped bool
	at      time.Time
}

// reader reads one device: what it gave before it failed comes back too.
type reader[T any] func(ctx context.Context, device string, said func(read int)) (*T, error)

func (p *reads[T]) ensure() bool {
	if p.init {
		return false
	}
	p.init = true
	p.pick.every = true
	p.chips = map[string]*widget.Clickable{}
	return true
}

// update is what was pressed. rows is how many a table has.
func (p *reads[T]) update(gtx C, u *ui, book *app.TargetBook, read reader[T], rows func(*T) int) {
	p.book = book
	p.targets, p.labels = u.askable(book)
	if open, changed := u.opensOn(p.targets, &p.isolated); changed && p.left == 0 {
		p.pick.only(open)
	}
	p.pick.read(gtx, book, p.targets, p.left > 0)
	if p.run.Clicked(gtx) {
		if p.left > 0 {
			p.cancel()
		} else if chosen := p.pick.list(p.targets); len(chosen) > 0 {
			p.devices, p.only = p.among(chosen), ""
			p.start(u, p.devices, read, rows)
		}
	}
	if p.again.Clicked(gtx) && p.left == 0 {
		p.start(u, p.shown(), read, rows)
	}
	for _, d := range p.devices {
		if clickOf(p.chips, d.device).Clicked(gtx) {
			if p.only == d.device {
				p.only = ""
			} else {
				p.only = d.device
			}
		}
	}
}

// among are the devices to read: what one read before said stays on screen until
// it answers again.
func (p *reads[T]) among(chosen []string) []*readOf[T] {
	out := make([]*readOf[T], len(chosen))
	for i, device := range chosen {
		if at := slices.IndexFunc(p.devices, func(d *readOf[T]) bool { return d.device == device }); at >= 0 {
			out[i] = p.devices[at]
		} else {
			out[i] = &readOf[T]{device: device}
		}
	}
	return out
}

// shown are the devices whose rows are on screen.
func (p *reads[T]) shown() []*readOf[T] {
	if p.only == "" {
		return p.devices
	}
	var out []*readOf[T]
	for _, d := range p.devices {
		if d.device == p.only {
			out = append(out, d)
		}
	}
	return out
}

// start reads the devices given, a few at once. Given up, each keeps what it had
// said.
func (p *reads[T]) start(u *ui, devices []*readOf[T], read reader[T], rows func(*T) int) {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.left = cancel, len(devices)
	p.changed++
	p.round++
	round := p.round
	slots := make(chan struct{}, readsAtOnce)
	for _, d := range devices {
		d.reading, d.count, d.failed, d.stopped = true, 0, "", false
		device := d.device
		go func() {
			var t *T
			var err error
			select {
			case slots <- struct{}{}:
				t, err = read(ctx, device, func(read int) {
					u.m.post(func() {
						if p.round == round {
							d.count = read
						}
					})
				})
				<-slots
			case <-ctx.Done():
				err = ctx.Err()
			}
			at, stopped := time.Now(), ctx.Err() != nil
			u.m.post(func() {
				if p.round != round {
					return // others were asked for since
				}
				d.reading, d.stopped = false, stopped && err != nil
				if err != nil && !d.stopped {
					d.failed = u.reason(err)
				}
				// What was read before it failed is worth more than nothing, and
				// less than the whole of what was read before.
				if t != nil && (err == nil || rows(t) > 0 && d.table == nil) {
					d.table, d.at = t, at
				}
				p.changed++
				if p.left--; p.left == 0 {
					cancel()
				}
			})
		}()
	}
}

// counted is how many rows those being read gave so far.
func (p *reads[T]) counted() int {
	n := 0
	for _, d := range p.devices {
		if d.reading {
			n += d.count
		}
	}
	return n
}

// setup is the card the devices are chosen on: title over them, action on the
// button, and progress beside it while they are read.
func (p *reads[T]) setup(gtx C, u *ui, title, action, progress string) D {
	th, tr := u.th, u.tr
	run := th.Button(&p.run, kit.Primary, action).WithIcon("play").Off(len(p.pick.list(p.targets)) == 0)
	if p.left > 0 {
		run = th.Button(&p.run, kit.Secondary, tr.T("common.stop")).WithIcon("square")
	}
	return th.Card(gtx, 14, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return u.inlineTop(gtx, title, 4, func(gtx C) D {
					return u.targetPickView(gtx, &p.pick, p.book, p.targets, p.labels)
				})
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				return kit.Flow(gtx, 12, run.Layout, func(gtx C) D {
					if p.left == 0 {
						return D{}
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 14, th.C.Muted) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Label(13, th.C.Muted, progress).Layout),
					)
				})
			}),
		)
	})
}

// nothingRead is the page before any device was read.
func (u *ui) nothingRead(gtx C, title, hint string) D {
	th := u.th
	return th.Card(gtx, 28, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Label(14, th.C.TextLight, title).Wrapped(2).Layout),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(th.Label(12, th.C.Muted, hint).Wrapped(3).Layout),
		)
	})
}

// chipsView is a chip a device read: what it gave, or that it gave nothing, and
// only its own rows when it is pressed. said is a table in a few words, whether
// it is whole, and whether it has anything.
func (p *reads[T]) chipsView(gtx C, u *ui, said func(*T) (words string, whole, any bool)) D {
	th := u.th
	c := th.C
	chips := make([]func(C) D, len(p.devices))
	for i, d := range p.devices {
		chips[i] = func(gtx C) D {
			name, col := "circle-check", c.Good
			label := u.anon.shownTarget(p.labels, d.device)
			whole, some := true, true
			if d.table != nil {
				var words string
				words, whole, some = said(d.table)
				label += " · " + words
			}
			switch {
			case d.reading:
				name, col = "loader-circle", c.Muted
			case d.failed != "" && d.table == nil:
				name, col = "circle-x", c.Bad
			case d.failed != "" || d.stopped || !whole:
				name, col = "triangle-alert", c.Warn
			case !some:
				name, col = "circle-dot", c.Muted
			}
			return u.chip(gtx, clickOf(p.chips, d.device), label, p.only == d.device, c.Accent, false, func(gtx C) D {
				return icon.Layout(gtx, name, 12, col)
			})
		}
	}
	return kit.Flow(gtx, 6, chips...)
}

// maxNamed is how many devices a note names, and how many of those that failed
// say why.
const maxNamed = 5

// failures say why the devices shown could not be read.
func (p *reads[T]) failures(u *ui) []layout.Widget {
	var out []layout.Widget
	n := 0
	for _, d := range p.shown() {
		if d.reading || d.failed == "" {
			continue
		}
		if n++; n <= maxNamed {
			out = append(out, u.note(u.anon.shownTarget(p.labels, d.device)+": "+u.anon.shownText(d.failed), true))
		}
	}
	if more := n - maxNamed; more > 0 {
		out = append(out, u.note(u.tr.T("native.routes.failed", "count", more), true))
	}
	return out
}

// deviceNames are devices as a note lists them.
func (u *ui) deviceNames(labels map[string]string, devices []string) string {
	names := make([]string, 0, maxNamed+1)
	for i, d := range devices {
		if i == maxNamed {
			names = append(names, u.tr.T("native.sheet.others", "count", len(devices)-maxNamed))
			break
		}
		names = append(names, u.anon.shownTarget(labels, d))
	}
	return strings.Join(names, ", ")
}
