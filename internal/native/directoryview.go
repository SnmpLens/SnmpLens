package native

import (
	"errors"
	"image"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/directory"
)

// The directory a server asks who people are (design/server.md, "A directory"): a page of the
// Server section, an administrator's. It is a draft until it is saved, and is asked as the
// draft has it.

type directoryForm struct {
	reading, read bool
	readAt        time.Time
	failed        string
	// now is as the server last said, and of what the draft was filled with.
	now team.DirectoryNow
	of  accounts.Directory

	on, startTLS                   widget.Bool
	addresses, reader, password    widget.Editor
	authorities, base, login, only widget.Editor
	more                           widget.Clickable
	open                           bool // what is seldom changed is shown
	gives                          []*giftRow

	// Asking it: what it says, and who somebody is.
	try, trust, trustNo widget.Clickable
	who                 widget.Editor
	trying              bool
	trial               *team.DirectoryTrial
	trialFailed         string

	// Choosing a group of it.
	text       widget.Editor
	search     widget.Clickable
	searching  bool
	searched   bool
	found      team.DirectoryGroups
	adds       map[string]*widget.Clickable
	findFailed string
	edit       *giftEditor

	save, back widget.Clickable
	saving     bool
	saveFailed string
}

type giftRow struct {
	accounts.Gift
	change, remove widget.Clickable
}

// giftEditor is what a group gives, or a claim of a provider, in a dialog: title and hint say
// so, and keep takes what was decided.
type giftEditor struct {
	title, hint string
	// named says that it may be given a name, which some providers have none for.
	named bool
	name  widget.Editor
	keep  func(name string, r accounts.Rights)

	dlg  kit.Dialog
	list widget.List
	rightsForm
	tried      bool
	ok, cancel widget.Clickable
}

// --- Reading it ---

// keepDirectoryRead reads it now and again while a page shows something of it.
func (u *ui) keepDirectoryRead(gtx C) {
	f := &u.settings.server
	d := &f.directory
	if d.reading || u.away() || gtx.Now.Sub(d.readAt) < peopleEvery {
		return
	}
	d.reading, d.readAt = true, gtx.Now
	gen, src := f.gen, u.app
	go func() {
		now, err := src.TeamDirectory()
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			if d.reading = false; err != nil {
				d.failed = sentence(u.reason(err))
				return
			}
			d.failed, d.now = "", now
			if !d.read || !d.saving && len(d.changes()) == 0 {
				d.fill(now.Directory) // nothing here is lost by it
			}
			d.read = true
		})
	}()
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(peopleEvery)})
}

func (d *directoryForm) fill(is accounts.Directory) {
	if d.read && d.is(is) {
		d.of = is
		return // what is typed in keeps its caret
	}
	d.of = is
	d.on.Value, d.startTLS.Value = is.On, is.StartTLS
	single(&d.addresses, strings.Join(is.Addresses, ", "))
	single(&d.reader, is.Reader)
	secret(&d.password, "")
	d.authorities.SetText(is.Authorities)
	single(&d.base, is.Base)
	single(&d.login, is.Login)
	single(&d.only, is.Only)
	if !d.read {
		single(&d.who, "")
		single(&d.text, "")
		d.who.Submit, d.text.Submit = true, true
		d.open = is.Login != "" || is.Only != "" || is.Authorities != ""
	}
	d.gives = nil
	for _, g := range is.Gives {
		d.gives = append(d.gives, &giftRow{Gift: g})
	}
}

// directory is what the form says.
func (d *directoryForm) directory() accounts.Directory {
	is := d.of
	is.On, is.StartTLS = d.on.Value, d.startTLS.Value
	is.Addresses = strings.FieldsFunc(d.addresses.Text(), func(r rune) bool { return strings.ContainsRune(", ;\t\n", r) })
	is.Reader, is.Authorities = strings.TrimSpace(d.reader.Text()), strings.TrimSpace(d.authorities.Text())
	if strings.TrimSpace(d.of.Authorities) == is.Authorities {
		is.Authorities = d.of.Authorities
	}
	is.Base, is.Login, is.Only = strings.TrimSpace(d.base.Text()), strings.TrimSpace(d.login.Text()), strings.TrimSpace(d.only.Text())
	if !slices.Equal(is.Addresses, d.of.Addresses) {
		is.Kind = "" // which another one says of itself
	}
	is.Gives = nil // and not an empty list, which would read as a change
	for _, g := range d.gives {
		is.Gives = append(is.Gives, g.Gift)
	}
	return is
}

// is says that the form says this.
func (d *directoryForm) is(of accounts.Directory) bool {
	changes, err := team.Changes(of, d.directory(), "addresses", "gives")
	return err == nil && len(changes) == 0
}

func (d *directoryForm) changes() []team.Edit {
	changes, _ := team.Changes(d.of, d.directory(), "addresses", "gives")
	return changes
}

// whole says that there is enough to ask it.
func (d *directoryForm) whole() bool {
	is := d.directory()
	return len(is.Addresses) > 0 && is.Reader != "" && (d.password.Len() > 0 || d.keepsPassword())
}

// keepsPassword says that the password the server has goes where this is.
func (d *directoryForm) keepsPassword() bool {
	return d.now.Password && d.directory().Way() == d.now.Way()
}

// --- Asking it ---

// asksDirectory asks it something in the way the form says, and gives what came of it to then.
func (u *ui) asksDirectory(do func(src windowSource, was, is accounts.Directory, password string) error, then func(error)) {
	f := &u.settings.server
	d := &f.directory
	gen, src, was, is, password := f.gen, u.app, d.of, d.directory(), d.password.Text()
	u.surely(func() error { return do(src, was, is, password) }, func(err error) {
		if f.gen == gen {
			then(err)
		}
	})
}

// ofDirectory is why it could not be asked: with what is behind it, which is what whoever has
// to see to it needs.
func (u *ui) ofDirectory(err error) string {
	why := sentence(u.reason(err))
	var c interface{ ErrorCode() string }
	if errors.As(err, &c) && strings.HasPrefix(c.ErrorCode(), "directory") && !u.anon.on {
		if m := err.Error(); m != why {
			why += "\n" + m
		}
	}
	return why
}

func (u *ui) tryDirectory() {
	d := &u.settings.server.directory
	if d.trying || !d.whole() {
		return
	}
	d.trying, d.trial, d.trialFailed = true, nil, ""
	who := strings.TrimSpace(d.who.Text())
	var t team.DirectoryTrial
	u.asksDirectory(func(src windowSource, was, is accounts.Directory, password string) (err error) {
		t, err = src.TryTeamDirectory(was, is, password, who)
		return err
	}, func(err error) {
		if d.trying = false; err != nil {
			d.trialFailed = u.ofDirectory(err)
		}
		if err == nil || t.By != "" {
			d.trial = &t
		}
	})
}

func (u *ui) searchGroups() {
	d := &u.settings.server.directory
	if d.searching || !d.whole() {
		return
	}
	d.searching, d.findFailed = true, ""
	text := strings.TrimSpace(d.text.Text())
	var g team.DirectoryGroups
	u.asksDirectory(func(src windowSource, was, is accounts.Directory, password string) (err error) {
		g, err = src.TeamDirectoryGroups(was, is, password, text)
		return err
	}, func(err error) {
		if d.searching = false; err != nil {
			d.findFailed = u.ofDirectory(err)
			return
		}
		d.searched, d.found = true, g
		keepClicks(&d.adds, g.List, func(g directory.Group) string { return g.ID })
	})
}

func (u *ui) saveDirectory() {
	d := &u.settings.server.directory
	d.saving, d.saveFailed = true, ""
	is := d.directory()
	u.asksDirectory(func(src windowSource, was, is accounts.Directory, password string) error {
		return src.SetTeamDirectory(was, is, password)
	}, func(err error) {
		if d.saving = false; err != nil {
			d.saveFailed = u.ofDirectory(err)
			return
		}
		d.password.SetText("")
		d.of, d.readAt = is, time.Time{} // and what the directory said of itself is read again
		u.m.tell(message{key: "native.server.directory.saved"}, kit.StateGood)
	})
}

func (u *ui) updateDirectory(gtx C) {
	d := &u.settings.server.directory
	u.keepDirectoryRead(gtx)
	if !d.read {
		return
	}
	if d.more.Clicked(gtx) {
		d.open = !d.open
	}
	d.startTLS.Update(gtx)
	d.on.Update(gtx)
	if submitted(gtx, &d.who) || d.try.Clicked(gtx) {
		u.tryDirectory()
	}
	if t := d.trial; t != nil && t.Certificate != nil {
		if d.trustNo.Clicked(gtx) {
			d.trial = nil
		} else if d.trust.Clicked(gtx) {
			d.authorities.SetText(strings.TrimSpace(strings.TrimSpace(d.authorities.Text()) + "\n" + t.Certificate.PEM))
			d.open = true
			u.tryDirectory()
		}
	}
	if submitted(gtx, &d.text) || d.search.Clicked(gtx) {
		u.searchGroups()
	}
	for _, g := range d.found.List {
		if d.adds[g.ID].Clicked(gtx) && !d.has(g.ID) {
			u.editGift(-1, accounts.Gift{Group: g.ID, Name: g.Name, DN: g.DN, Rights: accounts.Rights{Role: accounts.Reader}})
		}
	}
	for i, g := range d.gives {
		if g.change.Clicked(gtx) {
			u.editGift(i, g.Gift)
		}
		if g.remove.Clicked(gtx) {
			d.gives = slices.Delete(slices.Clone(d.gives), i, i+1)
			break
		}
	}
	if d.edit != nil && u.updateGift(gtx, d.edit) {
		d.edit = nil
	}
	if d.back.Clicked(gtx) {
		of, was := d.of, d.open
		d.read = false
		d.fill(of)
		d.read, d.open, d.saveFailed = true, was, ""
	}
	if d.save.Clicked(gtx) && !d.saving {
		u.saveDirectory()
	}
}

func (d *directoryForm) has(group string) bool {
	return slices.ContainsFunc(d.gives, func(g *giftRow) bool { return g.Group == group })
}

// --- What a group gives ---

// editGift is what the group of a row gives, -1 for one more.
func (u *ui) editGift(at int, g accounts.Gift) {
	d := &u.settings.server.directory
	d.edit = u.newGift(u.tr.T("native.server.directory.groupGives", "group", u.anon.shownSecret(g.Name)), u.tr.T("native.server.directory.givesHint"), g.Rights)
	d.edit.keep = func(_ string, r accounts.Rights) {
		if g.Rights = r; at < 0 {
			d.gives = append(d.gives, &giftRow{Gift: g})
		} else {
			d.gives[at].Gift = g
		}
	}
}

func (u *ui) newGift(title, hint string, r accounts.Rights) *giftEditor {
	e := &giftEditor{title: title, hint: hint}
	e.list.Axis = layout.Vertical
	e.fill(r, u.app.Targets().Groups)
	return e
}

// updateGift says that the dialog is done with.
func (u *ui) updateGift(gtx C, e *giftEditor) bool {
	if e.cancel.Clicked(gtx) || e.dlg.Dismissed(gtx) {
		return true
	}
	e.update(gtx)
	if !e.ok.Clicked(gtx) {
		return false
	}
	if e.tried = true; e.problem().key != "" {
		return false
	}
	e.keep(strings.TrimSpace(e.name.Text()), e.rights())
	return true
}

func (u *ui) giftDialog(gtx C, e *giftEditor) {
	th, tr := u.th, u.tr
	wrong := problem{}
	if m := e.problem(); e.tried && m.key != "" {
		wrong = problem{text: u.say(m), bad: true}
	}
	rows := []layout.Widget{u.sub(e.hint)}
	if e.named {
		rows = append(rows, u.fld(tr.T("native.server.provider.claimName"), th.Field(&e.name, "").Layout, tr.T("native.server.provider.claimNameHint")))
	}
	th.Dialog(&e.dlg, e.title).WithIcon("users").Wide(600).Fitted().Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &e.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
					return u.rows(gtx, 18, append(rows, u.rightsFields(&e.rightsForm, wrong, true, false)...)...)
				})
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.ok, kit.Primary, tr.T("native.server.directory.keep")).Layout))
		})
}

// --- The page ---

func (u *ui) directoryPage(gtx C) D {
	d := &u.settings.server.directory
	tr := u.tr
	if !d.read {
		return u.rows(gtx, 8, u.sub(tr.T("common.loading")), u.problemLine(problem{text: d.failed, bad: true}))
	}
	return u.rows(gtx, 24, u.directoryState, u.directoryWhere, u.directoryTrial, u.directoryGroups, u.directorySave)
}

func (u *ui) directoryState(gtx C) D {
	d := &u.settings.server.directory
	th, tr := u.th, u.tr
	at := func(t time.Time) string { return t.Local().Format("02/01/2006 15:04") }
	say, on := tr.T("native.server.directory.isOff"), false
	switch n := d.now; {
	case !n.On:
	case n.Why != "":
		say = tr.T("native.server.directory.isAway", "time", at(n.Failed))
	case n.Asked.IsZero():
		say, on = tr.T("native.server.directory.isOn"), true
	default:
		say, on = tr.T("native.server.directory.answered", "time", at(n.Asked), "server", u.anon.shownText(u.anon.shownHost(n.By))), true
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx C) D { return u.dot(gtx, on) }), layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(13, th.C.Text, say).Wrapped(3).Layout))
	}}
	if d.now.On && d.now.Why != "" {
		why := d.now.Why
		if u.anon.on {
			why = ""
		}
		rows = append(rows, u.problemLine(problem{text: why, bad: true}), u.sub(tr.T("native.server.directory.awayHint")))
	}
	return u.block(gtx, tr.T("native.server.directory.title"), tr.T("native.server.directory.hint"), append(rows, u.problemLine(problem{text: d.failed, bad: true}))...)
}

func (u *ui) directoryWhere(gtx C) D {
	d := &u.settings.server.directory
	th, tr := u.th, u.tr
	off := d.saving || u.away()
	password := tr.T("native.server.directory.passwordHint")
	held := ""
	if d.keepsPassword() {
		held = tr.T("native.server.directory.passwordKept")
	} else if d.now.Password {
		password = tr.T("native.server.directory.passwordMoved")
	}
	u.anon.anonMask(&d.addresses, &d.reader, &d.base)
	glyph := "chevron-right"
	if d.open {
		glyph = "chevron-down"
	}
	rows := []layout.Widget{
		u.fld(tr.T("native.server.directory.addresses"), th.Field(&d.addresses, "dc1.corp.example, dc2.corp.example").Off(off).Layout, tr.T("native.server.directory.addressesHint")),
		th.Checkbox(&d.startTLS, tr.T("native.server.directory.startTls")).Off(off).Layout,
		func(gtx C) D {
			return u.formGrid(gtx,
				u.fld(tr.T("native.server.directory.reader"), th.Field(&d.reader, "snmplens@corp.example").Off(off).Layout, tr.T("native.server.directory.readerHint")),
				u.fld(tr.T("native.team.password"), th.Field(&d.password, held).Off(off).Layout, password))
		},
		func(gtx C) D {
			return kit.Flow(gtx, 10, th.Button(&d.more, kit.Tertiary, tr.T("native.server.directory.more")).WithIcon(glyph).Folding(d.open).Smaller().Layout)
		},
	}
	if d.open {
		login := "uid"
		if d.now.Kind == directory.ActiveDirectory {
			login = "sAMAccountName"
		}
		rows = append(rows,
			u.fld(tr.T("native.server.directory.authorities"), th.Field(&d.authorities, "-----BEGIN CERTIFICATE-----").Rows(3).Code().Off(off).Layout, tr.T("native.server.directory.authoritiesHint")),
			u.fld(tr.T("native.server.directory.base"), th.Field(&d.base, "DC=corp,DC=example").Off(off).Layout, tr.T("native.server.directory.baseHint")),
			func(gtx C) D {
				return u.formGrid(gtx,
					u.fld(tr.T("native.server.directory.login"), th.Field(&d.login, login).Off(off).Layout, tr.T("native.server.directory.loginHint")),
					u.fld(tr.T("native.server.directory.filter"), th.Field(&d.only, "(department=Network)").Off(off).Layout, tr.T("native.server.directory.filterHint")))
			})
	}
	return u.block(gtx, tr.T("native.server.directory.where"), "", rows...)
}

func (u *ui) directoryTrial(gtx C) D {
	d := &u.settings.server.directory
	th, tr := u.th, u.tr
	off := d.trying || u.away() || !d.whole()
	label, glyph := tr.T("native.server.directory.try"), "play"
	if d.trying {
		label, glyph = tr.T("native.server.directory.trying"), "loader-circle"
	}
	u.anon.anonMask(&d.who)
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Field(&d.who, tr.T("native.server.directory.somebody")).Off(d.trying).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Button(&d.try, kit.Secondary, label).WithIcon(glyph).Off(off).Layout))
	}}
	if t := d.trial; t != nil && t.Certificate != nil {
		rows = append(rows, func(gtx C) D { return u.certificateShown(gtx, t.Certificate, &d.trust, &d.trustNo, d.trying) })
	} else if t != nil {
		rows = append(rows, u.directoryIs(t)...)
	}
	return u.block(gtx, tr.T("native.server.directory.tryTitle"), tr.T("native.server.directory.tryHint"), append(rows, u.problemLine(problem{text: d.trialFailed, bad: true}))...)
}

// directoryIs is what the directory said of itself, and of somebody.
func (u *ui) directoryIs(t *team.DirectoryTrial) []layout.Widget {
	th, tr := u.th, u.tr
	c := th.C
	kind := "LDAP"
	if t.Is.Kind == directory.ActiveDirectory {
		kind = "Active Directory"
	}
	if t.Is.Vendor != "" {
		kind += " (" + t.Is.Vendor + ")"
	}
	rows := []layout.Widget{
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "circle-check", 16, c.Good) }), layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(13, c.Text, tr.T("native.server.directory.answers", "kind", kind, "server", u.anon.shownText(u.anon.shownHost(t.By)), "base", u.anon.shownSecret(t.Is.Base))).Wrapped(4).Layout))
		},
	}
	if t.Is.Locks > 0 {
		if tries := u.settings.server.signInRules().Tries; tries >= t.Is.Locks {
			rows = append(rows, u.note(tr.T("native.server.directory.locksFirst", "count", t.Is.Locks, "tries", tries), true))
		} else {
			rows = append(rows, u.sub(tr.T("native.server.directory.locks", "count", t.Is.Locks)))
		}
	}
	p := t.Somebody
	if p == nil {
		return rows
	}
	say, col := tr.T("native.server.directory.comesIn"), c.Good
	switch {
	case p.Ours:
		say, col = tr.T("native.server.directory.isOurs"), c.Warn
	case p.Closed != "":
		say, col = u.say(closedWords[p.Closed]), c.Bad
	case !p.ComesIn():
		say, col = tr.T("native.server.directory.inNoGroup"), c.Bad
	}
	name := u.anon.shownSecret(p.Name)
	if p.Called != "" && !u.anon.on {
		name += " · " + p.Called
	}
	return append(rows, func(gtx C) D {
		return th.Card(gtx, 10, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			head := []func(C) D{th.Label(13, c.Text, name).Bold().Layout}
			if p.ComesIn() {
				head = append(head, u.rightsTags(p.Rights)...)
			}
			in := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 8, head...) }, th.Label(13, col, say).Wrapped(3).Layout}
			if len(p.Groups) > 0 {
				names := slices.Clone(p.Groups)
				for i, g := range names {
					names[i] = u.anon.shownSecret(g)
				}
				in = append(in, th.Label(12, c.TextLight, tr.T("native.server.directory.by", "groups", strings.Join(names, ", "))).Wrapped(4).Layout)
			}
			if p.ComesIn() && p.Rights.Role != accounts.Admin && len(p.Rights.Groups) > 0 {
				in = append(in, th.Label(12, c.TextLight, tr.T("native.server.sees", "groups", strings.Join(u.groupNames(p.Rights.Groups), ", "))).Wrapped(3).Layout)
			}
			return u.rows(gtx, 4, append(in, th.Code(12, c.Muted, u.anon.shownSecret(p.DN)).Wrapped(3).Layout)...)
		})
	})
}

var closedWords = map[directory.Why]message{
	directory.Disabled: {key: "native.server.directory.closed.disabled"},
	directory.Over:     {key: "native.server.directory.closed.over"},
	directory.Password: {key: "native.server.directory.closed.password"},
	directory.Hours:    {key: "native.server.directory.closed.hours"},
	directory.Locked:   {key: "native.server.directory.closed.locked"},
}

// certificateShown is one that nobody the server trusts has signed, to compare: a directory's,
// or a provider's.
func (u *ui) certificateShown(gtx C, x *team.ShownCertificate, trust, not *widget.Clickable, off bool) D {
	th, tr := u.th, u.tr
	c := th.C
	return th.Card(gtx, 12, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return u.rows(gtx, 10,
			th.Label(13, c.Text, tr.T("native.server.directory.compare", "server", u.anon.shownText(u.anon.shownHost(x.At)))).Wrapped(8).Layout,
			th.Code(12, c.Text, foldedFingerprint(x.Fingerprint)).Wrapped(4).Layout,
			th.Label(12, c.Muted, tr.T("native.server.directory.certificate", "subject", u.anon.shownSecret(x.Subject), "issuer", u.anon.shownSecret(x.Issuer), "until", x.Until.Local().Format("02/01/2006"))).Wrapped(4).Layout,
			func(gtx C) D {
				return kit.Flow(gtx, 10, th.Button(not, kit.Secondary, tr.T("common.cancel")).Smaller().Layout,
					th.Button(trust, kit.Primary, tr.T("native.team.certificate.same")).Smaller().Off(off).Layout)
			})
	})
}

func (u *ui) directoryGroups(gtx C) D {
	d := &u.settings.server.directory
	th, tr := u.th, u.tr
	off := d.saving || u.away()
	var rows []layout.Widget
	for _, g := range d.gives {
		rows = append(rows, func(gtx C) D { return u.giftView(gtx, g, off) })
	}
	if len(d.gives) == 0 {
		rows = append(rows, u.sub(tr.T("native.server.directory.noGroups")))
	}
	label, glyph := tr.T("native.server.directory.search"), "search"
	if d.searching {
		label, glyph = tr.T("native.server.directory.searching"), "loader-circle"
	}
	rows = append(rows, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Field(&d.text, tr.T("native.server.directory.searchHint")).Off(d.searching).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Button(&d.search, kit.Secondary, label).WithIcon(glyph).Off(d.searching || u.away() || !d.whole()).Layout))
	}, u.problemLine(problem{text: d.findFailed, bad: true}))
	if d.searched {
		left := slices.DeleteFunc(slices.Clone(d.found.List), func(g directory.Group) bool { return d.has(g.ID) })
		for _, g := range left {
			rows = append(rows, func(gtx C) D { return u.foundGroup(gtx, g, off) })
		}
		switch {
		case d.found.More:
			rows = append(rows, u.sub(tr.T("native.server.directory.moreGroups")))
		case len(left) == 0:
			rows = append(rows, u.sub(tr.T("native.server.directory.noneFound")))
		}
	}
	return u.block(gtx, tr.T("native.server.directory.groups"), tr.T("native.server.directory.groupsHint"), rows...)
}

func (u *ui) giftView(gtx C, g *giftRow, off bool) D {
	th := u.th
	return th.Card(gtx, 10, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				rows := []layout.Widget{func(gtx C) D {
					return kit.Flow(gtx, 8, append([]func(C) D{th.Label(13, th.C.Text, u.anon.shownSecret(g.Name)).Bold().Layout}, u.rightsTags(g.Rights)...)...)
				}}
				if g.Rights.Role != accounts.Admin && len(g.Rights.Groups) > 0 {
					rows = append(rows, th.Label(12, th.C.TextLight, u.tr.T("native.server.sees", "groups", strings.Join(u.groupNames(g.Rights.Groups), ", "))).Wrapped(3).Layout)
				}
				return u.rows(gtx, 4, append(rows, th.Code(12, th.C.Muted, u.anon.shownSecret(g.DN)).Wrapped(2).Layout)...)
			}),
			layout.Rigid(th.IconButton(&g.change, "pencil").Off(off).Layout),
			layout.Rigid(th.IconButton(&g.remove, "trash-2").Off(off).Layout))
	})
}

func (u *ui) foundGroup(gtx C, g directory.Group, off bool) D {
	d := &u.settings.server.directory
	th := u.th
	under := u.anon.shownSecret(g.DN)
	if g.About != "" && !u.anon.on {
		under = g.About + "\n" + under
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(th.IconButton(d.adds[g.ID], "plus").Off(off).Layout),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Flexed(1, func(gtx C) D {
			return u.rows(gtx, 2, th.Label(13, th.C.Text, u.anon.shownSecret(g.Name)).Layout, th.Label(12, th.C.Muted, under).Wrapped(3).Layout)
		}))
}

func (u *ui) directorySave(gtx C) D {
	d := &u.settings.server.directory
	th, tr := u.th, u.tr
	same := len(d.changes()) == 0 && d.password.Len() == 0
	off := d.saving || u.away()
	rows := []layout.Widget{th.Checkbox(&d.on, tr.T("native.server.directory.on")).Off(off).Layout}
	if d.of.On && !d.on.Value {
		rows = append(rows, u.note(tr.T("native.server.directory.offWarn"), true))
	} else {
		rows = append(rows, u.sub(tr.T("native.server.directory.onHint")))
	}
	return u.block(gtx, tr.T("native.server.directory.onTitle"), "", append(rows, u.problemLine(problem{text: d.saveFailed, bad: true}), func(gtx C) D {
		return kit.Flow(gtx, 10, th.Button(&d.back, kit.Secondary, tr.T("native.server.rules.asTheyWere")).Off(off || same).Layout,
			th.Button(&d.save, kit.Primary, tr.T("native.server.directory.saveIt")).Off(off || same).Layout)
	})...)
}
