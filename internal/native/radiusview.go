package native

import (
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/radius"
)

// view is the account and what came of it, on one page.
func (t *radiusTool) view(u *ui, gtx C) D {
	tr := u.tr
	fields := u.withFrom(u.toolFieldWide(tr.T("native.time.serverLabel"), &t.server, "radius.example.com", 200),
		u.toolSelect(tr.T("native.radius.methodLabel"), &t.method, 230, u.radiusMethods()...),
		u.toolSelect(tr.T("native.radius.overLabel"), &t.over, 130, "UDP", "TLS (RadSec)"))
	hint := ""
	if t.sealed() {
		hint = "radsec"
	}
	fields = append(fields, u.toolFieldWide(tr.T("native.radius.secretLabel"), &t.secret, hint, 160))
	if t.hasAccount() {
		fields = append(fields, u.toolFieldWide(tr.T("native.radius.userLabel"), &t.user, "", 160),
			u.toolFieldWide(tr.T("native.radius.passwordLabel"), &t.password, "", 160))
	}
	fields = append(fields, toolRunButton(u, &t.ask, u.notFromServer(), tr.T("native.radius.try"), "key-round"), t.more.button(u))
	var under []layout.Widget
	if t.shows() {
		under = append(under, t.certificates(u)...)
	}
	under = append(under, t.more.line(t.options(u)...)...)
	return toolView(u, gtx, &t.ask, toolPage{fields: fields, under: under, hint: tr.T("native.radius.hint"), sections: u.radiusSections()})
}

func (u *ui) radiusMethods() []string {
	out := make([]string, len(radius.Methods))
	for i, m := range radius.Methods {
		out[i] = u.radiusMethod(m)
	}
	return out
}

func (u *ui) radiusMethod(m string) string {
	switch m {
	case radius.PAP:
		return "PAP"
	case radius.CHAP:
		return "CHAP"
	case radius.MSCHAP:
		return "MS-CHAPv2"
	case radius.PEAP:
		return "PEAP (MS-CHAPv2)"
	case radius.TTLSPAP:
		return "EAP-TTLS (PAP)"
	case radius.TTLSMSCHAP:
		return "EAP-TTLS (MS-CHAPv2)"
	case radius.EAPTLS:
		return "EAP-TLS"
	}
	return u.tr.T("native.radius.status")
}

// certificates are the lines about them: which one the server is to show, and those of
// whoever asks.
func (t *radiusTool) certificates(u *ui) []layout.Widget {
	th, tr := u.th, u.tr
	line := []func(C) D{u.toolFieldWide(tr.T("native.radius.nameLabel"), &t.name, "radius.example.com", 230),
		th.Checkbox(&t.other, tr.T("native.time.otherAuthority")).Layout}
	if t.sealed() {
		line = append(line, th.Checkbox(&t.certified, tr.T("native.radius.certified")).Layout)
	}
	out := []layout.Widget{func(gtx C) D { return kit.Flow(gtx, 12, line...) }}
	var pasted []pemPasted
	if t.other.Value {
		pasted = append(pasted, pemPasted{tr.T("native.time.certificateOf"), &t.ca, "CERTIFICATE"})
	}
	pair := func(label string, p *pemPair) {
		pasted = append(pasted, pemPasted{label, &p.certificate, "CERTIFICATE"}, pemPasted{tr.T("native.radius.itsKey"), &p.key, "PRIVATE KEY"})
	}
	if t.how() == radius.EAPTLS {
		pair(tr.T("native.radius.personCertificate"), &t.person)
	}
	if t.sealed() && t.certified.Value {
		pair(tr.T("native.radius.clientCertificate"), &t.client)
	}
	if len(pasted) > 0 {
		out = append(out, u.pemFields(pasted))
	}
	return out
}

// pemPasted is a field where a certificate or a key is pasted.
type pemPasted struct {
	label string
	ed    *widget.Editor
	what  string
}

// pemFields are side by side, since one under another they would take as much room as one that
// is not kept low (pemHeight).
func (u *ui) pemFields(pasted []pemPasted) layout.Widget {
	return func(gtx C) D {
		w := gtx.Constraints.Max.X
		n := max(1, min(len(pasted), w/gtx.Dp(250)))
		w = min(gtx.Dp(540), (w-gtx.Dp(12)*(n-1))/n)
		fields := make([]func(C) D, len(pasted))
		for i, p := range pasted {
			fields[i] = func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.th.Label(13, u.th.C.TextLight, p.label).Layout), gapped(4, func(gtx C) D {
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(pemHeight))
					return u.th.Field(p.ed, "-----BEGIN "+p.what+"-----").Code().Rows(4).Layout(gtx)
				}))
			}
		}
		return kit.Flow(gtx, 12, fields...)
	}
}

// options are what is seldom changed: mostly what the server is told of whoever asks, by the
// names its rules have.
func (t *radiusTool) options(u *ui) []func(C) D {
	th, tr := u.th, u.tr
	port := radius.Port
	if t.sealed() {
		port = radius.PortTLS
	}
	out := []func(C) D{u.toolFieldWide(tr.T("native.tool.portLabel"), &t.port, strconv.Itoa(port), 70),
		u.toolFieldWide(tr.T("native.radius.waitLabel"), &t.wait, strconv.Itoa(int(radius.UsualWait/time.Second)), 60)}
	if radius.InTunnel(t.how()) {
		out = append(out, u.toolFieldWide(tr.T("native.radius.outerLabel"), &t.outer, "anonymous@example.com", 200))
	}
	if t.shows() {
		out = append(out, th.Checkbox(&t.oldTLS, tr.T("native.radius.oldTLS")).Layout)
	}
	out = append(out, u.toolFieldWide("NAS-IP-Address", &t.nasAddress, tr.T("native.radius.own"), 150),
		u.toolFieldWide("NAS-Identifier", &t.nasName, "", 150))
	if t.how() == radius.Status {
		return out // the rest is about somebody
	}
	out = append(out, u.toolSelect("NAS-Port-Type", &t.portType, 190, tr.T("native.radius.portUsual"), "Wireless-802.11 (19)", "Ethernet (15)", "Virtual (5)"),
		u.toolSelect("Service-Type", &t.service, 190, tr.T("native.radius.serviceNone"), "Framed (2)", "Login (1)", "Administrative (6)", "Authenticate-Only (8)", "Call-Check (10)"),
		u.toolFieldWide("Called-Station-Id", &t.called, "00-11-22-33-44-55:SSID", 200),
		u.toolFieldWide("Calling-Station-Id", &t.calling, "66-77-88-99-AA-BB", 160))
	if radius.InTunnel(t.how()) {
		out = append(out, u.toolFieldWide("Framed-MTU", &t.mtu, strconv.Itoa(radius.UsualMTU), 70))
	}
	return out
}

// radiusSections is the report, the verdict first.
func (u *ui) radiusSections() []toolSection {
	t := &u.network.pages.radius
	r := t.ask.report
	if r == nil {
		return nil
	}
	return t.ask.shown.kept(u, t.ask.version, func() []toolSection {
		out := []toolSection{u.radiusVerdict(r), u.radiusServer(r)}
		if len(r.Attributes) > 0 {
			s := toolSection{title: u.tr.T("native.radius.given"), head: []string{u.tr.T("native.radius.attribute"), u.tr.T("native.radius.value")}, weights: []float32{1, 2}}
			for _, a := range r.Attributes {
				s.rows = append(s.rows, []string{attributeName(a), u.attributeText(r, a)})
			}
			out = append(out, s)
		}
		out = append(out, u.radiusCertificates(r.Tunnel, u.tr.T("native.radius.serverCertificate"))...)
		out = append(out, u.radiusCertificates(r.Link, u.tr.T("native.radius.linkCertificate"))...)
		if len(r.Rounds) > 0 {
			out = append(out, u.radiusRounds(r))
		}
		if len(r.Sent) > 0 {
			s := toolSection{title: u.tr.T("native.radius.told"), note: u.tr.T("native.radius.toldNote")}
			for _, a := range r.Sent {
				s.facts = append(s.facts, fact{attributeName(a), u.attributeText(r, a)})
			}
			out = append(out, s)
		}
		return out
	})
}

// radiusVerdict is what it came to, with what there is to do next.
func (u *ui) radiusVerdict(r *radius.Report) toolSection {
	t, tr := &u.network.pages.radius, u.tr
	s := u.verdict(r.Findings, u.radiusFinding)
	if r.Message != "" {
		s.facts = append(s.facts, fact{tr.T("native.radius.message"), u.radiusText(r, r.Message)})
	}
	switch r.Outcome {
	case radius.Distrusted:
		if print := radiusShown(r).Accept(); print != "" {
			s.facts = append(s.facts, fact{tr.T("native.tls.fingerprint"), print})
			s.note = tr.T("native.radius.goOnNote")
			s.chart = u.th.Button(&t.goOn, kit.Secondary, tr.T("native.radius.goOn")).WithIcon("shield").Layout
		}
	case radius.Challenged:
		s.chart = func(gtx C) D {
			return kit.Flow(gtx, 12, u.toolFieldWide(tr.T("native.radius.codeLabel"), &t.code, "", 160),
				u.th.Button(&t.answer, kit.Primary, tr.T("native.radius.answer")).Layout)
		}
	}
	return s
}

func (u *ui) radiusServer(r *radius.Report) toolSection {
	tr := u.tr
	over := "UDP"
	if r.TLS {
		over = "TLS (RadSec)"
		if r.Link != nil && r.Link.Version != "" {
			over += ", " + r.Link.Version + ", " + r.Link.Cipher
		}
	}
	s := toolSection{title: tr.T("native.radius.asked"), facts: append(u.addressText(r.Server, r.Address, r.Port, r.Addresses),
		fact{tr.T("native.radius.over"), over}, fact{tr.T("native.radius.method"), u.radiusMethod(r.Method)})}
	if r.User != "" {
		s.facts = append(s.facts, fact{tr.T("native.radius.user"), u.anon.shownSecret(r.User)})
	}
	if r.Outer != "" {
		s.facts = append(s.facts, fact{tr.T("native.radius.outer"), u.anon.shownSecret(r.Outer)})
	}
	return toolSection{title: s.title, facts: append(s.facts, fact{tr.T("native.time.took"), lengthText(r.Took)})}
}

// radiusRounds is each packet with what answered it.
func (u *ui) radiusRounds(r *radius.Report) toolSection {
	tr := u.tr
	with := func(packet, eap string) string {
		if eap == "" {
			return packet
		}
		return packet + " · " + eap
	}
	s := toolSection{title: tr.T("native.radius.exchange"), weights: []float32{0.4, 2.4, 2.8, 1.1, 0.7, 1},
		head: []string{"#", tr.T("native.radius.sent"), tr.T("native.time.answer"), tr.T("native.radius.octets"), tr.T("native.radius.times"), tr.T("native.time.took")}}
	for i, a := range r.Rounds {
		answer, octets := with(a.Answer, a.Back), strconv.Itoa(a.Octets)
		if a.Answer == "" {
			answer = u.radiusWhy(a.Why)
		} else {
			octets += " → " + strconv.Itoa(a.Received)
		}
		s.rows = append(s.rows, []string{strconv.Itoa(i + 1), with(a.Sent, a.Said), answer, octets, strconv.Itoa(a.Tries), lengthText(a.Took)})
	}
	return s
}

// radiusWhy is why a packet has no answer.
func (u *ui) radiusWhy(why string) string {
	switch why {
	case radius.Refused:
		return u.tr.T("native.time.came.refused")
	case radius.Unreachable:
		return u.tr.T("native.time.came.unreachable")
	case radius.Unreadable:
		return u.tr.T("native.time.came.unreadable")
	case radius.Secret:
		return u.tr.T("native.radius.otherSecret")
	case radius.Closed:
		return u.tr.T("native.radius.ended")
	}
	return u.tr.T("native.time.came.silent")
}

// radiusCertificates is what a server showed: its certificate, then those that came with it.
func (u *ui) radiusCertificates(shown *radius.Shown, title string) []toolSection {
	if shown == nil {
		return nil
	}
	out := u.certificateSections(shown.Certificates)
	if len(out) > 0 {
		out[0].title = title
		if shown.Version != "" {
			out[0] = out[0].with(fact{"TLS", shown.Version + ", " + shown.Cipher})
		}
	}
	return out
}

func attributeName(a radius.Attribute) string {
	if a.Tag > 0 {
		return a.Name + ":" + strconv.Itoa(a.Tag)
	}
	return a.Name
}

// attributeText is an attribute's value as it is drawn: a length of time in a unit that says
// it, and a key not at all.
func (u *ui) attributeText(r *radius.Report, a radius.Attribute) string {
	if a.Hidden > 0 {
		return u.tr.T("native.radius.hidden", "count", a.Hidden)
	}
	switch a.Name {
	case "Session-Timeout", "Idle-Timeout", "Acct-Interim-Interval":
		if n, err := strconv.Atoi(a.Value); err == nil {
			return a.Value + " (" + duration(float64(n)*100) + ")"
		}
	case "User-Name", "Chargeable-User-Identity", "NAS-Identifier", "Calling-Station-Id", "Called-Station-Id":
		return u.anon.shownSecret(a.Value)
	}
	if strings.HasPrefix(a.Value, "0x") {
		return u.anon.shownSecret(a.Value) // octets may say a name as well
	}
	return u.radiusText(r, a.Value)
}

// radiusText is what a server wrote, which often has the name of whoever comes in.
func (u *ui) radiusText(r *radius.Report, s string) string {
	if u.anon.on && r.User != "" {
		s = strings.ReplaceAll(s, r.User, u.anon.shownSecret(r.User))
	}
	return u.anon.shownText(s)
}
