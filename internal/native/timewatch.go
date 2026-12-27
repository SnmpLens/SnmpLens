package native

import (
	"image/color"
	"slices"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/timewatch"
)

// The time servers the supervision asks by itself, in two places: how it is set, under
// the servers in the settings, and how it stands, over the clocks of the Network tab.

// ---- settings ----

// timeWatchForm is what the settings say of it.
type timeWatchForm struct {
	on          widget.Bool
	every, most kit.Select
	// everies and mosts are what may be chosen, in minutes and in seconds: the usual ones,
	// and the one kept when it is another.
	everies, mosts []int
}

func (t *timeWatchForm) load(w app.TimeWatch) {
	choices := func(usual []int, kept int) ([]int, kit.Select) {
		all := slices.Clone(usual)
		if !slices.Contains(all, kept) {
			all = append(all, kept)
			slices.Sort(all)
		}
		return all, kit.Select{Selected: slices.Index(all, kept)}
	}
	t.on.Value = w.On
	t.everies, t.every = choices([]int{1, 5, 15, 60}, w.Every)
	t.mosts, t.most = choices([]int{1, 5, 30, 60, 300}, w.Most)
}

// read is what the form says, or loaded where nothing was put in it.
func (t *timeWatchForm) read(loaded app.TimeWatch) app.TimeWatch {
	if len(t.everies) == 0 {
		return loaded
	}
	return app.TimeWatch{On: t.on.Value, Every: t.everies[t.every.Selected], Most: t.mosts[t.most.Selected]}
}

// timeWatchSection is under the time servers, which are what it asks.
func (u *ui) timeWatchSection(gtx C) D {
	g := &u.settings.general
	t := &g.watch
	th, tr := u.th, u.tr
	theirs := !u.may(accounts.Admin)
	parts := []layout.FlexChild{layout.Rigid(th.Checkbox(&t.on, tr.T("native.settings.timeWatch")).Off(theirs).Layout)}
	if t.on.Value {
		in := func(w layout.Widget) layout.FlexChild {
			return layout.Rigid(func(gtx C) D { return layout.Inset{Left: 28, Top: 8}.Layout(gtx, w) })
		}
		written := func(n []int, one time.Duration) []string {
			out := make([]string, len(n))
			for i, n := range n {
				out[i] = roundText(time.Duration(n) * one)
			}
			return out
		}
		choice := func(label string, s *kit.Select, options []string) func(C) D {
			return func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(13, th.C.TextLight, label).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Select(s, options...).Wide(96).Off(theirs).Layout))
			}
		}
		parts = append(parts, in(func(gtx C) D {
			return kit.Flow(gtx, 16,
				choice(tr.T("native.settings.timeEvery"), &t.every, written(t.everies, time.Minute)),
				choice(tr.T("native.settings.timeMost"), &t.most, written(t.mosts, time.Second)))
		}))
		if len((app.References{Time: g.refTime.Text()}).TimeServers()) == 0 {
			parts = append(parts, in(u.note(tr.T("native.settings.timeWatchNone"), true)))
		}
		hint := tr.T("native.settings.timeWatchHint")
		if u.team.now.Joined {
			hint = tr.T("native.settings.timeWatchHintServer")
		}
		parts = append(parts, in(th.Label(12, th.C.Muted, hint).Wrapped(6).Layout))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// roundText is a length somebody chose: 30 s, 5 min, 1 h.
func roundText(d time.Duration) string {
	for _, u := range []struct {
		of   time.Duration
		name string
	}{{time.Hour, "h"}, {time.Minute, "min"}} {
		if d >= u.of && d%u.of == 0 {
			return strconv.Itoa(int(d/u.of)) + " " + u.name
		}
	}
	return strconv.Itoa(int(d/time.Second)) + " s"
}

// ---- how it stands ----

// timeWatchView is the strip over the clocks: how far the clock that dates the events is,
// and each server it is compared with. Where nothing is watched it offers to, until there
// are clocks to look at.
func (u *ui) timeWatchView(gtx C) D {
	p := &u.network.clocks
	s := &u.network.watch
	th, tr := u.th, u.tr
	joined := u.team.now.Joined
	if !s.On() && (len(p.devices) > 0 || !u.may(accounts.Admin)) {
		return D{}
	}
	now := gtx.Now
	name := tr.T("native.clocks.watchHere")
	if joined {
		name = tr.T("native.clocks.watchServer")
	}
	state, col := u.clockStands(s, now)
	line := func(gtx C) D {
		first := []layout.FlexChild{
			layout.Rigid(th.Label(13, th.C.Text, name).Medium().Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, th.Label(13, col, state).Wrapped(3).Layout),
		}
		if u.may(accounts.Admin) {
			words := tr.T("native.clocks.watchSettings")
			if !s.On() {
				words = tr.T("native.clocks.watchSet")
			}
			first = append(first, layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(th.Button(&p.watchSet, kit.Tertiary, words).WithIcon("settings").Smaller().Layout))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, first...)
	}
	card := func(gtx C) D {
		if !s.On() {
			return line(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(line),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				var each []func(C) D
				for i := range s.Watched {
					each = append(each, func(gtx C) D { return u.timeServerStands(gtx, s, &s.Watched[i], now) })
				}
				if !s.At.IsZero() && !s.Stale(now) {
					each = append(each, th.Label(12, th.C.Muted, tr.T("native.clocks.watchedAt",
						"time", whenShort(s.At.Format(time.RFC3339Nano), now), "every", roundText(s.Every))).Layout)
				}
				return kit.Flow(gtx, 18, each...)
			}),
		)
	}
	return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D { return th.Card(gtx, 10, card) })
}

// aheadText is how far a server is ahead of the clock, or behind it.
func aheadText(d time.Duration) string {
	switch {
	case d.Abs() < time.Millisecond:
		return aboutText(d)
	case d < 0:
		return "-" + aboutText(d)
	}
	return "+" + aboutText(d)
}

// aboutText is a difference as far as anybody minds it.
func aboutText(d time.Duration) string {
	switch d = d.Abs(); {
	case d < time.Millisecond:
		return "< 1 ms"
	case d < time.Second:
		return strconv.Itoa(int(d.Milliseconds())) + " ms"
	case d < time.Minute:
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
	}
	return lengthText(d)
}

// clockStands is what is known of the clock, and the colour it is said in.
func (u *ui) clockStands(s *timewatch.State, now time.Time) (string, color.NRGBA) {
	th, tr := u.th, u.tr
	switch {
	case !s.On():
		return tr.T("native.clocks.watchOff"), th.C.TextLight
	case s.At.IsZero():
		return tr.T("native.clocks.watchSoon"), th.C.TextLight
	case s.Stale(now):
		return tr.T("native.clocks.watchStale", "time", whenShort(s.At.Format(time.RFC3339Nano), now)), th.C.Warn
	case s.By == "":
		return tr.T("native.clocks.watchNone"), th.C.Warn
	}
	said := []any{"server", u.dnsText(s.By), "time", aboutText(s.Offset)}
	switch {
	case s.Clock.Rounds == 0:
		return tr.T("native.clocks.watchRight", said...), th.C.Good
	case s.Offset < 0:
		return tr.T("native.clocks.watchAhead", said...), th.C.Bad
	}
	return tr.T("native.clocks.watchBehind", said...), th.C.Bad
}

// timeServerStands is one of the servers: a dot, its name and what is of it.
func (u *ui) timeServerStands(gtx C, s *timewatch.State, w *timewatch.Server, now time.Time) D {
	th := u.th
	col, state := th.C.Muted, ""
	switch {
	case s.At.IsZero() || s.Stale(now): // nothing is known of now
	case w.Rounds == 0:
		col, state = th.C.Good, aheadText(w.Offset)
	default:
		col = th.C.Warn
		state = u.whyNoTime(w, now)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.dotIn(gtx, col) }),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(th.Code(12, th.C.Text, u.dnsText(w.Name)).Layout),
		layout.Rigid(func(gtx C) D {
			if state == "" {
				return D{}
			}
			return layout.Inset{Left: 6}.Layout(gtx, th.Label(12, th.C.TextLight, state).Layout)
		}),
	)
}

// whyNoTime is why a server is no use, and since when once somebody was told of it.
func (u *ui) whyNoTime(w *timewatch.Server, now time.Time) string {
	tr := u.tr
	switch w.Why {
	case timewatch.Unset:
		return tr.T("native.clocks.serverUnset")
	case timewatch.Unknown:
		return tr.T("native.clocks.serverUnknown")
	case timewatch.Kiss:
		return tr.T("native.clocks.serverKiss")
	case timewatch.Astray:
		return tr.T("native.clocks.serverAstray", "offset", aheadText(w.Offset))
	}
	if w.Told() {
		return tr.T("native.clocks.serverSince", "time", whenShort(w.Since.Format(time.RFC3339Nano), now))
	}
	return tr.T("native.clocks.serverSilent")
}
