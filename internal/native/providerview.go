package native

import (
	"errors"
	"image"
	"net/url"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/openid"
)

// The OpenID Connect provider people sign in at by their browser (design/server.md, "OpenID
// Connect"): a page of the Server section, an administrator's. Like the directory's it is a
// draft until it is saved, and is asked as the draft has it.

type providerForm struct {
	reading, read bool
	readAt        time.Time
	failed        string
	// now is as the server last said, and of what the draft was filled with.
	now team.ProviderNow
	of  accounts.Provider

	on                            widget.Bool
	issuer, client, secret, label widget.Editor
	// forget has the secret that is kept be no more, which forgets presses.
	forget                     bool
	forgets                    widget.Clickable
	scopes, login, authorities widget.Editor
	shapes                     [len(providerShapes)]widget.Clickable
	home, more                 widget.Clickable
	open                       bool // what is seldom changed is shown

	// What its claims give, and one more of them written by hand.
	gives          []*claimRow
	claim, value   widget.Editor
	add, everybody widget.Clickable
	addWrong       message
	edit           *giftEditor

	// Asking it: what it is, and what it says of whoever is here.
	try, trust, trustNo, signIn widget.Clickable
	trying                      bool
	trial                       *team.ProviderTrial
	trialFailed                 string
	browser                     browserForm
	says                        *team.ProviderSays
	adds                        map[string]*widget.Clickable

	save, back widget.Clickable
	saving     bool
	saveFailed string
}

type claimRow struct {
	accounts.Claimed
	change, remove widget.Clickable
}

// providerShapes are the addresses of those most companies have, with what is theirs to
// change in capitals.
var providerShapes = [...]struct{ name, issuer string }{
	{"Microsoft Entra ID", "https://login.microsoftonline.com/TENANT-ID/v2.0"},
	{"Google", "https://accounts.google.com"},
	{"Keycloak", "https://HOST/realms/REALM"},
}

// providerHome is where every provider sends a browser back to: this computer, on whatever
// port is free.
const providerHome = "http://localhost"

// --- Reading it ---

func (u *ui) keepProviderRead(gtx C) {
	f := &u.settings.server
	d := &f.provider
	if d.reading || u.away() || gtx.Now.Sub(d.readAt) < peopleEvery {
		return
	}
	d.reading, d.readAt = true, gtx.Now
	gen, src := f.gen, u.app
	go func() {
		now, err := src.TeamProvider()
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			if d.reading = false; err != nil {
				d.failed = sentence(u.reason(err))
				return
			}
			d.failed, d.now = "", now
			if !d.read || !d.saving && d.same() {
				d.fill(now.Provider) // nothing here is lost by it
			}
			d.read = true
		})
	}()
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(peopleEvery)})
}

func (d *providerForm) fill(is accounts.Provider) {
	if d.read && d.is(is) {
		d.of = is
		return // what is typed in keeps its caret
	}
	d.of = is
	d.on.Value = is.On
	single(&d.issuer, is.Issuer)
	single(&d.client, is.Client)
	secret(&d.secret, "")
	d.forget = false
	single(&d.label, is.Label)
	single(&d.scopes, strings.Join(is.Scopes, " "))
	single(&d.login, is.Login)
	d.authorities.SetText(is.Authorities)
	if !d.read {
		single(&d.claim, "groups")
		single(&d.value, "")
		d.value.Submit = true
		d.open = len(is.Scopes) > 0 || is.Login != "" || is.Authorities != ""
	}
	d.gives = nil
	for _, g := range is.Gives {
		d.gives = append(d.gives, &claimRow{Claimed: g})
	}
}

// provider is what the form says.
func (d *providerForm) provider() accounts.Provider {
	is := d.of
	is.On, is.Label = d.on.Value, strings.TrimSpace(d.label.Text())
	// Which is what most of their pages give to be copied.
	is.Issuer = strings.TrimSuffix(strings.TrimSpace(d.issuer.Text()), "/.well-known/openid-configuration")
	is.Client, is.Login = strings.TrimSpace(d.client.Text()), strings.TrimSpace(d.login.Text())
	is.Scopes = nil // and not an empty list, which would read as a change
	if list := strings.FieldsFunc(d.scopes.Text(), func(r rune) bool { return strings.ContainsRune(", ;\t\n", r) }); len(list) > 0 {
		is.Scopes = list
	}
	is.Authorities = strings.TrimSpace(d.authorities.Text())
	if strings.TrimSpace(d.of.Authorities) == is.Authorities {
		is.Authorities = d.of.Authorities
	}
	is.Gives = nil
	for _, g := range d.gives {
		is.Gives = append(is.Gives, g.Claimed)
	}
	return is
}

// is says that the form says this.
func (d *providerForm) is(of accounts.Provider) bool {
	changes, err := team.Changes(of, d.provider(), "gives", "scopes")
	return err == nil && len(changes) == 0
}

// same says that nothing is changed.
func (d *providerForm) same() bool { return d.is(d.of) && d.secret.Len() == 0 && !d.forget }

// whole says that there is enough to ask it.
func (d *providerForm) whole() bool {
	is := d.provider()
	at, err := url.Parse(is.Issuer)
	return err == nil && at.Scheme == "https" && at.Host != "" && is.Client != ""
}

// keepsSecret says that the secret the server has goes where this is.
func (d *providerForm) keepsSecret() bool {
	return d.now.Secret && !d.forget && d.provider().Way() == d.now.Way()
}

// given is the secret as the server is told it, nil for the one it has.
func (d *providerForm) given() *string {
	if s := d.secret.Text(); s != "" || d.now.Secret && !d.keepsSecret() {
		return &s
	}
	return nil
}

func (d *providerForm) has(claim, value string) bool {
	return slices.ContainsFunc(d.gives, func(g *claimRow) bool { return g.Claim == claim && g.Value == value })
}

// --- Asking it ---

// asksProvider asks it something in the way the form says, and gives what came of it to then.
func (u *ui) asksProvider(do func(src windowSource, was, is accounts.Provider, secret *string) error, then func(error)) {
	f := &u.settings.server
	d := &f.provider
	gen, src, was, is, secret := f.gen, u.app, d.of, d.provider(), d.given()
	u.surely(func() error { return do(src, was, is, secret) }, func(err error) {
		if f.gen == gen {
			then(err)
		}
	})
}

// ofProvider is why it could not be asked, with what is behind it.
func (u *ui) ofProvider(err error) string {
	why := sentence(u.reason(err))
	var c interface{ ErrorCode() string }
	if errors.As(err, &c) && !u.anon.on {
		if m := err.Error(); m != why && (strings.HasPrefix(c.ErrorCode(), "provider") || team.NotTrusted.Is(err)) {
			why += "\n" + m
		}
	}
	return why
}

func (u *ui) tryProvider() {
	d := &u.settings.server.provider
	if d.trying || !d.whole() {
		return
	}
	d.trying, d.trial, d.says, d.trialFailed = true, nil, nil, ""
	d.browser.drop()
	var t team.ProviderTrial
	u.asksProvider(func(src windowSource, was, is accounts.Provider, secret *string) (err error) {
		t, err = src.TryTeamProvider(was, is, secret)
		return err
	}, func(err error) {
		if d.trying = false; err != nil {
			d.trialFailed = u.ofProvider(err)
			return
		}
		d.trial = &t
	})
}

// signInAtProvider has whoever is here sign in at it, to see what it says of them.
func (u *ui) signInAtProvider() {
	d := &u.settings.server.provider
	if d.trying || !d.whole() {
		return
	}
	d.trying, d.says, d.trialFailed = true, nil, ""
	var ask team.Ask
	u.asksProvider(func(src windowSource, was, is accounts.Provider, secret *string) (err error) {
		ask, err = src.SignInAtProvider(was, is, secret)
		return err
	}, func(err error) {
		if d.trying = false; err != nil {
			d.trialFailed = u.ofProvider(err)
			return
		}
		u.goes(&d.browser, ask.Browser)
	})
}

// providerSaid is a browser that came back from it.
func (u *ui) providerSaid(back openid.Back) {
	f := &u.settings.server
	d := &f.provider
	d.trying = true
	gen, src := f.gen, u.app
	go func() {
		says, err := src.ProviderSaysOf(back)
		u.m.post(func() {
			if f.gen != gen {
				return
			}
			if d.trying = false; err != nil {
				d.trialFailed = u.ofProvider(err)
				return
			}
			d.says = &says
			keepClicks(&d.adds, says.Says, saidKey)
		})
	}()
}

func saidKey(s openid.Said) string { return s.Claim + "\x00" + s.Value }

func (u *ui) saveProvider() {
	d := &u.settings.server.provider
	d.saving, d.saveFailed = true, ""
	is := d.provider()
	u.asksProvider(func(src windowSource, was, is accounts.Provider, secret *string) error {
		return src.SetTeamProvider(was, is, secret)
	}, func(err error) {
		if d.saving = false; err != nil {
			d.saveFailed = u.ofProvider(err)
			return
		}
		d.now.Secret = d.keepsSecret() || d.secret.Len() > 0
		d.now.Provider = is
		d.secret.SetText("")
		d.forget, d.of, d.readAt = false, is, time.Time{}
		u.m.tell(message{key: "native.server.provider.saved"}, kit.StateGood)
	})
}

func (u *ui) updateProvider(gtx C) {
	d := &u.settings.server.provider
	u.keepProviderRead(gtx)
	if !d.read {
		return
	}
	if d.more.Clicked(gtx) {
		d.open = !d.open
	}
	d.on.Update(gtx)
	if d.home.Clicked(gtx) {
		u.copyAs(gtx, providerHome, u.tr.T("native.server.provider.home"))
	}
	if d.forgets.Clicked(gtx) {
		d.forget = true
	}
	for i := range d.shapes {
		if d.shapes[i].Clicked(gtx) {
			d.issuer.SetText(providerShapes[i].issuer)
		}
	}
	if d.try.Clicked(gtx) {
		u.tryProvider()
	}
	if t := d.trial; t != nil && t.Certificate != nil {
		if d.trustNo.Clicked(gtx) {
			d.trial = nil
		} else if d.trust.Clicked(gtx) {
			d.authorities.SetText(strings.TrimSpace(strings.TrimSpace(d.authorities.Text()) + "\n" + t.Certificate.PEM))
			d.open = true
			u.tryProvider()
		}
	}
	if d.signIn.Clicked(gtx) {
		if d.browser.run != nil {
			u.browse(d.browser.run.url)
		} else {
			u.signInAtProvider()
		}
	}
	u.updateBrowser(gtx, &d.browser)
	if b := &d.browser; b.got != nil {
		back := *b.got
		b.got = nil
		u.providerSaid(back)
	}
	u.updateClaims(gtx)
	if d.back.Clicked(gtx) {
		of, was := d.of, d.open
		d.read = false
		d.fill(of)
		d.read, d.open, d.saveFailed = true, was, ""
	}
	if d.save.Clicked(gtx) && !d.saving {
		u.saveProvider()
	}
}

// --- What its claims give ---

func (u *ui) updateClaims(gtx C) {
	d := &u.settings.server.provider
	reader := accounts.Rights{Role: accounts.Reader}
	if submitted(gtx, &d.value) || d.add.Clicked(gtx) {
		claim, value := strings.TrimSpace(d.claim.Text()), strings.TrimSpace(d.value.Text())
		switch d.addWrong = (message{}); {
		case claim == "" || value == "":
		case !openid.Gives(claim):
			d.addWrong = message{key: "native.server.provider.claimNot", args: []any{"claim", claim}}
		case !d.has(claim, value):
			u.editClaim(-1, accounts.Claimed{Claim: claim, Value: value, Rights: reader})
		}
	}
	if d.everybody.Clicked(gtx) && !d.has("", "") {
		u.editClaim(-1, accounts.Claimed{Rights: reader})
	}
	if d.says != nil {
		for _, s := range d.says.Says {
			if s.Gives && d.adds[saidKey(s)].Clicked(gtx) && !d.has(s.Claim, s.Value) {
				u.editClaim(-1, accounts.Claimed{Claim: s.Claim, Value: s.Value, Rights: reader})
			}
		}
	}
	for i, g := range d.gives {
		if g.change.Clicked(gtx) {
			u.editClaim(i, g.Claimed)
		}
		if g.remove.Clicked(gtx) {
			d.gives = slices.Delete(slices.Clone(d.gives), i, i+1)
			break
		}
	}
	if d.edit != nil && u.updateGift(gtx, d.edit) {
		d.edit = nil
	}
}

func (u *ui) editClaim(at int, g accounts.Claimed) {
	d := &u.settings.server.provider
	e := u.newGift(u.tr.T("native.server.directory.groupGives", "group", u.claimName(g)), u.tr.T("native.server.provider.givesHint"), g.Rights)
	if e.named = g.Claim != ""; e.named {
		single(&e.name, g.Name)
		e.name.MaxLen = 100
	}
	e.keep = func(name string, r accounts.Rights) {
		if g.Name, g.Rights = name, r; at < 0 {
			d.gives = append(d.gives, &claimRow{Claimed: g})
			d.value.SetText("")
		} else {
			d.gives[at].Claimed = g
		}
	}
	d.edit = e
}

// claimName is a claim as somebody reads it.
func (u *ui) claimName(g accounts.Claimed) string {
	switch {
	case g.Claim == "":
		return u.tr.T("native.server.provider.everybody")
	case g.Name != "":
		return u.anon.shownSecret(g.Name)
	}
	return u.anon.shownSecret(g.Value)
}

// --- The page ---

func (u *ui) providerPage(gtx C) D {
	d := &u.settings.server.provider
	if !d.read {
		return u.rows(gtx, 8, u.sub(u.tr.T("common.loading")), u.problemLine(problem{text: d.failed, bad: true}))
	}
	return u.rows(gtx, 24, u.providerState, u.providerWhere, u.providerTrial, u.providerClaims, u.providerSave)
}

func (u *ui) providerState(gtx C) D {
	d := &u.settings.server.provider
	th, tr := u.th, u.tr
	at := func(t time.Time) string { return t.Local().Format("02/01/2006 15:04") }
	say, on := tr.T("native.server.provider.isOff"), false
	switch n := d.now; {
	case !n.On:
	case n.Why != "":
		say = tr.T("native.server.provider.isAway", "time", at(n.Failed))
	case n.Asked.IsZero():
		say, on = tr.T("native.server.provider.isOn"), true
	default:
		say, on = tr.T("native.server.provider.answered", "time", at(n.Asked)), true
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
		rows = append(rows, u.problemLine(problem{text: why, bad: true}), u.sub(tr.T("native.server.provider.awayHint")))
	}
	return u.block(gtx, tr.T("native.server.provider.title"), tr.T("native.server.provider.hint"), append(rows, u.problemLine(problem{text: d.failed, bad: true}))...)
}

func (u *ui) providerWhere(gtx C) D {
	d := &u.settings.server.provider
	th, tr := u.th, u.tr
	off := d.saving || u.away()
	held, hint := "", tr.T("native.server.provider.secretHint")
	kept := d.keepsSecret()
	switch {
	case kept:
		held = tr.T("native.server.directory.passwordKept")
	case d.forget:
		hint = tr.T("native.server.provider.secretGone")
	case d.now.Secret:
		hint = tr.T("native.server.provider.secretMoved")
	}
	u.anon.anonMask(&d.issuer, &d.client)
	glyph := "chevron-right"
	if d.open {
		glyph = "chevron-down"
	}
	shapes := []func(C) D{th.Label(12, th.C.Muted, tr.T("native.server.provider.shapes")).Layout}
	for i, s := range providerShapes {
		shapes = append(shapes, th.Button(&d.shapes[i], kit.Tertiary, s.name).Smaller().Off(off).Layout)
	}
	wrong := problem{}
	if at := strings.TrimSpace(d.issuer.Text()); at != "" && !strings.HasPrefix(at, "https://") {
		wrong = problem{text: tr.T("native.server.provider.issuerWrong"), bad: true}
	}
	rows := []layout.Widget{
		u.fld(tr.T("native.server.provider.home"), u.toCopy(&d.home, providerHome), tr.T("native.server.provider.homeHint")),
		u.fld(tr.T("native.server.provider.issuer"), th.Field(&d.issuer, "https://sso.corp.example/realms/corp").Wrong(wrong.bad).Off(off).Layout, tr.T("native.server.provider.issuerHint")),
		u.problemLine(wrong),
		func(gtx C) D { return kit.Flow(gtx, 6, shapes...) },
		func(gtx C) D {
			return u.formGrid(gtx,
				u.fld(tr.T("native.server.provider.client"), th.Field(&d.client, "snmplens").Off(off).Layout, tr.T("native.server.provider.clientHint")),
				func(gtx C) D {
					return u.rows(gtx, 6, u.fld(tr.T("native.server.provider.secret"), th.Field(&d.secret, held).Off(off).Layout, hint), func(gtx C) D {
						if !kept {
							return D{}
						}
						return kit.Flow(gtx, 6, th.Button(&d.forgets, kit.Tertiary, tr.T("native.server.provider.forget")).Smaller().Off(off).Layout)
					})
				})
		},
		u.fld(tr.T("native.server.provider.label"), th.Field(&d.label, tr.T("native.server.provider.labelExample")).Off(off).Layout, tr.T("native.server.provider.labelHint")),
		func(gtx C) D {
			return kit.Flow(gtx, 10, th.Button(&d.more, kit.Tertiary, tr.T("native.server.provider.more")).WithIcon(glyph).Folding(d.open).Smaller().Layout)
		},
	}
	if d.open {
		rows = append(rows,
			func(gtx C) D {
				return u.formGrid(gtx,
					u.fld(tr.T("native.server.provider.scopes"), th.Field(&d.scopes, "openid profile email offline_access").Off(off).Layout, tr.T("native.server.provider.scopesHint")),
					u.fld(tr.T("native.server.provider.login"), th.Field(&d.login, "preferred_username").Off(off).Layout, tr.T("native.server.provider.loginHint")))
			},
			u.fld(tr.T("native.server.directory.authorities"), th.Field(&d.authorities, "-----BEGIN CERTIFICATE-----").Rows(3).Code().Off(off).Layout, tr.T("native.server.directory.authoritiesHint")))
	}
	return u.block(gtx, tr.T("native.server.provider.where"), "", rows...)
}

func (u *ui) providerTrial(gtx C) D {
	d := &u.settings.server.provider
	th, tr := u.th, u.tr
	off := d.trying || u.away() || !d.whole()
	label, glyph := tr.T("native.server.directory.try"), "play"
	if d.trying {
		label, glyph = tr.T("native.server.directory.trying"), "loader-circle"
	}
	signIn := tr.T("native.server.provider.signIn")
	if d.browser.run != nil {
		signIn = tr.T("native.team.browser.openAgain")
	}
	rows := []layout.Widget{func(gtx C) D {
		return kit.Flow(gtx, 10, th.Button(&d.try, kit.Secondary, label).WithIcon(glyph).Off(off).Layout,
			th.Button(&d.signIn, kit.Secondary, signIn).WithIcon("globe").Off(off).Layout)
	}}
	if d.browser.run != nil {
		rows = append(rows, u.browserFields(&d.browser, d.browser.run.url, false, false)...)
	}
	switch t := d.trial; {
	case t != nil && t.Certificate != nil:
		rows = append(rows, func(gtx C) D { return u.certificateShown(gtx, t.Certificate, &d.trust, &d.trustNo, d.trying) })
	case t != nil:
		rows = append(rows, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "circle-check", 16, th.C.Good) }), layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(13, th.C.Text, tr.T("native.server.provider.answers", "host", u.anon.shownHost(t.Host))).Wrapped(4).Layout))
		})
		if !t.Renews {
			rows = append(rows, u.note(tr.T("native.server.provider.renewsNot"), true))
		}
	}
	if d.says != nil {
		rows = append(rows, u.providerSays)
	}
	why := d.trialFailed
	if why == "" && d.browser.failed != nil {
		why = sentence(u.browserReason(d.browser.failed))
	}
	return u.block(gtx, tr.T("native.server.directory.tryTitle"), tr.T("native.server.provider.tryHint"), append(rows, u.problemLine(problem{text: why, bad: true}))...)
}

// providerSays is what it said of whoever signed in at it.
func (u *ui) providerSays(gtx C) D {
	d := &u.settings.server.provider
	th, tr := u.th, u.tr
	c := th.C
	p := d.says
	name := u.anon.shownSecret(p.Name)
	if p.Called != "" && !u.anon.on {
		name += " · " + p.Called
	}
	// As the form has it now: a claim may have been given something since.
	rights, by, err := d.provider().Given(func(claim, value string) bool { return openid.Holds(p.Says, claim, value) })
	no := p.No
	if no == team.NoClaim.Code || no == "" {
		if no = ""; err != nil {
			no = team.NoClaim.Code
		}
	}
	say, col := tr.T("native.server.directory.comesIn"), c.Good
	if no != "" {
		say, col = cmpOr(u.refusal(no), no), c.Bad
	}
	head := []func(C) D{th.Label(13, c.Text, cmpOr(name, "?")).Bold().Layout}
	if no == "" {
		head = append(head, u.rightsTags(rights)...)
	}
	in := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 8, head...) }, th.Label(13, col, sentence(say)).Wrapped(4).Layout}
	if no == "" {
		names := make([]string, len(by))
		for i, g := range by {
			names[i] = u.claimName(g)
		}
		in = append(in, th.Label(12, c.TextLight, tr.T("native.server.directory.by", "groups", strings.Join(names, ", "))).Wrapped(4).Layout)
	}
	if !p.Renewed {
		in = append(in, u.note(tr.T("native.server.provider.renewsNot"), true))
	}
	if !p.When {
		in = append(in, u.note(tr.T("native.server.provider.whenNot"), false))
	}
	in = append(in, th.Label(12, c.Muted, tr.T("native.server.provider.says")).Wrapped(3).Layout)
	for _, s := range p.Says {
		in = append(in, func(gtx C) D { return u.saidView(gtx, s) })
	}
	return th.Card(gtx, 10, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return u.rows(gtx, 5, in...)
	})
}

func (u *ui) saidView(gtx C, s openid.Said) D {
	d := &u.settings.server.provider
	th := u.th
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			width := gtx.Dp(30)
			gtx.Constraints.Min.X = width
			if d.has(s.Claim, s.Value) {
				layout.Inset{Left: 7, Top: 5}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "check", 15, th.C.Good) })
			} else if s.Gives {
				th.IconButton(d.adds[saidKey(s)], "plus").Off(d.saving).Layout(gtx)
			}
			return D{Size: gtx.Constraints.Constrain(image.Pt(width, gtx.Dp(26)))}
		}),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(140)
			gtx.Constraints.Max.X = gtx.Dp(140)
			return th.Code(12, th.C.TextLight, s.Claim).Wrapped(2).Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Flexed(1, th.Code(12, th.C.Text, u.anon.shownSecret(s.Value)).Wrapped(3).Layout))
}

func (u *ui) providerClaims(gtx C) D {
	d := &u.settings.server.provider
	th, tr := u.th, u.tr
	off := d.saving || u.away()
	var rows []layout.Widget
	for _, g := range d.gives {
		rows = append(rows, func(gtx C) D { return u.claimView(gtx, g, off) })
	}
	if len(d.gives) == 0 {
		rows = append(rows, u.sub(tr.T("native.server.provider.noClaims")))
	}
	anybody := d.provider().Anybodys()
	if anybody {
		rows = append(rows, u.note(tr.T("native.server.provider.anybody"), true))
	}
	rows = append(rows, func(gtx C) D {
		return layout.Flex{Alignment: layout.End}.Layout(gtx,
			layout.Rigid(u.labelledField(tr.T("native.server.provider.claim"), th.Field(&d.claim, "groups").Wide(140).Off(off).Layout)),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, u.labelledField(tr.T("native.server.provider.value"), th.Field(&d.value, "net-admins").Off(off).Layout)),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Button(&d.add, kit.Secondary, tr.T("native.server.provider.add")).WithIcon("plus").
				Off(off || strings.TrimSpace(d.claim.Text()) == "" || strings.TrimSpace(d.value.Text()) == "").Layout))
	}, func(gtx C) D {
		if d.addWrong.key == "" {
			return D{}
		}
		return u.problemLine(problem{text: u.say(d.addWrong), bad: true})(gtx)
	}, u.sub(tr.T("native.server.provider.claimsWhere")), func(gtx C) D {
		if anybody || d.has("", "") {
			return D{}
		}
		return kit.Flow(gtx, 10, th.Button(&d.everybody, kit.Tertiary, tr.T("native.server.provider.giveEverybody")).WithIcon("users").Smaller().Off(off).Layout)
	})
	return u.block(gtx, tr.T("native.server.provider.claims"), tr.T("native.server.provider.claimsHint"), rows...)
}

func (u *ui) claimView(gtx C, g *claimRow, off bool) D {
	th := u.th
	return th.Card(gtx, 10, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				rows := []layout.Widget{func(gtx C) D {
					return kit.Flow(gtx, 8, append([]func(C) D{th.Label(13, th.C.Text, u.claimName(g.Claimed)).Bold().Layout}, u.rightsTags(g.Rights)...)...)
				}}
				if g.Rights.Role != accounts.Admin && len(g.Rights.Groups) > 0 {
					rows = append(rows, th.Label(12, th.C.TextLight, u.tr.T("native.server.sees", "groups", strings.Join(u.groupNames(g.Rights.Groups), ", "))).Wrapped(3).Layout)
				}
				if g.Claim != "" {
					rows = append(rows, th.Code(12, th.C.Muted, g.Claim+" = "+u.anon.shownSecret(g.Value)).Wrapped(2).Layout)
				}
				return u.rows(gtx, 4, rows...)
			}),
			layout.Rigid(th.IconButton(&g.change, "pencil").Off(off).Layout),
			layout.Rigid(th.IconButton(&g.remove, "trash-2").Off(off).Layout))
	})
}

func (u *ui) providerSave(gtx C) D {
	d := &u.settings.server.provider
	th, tr := u.th, u.tr
	off := d.saving || u.away() || d.same()
	rows := []layout.Widget{th.Checkbox(&d.on, tr.T("native.server.provider.on")).Off(d.saving || u.away()).Layout}
	is := d.provider()
	switch {
	case d.of.On && !d.on.Value:
		rows = append(rows, u.note(tr.T("native.server.directory.offWarn"), true))
	case d.of.On && (is.Issuer != d.of.Issuer || is.Client != d.of.Client):
		rows = append(rows, u.note(tr.T("native.server.provider.movedWarn"), true))
	default:
		rows = append(rows, u.sub(tr.T("native.server.provider.onHint")))
	}
	return u.block(gtx, tr.T("native.server.provider.onTitle"), "", append(rows, u.problemLine(problem{text: d.saveFailed, bad: true}), func(gtx C) D {
		return kit.Flow(gtx, 10, th.Button(&d.back, kit.Secondary, tr.T("native.server.rules.asTheyWere")).Off(off).Layout,
			th.Button(&d.save, kit.Primary, tr.T("native.server.provider.saveIt")).Off(off).Layout)
	})...)
}
