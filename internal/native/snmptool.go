package native

import (
	"context"
	"errors"
	"slices"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/snmpdiag"
)

// The SNMP diagnostic (design/advanced-tools.md): why a device does not answer. It asks as
// whom a target is asked, a profile, the defaults, or what is typed here, which is kept
// nowhere.
type snmpTool struct {
	init   bool
	device widget.Editor
	// targets are those offered while the device is being typed.
	targets map[string]*widget.Clickable

	// The identifiers are chosen by what they are and not by their place in the list, which
	// changes with the device and with the computer that asks. picked is the last choice.
	as     kit.Select
	picked snmpAs
	offers []snmpAs

	version   kit.Select
	community widget.Editor
	user      usmFields

	ask toolRun[snmpdiag.Report]
	// setWalk gives the target the number of values its answers bear, and walkSet says that
	// it was given.
	setWalk widget.Clickable
	walkSet bool
}

// snmpAs is whom a device may be asked as: whose identifiers, and which profile.
type snmpAs struct{ whose, profile string }

// snmpOffered is the most targets offered while one is typed.
const snmpOffered = 8

func (t *snmpTool) ensure() {
	if t.init {
		return
	}
	t.init = true
	t.user.load(app.NewV3)
	secret(&t.community, "")
	for _, ed := range t.fields() {
		ed.SingleLine, ed.Submit = true, true
	}
	t.version.Selected = indexIn(versions, "v2c")
}

// fields are those Enter starts from.
func (t *snmpTool) fields() []*widget.Editor {
	return []*widget.Editor{&t.device, &t.community, &t.user.user, &t.user.authPass.Editor, &t.user.privPass.Editor, &t.user.context}
}

// target is the one the device typed is, by its address or by its name.
func (t *snmpTool) target(book *app.TargetBook) (app.Target, bool) {
	return targetTyped(book, t.device.Text())
}

func (u *ui) targetTyped(typed string) (app.Target, bool) { return targetTyped(u.network.book, typed) }

func targetTyped(book *app.TargetBook, typed string) (app.Target, bool) {
	typed = strings.TrimSpace(typed)
	if typed == "" || book == nil {
		return app.Target{}, false
	}
	i := slices.IndexFunc(book.List, func(one app.Target) bool { return one.Address == typed })
	if i < 0 {
		i = slices.IndexFunc(book.List, func(one app.Target) bool { return strings.EqualFold(one.Label, typed) })
	}
	if i < 0 {
		// One that is asked at a port of its own is itself without it, unless two are there.
		for j, one := range book.List {
			if host, port := netaddr.SplitTarget(one.Address, 0); port != 0 && strings.EqualFold(host, typed) {
				if i >= 0 {
					return app.Target{}, false
				}
				i = j
			}
		}
	}
	if i < 0 {
		return app.Target{}, false
	}
	return book.List[i], true
}

// offered are whom the device may be asked as, by this account and from where the tools
// leave, the likeliest first. What a server keeps is asked with from the server alone, and
// there by an operator for a target only.
func (u *ui) snmpOffers() []snmpAs {
	t, book := &u.network.pages.snmp, u.network.book
	_, listed := t.target(book)
	if u.team.now.Joined && u.leaves() == fromHere {
		return []snmpAs{{whose: snmpdiag.WhoseTyped}}
	}
	var out []snmpAs
	if listed || !u.may(accounts.Admin) {
		out = append(out, snmpAs{whose: snmpdiag.WhoseOwn})
	}
	if !u.may(accounts.Admin) {
		return out
	}
	out = append(out, snmpAs{whose: snmpdiag.WhoseDefaults})
	if book != nil {
		for _, p := range book.Profiles {
			out = append(out, snmpAs{snmpdiag.WhoseProfile, p.ID})
		}
	}
	return append(out, snmpAs{whose: snmpdiag.WhoseTyped})
}

// snmpAsked is the one chosen, or the first there is when it is not offered.
func (t *snmpTool) asked() snmpAs {
	if slices.Contains(t.offers, t.picked) {
		return t.picked
	}
	if len(t.offers) == 0 {
		return snmpAs{whose: snmpdiag.WhoseDefaults}
	}
	return t.offers[0]
}

// notDiagnosed says why this account may not ask what is typed from where the tools leave.
func (u *ui) notDiagnosed() string {
	t := &u.network.pages.snmp
	switch {
	case u.leaves() == fromHere || u.may(accounts.Admin):
		return ""
	case !u.may(accounts.Operator):
		return u.tr.T("native.tools.notFromServer")
	}
	if _, listed := t.target(u.network.book); listed || strings.TrimSpace(t.device.Text()) == "" {
		return ""
	}
	return u.tr.T("native.snmpdiag.listedOnly")
}

func (t *snmpTool) update(u *ui, gtx C) {
	t.ensure()
	for address, click := range t.targets {
		if click.Clicked(gtx) {
			t.device.SetText(address)
			t.device.SetCaret(t.device.Len(), 0)
			gtx.Execute(key.FocusCmd{Tag: &t.device})
		}
	}
	t.offers = u.snmpOffers()
	if !t.as.Open() {
		t.as.Selected = max(0, slices.Index(t.offers, t.asked()))
	}
	if t.as.Update(gtx, len(t.offers)) {
		t.picked = t.offers[t.as.Selected]
	}
	t.version.Update(gtx, len(versions))
	t.user.level.Update(gtx, len(app.SecLevels))
	t.user.auth.Update(gtx, len(app.AuthProtocols))
	t.user.priv.Update(gtx, len(app.PrivProtocols))
	if t.ask.wants(gtx, t.fields()...) {
		u.diagnoseSNMP()
	}
	if t.setWalk.Clicked(gtx) {
		u.setWalkOf()
	}
	toolExports(u, gtx, &t.ask, u.snmpSections(), "snmp-diagnostic")
}

// diagnoseSNMP asks the device typed.
func (u *ui) diagnoseSNMP() {
	t := &u.network.pages.snmp
	device := strings.TrimSpace(t.device.Text())
	if device == "" {
		u.m.tell(message{key: "native.snmpdiag.deviceMissing"}, kit.StateBad)
		return
	}
	if why := u.notDiagnosed(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	if one, listed := t.target(u.network.book); listed {
		device = one.Address
	}
	as := t.asked()
	q := app.SNMPDiagnosis{Target: device, Whose: as.whose, Profile: as.profile}
	if as.whose == snmpdiag.WhoseTyped {
		if q.Version = versions[t.version.Selected]; q.Version == "v3" {
			q.V3 = t.user.value()
		} else {
			q.Community = t.community.Text()
		}
	}
	t.walkSet = false
	begin(u, &t.ask, func(ctx context.Context, tools app.NetTools, said func(snmpdiag.Report)) (snmpdiag.Report, error) {
		r, err := tools.DiagnoseSNMP(ctx, q, said)
		return r, u.snmpRefused(err)
	})
}

// snmpRefused is why a device could not be asked at all, in the window's language. It is
// read where the answer comes, which is not the window's goroutine.
func (u *ui) snmpRefused(err error) error {
	tr := u.spoken.Load()
	switch {
	case errors.Is(err, app.ErrNoSuchTarget):
		return errors.New(tr.T("native.snmpdiag.notListed"))
	case errors.Is(err, app.ErrNoSuchProfile):
		return errors.New(tr.T("native.snmpdiag.noProfile"))
	case errors.Is(err, app.ErrKeptThere):
		return errors.New(tr.T("native.snmpdiag.keptThere"))
	case errors.Is(err, snmpdiag.ErrBrowser):
		return errors.New(tr.T("native.snmpdiag.browser"))
	}
	return err
}

// whySilent opens the diagnostic on a target that does not answer, and asks it with what the
// target is asked with.
func (u *ui) whySilent(address string) {
	t := &u.network.pages.snmp
	u.network.ensure()
	t.ensure()
	u.network.from.pick.Selected = fromServer // where its identifiers are, in a team
	u.network.book = u.app.Targets()
	u.network.list.open, u.network.view = false, netSNMP
	u.tab.Selected = indexOf(tabNetwork)
	t.device.SetText(address)
	t.picked = snmpAs{whose: snmpdiag.WhoseOwn}
	t.offers = u.snmpOffers()
	u.diagnoseSNMP()
}

// walkOffered is how many values the walks of the target that was asked could ask for, 0 when
// there is nothing to change or it is no target.
func (u *ui) walkOffered() int {
	t := &u.network.pages.snmp
	r := t.ask.report
	if r == nil || !r.Done || t.walkSet || r.Size == nil || r.Size.Broke == 0 || r.Size.Values == 0 || r.Size.Values >= r.Walk {
		return 0
	}
	if b := u.network.book; b == nil || !slices.ContainsFunc(b.List, func(one app.Target) bool { return one.Address == r.Target }) {
		return 0
	}
	return r.Size.Values
}

func (u *ui) setWalkOf() {
	t := &u.network.pages.snmp
	n := u.walkOffered()
	if n == 0 || !u.may(accounts.Admin) {
		return
	}
	device := t.ask.report.Target
	name := u.anon.shownTarget(targetLabels(u.network.book), device)
	if u.changeTargets(func(b *app.TargetBook) error { return b.Change(app.TargetsChange{Repetitions: &n}, device) }) == nil {
		t.walkSet = true
		u.m.tell(message{key: "native.snmpdiag.walkIsSet", args: []any{"device", name, "values", n}}, kit.StateGood)
	}
}

func (t *snmpTool) running() bool { return t.ask.cancel != nil }

func (t *snmpTool) take(u *ui, typed string) {
	t.ensure()
	t.device.SetText(typed)
}

// said is what was found, and whose identifiers it was asked with: never the identifiers.
func (t *snmpTool) said(u *ui, s *screenSaid, about func(string), whole bool) {
	r := t.ask.report
	if r == nil {
		return
	}
	about(r.Target)
	if !whole {
		return
	}
	s.say("asked at %s, UDP port %d, from %s, with %s", r.Address, r.Port, cmpOr(r.From, "an unknown address"), u.snmpAsText(r.As))
	some(s, r.Findings, func(f snmpdiag.Finding) string { return u.snmpFindingText(f) })
}

// --- The form ---

func (t *snmpTool) view(u *ui, gtx C) D {
	th, tr := u.th, u.tr
	as := t.asked()
	names := make([]string, len(t.offers))
	for i, one := range t.offers {
		names[i] = u.snmpOfferText(one)
	}
	fields := u.withFrom(u.toolFieldWide(tr.T("native.snmpdiag.deviceLabel"), &t.device, tr.T("native.snmpdiag.devicePlaceholder"), 230),
		u.toolSelect(tr.T("native.snmpdiag.asLabel"), &t.as, 290, names...))
	if as.whose == snmpdiag.WhoseTyped {
		fields = append(fields, u.snmpTypedFields()...)
	}
	fields = append(fields, toolRunButton(u, &t.ask, u.notDiagnosed(), tr.T("native.snmpdiag.run"), "stethoscope"))
	var under []layout.Widget
	if chips := t.chips(u, gtx); len(chips) > 0 {
		under = append(under, func(gtx C) D { return kit.Flow(gtx, 6, chips...) })
	}
	if u.team.now.Joined && u.leaves() == fromHere {
		under = append(under, th.Label(12, th.C.Muted, tr.T("native.snmpdiag.keptThere")).Wrapped(3).Layout)
	}
	return toolView(u, gtx, &t.ask, toolPage{fields: fields, under: under, hint: tr.T("native.snmpdiag.hint"), sections: u.snmpSections()})
}

// snmpTypedFields are a community, or an SNMPv3 user with what its level uses.
func (u *ui) snmpTypedFields() []func(C) D {
	t, tr := &u.network.pages.snmp, u.tr
	out := []func(C) D{u.toolPick(tr.T("settings.snmp.testVersion"), u.versionList(&t.version, versions).Wide(80))}
	if versions[t.version.Selected] != "v3" {
		return append(out, u.toolFieldWide(tr.T("settings.snmp.community"), &t.community, "", 170))
	}
	f := &t.user
	u.anon.anonMask(&f.user)
	level := app.SecLevels[f.level.Selected]
	out = append(out, u.toolFieldWide(tr.T("settings.snmp.username"), &f.user, "", 150),
		u.toolSelect(tr.T("settings.snmp.securityLevel"), &f.level, 140, app.SecLevels...))
	if app.UsesAuth(level) {
		out = append(out, u.toolSelect(tr.T("settings.snmp.authProtocol"), &f.auth, 110, labelsOf(app.AuthProtocols)...),
			u.toolFieldWide(tr.T("settings.snmp.authPassword"), &f.authPass.Editor, "", 150))
	}
	if app.UsesPriv(level) {
		out = append(out, u.toolSelect(tr.T("settings.snmp.privProtocol"), &f.priv, 180, labelsOf(app.PrivProtocols)...),
			u.toolFieldWide(tr.T("settings.snmp.privPassword"), &f.privPass.Editor, "", 150))
	}
	return append(out, u.toolFieldWide(tr.T("settings.snmp.contextName"), &f.context, tr.T("native.targets.optional"), 120))
}

// chips are the targets that are what is being typed, offered while the field or one of them
// has the keyboard: pressing one takes it from the field.
func (t *snmpTool) chips(u *ui, gtx C) []func(C) D {
	book := u.network.book
	here := gtx.Focused(&t.device)
	for _, c := range t.targets {
		here = here || gtx.Focused(c)
	}
	// Nothing is offered of what Anonymous Mode hides.
	if _, whole := t.target(book); !here || whole || book == nil || u.anon.on {
		return nil
	}
	want := strings.ToLower(strings.TrimSpace(t.device.Text()))
	var out []func(C) D
	for _, one := range book.List {
		if !strings.Contains(strings.ToLower(one.Address), want) && !strings.Contains(strings.ToLower(one.Label), want) {
			continue
		}
		if len(out) == snmpOffered {
			break
		}
		name := one.Address
		if one.Label != "" {
			name = one.Label + " · " + one.Address
		}
		click := clickAt(&t.targets, one.Address)
		out = append(out, func(gtx C) D { return u.chip(gtx, click, name, false, u.th.C.Accent, false, nil) })
	}
	return out
}

// snmpOfferText is whom a device may be asked as, in the list of them.
func (u *ui) snmpOfferText(as snmpAs) string {
	tr, book := u.tr, u.network.book
	switch as.whose {
	case snmpdiag.WhoseOwn:
		if one, listed := u.network.pages.snmp.target(book); listed {
			return tr.T("native.snmpdiag.ofTarget", "access", u.accessText(book.Access(one.Address)))
		}
		return tr.T("native.snmpdiag.ofAnyTarget")
	case snmpdiag.WhoseDefaults:
		return tr.T("profiles.useDefault")
	case snmpdiag.WhoseProfile:
		for _, p := range book.Profiles {
			if p.ID == as.profile {
				return tr.T("native.snmpdiag.profile", "name", p.Name+" · "+p.Version)
			}
		}
	}
	return tr.T("native.snmpdiag.typed")
}

// snmpAsText is whom a device was asked as, for a report: no user is named.
func (u *ui) snmpAsText(as snmpdiag.As) string {
	tr := u.tr
	parts := []string{tr.T("native.snmpdiag.whoseTyped")}
	switch as.Whose {
	case snmpdiag.WhoseOwn:
		parts[0] = tr.T("native.snmpdiag.whoseOwn")
	case snmpdiag.WhoseDefaults:
		parts[0] = tr.T("native.snmpdiag.whoseDefaults")
	case snmpdiag.WhoseProfile:
		parts[0] = tr.T("native.snmpdiag.profile", "name", as.Name)
	}
	parts = append(parts, snmpWay(as.Version, as.Level))
	for _, p := range []string{as.Auth, as.Priv} {
		if p != "" {
			parts = append(parts, cmpOr(protocolLabels[p], p))
		}
	}
	return strings.Join(parts, " · ")
}

// snmpWay is a version, with the level of an SNMPv3 user.
func snmpWay(version, level string) string {
	name := "SNMP" + version
	if level != "" {
		name += ", " + level
	}
	return name
}
