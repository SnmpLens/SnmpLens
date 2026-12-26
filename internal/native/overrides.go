package native

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// A target's overrides (TargetOverrideForm.svelte), open in its panel of the
// Targets window: where its identity comes from — the defaults, a credential
// profile, or identifiers of its own — and its transport. Opened and sealed in
// Go (app.TargetOverrides), written as one change by its own Save: a credential
// is not a thing to write by leaving a field.

// overrideSource is what the form asks of the application.
type overrideSource interface {
	TargetOverrides(address string) (app.TargetOverrides, error)
	SetTargetOverride(address string, was, is app.TargetOverride) error
	SaveTargetAsProfile(address string, p app.CredentialProfile, transport app.TargetOverride) (app.SnmpSaved, error)
}

// overrideForm is the form of the target whose overrides are open.
type overrideForm struct {
	address, label string
	loaded         app.TargetOverrides
	// identity is the defaults (0), a profile (1 to n) or the target's own
	// identifiers (n+1).
	identity kit.Select
	// Which of the target's own fields are overridden, and their values;
	// a v3 select at 0 is "(use default)".
	community, version, v3     widget.Bool
	communityEd                credential
	versionSel                 kit.Select
	authPass, privPass         credential
	user, context              widget.Editor
	level, auth, priv          kit.Select
	port, timeout, retries     widget.Bool
	repeats                    widget.Bool
	repeatsEd                  widget.Editor
	portEd, timeoutEd, retryEd widget.Editor
	profileName                widget.Editor
	profileErr                 string
	saveAs, clear, cancel      widget.Clickable
	save                       widget.Clickable
	saveAsTip                  kit.Tip
	busy                       bool
}

// load fills the form from what is stored, as the form's local copy is.
func (o *overrideForm) load(address, label string, v app.TargetOverrides) {
	*o = overrideForm{address: address, label: label, loaded: v}
	own := v.Own
	o.identity.Selected = 0
	if i := slices.IndexFunc(v.Profiles, func(p app.CredentialProfile) bool { return p.ID == own.Profile }); own.Profile != "" && i >= 0 {
		o.identity.Selected = 1 + i
	} else if own.Community != nil || own.SnmpVersion != nil || own.V3 != nil {
		o.identity.Selected = len(v.Profiles) + 1
	}
	o.community.Value = own.Community != nil
	o.communityEd.load(deref(own.Community), false)
	o.version.Value = own.SnmpVersion != nil
	o.versionSel.Selected = max(0, indexIn(versions, deref(own.SnmpVersion)))
	if own.SnmpVersion == nil || *own.SnmpVersion == "" {
		o.versionSel.Selected = indexIn(versions, "v2c")
	}
	o.v3.Value = own.V3 != nil
	var v3 app.V3Block
	if own.V3 != nil {
		v3 = *own.V3
	}
	single(&o.user, v3.User)
	o.authPass.load(v3.AuthPass, true)
	o.privPass.load(v3.PrivPass, true)
	single(&o.context, v3.ContextName)
	o.level.Selected = 1 + indexIn(app.SecLevels, v3.SecLevel)
	o.auth.Selected = 1 + indexIn(app.AuthProtocols, v3.AuthProto)
	o.priv.Selected = 1 + indexIn(app.PrivProtocols, v3.PrivProto)
	for _, n := range []struct {
		b  *widget.Bool
		ed *widget.Editor
		v  *int
	}{{&o.port, &o.portEd, own.Port}, {&o.timeout, &o.timeoutEd, own.Timeout}, {&o.retries, &o.retryEd, own.Retries},
		{&o.repeats, &o.repeatsEd, own.Repetitions}} {
		n.b.Value = n.v != nil
		text := ""
		if n.v != nil {
			text = strconv.Itoa(*n.v)
		}
		single(n.ed, text)
	}
	single(&o.profileName, "")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// custom says whether the target is given identifiers of its own.
func (o *overrideForm) custom() bool { return o.identity.Selected == len(o.loaded.Profiles)+1 }

// chosen is the profile the target is given, nil for none.
func (o *overrideForm) chosen() *app.CredentialProfile {
	if i := o.identity.Selected - 1; i >= 0 && i < len(o.loaded.Profiles) {
		return &o.loaded.Profiles[i]
	}
	return nil
}

// orDefault is the value chosen in a list whose first entry is "(use
// default)": "" for that one.
func orDefault(s kit.Select, values []string) string {
	if i := s.Selected - 1; i >= 0 && i < len(values) {
		return values[i]
	}
	return ""
}

// own is the identifiers of the target's own, as ownIdentity reads them: a
// field switched on and filled in, a v3 field filled in or chosen.
func (o *overrideForm) own() app.TargetOverride {
	var out app.TargetOverride
	if c := o.communityEd.value(); o.community.Value && c != "" {
		out.Community = &c
	}
	if o.version.Value {
		v := versions[o.versionSel.Selected]
		out.SnmpVersion = &v
	}
	if o.v3.Value {
		v3 := app.V3Block{
			User: o.user.Text(), SecLevel: orDefault(o.level, app.SecLevels),
			AuthProto: orDefault(o.auth, app.AuthProtocols), AuthPass: o.authPass.value(),
			PrivProto: orDefault(o.priv, app.PrivProtocols), PrivPass: o.privPass.value(),
			ContextName: o.context.Text(),
		}
		if v3 != (app.V3Block{}) {
			out.V3 = &v3
		}
	}
	return out
}

// transport is the port, timeout and retries switched on, and whether each
// is a number it may be; the port when the address names none.
func (o *overrideForm) transport() (app.TargetOverride, bool) {
	var out app.TargetOverride
	ok := true
	for _, n := range []struct {
		on   bool
		ed   *widget.Editor
		l    app.Limit
		into **int
	}{
		{o.port.Value && o.loaded.PortInAddress == 0, &o.portEd, app.PortLimit, &out.Port},
		{o.timeout.Value, &o.timeoutEd, app.TimeoutLimit, &out.Timeout},
		{o.retries.Value, &o.retryEd, app.RetriesLimit, &out.Retries},
		{o.repeats.Value, &o.repeatsEd, app.RepetitionsLimit, &out.Repetitions},
	} {
		if !n.on || strings.TrimSpace(n.ed.Text()) == "" {
			continue
		}
		v, good := number(n.ed, n.l)
		if !good {
			ok = false
			continue
		}
		*n.into = &v
	}
	return out, ok
}

// asProfile is what the target authenticates with now — its own identifiers
// over the defaults — as a profile named name, saveAsProfile's draft.
func (o *overrideForm) asProfile(name string) app.CredentialProfile {
	own := o.own()
	d := o.loaded
	version := d.SnmpVersion
	if own.SnmpVersion != nil {
		version = *own.SnmpVersion
	}
	if !slices.Contains(app.ProfileVersions, version) {
		version = "v2c"
	}
	p := app.CredentialProfile{Name: name, Version: version}
	if version == "v3" {
		p.V3, p.AcceptTraps = d.V3, true
		if v := own.V3; v != nil {
			for _, f := range []struct {
				to   *string
				from string
			}{
				{&p.V3.User, v.User}, {&p.V3.SecLevel, v.SecLevel}, {&p.V3.AuthProto, v.AuthProto}, {&p.V3.AuthPass, v.AuthPass},
				{&p.V3.PrivProto, v.PrivProto}, {&p.V3.PrivPass, v.PrivPass}, {&p.V3.ContextName, v.ContextName},
			} {
				if f.from != "" {
					*f.to = f.from
				}
			}
		}
	} else {
		p.Community = d.Community
		if own.Community != nil {
			p.Community = *own.Community
		}
	}
	return p.Normalised()
}

// openOverrides opens the form in a target's panel, once what is stored is
// opened: on the identifiers picked, by their place in the list, or on those it
// has when picked is negative.
func (u *ui) openOverrides(t app.Target, picked int) {
	d := &u.targets
	src := u.app
	go func() {
		v, err := src.TargetOverrides(t.Address)
		if err != nil {
			u.failed(err)
			return
		}
		u.m.post(func() {
			// Another target may have been opened meanwhile.
			if d.at != t.Address {
				return
			}
			d.ov.load(t.Address, t.Label, v)
			if picked >= 0 {
				d.ov.identity.Selected = min(picked, len(v.Profiles)+1)
			}
			d.overridesFor = t.Address
		})
	}()
}

// updateOverrides reads the open form's buttons and lists.
func (u *ui) updateOverrides(gtx C) {
	d := &u.targets
	o := &d.ov
	if d.overridesFor == "" || o.busy {
		return
	}
	o.identity.Update(gtx, len(o.loaded.Profiles)+2)
	o.versionSel.Update(gtx, len(versions))
	o.level.Update(gtx, len(app.SecLevels)+1)
	o.auth.Update(gtx, len(app.AuthProtocols)+1)
	o.priv.Update(gtx, len(app.PrivProtocols)+1)
	if o.cancel.Clicked(gtx) {
		d.overridesFor = ""
		return
	}
	if o.clear.Clicked(gtx) {
		u.writeOverride(app.TargetOverride{}, nil)
	}
	if o.save.Clicked(gtx) {
		ov, ok := o.transport()
		if !ok {
			return
		}
		if p := o.chosen(); p != nil {
			ov.Profile = p.ID
		} else if o.custom() {
			own := o.own()
			ov.Community, ov.SnmpVersion, ov.V3 = own.Community, own.SnmpVersion, own.V3
		}
		u.writeOverride(ov, nil)
	}
	if o.saveAs.Clicked(gtx) {
		ov, ok := o.transport()
		if !ok {
			return
		}
		name := strings.TrimSpace(o.profileName.Text())
		// Never named after the target in Anonymous Mode: a profile's name
		// is shown unmasked, and the address is what the mode hides.
		if name == "" && !u.anon.on {
			name = u.tr.T("profiles.fromTarget", "target", cmpOr(o.label, o.address))
		}
		p := o.asProfile(app.UniqueName(name, o.loaded.Profiles, ""))
		if c := app.CheckProfile(p, o.loaded.Profiles); len(c.Errors) > 0 {
			o.profileErr = u.say(problemMessage(c.Errors[0]))
			return
		}
		o.profileErr = ""
		u.writeOverride(ov, &p)
	}
}

// problemMessage is a profile's problem as a message.
func problemMessage(p app.ProfileProblem) message {
	var args []any
	for k, v := range p.Values {
		args = append(args, k, v)
	}
	return message{key: p.Key, args: args}
}

// writeOverride writes the target's overrides — with a profile made of its
// identifiers, when p is one — then closes the form and reads the targets
// back. What is refused is said, and the form stays open.
func (u *ui) writeOverride(ov app.TargetOverride, p *app.CredentialProfile) {
	d := &u.targets
	o := &d.ov
	o.busy = true
	address, was, src := o.address, o.loaded.Own, u.app
	go func() {
		var err error
		var saved app.SnmpSaved
		if p != nil {
			saved, err = src.SaveTargetAsProfile(address, *p, ov)
		} else {
			err = src.SetTargetOverride(address, was, ov)
		}
		book := src.Targets()
		switch {
		case err != nil:
			u.failed(err)
		case p != nil:
			u.m.tell(message{key: "profiles.savedFromTarget", args: []any{"name", p.Name}}, kit.StateGood)
			if saved.TrapError != "" {
				u.m.tell(message{text: saved.TrapError}, kit.StateWarn)
			}
		}
		u.m.post(func() {
			o.busy = false
			u.readTargets(book)
			if err != nil {
				return
			}
			u.forgetChecks(address)
			if d.overridesFor == address {
				d.overridesFor = ""
			}
		})
		u.m.refreshHead()
	}()
}

// overridesView is .override-form, in the target's panel: where its identity
// comes from, its own identifiers when it has them, its transport, and Clear,
// Cancel and Save.
func (u *ui) overridesView(gtx C) D {
	o := &u.targets.ov
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{u.identityRow}
	if o.custom() {
		rows = append(rows, u.ownIdentifiers)
		if o.v3.Value {
			rows = append(rows, u.ownV3)
		}
		rows = append(rows, u.asProfileRow)
	}
	rows = append(rows, u.transportRow, func(gtx C) D {
		return kit.Flow(gtx, 8,
			th.Button(&o.save, kit.Primary, tr.T("common.save")).Smaller().Off(o.busy).Layout,
			th.Button(&o.cancel, kit.Secondary, tr.T("common.cancel")).Smaller().Off(o.busy).Layout,
			th.Button(&o.clear, kit.Tertiary, tr.T("targets.overrides.clear")).Smaller().Off(o.busy).Layout,
		)
	})
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(12).Layout(gtx, func(gtx C) D { return u.rows(gtx, 12, rows...) })
	call := m.Stop()
	dims.Size.X = gtx.Constraints.Max.X
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(c.Bg, c.Card, 0.5), r, gtx.Dp(4))
	kit.Outline(gtx, c.Border, r, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// identityRow is .identity-row: the choice and a word on what it means.
func (u *ui) identityRow(gtx C) D {
	o := &u.targets.ov
	th, tr := u.th, u.tr
	names := []string{tr.T("profiles.useDefault")}
	for _, p := range o.loaded.Profiles {
		names = append(names, p.Name+" · "+p.Version)
	}
	names = append(names, tr.T("profiles.custom"))
	note := ""
	if p := o.chosen(); p != nil {
		note = p.Version
		if p.Version == "v3" {
			note = "v3 · " + u.anon.shownSecret(p.V3.User) + " · " + p.V3.SecLevel
		}
	} else if o.identity.Selected == 0 {
		note = o.loaded.SnmpVersion
	}
	return u.rows(gtx, 6,
		u.named(tr.T("profiles.identifiers"), th.Select(&o.identity, names...).Layout),
		th.Code(12, th.C.Muted, note).Layout,
	)
}

// toggled is .override-field: a field switched on by its checkbox, or the
// value it falls back on while off.
func (u *ui) toggled(b *widget.Bool, label string, on layout.Widget, fallback string) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.th.Checkbox(b, label).Layout),
			layout.Rigid(layout.Spacer{Height: 4}.Layout),
			layout.Rigid(func(gtx C) D {
				if b.Value {
					return on(gtx)
				}
				return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, u.th.Code(13, u.th.C.Muted, fallback).Layout)
			}),
		)
	}
}

// threeColumns lays cells out side by side, one under another below 480 dp.
func (u *ui) threeColumns(gtx C, cells ...layout.Widget) D {
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 480 {
		return u.rows(gtx, 10, cells...)
	}
	var children []layout.FlexChild
	for i, cell := range cells {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 12}.Layout))
		}
		children = append(children, layout.Flexed(1, cell))
	}
	return layout.Flex{}.Layout(gtx, children...)
}

// ownIdentifiers is the community, the version and SNMPv3, each switched on
// apart.
func (u *ui) ownIdentifiers(gtx C) D {
	o := &u.targets.ov
	th, tr := u.th, u.tr
	u.anon.anonMask(&o.communityEd.Editor)
	def := u.anon.shownSecret(o.loaded.Community)
	if app.KeptByServer(o.loaded.Community) {
		def = tr.T("native.snmp.keptDefault")
	}
	return u.threeColumns(gtx,
		u.toggled(&o.community, "Community", u.credentialField(&o.communityEd, def).Layout, def),
		u.toggled(&o.version, tr.T("common.version"), th.Select(&o.versionSel, versions...).Layout, o.loaded.SnmpVersion),
		u.toggled(&o.v3, "SNMPv3", func(gtx C) D { return D{} }, tr.T("targets.overrides.useDefault")),
	)
}

// ownV3 is .v3-overrides: each field of the user, a list's first entry
// falling back on the default's.
func (u *ui) ownV3(gtx C) D {
	o := &u.targets.ov
	th, tr := u.th, u.tr
	byDefault := "(" + tr.T("targets.overrides.useDefault") + ")"
	with := func(values []string) []string { return append([]string{byDefault}, values...) }
	cell := func(label string, w layout.Widget) layout.Widget {
		return func(gtx C) D { return u.labelled(gtx, label, w) }
	}
	def := o.loaded.V3
	u.anon.anonMask(&o.user)
	return u.rows(gtx, 12,
		func(gtx C) D {
			return u.formGrid(gtx,
				cell(tr.T("settings.snmp.username"), th.Field(&o.user, u.anon.shownSecret(def.User)).Layout),
				cell(tr.T("settings.snmp.securityLevel"), th.Select(&o.level, with(app.SecLevels)...).Layout),
				cell(tr.T("settings.snmp.authProtocol"), th.Select(&o.auth, with(labelsOf(app.AuthProtocols))...).Layout),
				cell(tr.T("settings.snmp.authPassword"), u.credentialField(&o.authPass, "••••").Layout),
				cell(tr.T("settings.snmp.privProtocol"), th.Select(&o.priv, with(labelsOf(app.PrivProtocols))...).Layout),
				cell(tr.T("settings.snmp.privPassword"), u.credentialField(&o.privPass, "••••").Layout),
			)
		},
		cell(tr.T("settings.snmp.contextName"), th.Field(&o.context, def.ContextName).Layout),
	)
}

// asProfileRow is .as-profile: a name and the button that makes a profile
// of the target's identifiers.
func (u *ui) asProfileRow(gtx C) D {
	o := &u.targets.ov
	th, tr := u.th, u.tr
	return u.rows(gtx, 6,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Field(&o.profileName, tr.T("profiles.namePlaceholder")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					return th.Tip(&o.saveAsTip, tr.T("profiles.saveAsProfileHint")).Layout(gtx,
						th.Button(&o.saveAs, kit.Secondary, tr.T("profiles.saveAsProfile")).Smaller().Off(o.busy).Layout)
				}),
			)
		},
		func(gtx C) D {
			if o.profileErr == "" {
				return D{}
			}
			return th.Label(12, th.C.Bad, o.profileErr).Wrapped(3).Layout(gtx)
		},
	)
}

// transportRow is the port, the timeout, the retries and what a walk asks for
// at once; the port the address names when it names one.
func (u *ui) transportRow(gtx C) D {
	o := &u.targets.ov
	th, tr := u.th, u.tr
	d := o.loaded
	number := func(ed *widget.Editor, l app.Limit, fallback int) layout.Widget {
		return func(gtx C) D {
			_, ok := number(ed, l)
			return th.Field(ed, strconv.Itoa(fallback)).Wrong(!ok && strings.TrimSpace(ed.Text()) != "").Layout(gtx)
		}
	}
	port := u.toggled(&o.port, "Port", number(&o.portEd, app.PortLimit, d.Port), strconv.Itoa(d.Port))
	if d.PortInAddress != 0 {
		port = func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Label(13, th.C.Text, "Port").Layout),
				layout.Rigid(layout.Spacer{Height: 4}.Layout),
				layout.Rigid(func(gtx C) D {
					note := strconv.Itoa(d.PortInAddress) + " · " + tr.T("targets.portInAddress")
					return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, th.Code(13, th.C.Muted, note).Layout)
				}),
			)
		}
	}
	return u.rows(gtx, 10, func(gtx C) D {
		return u.threeColumns(gtx,
			port,
			u.toggled(&o.timeout, "Timeout", number(&o.timeoutEd, app.TimeoutLimit, d.Timeout), strconv.Itoa(d.Timeout)+"s"),
			u.toggled(&o.retries, tr.T("settings.general.retries"), number(&o.retryEd, app.RetriesLimit, d.Retries), strconv.Itoa(d.Retries)),
		)
	}, u.toggled(&o.repeats, tr.T("native.settings.walkRepetitions"), number(&o.repeatsEd, app.RepetitionsLimit, d.Repetitions), strconv.Itoa(d.Repetitions)))
}
