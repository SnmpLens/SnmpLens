package native

import (
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
)

// What proves who somebody is, beside their password: their second factors and the computers
// they come from, each person's own in the page of the connection, and everybody's for an
// administrator in the account they open.

// ownSecurity is that of whoever is here.
type ownSecurity struct {
	reading, read bool
	readAt        time.Time
	failed        string
	me            accounts.Account
	add, codes    widget.Clickable
	removes       map[string]*widget.Clickable
	forgets       map[string]*widget.Clickable
	busy          bool
	// asked is a factor being added, and then the codes that come with the first one.
	asked   askedForm
	refused error
	stop    widget.Clickable
	lock    widget.Clickable
}

func (u *ui) readOwn(now time.Time) {
	f := &u.settings.server
	o := &f.mine
	o.reading, o.readAt = true, now
	gen, src := f.gen, u.app
	go func() {
		me, err := src.Own()
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			if o.reading = false; err != nil {
				o.failed = sentence(u.reason(err))
				return
			}
			o.read, o.failed, o.me = true, "", me
			keepClicks(&o.removes, me.Factors, func(x accounts.Factor) string { return x.ID })
			keepClicks(&o.forgets, me.Computers, func(c accounts.Computer) string { return c.Key })
		})
	}()
}

// keepClicks has a button for each of a list, those there were staying the same.
func keepClicks[T any](of *map[string]*widget.Clickable, list []T, key func(T) string) {
	was := *of
	*of = make(map[string]*widget.Clickable, len(list))
	for _, x := range list {
		k := key(x)
		if (*of)[k] = was[k]; (*of)[k] == nil {
			(*of)[k] = &widget.Clickable{}
		}
	}
}

// mineDo does something to what is theirs, and reads it again.
func (u *ui) mineDo(do func(src windowSource) error, then func()) {
	f := &u.settings.server
	o := &f.mine
	if o.busy {
		return
	}
	o.busy, o.failed, o.refused = true, "", nil
	gen, src := f.gen, u.app
	u.surely(func() error { return do(src) }, func(err error) {
		if f.gen != gen {
			return
		}
		o.busy, o.readAt = false, time.Time{}
		if err == nil {
			if then != nil {
				then()
			}
			return
		}
		if o.asked.ask != nil {
			o.refused = err
			o.asked.code.SetText("")
			return
		}
		o.failed = sentence(u.reason(err))
	})
}

func (u *ui) updateOwnSecurity(gtx C) {
	o := &u.settings.server.mine
	if !o.reading && o.readAt.IsZero() && !u.away() {
		u.readOwn(gtx.Now)
	}
	if o.lock.Clicked(gtx) {
		u.lockNow()
		return
	}
	if o.add.Clicked(gtx) {
		var ask team.Ask
		u.mineDo(func(src windowSource) (err error) { ask, err = src.OwnFactor(); return err }, func() { o.asked.asks(&ask) })
	}
	if o.codes.Clicked(gtx) {
		var list []string
		u.mineDo(func(src windowSource) (err error) { list, err = src.OwnRecovery(); return err },
			func() { o.asked.asks(&team.Ask{For: team.AsksKept, Codes: list}) })
	}
	if o.stop.Clicked(gtx) {
		o.asked.asks(nil)
		o.refused = nil
	}
	for _, x := range o.me.Factors {
		if o.removes[x.ID].Clicked(gtx) {
			u.mineDo(func(src windowSource) error { return src.OwnFactorRemove(x.ID) }, nil)
		}
	}
	for _, c := range o.me.Computers {
		if o.forgets[c.Key].Clicked(gtx) {
			u.mineDo(func(src windowSource) error { return src.OwnForget(c.Key) }, nil)
		}
	}
	a, ok := u.askedAnswer(gtx, &o.asked, u.team.now.Name)
	switch {
	case !ok:
	case o.asked.ask.For == team.AsksKept:
		o.asked.asks(nil)
	default:
		var list []string
		secret := o.asked.ask.Secret
		u.mineDo(func(src windowSource) (err error) { list, err = src.OwnFactorAdd(secret, a); return err }, func() {
			var next *team.Ask
			if len(list) > 0 {
				next = &team.Ask{For: team.AsksKept, Codes: list}
			}
			o.asked.asks(next)
		})
	}
}

func (u *ui) ownSecurityView(gtx C) D {
	f := &u.settings.server
	o := &f.mine
	th, tr := u.th, u.tr
	if o.asked.ask != nil {
		return u.block(gtx, u.askedTitle(o.asked.ask), "", func(gtx C) D {
			return u.askedFields(gtx, &o.asked, u.team.now.Name, o.refused, o.busy)
		}, func(gtx C) D {
			buttons := []func(C) D{u.askedButton(&o.asked).Off(o.busy || !o.asked.whole()).Layout}
			if o.asked.ask.For != team.AsksKept {
				buttons = append([]func(C) D{th.Button(&o.stop, kit.Secondary, tr.T("common.cancel")).Layout}, buttons...)
			}
			return kit.Flow(gtx, 10, buttons...)
		})
	}
	off := o.busy || u.away()
	hint := tr.T("native.server.secondHint")
	if f.signInRules().Second.Has(o.me) {
		hint = tr.T("native.server.secondNeeded")
	}
	rows := []layout.Widget{}
	for _, x := range o.me.Factors {
		rows = append(rows, u.kept("key-round", u.factorName(x), u.madeAndSeen(x.Made, x.Seen), o.removes[x.ID], off))
	}
	buttons := []func(C) D{th.Button(&o.add, kit.Secondary, tr.T("native.server.addSecond")).WithIcon("plus").Smaller().Off(off).Layout}
	if len(o.me.Factors) > 0 {
		left := th.C.Muted
		if o.me.Recovery < 3 {
			left = th.C.Warn
		}
		rows = append(rows, th.Label(12, left, tr.T("native.server.recoveryLeft", "count", o.me.Recovery)).Wrapped(3).Layout)
		buttons = append(buttons, th.Button(&o.codes, kit.Tertiary, tr.T("native.server.recoveryNew")).Smaller().Off(off).Layout)
	}
	rows = append(rows, func(gtx C) D { return kit.Flow(gtx, 10, buttons...) }, u.problemLine(problem{text: o.failed, bad: true}))
	computers := []layout.Widget{}
	for _, c := range o.me.Computers {
		computers = append(computers, u.computerRow(c, o.forgets[c.Key], off))
	}
	lockHint := tr.T("native.server.lockHint")
	if n := u.team.idle.minutes; n > 0 {
		lockHint = tr.T("native.server.lockIdle", "count", n)
	}
	return u.rows(gtx, 24,
		func(gtx C) D { return u.block(gtx, tr.T("native.server.second"), hint, rows...) },
		func(gtx C) D {
			if len(computers) == 0 {
				return D{}
			}
			return u.block(gtx, tr.T("native.server.computers"), tr.T("native.server.computersHint"), computers...)
		},
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.lock"), lockHint, func(gtx C) D {
				return kit.Flow(gtx, 10, th.Button(&o.lock, kit.Secondary, tr.T("native.server.lockNow")).Smaller().Layout)
			})
		})
}

// kept is a thing somebody has, when it was made and used, and the way to take it away: nil
// for none.
func (u *ui) kept(glyph, name, when string, remove *widget.Clickable, off bool) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return th.Card(gtx, 8, func(gtx C) D {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 16, th.C.TextLight) }),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return u.rows(gtx, 2, th.Label(13, th.C.Text, name).Medium().Layout, th.Label(12, th.C.Muted, when).Wrapped(2).Layout)
				}),
			}
			if remove != nil {
				children = append(children, layout.Rigid(th.IconButton(remove, "trash-2").Off(off).Layout))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		})
	}
}

func (u *ui) factorName(f accounts.Factor) string {
	if f.Kind == accounts.ByKey {
		return cmpOr(f.Name, u.tr.T("native.server.securityKey"))
	}
	return cmpOr(f.Name, u.tr.T("native.server.codeApp"))
}

func (u *ui) madeAndSeen(made, seen time.Time) string {
	return u.tr.T("native.server.madeAndSeen", "made", made.Local().Format("02/01/2006"), "seen", seen.Local().Format("02/01/2006 15:04"))
}

func (u *ui) computerRow(c accounts.Computer, forget *widget.Clickable, off bool) layout.Widget {
	name := cmpOr(u.anon.shownHost(c.Name), u.anon.shownAddr(c.Place))
	when := u.madeAndSeen(c.Made, c.Seen)
	if c.Place != "" {
		when += " · " + u.anon.shownAddr(c.Place)
	}
	if c.Key == u.team.now.Computer {
		name += " · " + u.tr.T("native.server.thisComputer")
	}
	return u.kept("monitor", name, when, forget, off)
}

// --- Of somebody else's account ---

// accountSecurity is what proves who they are, in the account an administrator opened.
type accountSecurity struct {
	unlock, unfactor, invite, copy widget.Clickable
	forgets                        map[string]*widget.Clickable
	// code is what lets one more computer in, until then.
	code   string
	until  time.Time
	busy   bool
	failed string
}

// theirsDo does something at once to the account that is open, and reads the accounts again.
func (u *ui) theirsDo(e *accountEditor, do func(src windowSource) error, then func()) {
	f := &u.settings.server
	x := &e.security
	if x.busy {
		return
	}
	x.busy, x.failed = true, ""
	gen, src := f.gen, u.app
	u.surely(func() error { return do(src) }, func(err error) {
		if f.gen != gen {
			return
		}
		f.people.readAt = time.Time{}
		if x.busy = false; err != nil {
			x.failed = sentence(u.reason(err))
		} else if then != nil {
			then()
		}
	})
}

// inviteFor makes the code that lets one more of their computers in.
func (u *ui) inviteFor(e *accountEditor) {
	name := e.was.Name
	var i team.Invite
	u.theirsDo(e, func(src windowSource) (err error) { i, err = src.AccountInvite(name); return err }, func() { e.security.code, e.security.until = i.Code, i.Until })
}

func (u *ui) updateAccountSecurity(gtx C, e *accountEditor) {
	x := &e.security
	name := e.was.Name
	if x.copy.Clicked(gtx) {
		u.copyAs(gtx, x.code, u.tr.T("native.team.invite"))
	}
	if x.unlock.Clicked(gtx) {
		u.theirsDo(e, func(src windowSource) error { return src.AccountUnlock(name) }, func() { e.was.Locks = nil })
	}
	if x.unfactor.Clicked(gtx) {
		u.theirsDo(e, func(src windowSource) error { return src.AccountUnfactor(name) }, func() { e.was.Factors, e.was.Recovery = nil, 0 })
	}
	if x.invite.Clicked(gtx) {
		u.inviteFor(e)
	}
	for i, c := range e.was.Computers {
		if x.forgets[c.Key].Clicked(gtx) {
			u.theirsDo(e, func(src windowSource) error { return src.AccountForget(name, c.Key) }, func() {
				e.was.Computers = append(append([]accounts.Computer(nil), e.was.Computers[:i]...), e.was.Computers[i+1:]...)
			})
		}
	}
}

func (u *ui) accountSecurityView(gtx C, e *accountEditor) D {
	x := &e.security
	th, tr := u.th, u.tr
	rules := u.settings.server.signInRules()
	off := x.busy || u.away()
	var rows []layout.Widget
	if len(e.was.Locked(rules, time.Now())) > 0 {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, th.C.Bad, tr.T("native.server.isLocked")).Wrapped(3).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&x.unlock, kit.Secondary, tr.T("native.server.unlock")).Smaller().Off(off).Layout))
		})
	}
	second := tr.T("native.server.hasNoSecond")
	if e.was.Source == accounts.FromProvider {
		second = tr.T("native.server.provider.hasNoSecond")
	}
	if n := len(e.was.Factors); n > 0 {
		names := make([]string, n)
		for i, f := range e.was.Factors {
			names[i] = u.factorName(f)
		}
		second = tr.T("native.server.hasSecond", "names", strings.Join(names, ", "), "count", e.was.Recovery)
	}
	rows = append(rows, func(gtx C) D {
		children := []layout.FlexChild{layout.Flexed(1, th.Label(13, th.C.TextLight, second).Wrapped(3).Layout)}
		if len(e.was.Factors) > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&x.unfactor, kit.Secondary, tr.T("native.server.unfactor")).Smaller().Off(off).Layout))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	})
	if rules.Known {
		rows = append(rows, func(gtx C) D {
			return kit.Flow(gtx, 10, th.Button(&x.invite, kit.Secondary, tr.T("native.server.invite")).WithIcon("plus").Smaller().Off(off).Layout)
		})
		if x.code != "" {
			rows = append(rows, u.toCopy(&x.copy, x.code), u.sub(tr.T("native.server.inviteHint", "time", x.until.Local().Format("02/01/2006 15:04"))))
		}
	}
	for _, c := range e.was.Computers {
		rows = append(rows, u.computerRow(c, x.forgets[c.Key], off))
	}
	rows = append(rows, u.problemLine(problem{text: x.failed, bad: true}))
	return u.labelled(gtx, tr.T("native.server.comingIn"), func(gtx C) D { return u.rows(gtx, 8, rows...) })
}

// tellInvite opens an account that was just made, with the code its owner needs beside their
// password.
func (u *ui) tellInvite(name string, r accounts.Rights) {
	u.editAccount(accounts.Account{Name: name, Role: r.Role, Writes: r.Writes, Mibs: r.Mibs, Agent: r.Agent, Groups: r.Groups, Disabled: r.Disabled}, false)
	u.inviteFor(u.settings.server.people.edit)
}
