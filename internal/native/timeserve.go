package native

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ntp"
)

// This computer answering as a time server, to try clients on it: a part of the simulator,
// under its devices (design/ntp.md). It goes on when the simulator is closed, and ends with
// the window.

// What it is made to answer, in the order they are offered.
const (
	serveWell = iota
	serveNotSet
	serveAhead
	serveRate
	serveDeny
	serveLose
	serveKinds
)

// serveListed is how many of those who ask are listed: the last to have asked.
const serveListed = 20

type timeServe struct {
	init        bool
	port, ahead widget.Editor
	everywhere  widget.Bool
	as          kit.Select
	key         timeKey
	start, stop widget.Clickable
	service     *ntp.Service
	failed      string
	// with is what it answers with now, by the form.
	with    string
	read    time.Time
	clients []ntp.Client
	asked   int
	refused int
}

func (l *timeServe) ensure() {
	if l.init {
		return
	}
	l.init = true
	for _, ed := range []*widget.Editor{&l.port, &l.ahead} {
		ed.SingleLine, ed.Submit = true, true
	}
	l.key.ensure()
	l.port.SetText("10123") // 123 takes rights on Linux, and is Windows's own clock's
	l.ahead.SetText("60")
}

// serving is what the form has this computer answer.
func (u *ui) serving() (ntp.Serving, bool) {
	l := &u.timeServe
	port, ok := u.numberTyped(&l.port, -1, 1, 65535)
	if !ok {
		return ntp.Serving{}, false
	}
	key, ok := u.keyTyped(&l.key)
	if !ok {
		return ntp.Serving{}, false
	}
	w := ntp.Serving{Port: port, Everywhere: l.everywhere.Value, Key: key}
	switch l.as.Selected {
	case serveNotSet:
		w.NotSet = true
	case serveAhead:
		seconds, ok := u.numberTyped(&l.ahead, -1, -366*86400, 366*86400)
		if !ok {
			return ntp.Serving{}, false
		}
		w.Ahead = time.Duration(seconds) * time.Second
	case serveRate:
		w.Kiss = "RATE"
	case serveDeny:
		w.Kiss = "DENY"
	case serveLose:
		w.Lose = 50
	}
	return w, true
}

// form is what the answers depend on, to know when they are to change.
func (l *timeServe) form() string {
	return strings.Join([]string{strconv.Itoa(l.as.Selected), l.ahead.Text(), strconv.Itoa(l.key.kind.Selected), l.key.id.Text(), l.key.secret.Text()}, "\x00")
}

func (u *ui) serveUpdate(gtx C) {
	l := &u.timeServe
	l.ensure()
	entered := submitted(gtx, &l.port, &l.ahead, &l.key.id, &l.key.secret)
	keyed, picked := l.key.update(gtx), l.as.Update(gtx, serveKinds)
	switch {
	case l.stop.Clicked(gtx):
		u.stopServingTime()
	case l.service == nil && (l.start.Clicked(gtx) || entered):
		u.serveTime()
	case l.service != nil && (picked || keyed || entered) && l.with != l.form():
		// What it answers follows the form, without those who ask having to begin again. A
		// kind of key just picked has no secret yet: it waits for it.
		if keyed && !entered && l.key.kind.Selected > 0 && l.key.secret.Len() == 0 {
			break
		}
		if w, ok := u.serving(); ok {
			if err := l.service.Change(w); err != nil {
				u.failed(err)
			}
			l.with = l.form()
		}
	}
	if l.service != nil {
		if gtx.Now.Sub(l.read) >= time.Second/2 {
			l.read = gtx.Now
			l.clients, l.asked, l.refused = l.service.Clients()
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
	}
}

func (u *ui) serveTime() {
	l := &u.timeServe
	w, ok := u.serving()
	if !ok {
		return
	}
	s, err := ntp.Serve(context.Background(), w)
	if err != nil {
		l.failed = err.Error()
		if w.Port < 1024 && runtime.GOOS != "windows" {
			l.failed += "\n" + u.tr.T("native.time.listenRights")
		}
		return
	}
	l.failed, l.service, l.with, l.read = "", s, l.form(), time.Time{}
}

// stopServingTime ends it, with the window at the latest.
func (u *ui) stopServingTime() {
	l := &u.timeServe
	if l.service == nil {
		return
	}
	l.clients, l.asked, l.refused = l.service.Clients()
	l.service.Close()
	l.service = nil
}

// serveView is its part of the simulator.
func (u *ui) serveView(gtx C) D {
	l := &u.timeServe
	th, tr := u.th, u.tr
	on := l.service != nil
	var fields []func(C) D
	if !on { // neither changes under those who ask
		fields = append(fields, u.toolFieldWide(tr.T("native.tool.portLabel"), &l.port, "123", 80), th.Checkbox(&l.everywhere, tr.T("native.time.everywhere")).Layout)
	}
	fields = append(fields, u.toolSelect(tr.T("native.time.answersLabel"), &l.as, 230, tr.T("native.time.asWell"), tr.T("native.time.asNotSet"),
		tr.T("native.time.asAhead"), tr.T("native.time.asRate"), tr.T("native.time.asDeny"), tr.T("native.time.asLose")))
	if l.as.Selected == serveAhead {
		fields = append(fields, u.toolFieldWide(tr.T("native.time.aheadLabel"), &l.ahead, "60", 90))
	}
	fields = append(fields, u.keyFields(&l.key)...)
	if on {
		fields = append(fields, th.Button(&l.stop, kit.Secondary, tr.T("common.stop")).WithIcon("square").Smaller().Layout)
	} else {
		fields = append(fields, th.Button(&l.start, kit.Secondary, tr.T("native.time.listenStart")).WithIcon("play").Smaller().Layout)
	}
	rows := []layout.Widget{u.categoryTitle("timer", tr.T("native.time.listen")), u.sub(tr.T("native.time.listenHint")),
		func(gtx C) D { return kit.Flow(gtx, 12, fields...) }}
	switch {
	case l.failed != "":
		rows = append(rows, th.Label(13, th.C.Bad, tr.T("native.time.listenFailed", "error", l.failed)).Wrapped(5).Layout)
	case on || l.asked+l.refused > 0:
		state := tr.T("native.time.listenStopped")
		if on {
			state = tr.T("native.time.listening", "address", l.service.Addr().String())
		}
		rows = append(rows, u.stateDot(state, on), th.Label(13, th.C.TextLight, tr.T("native.time.askedBy", "count", counted(l.asked, tr.Locale()), "clients", len(l.clients))).Layout)
		if l.refused > 0 {
			rows = append(rows, th.Label(13, th.C.Warn, tr.T("native.time.turnedAway", "count", counted(l.refused, tr.Locale()))).Wrapped(2).Layout)
		}
		if len(l.clients) > 0 {
			rows = append(rows, func(gtx C) D { return u.sectionGrid(gtx, u.serveClients()) })
		}
	}
	return u.rows(gtx, 8, rows...)
}

// serveClients are those who asked last.
func (u *ui) serveClients() toolSection {
	l, tr := &u.timeServe, u.tr
	s := toolSection{weights: []float32{2, 1, 1.4, 1, 1.4, 1},
		head: []string{tr.T("native.time.client"), tr.T("native.time.version"), tr.T("native.time.key"), tr.T("native.time.clientAsked"), tr.T("native.time.every"), tr.T("native.time.last")}}
	for _, k := range l.clients[:min(len(l.clients), serveListed)] {
		key, every := "-", "-"
		switch {
		case k.Key != 0 && k.KeyGood:
			key = tr.T("native.time.clientKeyGood", "id", k.Key)
		case k.Key != 0:
			key = tr.T("native.time.clientKeyBad", "id", k.Key)
		}
		if k.Asked > 1 {
			every = lengthText(k.Last.Sub(k.First) / time.Duration(k.Asked-1))
		}
		s.rows = append(s.rows, []string{u.anon.shownText(k.Address), "NTPv" + strconv.Itoa(k.Version), key, counted(k.Asked, tr.Locale()), every, k.Last.Local().Format("15:04:05")})
	}
	return s
}
