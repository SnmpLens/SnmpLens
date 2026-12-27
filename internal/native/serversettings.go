package native

import (
	"context"
	"errors"
	"image"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/updater"
)

// The Server section (design/server.md): for a window that works on its own, the way to
// a server; for one that works on a server, which one, as whom, the way out, and for an
// administrator who comes there (accountsview.go). Each change is made when it is asked
// for, never by Save.

type serverForm struct {
	gen  int
	join joinForm

	// view is the page an administrator is on.
	view kit.Choice
	copy widget.Clickable

	leave, leaveYes, leaveNo widget.Clickable
	asking, leaving          bool
	leaveDlg                 kit.Dialog

	own  ownPassword
	mine ownSecurity

	// gives is what the server has for the windows, nil until it was read.
	gives      *team.Update
	copyUpdate widget.Clickable

	// rules are what coming in takes, nil until they were read.
	rules        *accounts.Rules
	readingRules bool
	signIn       rulesForm

	// What the administrators decide of the server itself.
	read, saving bool
	loaded       app.ServerSettings
	name         widget.Editor
	follow       widget.Bool
	saveName     widget.Clickable

	people    peopleForm
	directory directoryForm
	provider  providerForm
	activity  activityForm
}

// joinForm is how this window comes to a server.
type joinForm struct {
	filled                  bool
	address, name, password widget.Editor
	invite                  widget.Editor
	invited                 bool // the server asked for it
	keep                    widget.Bool
	connect, copy           widget.Clickable
	trust, back, get        widget.Clickable
	// busy is a coming in under way, which stop gives up.
	busy bool
	stop context.CancelFunc
	// untrusted is a certificate to compare, was the fingerprint there was before,
	// version two that do not go together, and failed what else it was refused for.
	untrusted *team.Untrusted
	was       string
	// asked is what the server asks for after the password, and refused why the last
	// answer was not one.
	asked   askedForm
	refused error
	version *team.VersionError
	// letGo ends the connection that is held for the update of this window.
	letGo  func()
	failed string
	// byBrowser is the way in by the provider of a company; browser says that they took it,
	// and another that they choose there whom they come in as.
	byBrowser        widget.Clickable
	browser, another bool
	// same is the certificate the person said is the server's, and sameAt the address
	// it was shown at: a password typed wrong does not ask about it again.
	same   *team.Untrusted
	sameAt string
}

// ownPassword is somebody changing theirs.
type ownPassword struct {
	open, tried, saving bool
	was, is, again      widget.Editor
	ask, save, cancel   widget.Clickable
	failed              string
}

const serverCommand = "snmplens server"

// again is the section as it opens, which gives up what it was doing.
func (f *serverForm) again() {
	f.join.giveUp()
	f.join.asked.key.drop()
	f.mine.asked.key.drop()
	f.mine.asked.browser.drop()
	f.provider.browser.drop()
	*f = serverForm{gen: f.gen + 1}
}

// escape steps back one thing, false when there is none.
func (f *serverForm) escape() bool {
	switch {
	case f.people.edit != nil:
		f.people.edit = nil
	case f.directory.edit != nil:
		f.directory.edit = nil
	case f.provider.edit != nil:
		f.provider.edit = nil
	case f.people.removing != "":
		f.people.removing = ""
	case f.asking:
		f.asking = false
	case f.own.open:
		f.own = ownPassword{}
	case f.mine.asked.ask != nil:
		if f.mine.asked.ask.For != team.AsksKept { // which are shown once
			f.mine.asked.asks(nil)
		}
	case f.join.untrusted != nil, f.join.version != nil, f.join.asked.ask != nil:
		f.join.stepBack()
	default:
		return false
	}
	return true
}

func (u *ui) updateServer(gtx C) {
	if !u.team.now.Joined {
		u.updateJoin(gtx)
		return
	}
	f := &u.settings.server
	f.view.Update(gtx)
	u.readSignInRules()
	if !u.may(accounts.Admin) {
		f.view.Selected = serverConnection // the role was taken back meanwhile
	}
	switch f.view.Selected {
	case serverPeople:
		u.updatePeople(gtx)
	case serverDirectory:
		u.updateDirectory(gtx)
	case serverProvider:
		u.updateProvider(gtx)
	case serverRules:
		u.updateRules(gtx)
	case serverActivity:
		u.updateActivity(gtx)
	default:
		u.updateConnection(gtx)
	}
}

// The pages of the section, in a window that works on a server.
const (
	serverConnection = iota
	serverPeople
	serverDirectory
	serverProvider
	serverRules
	serverActivity
)

// signInRules are what coming in to this server takes, as far as is known.
func (f *serverForm) signInRules() accounts.Rules {
	if f.rules == nil {
		return accounts.FirstRules
	}
	return *f.rules
}

func (u *ui) readSignInRules() {
	f := &u.settings.server
	if f.rules != nil || f.readingRules || u.away() {
		return
	}
	f.readingRules = true
	gen, src := f.gen, u.app
	go func() {
		r, err := src.SignInRules()
		u.m.post(func() {
			// One that could not be read is asked for again when the section opens: the server
			// holds a password to them whatever this window thinks.
			if f.gen == gen && err == nil {
				f.rules, f.readingRules = &r, false
			}
		})
	}()
}

func (u *ui) serverSection(gtx C) D {
	if !u.team.now.Joined {
		return u.joinSection(gtx)
	}
	f := &u.settings.server
	page := u.connectionPage
	switch f.view.Selected {
	case serverPeople:
		page = u.peoplePage
	case serverDirectory:
		page = u.directoryPage
	case serverProvider:
		page = u.providerPage
	case serverRules:
		page = u.rulesPage
	case serverActivity:
		page = u.activityPage
	}
	if !u.may(accounts.Admin) {
		return page(gtx)
	}
	tr := u.tr
	return u.rows(gtx, 20,
		u.th.Segmented(&f.view, tr.T("native.server.connection"), tr.T("native.server.accounts"), tr.T("native.server.directory.title"), tr.T("native.server.provider.tab"), tr.T("native.server.signInPage"), tr.T("native.server.record")).
			WithIcons("server", "key-round", "users", "globe", "shield-check", "history").Layout,
		page)
}

// --- Coming to a server ---

func (u *ui) updateJoin(gtx C) {
	f := &u.settings.server.join
	if !f.filled {
		f.filled = true
		last, _ := u.app.LastServer()
		single(&f.address, last.Address)
		single(&f.name, last.User)
		secret(&f.password, "")
		single(&f.invite, "")
		f.address.Submit, f.name.Submit, f.password.Submit, f.invite.Submit = true, true, true, true
		f.keep.Value = last.Keep || last.Address == ""
	}
	enter := submitted(gtx, &f.address, &f.name, &f.password, &f.invite)
	if (f.connect.Clicked(gtx) || enter) && f.whole() && !f.busy {
		f.browser = false
		u.joinServer(nil)
	}
	if another := f.asked.browser.another.Clicked(gtx); (f.byBrowser.Clicked(gtx) || another) && f.hasAddress() && !f.busy {
		f.asked.asks(nil)
		f.browser, f.another = true, another
		u.joinServer(nil)
	}
	if f.trust.Clicked(gtx) && f.untrusted != nil {
		u.joinServer(f.untrusted)
	}
	if f.back.Clicked(gtx) {
		f.stepBack()
	}
	if a, ok := u.askedAnswer(gtx, &f.asked, f.name.Text()); ok && !f.busy {
		u.joinBy(nil, a)
	}
	if f.get.Clicked(gtx) && f.version != nil {
		u.browse(releasePage(f.version.Server))
	}
	if f.copy.Clicked(gtx) {
		u.copyAs(gtx, serverCommand, u.tr.T("native.agent.command"))
	}
}

func (f *joinForm) hasAddress() bool { return strings.TrimSpace(f.address.Text()) != "" }

// whole says that there is enough to come in with.
func (f *joinForm) whole() bool {
	return f.hasAddress() && strings.TrimSpace(f.name.Text()) != "" && f.password.Len() > 0
}

// joinServer comes to the server and has SnmpLens start again on it. compared is the
// certificate a person just said to be the server's, nil when they were not asked.
func (u *ui) joinServer(compared *team.Untrusted) { u.joinBy(compared, team.Answer{}) }

// joinBy is joinServer by what the server asked for after the password.
func (u *ui) joinBy(compared *team.Untrusted, answer team.Answer) {
	s := &u.settings.server
	f := &s.join
	ctx, stop := context.WithCancel(context.Background())
	f.busy, f.stop = true, stop
	f.forget()
	f.failed, f.was = "", ""
	if last, ok := u.app.LastServer(); ok && last.Trust != nil {
		f.was = team.Fingerprint(last.Trust)
	}
	l := app.ServerLogin{Address: strings.TrimSpace(f.address.Text()), User: strings.TrimSpace(f.name.Text()), Password: f.password.Text(), Keep: f.keep.Value,
		Invite: strings.TrimSpace(f.invite.Text()), Answer: answer}
	if l.Browser, l.Another = f.browser, f.another; l.Browser {
		l.User = ""
	}
	if answer.Ticket != "" || l.Browser {
		l.Password = ""
	}
	if compared != nil {
		f.same, f.sameAt = compared, l.Address
	}
	if f.same != nil && f.sameAt == l.Address {
		if l.Trust, l.Trusted, f.was = f.same.Trust(), true, ""; l.Trust != nil {
			f.was = team.Fingerprint(l.Trust)
		}
	}
	gen, src := s.gen, u.app
	go func() {
		defer stop()
		err := src.JoinServer(ctx, l, u.refusal)
		if err == nil && ctx.Err() != nil {
			_ = src.LeaveServer(context.Background()) // it was given up meanwhile
			return
		}
		joined := err == nil
		if joined {
			err = src.InterfaceRestart()
		}
		u.m.post(func() {
			if s.gen != gen {
				return
			}
			if f.stop = nil; err == nil {
				return // the window is about to go
			}
			f.busy, f.invited = false, f.invited || asksInvite(err)
			if f.browser && answer.Ticket == "" {
				f.asked.asksBrowser(team.AskOf(err))
			} else {
				f.asked.asks(team.AskOf(err))
			}
			switch {
			case joined:
				f.failed = u.tr.T("settings.general.interfaceRestartFailed", "error", err.Error())
			case f.asked.ask != nil:
				f.refused = err
			case errors.As(err, &f.untrusted):
			case errors.As(err, &f.version):
				other := f.version
				f.letGo = func() {
					src.LetGo(other)
					u.upd.notOfThem()
				}
				u.upd.notOfThem()
				u.lookFor(func(online bool) updater.UpdateInfo { return src.FindUpdateOf(other, online) }, src.GeneralSettings().AutoCheckUpdates)
			default:
				f.failed = sentence(u.reason(err))
			}
		})
	}()
}

// stepBack is one step back, to the name and the password.
func (f *joinForm) stepBack() {
	f.forget()
	f.asked.asks(nil)
}

// forget leaves what the last try came to, and the connection that was held for it.
func (f *joinForm) forget() {
	if f.letGo != nil {
		f.letGo()
		f.letGo = nil
	}
	f.untrusted, f.version, f.refused = nil, nil, nil
}

// giveUp ends a coming in under way, as when the section is no longer shown.
func (f *joinForm) giveUp() {
	if f.version != nil {
		f.stepBack()
	}
	f.asked.browser.drop()
	if f.stop != nil {
		f.stop()
	}
}

func (u *ui) joinSection(gtx C) D {
	f := &u.settings.server.join
	th, tr := u.th, u.tr
	switch {
	case f.untrusted != nil:
		buttons := []func(C) D{th.Button(&f.back, kit.Secondary, tr.T("common.cancel")).Layout}
		if f.untrusted.Why == nil {
			kind := kit.Primary
			if f.untrusted.Changed {
				kind = kit.Danger
			}
			buttons = append(buttons, th.Button(&f.trust, kind, tr.T("native.team.certificate.same")).Off(f.busy).Layout)
		}
		return u.rows(gtx, 14, th.Label(15, th.C.Text, tr.T("native.team.door.compare")).Medium().Layout,
			func(gtx C) D { return u.certificateToCompare(gtx, f.untrusted, f.was) },
			func(gtx C) D { return kit.Flow(gtx, 10, buttons...) })
	case f.asked.ask != nil:
		return u.rows(gtx, 14, th.Label(15, th.C.Text, u.askedTitle(f.asked.ask)).Medium().Layout,
			func(gtx C) D { return u.askedFields(gtx, &f.asked, f.name.Text(), f.refused, f.busy) },
			func(gtx C) D {
				return kit.Flow(gtx, 10, th.Button(&f.back, kit.Secondary, tr.T("common.cancel")).Off(f.busy).Layout, u.askedButton(&f.asked).Off(f.busy || !f.asked.whole()).Layout)
			})
	case f.version != nil:
		get := u.updateButton()
		if get == nil {
			get = th.Button(&f.get, kit.Primary, tr.T("native.team.version.get")).WithIcon("download").Layout
		}
		rows := append([]layout.Widget{th.Label(15, th.C.Text, tr.T("native.team.door.version")).Medium().Layout,
			th.Label(13, th.C.TextLight, u.versionWords(f.version)).Wrapped(8).Layout}, u.updateStatus()...)
		return u.rows(gtx, 14, append(rows, func(gtx C) D {
			return kit.Flow(gtx, 10, th.Button(&f.back, kit.Secondary, tr.T("common.cancel")).Layout, get)
		})...)
	}
	label, glyph := tr.T("native.server.connect"), "plug"
	if f.busy {
		label, glyph = tr.T("native.team.trying"), "loader-circle"
	}
	u.anon.anonMask(&f.address, &f.name)
	return u.rows(gtx, 24,
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.title"), tr.T("native.server.hint"),
				func(gtx C) D {
					return u.rows(gtx, 12,
						func(gtx C) D {
							return u.labelled(gtx, tr.T("native.server.address"), th.Field(&f.address, "nms.example.com").Off(f.busy).Layout)
						},
						func(gtx C) D {
							return u.formGrid(gtx,
								func(gtx C) D {
									return u.labelled(gtx, tr.T("native.team.name"), th.Field(&f.name, "").Off(f.busy).Layout)
								},
								func(gtx C) D {
									return u.labelled(gtx, tr.T("native.team.password"), th.Field(&f.password, "").Off(f.busy).Layout)
								})
						},
						func(gtx C) D {
							if !f.invited {
								return D{}
							}
							return u.inviteField(&f.invite, f.busy)(gtx)
						},
						th.Checkbox(&f.keep, tr.T("native.team.keep")).Off(f.busy).Layout,
						func(gtx C) D {
							return kit.Flow(gtx, 10, th.Button(&f.connect, kit.Primary, label).WithIcon(glyph).Off(f.busy || !f.whole()).Layout,
								u.browserButton(&f.byBrowser, kit.Secondary, "").Off(f.busy || !f.hasAddress()).Layout)
						},
						func(gtx C) D {
							if f.failed == "" {
								return D{}
							}
							return th.Label(13, th.C.Bad, f.failed).Wrapped(6).Layout(gtx)
						})
				},
				u.note(tr.T("native.server.restarts"), false),
				u.note(tr.T("native.server.meanwhile"), false))
		},
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.makeTitle"), tr.T("native.server.makeHint", "port", strconv.Itoa(app.DefaultServerPort)),
				u.toCopy(&f.copy, serverCommand))
		})
}

// --- The server this window works on ---

func (u *ui) updateConnection(gtx C) {
	f := &u.settings.server
	if f.copy.Clicked(gtx) {
		u.copyAs(gtx, u.team.now.Fingerprint, u.tr.T("native.server.fingerprint"))
	}
	if f.leave.Clicked(gtx) {
		f.asking = true
	}
	if f.asking {
		if f.leaveNo.Clicked(gtx) || f.leaveDlg.Dismissed(gtx) {
			f.asking = false
		}
		if f.leaveYes.Clicked(gtx) && !f.leaving {
			f.leaving = true
			u.leaveServer(func() { f.leaving = false })
		}
	}
	u.updateOwnPassword(gtx)
	u.updateOwnSecurity(gtx)
	if u.may(accounts.Admin) {
		u.updateServerSettings(gtx)
	}
}

func (u *ui) updateServerSettings(gtx C) {
	f := &u.settings.server
	if !f.read {
		f.read, f.loaded = true, u.app.ServerSettings()
		single(&f.name, f.loaded.Name)
		f.name.Submit, f.name.MaxLen = true, app.MaxServerName
		f.follow.Value = f.loaded.Follow
		u.readServerPackages()
	}
	if f.copyUpdate.Clicked(gtx) {
		u.copyAs(gtx, serverUpdate, u.tr.T("native.update.command"))
	}
	enter := submitted(gtx, &f.name)
	next := f.loaded
	if f.follow.Update(gtx) {
		next.Follow = f.follow.Value
	}
	if f.saveName.Clicked(gtx) || enter {
		next.Name = strings.TrimSpace(f.name.Text())
	}
	if next == f.loaded || f.saving {
		return
	}
	f.saving = true
	gen, src := f.gen, u.app
	go func() {
		err := src.SaveServerSettings(next)
		if err != nil {
			u.failed(err)
		}
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			if f.saving = false; err != nil {
				f.follow.Value = f.loaded.Follow
				return
			}
			f.loaded = next
		})
	}()
}

func (u *ui) connectionPage(gtx C) D {
	f := &u.settings.server
	th, tr := u.th, u.tr
	c := th.C
	s := u.team.now
	state := tr.T("native.server.since", "time", s.Since.Local().Format("02/01/2006 15:04:05"))
	if !s.Connected {
		state = tr.T("native.server.lost")
	}
	certificate := []layout.Widget{th.Label(13, c.TextLight, tr.T("native.server.vouched")).Wrapped(3).Layout}
	if s.Fingerprint != "" {
		certificate = []layout.Widget{
			th.Label(13, c.TextLight, tr.T("native.server.fingerprint")).Layout,
			u.toCopy(&f.copy, foldedFingerprint(s.Fingerprint)),
		}
	}
	at := u.anon.shownAddr(s.Address)
	if s.Version != "" {
		at += "   SnmpLens " + s.Version
	}
	rows := []layout.Widget{
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.this"), "", append([]layout.Widget{
				func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return u.dot(gtx, s.Connected) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Label(14, c.Text, u.teamName()).Bold().Layout),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, th.Label(12, c.Muted, state).Wrapped(2).Layout))
				},
				th.Code(12, c.Muted, at).Layout,
			}, certificate...)...)
		},
		u.whoIsHere,
		u.ownSecurityView,
	}
	if u.may(accounts.Admin) {
		rows = append(rows, u.serverSettingsView, u.serverUpdatesView)
	}
	return u.rows(gtx, 24, append(rows, func(gtx C) D {
		return u.block(gtx, tr.T("native.server.leaveTitle"), tr.T("native.server.leaveHint"), func(gtx C) D {
			return kit.Flow(gtx, 10, th.Button(&f.leave, kit.Secondary, tr.T("native.server.leave")).Off(f.leaving).Layout)
		})
	})...)
}

// whoIsHere is whoever is signed in, what they may do, and their password.
func (u *ui) whoIsHere(gtx C) D {
	o := &u.settings.server.own
	th, tr := u.th, u.tr
	s := u.team.now
	rows := []layout.Widget{
		th.Label(13, th.C.Text, tr.T("native.server.signedIn", "user", u.anon.shownSecret(s.Name), "role", u.say(roleWords[s.Role]))).Wrapped(2).Layout,
		th.Label(12, th.C.Muted, u.say(roleHints[s.Role])).Wrapped(4).Layout,
	}
	writes := tr.T("native.server.writesNot")
	if s.Writes {
		writes = tr.T("native.server.writes")
	}
	mibs := tr.T("native.server.mibsNot")
	if s.MayMibs() {
		mibs = tr.T("native.server.mibs")
	}
	agent := tr.T("native.server.agentNot")
	if s.Agent {
		agent = tr.T("native.server.agent")
	}
	for _, may := range []string{writes, mibs, agent} {
		rows = append(rows, th.Label(12, th.C.Muted, may).Wrapped(3).Layout)
	}
	if s.Scoped() {
		rows = append(rows, th.Label(12, th.C.Muted, tr.T("native.server.sees", "groups", strings.Join(u.groupNames(s.Groups), ", "))).Wrapped(4).Layout)
	}
	switch {
	case u.settings.server.mine.me.Source == accounts.FromProvider:
		rows = append(rows, u.note(tr.T("native.server.provider.ownPassword"), false))
	case u.settings.server.mine.me.Source != "":
		rows = append(rows, u.note(tr.T("native.server.directory.ownPassword"), false))
	case !o.open:
		rows = append(rows, func(gtx C) D {
			return kit.Flow(gtx, 10, th.Button(&o.ask, kit.Secondary, tr.T("native.server.ownPassword")).WithIcon("key-round").Smaller().Off(u.away()).Layout)
		})
	default:
		rows = append(rows, u.ownPasswordForm)
	}
	return u.block(gtx, tr.T("native.server.you"), "", rows...)
}

// groupNames are groups of targets by the names they have, or their identifiers when
// they are no more.
func (u *ui) groupNames(ids []string) []string {
	named := map[string]string{}
	for _, g := range u.app.Targets().Groups {
		named[g.ID] = g.Name
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = cmpOr(named[id], id)
	}
	return out
}

func (o *ownPassword) problem(r accounts.Rules, name string) message {
	weak := passwordProblem(r, o.is.Text(), name)
	switch {
	case weak.key != "":
		return weak
	case o.is.Text() != o.again.Text():
		return message{key: "native.server.passwordDiffers"}
	}
	return message{}
}

func (u *ui) updateOwnPassword(gtx C) {
	f := &u.settings.server
	o := &f.own
	if o.ask.Clicked(gtx) {
		*o = ownPassword{open: true}
		for _, ed := range []*widget.Editor{&o.was, &o.is, &o.again} {
			secret(ed, "")
			ed.Submit = true
		}
	}
	if !o.open {
		return
	}
	if o.cancel.Clicked(gtx) {
		*o = ownPassword{}
		return
	}
	enter := submitted(gtx, &o.was, &o.is, &o.again)
	if !o.save.Clicked(gtx) && !enter || o.saving {
		return
	}
	if o.tried = true; o.problem(f.signInRules(), u.team.now.Name).key != "" || o.was.Len() == 0 {
		return
	}
	o.saving, o.failed = true, ""
	was, is, gen, src := o.was.Text(), o.is.Text(), f.gen, u.app
	go func() {
		err := src.OwnPassword(was, is)
		if err == nil {
			u.m.tell(message{key: "native.server.passwordChanged"}, kit.StateGood)
		}
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			if o.saving = false; err == nil {
				*o = ownPassword{}
				return
			}
			if o.failed = sentence(u.reason(err)); errors.Is(err, team.Refused) {
				o.failed = u.tr.T("native.server.passwordWrong")
			}
		})
	}()
}

func (u *ui) ownPasswordForm(gtx C) D {
	o := &u.settings.server.own
	th, tr := u.th, u.tr
	field := func(label string, ed *widget.Editor) layout.Widget {
		return func(gtx C) D { return u.labelled(gtx, label, th.Field(ed, "").Wide(300).Off(o.saving).Layout) }
	}
	wrong := o.failed
	if p := o.problem(u.settings.server.signInRules(), u.team.now.Name); wrong == "" && o.tried && p.key != "" {
		wrong = u.say(p)
	}
	return th.Card(gtx, 14, func(gtx C) D {
		return u.rows(gtx, 12, field(tr.T("native.server.passwordNow"), &o.was), field(tr.T("native.server.passwordNew"), &o.is), field(tr.T("native.server.passwordAgain"), &o.again),
			u.problemLine(problem{text: wrong, bad: true}),
			u.sub(tr.T("native.server.ownPasswordHint")),
			func(gtx C) D {
				return kit.Flow(gtx, 10, th.Button(&o.cancel, kit.Secondary, tr.T("common.cancel")).Smaller().Off(o.saving).Layout,
					th.Button(&o.save, kit.Primary, tr.T("native.server.changePassword")).Smaller().Off(o.saving || o.was.Len() == 0).Layout)
			})
	})
}

// readServerPackages asks the server what it has for the windows.
func (u *ui) readServerPackages() {
	f, src := &u.settings.server, u.app
	gen := f.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		gives, err := src.ServerPackages(ctx)
		if err != nil {
			return // the banner of the connection says it
		}
		u.m.post(func() {
			if f.gen == gen {
				f.gives = &gives
			}
		})
	}()
}

// serverUpdatesView is how the server is updated, and what it gives the windows.
func (u *ui) serverUpdatesView(gtx C) D {
	f, tr := &u.settings.server, u.tr
	rows := []layout.Widget{u.toCopy(&f.copyUpdate, serverUpdate), u.sub(tr.T("native.server.updates.offline", "name", updater.BundleFile))}
	if g := f.gives; g != nil {
		has := tr.T("native.server.updates.none", "version", strings.TrimPrefix(g.Version, "v"))
		if len(g.Files) > 0 {
			packages, size := 0, int64(0)
			for _, p := range g.Files {
				if updater.IsPackage(p.Name) {
					packages++
				}
				size += p.Size
			}
			has = tr.T("native.server.updates.has", "version", strings.TrimPrefix(g.Version, "v"), "count", packages, "size", octetsText(uint64(size)))
		}
		rows = append([]layout.Widget{u.th.Label(13, u.th.C.Text, has).Wrapped(3).Layout}, rows...)
	}
	return u.block(gtx, tr.T("native.server.updates.title"), tr.T("native.server.updates.hint"), rows...)
}

func (u *ui) serverSettingsView(gtx C) D {
	f := &u.settings.server
	th, tr := u.th, u.tr
	off := f.saving || u.away()
	return u.block(gtx, tr.T("native.server.settings"), "",
		func(gtx C) D {
			return u.labelled(gtx, tr.T("native.server.name"), func(gtx C) D {
				children := []layout.FlexChild{layout.Rigid(th.Field(&f.name, tr.T("native.server.nameExample")).Wide(300).Off(off).Layout)}
				if strings.TrimSpace(f.name.Text()) != f.loaded.Name {
					children = append(children, layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Rigid(th.Button(&f.saveName, kit.Primary, tr.T("common.save")).Smaller().Off(off).Layout))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			})
		},
		u.sub(tr.T("native.server.nameHint")),
		th.Checkbox(&f.follow, tr.T("native.server.follow")).Off(off).Layout,
		u.sub(tr.T("native.server.followHint")))
}

// leaveDialog asks before the window goes back to its own.
func (u *ui) leaveDialog(gtx C) {
	f := &u.settings.server
	th, tr := u.th, u.tr
	th.Dialog(&f.leaveDlg, tr.T("native.server.leaveAsk", "server", u.teamName())).WithIcon("server").Wide(500).Fitted().Layout(gtx,
		func(gtx C) D {
			rows := []layout.Widget{th.Label(14, th.C.Text, tr.T("native.server.leaveWhat")).Wrapped(8).Layout}
			if n := u.team.now.Waiting; n > 0 && u.away() {
				rows = append(rows, th.Label(14, th.C.Warn, tr.T("native.server.leaveWaiting", "count", n)).Wrapped(4).Layout)
			}
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D { return u.rows(gtx, 10, rows...) })
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&f.leaveNo, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&f.leaveYes, kit.Primary, tr.T("native.server.leaveNow")).Off(f.leaving).Layout))
		})
}

// roleHints say what each role may do.
var roleHints = map[accounts.Role]message{
	accounts.Reader:   {key: "native.server.can.reader"},
	accounts.Operator: {key: "native.server.can.operator"},
	accounts.Admin:    {key: "native.server.can.admin"},
}
