package native

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/network"
	"SnmpLens/pkg/openid"
)

// Who comes to the server, and what they did there: two pages of the Server section, an
// administrator's.

// peopleSource is what an administrator asks of who comes to the server, and anybody of
// themselves.
type peopleSource interface {
	OwnPassword(was, is string) error
	Accounts() ([]accounts.Account, error)
	AccountAdd(name, password string, r accounts.Rights) error
	AccountSetRights(name string, was, is accounts.Rights) error
	AccountSetPassword(name, password string) error
	AccountRemove(name string) error
	AccountUnlock(name string) error
	AccountForget(name, key string) error
	Own() (accounts.Account, error)
	OwnForget(key string) error
	SignInRules() (accounts.Rules, error)
	SetSignInRules(was, is accounts.Rules) error
	Prove(a team.Answer) error
	OwnFactor() (team.Ask, error)
	OwnFactorAdd(secret string, a team.Answer) ([]string, error)
	keySource
	OwnFactorRemove(id string) error
	OwnRecovery() ([]string, error)
	AccountInvite(name string) (team.Invite, error)
	AccountUnfactor(name string) error
	AccountsHere() ([]team.Here, error)
	TeamDirectory() (team.DirectoryNow, error)
	SetTeamDirectory(was, is accounts.Directory, password string) error
	TryTeamDirectory(was, is accounts.Directory, password, name string) (team.DirectoryTrial, error)
	TeamProvider() (team.ProviderNow, error)
	SetTeamProvider(was, is accounts.Provider, secret *string) error
	TryTeamProvider(was, is accounts.Provider, secret *string) (team.ProviderTrial, error)
	SignInAtProvider(was, is accounts.Provider, secret *string) (team.Ask, error)
	ProviderSaysOf(back openid.Back) (team.ProviderSays, error)
	TeamDirectoryGroups(was, is accounts.Directory, password, text string) (team.DirectoryGroups, error)
	AccountFrom(name string) (accounts.Account, error)
	ServerRecord(q team.RecordQuestion) ([]team.Done, error)
	ServerLog(q logs.Question) (team.LogNow, error)
	ServerSettings() app.ServerSettings
	SaveServerSettings(app.ServerSettings) error
}

// peopleForm is the accounts.
type peopleForm struct {
	reading, read bool
	readAt        time.Time
	failed        string
	list          []accounts.Account
	here          []team.Here
	rows          map[string]*personRow
	add           widget.Clickable
	// removing is whose account is asked about.
	removing            string
	removeYes, removeNo widget.Clickable
	busy                bool
	edit                *accountEditor
}

type personRow struct{ edit, remove widget.Clickable }

// accountEditor is one account being made or changed: a draft, until it is saved.
type accountEditor struct {
	isNew bool
	was   accounts.Account
	dlg   kit.Dialog
	list  widget.List

	// from is where a new one is of: this server, or the directory it asks.
	from           kit.Choice
	name, password widget.Editor
	rightsForm
	off widget.Bool
	// another says that they are given another password.
	another, makeUp, copy widget.Clickable
	changing              bool
	save, cancel          widget.Clickable
	tried, saving         bool
	failed                string
	security              accountSecurity
}

// peopleEvery is how often the page reads who is there again while it is shown.
const peopleEvery = 5 * time.Second

func (u *ui) readPeople(now time.Time) {
	f := &u.settings.server
	p := &f.people
	p.reading, p.readAt = true, now
	gen, src := f.gen, u.app
	go func() {
		list, err := src.Accounts()
		var here []team.Here
		if err == nil {
			here, err = src.AccountsHere()
		}
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			p.reading = false
			if err != nil {
				p.failed = sentence(u.reason(err))
				return
			}
			p.read, p.failed, p.list, p.here = true, "", list, here
			for _, a := range list {
				if p.rows[a.Name] == nil {
					if p.rows == nil {
						p.rows = map[string]*personRow{}
					}
					p.rows[a.Name] = &personRow{}
				}
			}
		})
	}()
}

func (u *ui) updatePeople(gtx C) {
	p := &u.settings.server.people
	u.keepDirectoryRead(gtx)
	if !p.reading && gtx.Now.Sub(p.readAt) >= peopleEvery && !u.away() {
		u.readPeople(gtx.Now)
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(peopleEvery)})
	if p.add.Clicked(gtx) {
		u.editAccount(accounts.Account{Role: accounts.Reader}, true)
	}
	for _, a := range p.list {
		r := p.rows[a.Name]
		if r.edit.Clicked(gtx) {
			u.editAccount(a, false)
		}
		if r.remove.Clicked(gtx) {
			p.removing = a.Name
		}
	}
	if p.removeNo.Clicked(gtx) {
		p.removing = ""
	}
	if name := p.removing; name != "" && p.removeYes.Clicked(gtx) && !p.busy {
		p.busy = true
		gen, src := u.settings.server.gen, u.app
		u.surely(func() error { return src.AccountRemove(name) }, func(err error) {
			if err != nil {
				u.m.tell(message{text: sentence(u.reason(err))}, kit.StateBad)
			}
			if u.settings.server.gen == gen {
				p.busy, p.removing, p.readAt = false, "", time.Time{}
			}
		})
	}
	if p.edit != nil {
		u.updateAccount(gtx, p.edit)
	}
}

func (u *ui) editAccount(a accounts.Account, isNew bool) {
	e := &accountEditor{isNew: isNew, was: a}
	e.list.Axis = layout.Vertical
	single(&e.name, a.Name)
	secret(&e.password, "")
	e.fill(a.Rights(), u.app.Targets().Groups)
	e.off.Value = a.Disabled
	keepClicks(&e.security.forgets, a.Computers, func(c accounts.Computer) string { return c.Key })
	u.settings.server.people.edit = e
}

// there says that the account is one of the directory: what they may do is said there, and
// their password.
func (e *accountEditor) there() bool { return e.was.Source != "" || e.isNew && e.from.Selected == 1 }

// rights are what the form says.
func (e *accountEditor) rights() accounts.Rights {
	r := e.rightsForm.rights()
	if e.there() {
		r = e.was.Rights()
	}
	r.Disabled = e.off.Value
	return r
}

// problems are what is wrong with it, by field.
func (e *accountEditor) problems(rules accounts.Rules) map[string]message {
	out := map[string]message{}
	if e.there() {
		if e.isNew && strings.TrimSpace(e.name.Text()) == "" {
			out["name"] = message{key: "native.server.directory.nameNeeded"}
		}
		return out
	}
	if e.isNew && !accounts.GoodName(strings.TrimSpace(e.name.Text())) {
		out["name"] = message{key: "native.server.nameRule"}
	}
	if e.isNew || e.changing {
		if m := passwordProblem(rules, e.password.Text(), strings.TrimSpace(e.name.Text())); m.key != "" {
			out["password"] = m
		}
	}
	if m := e.rightsForm.problem(); m.key != "" {
		out["groups"] = m
	}
	return out
}

func (u *ui) updateAccount(gtx C, e *accountEditor) {
	p := &u.settings.server.people
	if e.cancel.Clicked(gtx) || e.dlg.Dismissed(gtx) {
		p.edit = nil
		return
	}
	e.update(gtx)
	e.from.Update(gtx)
	if !e.isNew {
		u.updateAccountSecurity(gtx, e)
	}
	if e.another.Clicked(gtx) {
		e.changing = true
	}
	if e.makeUp.Clicked(gtx) {
		e.password.SetText(accounts.RandomPassword())
		e.password.Mask = 0 // there is nobody to tell it but whoever reads it here
	}
	if e.copy.Clicked(gtx) {
		u.copyAs(gtx, e.password.Text(), u.tr.T("native.team.password"))
	}
	if !e.save.Clicked(gtx) || e.saving {
		return
	}
	if e.tried = true; len(e.problems(u.settings.server.signInRules())) > 0 {
		return
	}
	e.saving, e.failed = true, ""
	name, password, r := strings.TrimSpace(e.name.Text()), e.password.Text(), e.rights()
	was, there := e.was.Rights(), e.there()
	gen, src := u.settings.server.gen, u.app
	u.surely(func() error {
		if e.isNew && there {
			a, err := src.AccountFrom(name)
			name, r = a.Name, a.Rights() // as the directory has them
			return err
		}
		if e.isNew {
			return src.AccountAdd(name, password, r)
		}
		err := src.AccountSetRights(name, was, r)
		if err == nil && e.changing {
			err = src.AccountSetPassword(name, password)
		}
		return err
	}, func(err error) {
		if u.settings.server.gen != gen || p.edit != e {
			return
		}
		p.readAt = time.Time{}
		if e.saving = false; err != nil {
			e.failed = sentence(u.reason(err))
			return
		}
		if p.edit = nil; e.isNew && u.settings.server.signInRules().Known {
			u.tellInvite(name, r)
		}
	})
}

func (u *ui) peoplePage(gtx C) D {
	p := &u.settings.server.people
	th, tr := u.th, u.tr
	rows := []layout.Widget{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(15, th.C.Text, tr.T("native.server.accounts")).Medium().Layout),
				layout.Rigid(th.Button(&p.add, kit.Primary, tr.T("native.server.addAccount")).WithIcon("plus").Smaller().Off(u.away()).Layout))
		},
		u.sub(tr.T("native.server.accountsHint")),
		u.problemLine(problem{text: p.failed, bad: true}),
	}
	if !p.read && p.failed == "" {
		rows = append(rows, u.sub(tr.T("common.loading")))
	}
	for _, a := range p.list {
		rows = append(rows, func(gtx C) D { return u.personView(gtx, a) })
	}
	return u.rows(gtx, 8, rows...)
}

func (u *ui) personView(gtx C, a accounts.Account) D {
	p := &u.settings.server.people
	r := p.rows[a.Name]
	th, tr := u.th, u.tr
	c := th.C
	presence, there := u.presence(a)
	line := func(gtx C) D {
		name := u.anon.shownSecret(a.Name)
		if a.Called != "" && !u.anon.on {
			name += " · " + a.Called
		}
		tags := append([]func(C) D{th.Label(13, c.Text, name).Bold().Layout}, u.rightsTags(a.Rights())...)
		switch a.Source {
		case accounts.FromDirectory:
			tags = append(tags, func(gtx C) D { return th.Tag(gtx, c.TextLight, tr.T("native.server.directory.tag")) })
		case accounts.FromProvider:
			tags = append(tags, func(gtx C) D { return th.Tag(gtx, c.TextLight, tr.T("native.server.provider.tag")) })
		}
		if len(a.Factors) > 0 {
			tags = append(tags, func(gtx C) D { return th.Tag(gtx, c.Good, tr.T("native.server.secondTag")) })
		}
		if len(a.Locked(u.settings.server.signInRules(), gtx.Now)) > 0 {
			tags = append(tags, func(gtx C) D { return th.Tag(gtx, c.Bad, tr.T("native.server.lockedTag")) })
		}
		if a.Disabled {
			tags = append(tags, func(gtx C) D { return th.Tag(gtx, c.Bad, tr.T("native.server.off")) })
		}
		under := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 8, tags...) }}
		if a.Scoped() {
			under = append(under, th.Label(12, c.TextLight, tr.T("native.server.sees", "groups", strings.Join(u.groupNames(a.Groups), ", "))).Wrapped(3).Layout)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return u.rows(gtx, 4, append(under, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return u.dot(gtx, there) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, th.Label(12, c.Muted, presence).Wrapped(3).Layout))
				})...)
			}),
			layout.Rigid(th.IconButton(&r.edit, "pencil").Layout),
			layout.Rigid(th.IconButton(&r.remove, "trash-2").Layout))
	}
	ask := tr.T("native.server.removeAsk", "name", u.anon.shownSecret(a.Name))
	switch a.Source {
	case accounts.FromDirectory:
		ask = tr.T("native.server.directory.removeAsk", "name", u.anon.shownSecret(a.Name))
	case accounts.FromProvider:
		ask = tr.T("native.server.provider.removeAsk", "name", u.anon.shownSecret(a.Name))
	}
	return th.Card(gtx, 10, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		if p.removing != a.Name {
			return line(gtx)
		}
		return u.rows(gtx, 8, line, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(12, c.Text, ask).Wrapped(5).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&p.removeYes, kit.Danger, tr.T("common.delete")).Smaller().Off(p.busy).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Button(&p.removeNo, kit.Secondary, tr.T("common.cancel")).Smaller().Layout))
		})
	})
}

// presence says where somebody is connected from, or how many computers bring them back
// without their password.
func (u *ui) presence(a accounts.Account) (string, bool) {
	var from []string
	for _, h := range u.settings.server.people.here {
		if h.Name != a.Name {
			continue
		}
		where := u.anon.shownAddr(h.From)
		if h.What != "" {
			where = u.anon.shownHost(h.What) + " (" + where + ")"
		}
		is := "native.server.hereFrom"
		if h.Agent {
			is = "native.server.agentFrom"
		}
		from = append(from, u.say(message{key: is, args: []any{"where", where, "time", h.Since.Local().Format("02/01 15:04")}}))
	}
	if len(from) > 0 {
		return strings.Join(from, "\n"), true
	}
	var last time.Time
	n := 0
	for _, t := range a.Tokens {
		if t.Agent {
			continue // it brings back no window
		}
		if time.Now().Before(t.Until) {
			n++
		}
		if t.Seen.After(last) {
			last = t.Seen
		}
	}
	if n == 0 {
		return u.tr.T("native.server.nowhere"), false
	}
	return u.tr.T("native.server.signedInOn", "count", n, "time", last.Local().Format("02/01/2006 15:04")), false
}

// accountDialog is the editor, over the settings.
func (u *ui) accountDialog(gtx C) {
	e := u.settings.server.people.edit
	th, tr := u.th, u.tr
	title := tr.T("native.server.addAccount")
	if !e.isNew {
		title = tr.T("native.server.accountOf", "name", u.anon.shownSecret(e.was.Name))
	}
	th.Dialog(&e.dlg, title).WithIcon("key-round").Wide(600).Fitted().Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &e.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(20).Layout(gtx, func(gtx C) D { return u.accountFields(gtx, e) })
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, th.C.Bad, e.failed).Wrapped(3).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.save, kit.Primary, tr.T("common.save")).Off(e.saving || u.away()).Layout))
		})
}

func (u *ui) accountFields(gtx C, e *accountEditor) D {
	th, tr := u.th, u.tr
	wrong := map[string]problem{}
	if e.tried {
		for field, m := range e.problems(u.settings.server.signInRules()) {
			wrong[field] = problem{text: u.say(m), bad: true}
		}
	}
	var rows []layout.Widget
	there := e.there()
	if e.isNew {
		if u.settings.server.directory.now.On {
			rows = append(rows, th.Segmented(&e.from, tr.T("native.server.directory.ofServer"), tr.T("native.server.directory.ofDirectory")).Stretched().Layout)
		}
		rows = append(rows, func(gtx C) D {
			return u.labelled(gtx, tr.T("native.team.name"), func(gtx C) D {
				return u.rows(gtx, 4, th.Field(&e.name, "").Wrong(wrong["name"].bad).Layout, u.problemLine(wrong["name"]))
			})
		})
	}
	switch {
	case there && e.isNew:
		rows = append(rows, u.note(tr.T("native.server.directory.addHint"), false))
	case there:
		hint := tr.T("native.server.directory.accountHint")
		if e.was.Source == accounts.FromProvider {
			hint = tr.T("native.server.provider.accountHint")
		}
		rows = append(rows, u.note(hint, false))
		rows = append(rows, u.rightsFields(&e.rightsForm, problem{}, false, true)...)
	default:
		rows = append(rows, u.rightsFields(&e.rightsForm, wrong["groups"], false, false)...)
		rows = append(rows, func(gtx C) D { return u.accountPassword(gtx, e, wrong["password"]) })
	}
	if !e.isNew {
		rows = append(rows, func(gtx C) D { return u.accountSecurityView(gtx, e) })
		rows = append(rows, func(gtx C) D {
			return u.rows(gtx, 4, th.Checkbox(&e.off, tr.T("native.server.switchedOff")).Layout,
				func(gtx C) D {
					return layout.Inset{Left: 26}.Layout(gtx, u.sub(tr.T("native.server.switchedOffHint")))
				})
		})
	}
	return u.rows(gtx, 18, rows...)
}

func (u *ui) accountPassword(gtx C, e *accountEditor, wrong problem) D {
	th, tr := u.th, u.tr
	if !e.isNew && !e.changing {
		return kit.Flow(gtx, 10, th.Button(&e.another, kit.Secondary, tr.T("native.server.another")).WithIcon("key-round").Smaller().Layout)
	}
	hint := tr.T("native.server.passwordTell")
	if !e.isNew {
		hint = tr.T("native.server.anotherHint")
	}
	return u.labelled(gtx, tr.T("native.team.password"), func(gtx C) D {
		return u.rows(gtx, 6,
			func(gtx C) D {
				children := []layout.FlexChild{
					layout.Flexed(1, th.Field(&e.password, "").Code().Wrong(wrong.bad).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Button(&e.makeUp, kit.Secondary, tr.T("native.server.makeUp")).Smaller().Layout),
				}
				if e.password.Mask == 0 && e.password.Len() > 0 {
					children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Button(&e.copy, kit.Secondary, tr.T("common.copy")).WithIcon("copy").Smaller().Layout))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			},
			u.problemLine(wrong), u.sub(hint))
	})
}

// roleNames are the roles as a choice names them.
var roleNames = map[accounts.Role]message{
	accounts.Reader:   {key: "native.server.roles.reader"},
	accounts.Operator: {key: "native.server.roles.operator"},
	accounts.Admin:    {key: "native.server.roles.admin"},
}

// --- What was done ---

// activityForm is who did what, the newest first.
type activityForm struct {
	// of is whose: what the people did, what their AI agents asked, or what the server says
	// of itself, which is its log and said by now.
	of             kit.Choice
	said           team.LogNow
	wrong          widget.Bool
	asked, reading bool
	failed         string
	search         widget.Editor
	typedAt        time.Time
	searched       string
	again          widget.Clickable
	list           []team.Done
	version        int
	table          kit.Table
	// copy takes the line that is pressed, which is written whole under the table.
	copy widget.Clickable
}

// activityMost is how much of it is asked for at once.
const activityMost = 500

// ofLog is the server's log in activityForm.of.
const ofLog = 2

func (u *ui) readActivity() {
	f := &u.settings.server
	r := &f.activity
	if r.of.Selected == ofLog {
		u.readServerLog()
		return
	}
	r.asked, r.reading, r.searched = true, true, strings.TrimSpace(r.search.Text())
	of := r.of.Selected
	gen, q, src := f.gen, team.RecordQuestion{Most: activityMost, Text: r.searched, Did: u.doneAs(r.searched), Agents: r.of.Selected == 1}, u.app
	go func() {
		list, err := src.ServerRecord(q)
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			r.reading = false
			if r.of.Selected != of {
				r.asked = false // they have looked at the others since
				return
			}
			if err != nil {
				r.failed = sentence(u.reason(err))
				return
			}
			r.failed, r.list = "", list
			r.version++
		})
	}()
}

func (u *ui) readServerLog() {
	f := &u.settings.server
	r := &f.activity
	r.asked, r.reading, r.searched = true, true, strings.TrimSpace(r.search.Text())
	gen, q, src := f.gen, logs.Question{Most: activityMost, Text: r.searched, Level: slog.LevelDebug}, u.app
	if r.wrong.Value {
		q.Level = slog.LevelWarn
	}
	go func() {
		now, err := src.ServerLog(q)
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			r.reading = false
			switch {
			case r.of.Selected != ofLog || r.wrong.Value != (q.Level == slog.LevelWarn):
				r.asked = false // they have looked at something else since
			case err != nil:
				r.failed = sentence(u.reason(err))
			default:
				r.failed, r.said = "", now
				r.version++
			}
		})
	}()
}

func (u *ui) updateActivity(gtx C) {
	r := &u.settings.server.activity
	if of, wrong := r.of.Update(gtx), r.wrong.Update(gtx); of || wrong {
		r.list, r.said, r.failed, r.asked = nil, team.LogNow{}, "", r.reading // which is asked again once it is read
		r.version++
	}
	if !r.asked && !r.reading {
		single(&r.search, r.search.Text())
		u.readActivity()
	}
	for {
		e, ok := r.search.Update(gtx)
		if !ok {
			break
		}
		if _, ok := e.(widget.ChangeEvent); ok {
			r.typedAt = gtx.Now
		}
	}
	due := r.typedAt.Add(searchPause)
	switch {
	case r.reading || u.away():
	case r.again.Clicked(gtx):
		u.readActivity()
	case strings.TrimSpace(r.search.Text()) == r.searched:
	case gtx.Now.Before(due):
		gtx.Execute(op.InvalidateCmd{At: due})
	default:
		u.readActivity()
	}
}

// doneAs is what goes by words that hold text, by its names.
func (u *ui) doneAs(text string) []string {
	if text == "" {
		return nil
	}
	var names []string
	for what, words := range doneWords {
		if strings.Contains(strings.ToLower(u.say(words)), strings.ToLower(text)) {
			names = append(names, what)
		}
	}
	slices.Sort(names)
	return names
}

// The columns of the record.
const (
	activityWhen = iota
	activityWho
	activityWhat
	activityAbout
	activityFrom
)

func (u *ui) activityPage(gtx C) D {
	r := &u.settings.server.activity
	th, tr := u.th, u.tr
	c := th.C
	text := func(i, col int) string {
		d := r.list[i]
		switch col {
		case activityWhen:
			if at := d.At.Local(); at.Year() != time.Now().Year() {
				return at.Format("02/01/2006 15:04")
			}
			return d.At.Local().Format("02/01 15:04:05")
		case activityWho:
			return u.anon.shownSecret(d.Who)
		case activityWhat:
			return u.doneWord(d.What)
		case activityAbout:
			about := u.maskedAbout(d.What, u.doneAbout(d))
			if d.Error != "" {
				about = strings.TrimPrefix(about+" — "+u.anon.shownText(cmp.Or(u.refusal(d.Code), d.Error)), " — ")
			}
			return about
		}
		return u.doneFrom(d)
	}
	model := kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("native.server.when"), Width: 116},
			{Title: tr.T("native.server.who"), Width: 72, Grow: 1},
			{Title: tr.T("native.server.what"), Width: 196, Grow: 2},
			{Title: tr.T("native.server.about"), Width: 140, Grow: 3},
			{Title: tr.T("native.server.from"), Width: 96},
		},
		Rows: len(r.list), Version: r.version,
		Key:  func(i int) any { return r.list[i].Seq },
		Text: text,
		SortKey: func(i, col int) string {
			if col == activityWhen {
				return r.list[i].At.UTC().Format(time.RFC3339Nano)
			}
			return text(i, col)
		},
		Tint: func(i int) (color.NRGBA, bool) { return kit.Wash(c.Bad, 0.1), r.list[i].Error != "" },
	}
	rows, hint, only, sent := len(r.list), tr.T("native.server.recordHint"), nothingHere, nothingHere
	switch r.of.Selected {
	case 1:
		hint = tr.T("native.server.recordAgentsHint")
	case ofLog:
		model, rows = u.logModel(), len(r.said.Lines)
		hint = tr.T("native.server.logHint")
		only = th.Checkbox(&r.wrong, tr.T("native.server.logWrong")).Layout
		sent = u.logSent()
	}
	nothing := func(gtx C) D {
		if r.reading || r.failed != "" || rows > 0 {
			return D{}
		}
		return u.sub(tr.T("native.server.nothingDone"))(gtx)
	}
	return u.rows(gtx, 10,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(15, c.Text, tr.T("native.server.record")).Medium().Layout),
				layout.Rigid(th.Button(&r.again, kit.Secondary, tr.T("native.server.readAgain")).WithIcon("refresh-cw").Smaller().Off(r.reading || u.away()).Layout))
		},
		th.Segmented(&r.of, tr.T("native.server.byPeople"), tr.T("native.server.byAgents"), tr.T("native.server.byServer")).Layout,
		u.sub(hint),
		sent,
		th.Field(&r.search, tr.T("common.search")).WithIcon("search").Layout,
		only,
		u.problemLine(problem{text: r.failed, bad: true}),
		nothing,
		func(gtx C) D {
			if rows == 0 {
				return D{}
			}
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			return boundedTable(gtx, th.Table(&r.table, model), rows, 380)
		},
		func(gtx C) D { return u.pressedLine(gtx, model) })
}

// pressedLine is the line that is pressed in the table, whole: a column has the width it has, and
// what went wrong is said at the end of a line.
func (u *ui) pressedLine(gtx C, model kit.TableModel) D {
	r, th, tr := &u.settings.server.activity, u.th, u.tr
	i := r.table.Cursor()
	switch {
	case model.Rows == 0:
		return D{}
	case i < 0 || i >= model.Rows:
		return u.sub(tr.T("native.server.pressLine"))(gtx)
	}
	var cells []string
	for col := range model.Columns {
		if s := model.Text(i, col); s != "" {
			cells = append(cells, s)
		}
	}
	line := strings.Join(cells, "  ")
	if r.copy.Clicked(gtx) {
		u.copyAs(gtx, line, tr.T("native.server.line"))
	}
	return layout.Flex{Alignment: layout.Start}.Layout(gtx,
		layout.Flexed(1, th.Code(12.5, th.C.Text, line).Wrapped(12).Layout),
		layout.Rigid(layout.Spacer{Width: 10}.Layout),
		layout.Rigid(th.Button(&r.copy, kit.Secondary, tr.T("common.copy")).WithIcon("copy").Smaller().Layout))
}

// logModel is what the server says of itself, as it is written where it runs: in English, which
// is what one looks for.
func (u *ui) logModel() kit.TableModel {
	r := &u.settings.server.activity
	c, list := u.th.C, r.said.Lines
	text := func(i, col int) string {
		l := list[i]
		switch col {
		case 0:
			return l.At.Local().Format("02/01 15:04:05")
		case 1:
			return l.Level.String()
		}
		return u.anon.shownText(l.String())
	}
	return kit.TableModel{
		Columns: []kit.TableColumn{
			{ID: "log.when", Title: u.tr.T("native.server.when"), Width: 116},
			{ID: "log.level", Title: u.tr.T("native.server.logLevel"), Width: 64},
			{ID: "log.said", Title: u.tr.T("native.server.logSaid"), Width: 320, Grow: 1, Mono: true},
		},
		Rows: len(list), Version: r.version,
		Key:  func(i int) any { return list[i].Seq },
		Text: text,
		SortKey: func(i, col int) string {
			if col == 0 {
				return fmt.Sprintf("%020d", list[i].Seq)
			}
			return text(i, col)
		},
		Tint: func(i int) (color.NRGBA, bool) {
			if list[i].Level >= slog.LevelError {
				return kit.Wash(c.Bad, 0.1), true
			}
			return kit.Wash(c.Warn, 0.1), list[i].Level >= slog.LevelWarn
		},
	}
}

// nothingHere takes no place on a page.
func nothingHere(C) D { return D{} }

// logSent is how sending the log and the record to a collector goes, and nothing when the
// server sends them to none.
func (u *ui) logSent() layout.Widget {
	f := u.settings.server.activity.said.Forward
	if f == nil {
		return nothingHere
	}
	to := u.anon.shownText(f.To)
	if f.Error != "" {
		return u.problemLine(problem{text: u.tr.T("native.server.logNotSent", "count", f.Waiting, "to", to, "since", f.Since.Local().Format("02/01 15:04"), "error", u.anon.shownText(f.Error)), bad: true})
	}
	return u.sub(u.tr.T("native.server.logSent", "to", to))
}

// doneWord is what somebody did, in the window's language: as the server names it when
// it is newer than this window.
func (u *ui) doneWord(what string) string {
	if m, ok := doneWords[what]; ok {
		return u.say(m)
	}
	return what
}

var doneWords = map[string]message{
	"signIn":              {key: "native.server.did.signIn"},
	"signOut":             {key: "native.server.did.signOut"},
	"account.ownPassword": {key: "native.server.did.ownPassword"},
	"agent.on":            {key: "native.server.did.agentOn"},
	"agent.off":           {key: "native.server.did.agentOff"},
	"agent.come":          {key: "native.server.did.agentCome"},
	"agent.ask":           {key: "native.server.did.agentAsk"},
	"account.add":         {key: "native.server.did.accountAdd"},
	"account.rights":      {key: "native.server.did.accountRights"},
	"account.password":    {key: "native.server.did.accountPassword"},
	"account.remove":      {key: "native.server.did.accountRemove"},
	"account.lock":        {key: "native.server.did.accountLock"},
	"account.unlock":      {key: "native.server.did.accountUnlock"},
	"account.forget":      {key: "native.server.did.accountForget"},
	"account.invite":      {key: "native.server.did.accountInvite"},
	"account.unfactor":    {key: "native.server.did.accountUnfactor"},
	"account.arrive":      {key: "native.server.did.accountArrive"},
	"account.rename":      {key: "native.server.did.accountRename"},
	"account.follow":      {key: "native.server.did.accountFollow"},
	"account.leave":       {key: "native.server.did.accountLeave"},
	"account.from":        {key: "native.server.did.accountFrom"},
	"directory.change":    {key: "native.server.did.directoryChange"},
	"directory.try":       {key: "native.server.did.directoryTry"},
	"provider.change":     {key: "native.server.did.providerChange"},
	"provider.try":        {key: "native.server.did.providerTry"},
	"factor.add":          {key: "native.server.did.factorAdd"},
	"factor.remove":       {key: "native.server.did.factorRemove"},
	"factor.codes":        {key: "native.server.did.factorCodes"},
	"factor.recover":      {key: "native.server.did.factorRecover"},
	"window.open":         {key: "native.server.did.windowOpen"},
	"server.update":       {key: "native.server.did.serverUpdate"},
	"update.take":         {key: "native.server.did.updateTake"},
	"server.signIn":       {key: "native.server.did.signInRules"},
	"history.delete":      {key: "native.server.did.historyDelete"},
	"history.clear":       {key: "native.server.did.historyClear"},
	"history.clean":       {key: "native.server.did.historyClean"},
	"events.ack":          {key: "native.server.did.eventsAck"},
	"events.take":         {key: "native.server.did.eventsTake"},
	"incident.open":       {key: "native.server.did.incidentOpen"},
	"incident.events":     {key: "native.server.did.incidentEvents"},
	"incident.change":     {key: "native.server.did.incidentChange"},
	"incident.note":       {key: "native.server.did.incidentNote"},
	"incident.delete":     {key: "native.server.did.incidentDelete"},
	"maintenance.save":    {key: "native.server.did.maintSave"},
	"maintenance.end":     {key: "native.server.did.maintEnd"},
	"maintenance.extend":  {key: "native.server.did.maintExtend"},
	"maintenance.delete":  {key: "native.server.did.maintDelete"},
	"events.delete":       {key: "native.server.did.eventsDelete"},
	"events.clear":        {key: "native.server.did.eventsClear"},
	"session.make":        {key: "native.server.did.sessionMake"},
	"session.start":       {key: "native.server.did.sessionStart"},
	"session.stop":        {key: "native.server.did.sessionStop"},
	"session.board":       {key: "native.server.did.sessionBoard"},
	"session.slow":        {key: "native.server.did.sessionSlow"},
	"session.limits":      {key: "native.server.did.sessionLimits"},
	"session.forget":      {key: "native.server.did.sessionForget"},
	"session.delete":      {key: "native.server.did.sessionDelete"},
	"change":              {key: "native.server.did.change"},
	"device.set":          {key: "native.server.did.deviceSet"},
	"device.test":         {key: "native.server.did.deviceTest"},
	"device.find":         {key: "native.server.did.deviceFind"},
	"network.scan":        {key: "native.server.did.networkScan"},
	"scan.save":           {key: "native.server.did.scanSave"},
	"scan.delete":         {key: "native.server.did.scanDelete"},
	"scan.start":          {key: "native.server.did.scanStart"},
	"scan.stop":           {key: "native.server.did.scanStop"},
	"scan.ignore":         {key: "native.server.did.scanIgnore"},
	"destination.save":    {key: "native.server.did.destinationSave"},
	"destination.delete":  {key: "native.server.did.destinationDelete"},
	"destination.test":    {key: "native.server.did.destinationTest"},
	"destination.retry":   {key: "native.server.did.destinationRetry"},
	"rule.save":           {key: "native.server.did.ruleSave"},
	"rule.delete":         {key: "native.server.did.ruleDelete"},
	"listener.start":      {key: "native.server.did.listenerStart"},
	"listener.stop":       {key: "native.server.did.listenerStop"},
	"identifiers.save":    {key: "native.server.did.identifiersSave"},
	"target.identifiers":  {key: "native.server.did.targetIdentifiers"},
	"mib.change":          {key: "native.server.did.mibChange"},
	"mib.on":              {key: "native.server.did.mibOn"},
	"mib.off":             {key: "native.server.did.mibOff"},
	"picture.change":      {key: "native.server.did.pictureChange"},
	"preset.change":       {key: "native.server.did.presetChange"},
	"tool.ping":           {key: "native.server.did.toolPing"},
	"tool.trace":          {key: "native.server.did.toolTrace"},
	"tool.scan":           {key: "native.server.did.toolScan"},
	"tool.lookUp":         {key: "native.server.did.toolLookUp"},
	"tool.wake":           {key: "native.server.did.toolWake"},
	"tool.time":           {key: "native.server.did.toolTime"},
	"tool.syslog":         {key: "native.server.did.toolSyslog"},
	"tool.dhcp":           {key: "native.server.did.toolDHCP"},
	"tool.nts":            {key: "native.server.did.toolNts"},
	"tool.tls":            {key: "native.server.did.toolTls"},
	"tool.load":           {key: "native.server.did.toolLoad"},
	"tool.snmp":           {key: "native.server.did.toolSnmp"},
	"tool.radius":         {key: "native.server.did.toolRadius"},
	"server.backup":       {key: "native.server.did.serverBackup"},
	"server.restore":      {key: "native.server.did.serverRestore"},
	"server.database":     {key: "native.server.did.serverDatabase"},
	"server.key":          {key: "native.server.did.serverKey"},
	"server.forget":       {key: "native.server.did.serverForget"},
}

// doneFrom is where somebody was who did it: the server itself for a command that was run
// there, and for what it does alone.
func (u *ui) doneFrom(d team.Done) string {
	if d.From == team.CommandLine || d.From == "" {
		return u.tr.T("native.server.commandLine")
	}
	return u.anon.shownAddr(d.From)
}

// changedWords are what an edit of a shared document is of: of which document, or by the
// first step of the way to it in the settings, whose other fields are settings.
var changedWords = map[string]message{
	"snmplens_native_maps":   {key: "native.server.of.maps"},
	"snmplens_native_plans":  {key: "native.server.of.plans"},
	"snmplens_native_cables": {key: "native.server.of.cables"},
	"targets":                {key: "native.server.of.targets"},
	"targetGroups":           {key: "native.server.of.groups"},
	"targetGroupAssignments": {key: "native.server.of.groups"},
	"targetLocations":        {key: "native.server.of.places"},
	"targetAssets":           {key: "native.server.of.assets"},
	"targetOverrides":        {key: "native.server.of.identifiers"},
	"credentialProfiles":     {key: "native.server.of.identifiers"},
	"community":              {key: "native.server.of.identifiers"},
	"v3":                     {key: "native.server.of.identifiers"},
	"settings":               {key: "native.server.of.settings"},
}

// maskedAbout masks it in Anonymous Mode: what a tool of the network was about is a name or
// a MAC as often as an address.
func (u *ui) maskedAbout(what, about string) string {
	if !u.anon.on || !strings.HasPrefix(what, "tool.") {
		return u.anon.shownText(about)
	}
	words := strings.Fields(about)
	for i, w := range words {
		w = strings.Trim(w, "@,")
		if _, err := network.ParseMAC(w); err == nil {
			words[i] = u.anon.shownMac(w)
		} else if strings.ContainsAny(w, ".:") {
			words[i] = u.dnsText(w)
		}
	}
	return strings.Join(words, " ")
}

// doneAbout is what it was done to. The server writes down the way to each thing changed in
// a document, "settings: targetLocations/10.0.0.1/site", which is what an audit wants and
// says nothing to a person: here it is what it is, with the devices it is about.
func (u *ui) doneAbout(d team.Done) string {
	doc, ways, ok := strings.Cut(d.About, ": ")
	if d.What != "change" || !ok {
		return d.About
	}
	if m, ok := changedWords[doc]; ok && doc != "settings" {
		return u.say(m)
	}
	ways, more, _ := strings.Cut(ways, " and ") // so many more
	var kinds []string
	of := map[string][]string{}
	for way := range strings.SplitSeq(ways, ", ") {
		steps := strings.Split(way, "/")
		m, ok := changedWords[steps[0]]
		if !ok {
			m = changedWords["settings"]
		}
		kind := u.say(m)
		if _, ok := of[kind]; !ok {
			kinds, of[kind] = append(kinds, kind), nil
		}
		if strings.HasPrefix(steps[0], "target") && steps[0] != "targetGroups" && len(steps) > 1 && !slices.Contains(of[kind], steps[1]) {
			of[kind] = append(of[kind], steps[1])
		}
	}
	for i, kind := range kinds {
		if len(of[kind]) > 0 {
			kinds[i] += ": " + strings.Join(of[kind], ", ")
		}
	}
	if more != "" {
		kinds = append(kinds, "…")
	}
	return strings.Join(kinds, ", ")
}
