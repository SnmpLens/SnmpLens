package native

import (
	"context"
	"slices"
	"strings"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/radius"
)

// The RADIUS tester (design/advanced-tools.md): one account, tried once a press. What is
// typed to try it is in the form alone, and goes with the window.
type radiusTool struct {
	init                                     bool
	server, secret, user, password, name, ca widget.Editor
	method, over                             kit.Select
	other, certified                         widget.Bool
	// person is who comes in by EAP-TLS, and client this side of RadSec.
	person, client pemPair

	more                                              toolMore
	port, outer, nasAddress, nasName, called, calling widget.Editor
	mtu, wait                                         widget.Editor
	portType, service                                 kit.Select
	oldTLS                                            widget.Bool

	// goOn goes on with the certificate that was shown, and answer says to the server what it
	// asks for: another try each, that the person begins.
	goOn, answer widget.Clickable
	code         widget.Editor
	// accepted are the certificates of acceptedOf gone on with, until another server is named.
	accepted   []string
	acceptedOf string
	// tried is the server of the last try, and its port, as they were typed: what was shown
	// is gone on with there, and a code is said to nobody else.
	tried [2]string

	ask toolRun[radius.Report]
}

// pemPair is a certificate and its key, as they are pasted.
type pemPair struct{ certificate, key widget.Editor }

func (p *pemPair) texts() (certificate, key string) {
	return strings.TrimSpace(p.certificate.Text()), strings.TrimSpace(p.key.Text())
}

// radiusPorts and radiusServices are what may be said of whoever asks, by their numbers
// (RFC 2865, 5.41 and 5.6).
var (
	radiusPorts    = []int{0, 19, 15, 5}
	radiusServices = []int{0, 2, 1, 6, 8, 10}
)

func (t *radiusTool) ensure() {
	if t.init {
		return
	}
	t.init = true
	for _, ed := range []*widget.Editor{&t.server, &t.secret, &t.user, &t.password, &t.name, &t.port, &t.outer, &t.nasAddress, &t.nasName, &t.called, &t.calling, &t.mtu, &t.wait, &t.code} {
		ed.SingleLine, ed.Submit = true, true
	}
	for _, ed := range []*widget.Editor{&t.secret, &t.password, &t.person.key, &t.client.key} {
		ed.Mask = '•'
	}
}

func (t *radiusTool) how() string { return radius.Methods[max(0, t.method.Selected)] }

// hasAccount says that a name and a password go with the method, sealed that it is over
// RadSec, and shows that the server shows a certificate either way.
func (t *radiusTool) hasAccount() bool { return t.how() != radius.EAPTLS && t.how() != radius.Status }
func (t *radiusTool) sealed() bool     { return t.over.Selected == 1 }
func (t *radiusTool) shows() bool      { return t.sealed() || radius.InTunnel(t.how()) }

func (t *radiusTool) running() bool { return t.ask.cancel != nil }

// take has the server as it was typed: with its port or without, which the tester reads.
func (t *radiusTool) take(u *ui, typed string) {
	t.ensure()
	t.server.SetText(strings.TrimSpace(typed))
	t.port.SetText("")
}

func (t *radiusTool) update(u *ui, gtx C) {
	t.ensure()
	t.more.update(gtx)
	t.method.Update(gtx, len(radius.Methods))
	t.over.Update(gtx, 2)
	t.portType.Update(gtx, len(radiusPorts))
	t.service.Update(gtx, len(radiusServices))
	u.anon.anonMask(&t.user, &t.outer, &t.nasName, &t.called, &t.calling)
	if t.ask.wants(gtx, &t.server, &t.secret, &t.user, &t.password, &t.name, &t.port, &t.outer, &t.nasAddress, &t.nasName, &t.called, &t.calling, &t.mtu, &t.wait) {
		u.tryRADIUS(nil, "")
	}
	r := t.ask.report
	if t.goOn.Clicked(gtx) && r != nil && t.ask.cancel == nil {
		if print := radiusShown(r).Accept(); print != "" {
			t.again()
			t.accepted, t.acceptedOf = append(t.accepted, print), t.server.Text()
			u.tryRADIUS(nil, "")
		}
	}
	entered := submitted(gtx, &t.code)
	if (t.answer.Clicked(gtx) || entered) && r != nil && r.Outcome == radius.Challenged && t.ask.cancel == nil {
		if said := strings.TrimSpace(t.code.Text()); said != "" {
			t.code.SetText("")
			t.again()
			u.tryRADIUS(r.State, said)
		}
	}
	toolExports(u, gtx, &t.ask, u.radiusSections(), "radius")
}

// again has the form name the server that was tried, whatever was typed there since.
func (t *radiusTool) again() {
	t.server.SetText(t.tried[0])
	t.port.SetText(t.tried[1])
}

// radiusShown is what a server showed that a person may go on with.
func radiusShown(r *radius.Report) *radius.Shown {
	if r.Tunnel != nil {
		return r.Tunnel
	}
	return r.Link
}

// radiusTyped is the request that the form holds, and false when something of it is missing.
func (u *ui) radiusTyped() (q radius.Request, ok bool) {
	t := &u.network.pages.radius
	typed := func(ed *widget.Editor) string { return strings.TrimSpace(ed.Text()) }
	missing := func(key string) (radius.Request, bool) {
		u.m.tell(message{key: key}, kit.StateBad)
		return radius.Request{}, false
	}
	q = radius.Request{Server: typed(&t.server), Method: t.how(), Secret: t.secret.Text(), TLS: t.sealed(), OldTLS: t.oldTLS.Value,
		NASAddress: typed(&t.nasAddress), NASName: typed(&t.nasName), Called: typed(&t.called), Calling: typed(&t.calling),
		PortType: radiusPorts[max(0, t.portType.Selected)], Service: radiusServices[max(0, t.service.Selected)]}
	switch {
	case q.Server == "":
		return missing("native.radius.serverMissing")
	case q.Secret == "" && !q.TLS:
		return missing("native.radius.secretMissing")
	case t.hasAccount() && typed(&t.user) == "":
		return missing("native.radius.userMissing")
	case q.Method == radius.EAPTLS && typed(&t.person.certificate) == "":
		return missing("native.radius.certificateMissing")
	}
	if q.Method != radius.Status {
		q.User = typed(&t.user)
	}
	if t.hasAccount() {
		q.Password = t.password.Text()
	}
	if radius.InTunnel(q.Method) {
		q.Outer = typed(&t.outer)
	}
	if q.Method == radius.EAPTLS {
		q.UserCertificate, q.UserKey = t.person.texts()
	}
	if t.shows() {
		q.Name = typed(&t.name)
		if t.other.Value {
			q.CA = typed(&t.ca)
		}
		if t.acceptedOf == t.server.Text() {
			q.Accepted = slices.Clone(t.accepted)
		} else {
			t.accepted = nil
		}
	}
	if q.TLS && t.certified.Value {
		q.Certificate, q.Key = t.client.texts()
	}
	if q.Port, ok = u.numberTyped(&t.port, 0, 1, 65535); !ok {
		return q, false
	}
	if q.MTU, ok = u.numberTyped(&t.mtu, radius.UsualMTU, radius.MinMTU, radius.MaxMTU); !ok {
		return q, false
	}
	wait, ok := u.numberTyped(&t.wait, int(radius.UsualWait/time.Second), 1, int(radius.MaxWait/time.Second))
	q.Timeout = time.Duration(wait) * time.Second
	return q, ok
}

// tryRADIUS tries the account of the form, once: with what the server asked for when it asked
// for something, and gave state to go with it.
func (u *ui) tryRADIUS(state []byte, answer string) {
	if why := u.notFromServer(); why != "" {
		u.m.tell(message{text: why}, kit.StateBad)
		return
	}
	q, ok := u.radiusTyped()
	if !ok {
		return
	}
	t := &u.network.pages.radius
	q.State, q.Answer, t.tried = state, answer, [2]string{t.server.Text(), t.port.Text()}
	begin(u, &u.network.pages.radius.ask, func(ctx context.Context, tools app.NetTools, said func(radius.Report)) (radius.Report, error) {
		return tools.TryRADIUS(ctx, q, said)
	})
}

// said is what a try came to: nothing of what was typed for it but the server.
func (t *radiusTool) said(u *ui, s *screenSaid, about func(string), whole bool) {
	r := t.ask.report
	if r == nil {
		return
	}
	about(r.Server)
	s.say("one account was tried by %s, on port %d: %s", r.Method, r.Port, cmpOr(r.Outcome, "under way"))
	if whole {
		some(s, r.Findings, func(f radius.Finding) string { return u.radiusFinding(f) })
	}
}
