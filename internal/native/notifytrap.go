package native

import (
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
)

// A trap destination is another manager the traps received here are sent on
// to: the one kind with no message to write, so what is beside its fields says
// what it is sent instead. The classic window does not have it.

type trapSinkForm struct {
	host, port, community      widget.Editor
	user, authPass, privPass   widget.Editor
	receiverID                 widget.Editor
	version, level, auth, priv kit.Select
	inform                     widget.Bool
	copyID                     widget.Clickable
	ownID                      string // SnmpLens's, which an SNMPv3 trap is sent as
	hostWrong, whoWrong, tried bool
	authWrong, privWrong       bool
}

func (f *trapSinkForm) load(c notify.TrapConfig) {
	single(&f.host, c.Host)
	if c.Port == 0 {
		c.Port = snmp.DefaultTrapPort
	}
	single(&f.port, strconv.Itoa(c.Port))
	single(&f.user, c.User)
	single(&f.receiverID, c.EngineID)
	for _, ed := range []*widget.Editor{&f.community, &f.authPass, &f.privPass} {
		secret(ed, "")
	}
	f.version.Selected = pick(app.ProfileVersions, c.Version)
	f.level.Selected = pick(app.SecLevels, cmpOr(c.SecLevel, app.NewV3.SecLevel))
	f.auth.Selected = pick(app.AuthProtocols, cmpOr(c.AuthProto, app.NewV3.AuthProto))
	f.priv.Selected = pick(app.PrivProtocols, cmpOr(c.PrivProto, app.NewV3.PrivProto))
	f.inform.Value = c.Inform
}

// value is the destination, and what was typed of its credentials. A version
// keeps nothing of another's: a user left in a v2c destination would be one
// nobody sees.
func (f *trapSinkForm) value() (notify.TrapConfig, notify.TrapSecret) {
	c := notify.TrapConfig{Host: strings.TrimSpace(f.host.Text()), Port: numberOr(&f.port, snmp.DefaultTrapPort),
		Version: app.ProfileVersions[f.version.Selected]}
	c.Inform = f.inform.Value && c.Version != "v1"
	if c.Version != "v3" {
		return c, notify.TrapSecret{Community: f.community.Text()}
	}
	var s notify.TrapSecret
	c.User, c.SecLevel = strings.TrimSpace(f.user.Text()), app.SecLevels[f.level.Selected]
	if app.UsesAuth(c.SecLevel) {
		c.AuthProto, s.AuthPass = app.AuthProtocols[f.auth.Selected], f.authPass.Text()
	}
	if app.UsesPriv(c.SecLevel) {
		c.PrivProto, s.PrivPass = app.PrivProtocols[f.priv.Selected], f.privPass.Text()
	}
	if c.Inform {
		c.EngineID = strings.TrimSpace(f.receiverID.Text())
	}
	return c, s
}

// check marks what is missing, once saving was asked for. A credential on file
// is not, whichever it is: Go knows which it holds and says so.
func (f *trapSinkForm) check(onFile bool) bool {
	c, s := f.value()
	f.hostWrong = c.Host == ""
	f.whoWrong = c.Version == "v3" && c.User == "" || c.Version != "v3" && s.Community == "" && !onFile
	f.authWrong = app.UsesAuth(c.SecLevel) && s.AuthPass == "" && !onFile
	f.privWrong = app.UsesPriv(c.SecLevel) && s.PrivPass == "" && !onFile
	return !(f.hostWrong || f.whoWrong || f.authWrong || f.privWrong)
}

func (u *ui) updateTrapSink(gtx C, e *sinkEditor) {
	f := &e.trap
	f.version.Update(gtx, len(app.ProfileVersions))
	f.level.Update(gtx, len(app.SecLevels))
	f.auth.Update(gtx, len(app.AuthProtocols))
	f.priv.Update(gtx, len(app.PrivProtocols))
	if f.copyID.Clicked(gtx) {
		u.copy(gtx, f.ownID, "notify.trap.engineCopied")
	}
	if f.tried {
		f.check(e.hasSecret)
	}
}

// readOwnEngine reads what an SNMPv3 trap is sent as, for the form to show.
func (u *ui) readOwnEngine(e *sinkEditor) {
	src, f, gen := u.app, &u.settings.notify, u.settings.notify.gen
	go func() {
		id := src.TrapListenerEngineID()
		u.m.post(func() {
			if f.gen == gen && f.sink == e {
				e.trap.ownID = id
			}
		})
	}()
}

// trapSinkConfig is the fields under the destination's name.
func (u *ui) trapSinkConfig(e *sinkEditor, secretHint, clear layout.Widget, onFile func(string) string) []layout.Widget {
	f := &e.trap
	th, tr := u.th, u.tr
	wrong := func(w layout.Widget, bad bool, why string) layout.Widget {
		if !bad {
			return w
		}
		return func(gtx C) D { return u.rows(gtx, 4, w, u.problemLine(problem{text: why, bad: true})) }
	}
	version := app.ProfileVersions[f.version.Selected]
	rows := []layout.Widget{
		u.grpHead(tr.T("notify.grpConnection")),
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, u.fld(tr.T("notify.trap.host"),
					wrong(th.Field(&f.host, "10.0.0.60").Code().Wrong(f.hostWrong).Layout, f.hostWrong, tr.T("notify.trap.needHost")), "")),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(u.fld(tr.T("notify.port"), th.Field(&f.port, "162").Code().Wide(90).Layout, "")),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(u.fld(tr.T("profiles.version"), u.versionList(&f.version, app.ProfileVersions).Wide(110).Layout, "")),
			)
		},
	}
	if version != "v1" {
		rows = append(rows, func(gtx C) D {
			return u.rows(gtx, 2, th.Checkbox(&f.inform, tr.T("simulator.traps.inform")).Layout,
				func(gtx C) D { return layout.Inset{Left: 26}.Layout(gtx, u.sub(tr.T("notify.trap.informHint"))) })
		})
	}
	rows = append(rows, u.grpHead(tr.T("notify.grpCredentials")))
	if version != "v3" {
		return append(rows, u.fld(tr.T("profiles.community"),
			wrong(th.Field(&f.community, onFile("")).Wrong(f.whoWrong).Layout, f.whoWrong, tr.T("notify.trap.needCommunity")), ""),
			clear, secretHint)
	}
	u.anon.anonMask(&f.user)
	level := app.SecLevels[f.level.Selected]
	noAuth, noPriv := !app.UsesAuth(level), !app.UsesPriv(level)
	rows = append(rows,
		side(
			u.fld(tr.T("notify.trap.user"), wrong(th.Field(&f.user, "").Wrong(f.whoWrong).Layout, f.whoWrong, tr.T("notify.trap.needUser")), ""),
			u.fld(tr.T("notify.trap.level"), th.Select(&f.level, app.SecLevels...).Layout, ""),
		),
		side(
			u.fld(tr.T("notify.trap.authProto"), th.Select(&f.auth, labelsOf(app.AuthProtocols)...).Off(noAuth).Layout, ""),
			u.fld(tr.T("notify.trap.authPass"), wrong(th.Field(&f.authPass, onFile("")).Off(noAuth).Wrong(f.authWrong).Layout,
				f.authWrong, tr.T("profiles.err.authPassRequired")), ""),
		),
		side(
			u.fld(tr.T("notify.trap.privProto"), th.Select(&f.priv, labelsOf(app.PrivProtocols)...).Off(noPriv).Layout, ""),
			u.fld(tr.T("notify.trap.privPass"), wrong(th.Field(&f.privPass, onFile("")).Off(noPriv).Wrong(f.privWrong).Layout,
				f.privWrong, tr.T("profiles.err.privPassRequired")), ""),
		),
		clear, secretHint)
	if f.inform.Value {
		rows = append(rows, u.fld(tr.T("simulator.traps.engineId"),
			th.Field(&f.receiverID, tr.T("simulator.traps.engineIdPlaceholder")).Code().Layout, tr.T("notify.trap.receiverHint")))
	}
	return rows
}

// trapSinkSends is beside the fields, where the other kinds have a message.
func (u *ui) trapSinkSends(gtx C) D {
	f := &u.settings.notify.sink.trap
	th, tr := u.th, u.tr
	c := th.C
	cfg, _ := f.value()
	rows := []layout.Widget{
		th.Label(13, c.Text, tr.T("notify.trap.sentTitle")).Bold().Layout,
		u.iconNote("radio", tr.T("notify.trap.sentAsIs")),
		u.iconNote("server", tr.T("notify.trap.sentDevice")),
		u.iconNote("refresh-cw", tr.T("notify.trap.sentOnce")),
	}
	switch {
	case cfg.Version == "v1":
		rows = append(rows, u.iconNote("triangle-alert", tr.T("notify.trap.sentV1")))
	case cfg.Version == "v3" && !cfg.Inform:
		rows = append(rows, func(gtx C) D {
			return boxed(gtx, c.Card, c.Border, 5, func(gtx C) D {
				return layout.UniformInset(10).Layout(gtx, func(gtx C) D {
					return u.rows(gtx, 6,
						th.Label(12, c.TextLight, tr.T("notify.trap.ownEngine")).Medium().Wrapped(2).Layout,
						func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, th.Code(12, c.OID, u.anon.shownSecret(f.ownID)).Wrapped(2).Layout),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(th.IconButton(&f.copyID, "copy").Off(f.ownID == "").Layout),
							)
						},
						u.sub(tr.T("notify.trap.ownEngineHint")),
					)
				})
			})
		})
	}
	return u.rows(gtx, 12, rows...)
}

// onlyTraps names the trap destinations of a rule that lets through more than
// traps, "" when there is none to warn about.
func onlyTraps(categories, sinkIDs []string, sinks []notify.SinkConfig) string {
	if len(categories) == 1 && categories[0] == "trap" {
		return ""
	}
	var names []string
	for _, s := range sinks {
		for _, id := range sinkIDs {
			if s.ID == id && s.Kind == notify.SinkTrap {
				names = append(names, s.Name)
			}
		}
	}
	return strings.Join(names, ", ")
}
