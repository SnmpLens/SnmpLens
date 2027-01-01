package native

import (
	"encoding/json"
	"image"
	"image/color"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/notify"
)

// The destination editor is NotifySettings.svelte's sink editor beside
// TemplateEditor.svelte: the destination's own fields on one side, the
// message it is sent on the other, previewed as Go will send it.

// secretPlaceholder is notify.SecretPlaceholder, shown in the headers' hint.
const secretPlaceholder = notify.SecretPlaceholder

// The choices each select offers, by value; the labels are drawn beside.
var (
	syslogProtocols = []string{"udp", "tcp", "tls"}
	webhookMethods  = []string{"POST", "PUT", "PATCH"}
	payloadModes    = []string{"envelope", "template"}
	bodyFormats     = []string{"json", "text", "xml", "form"}
	encryptions     = []string{"starttls", "tls", "none"}
	authMethods     = []string{"plain", "login", "none"}
	mailFormats     = []string{"text", "html"}
	previewKinds    = []string{"threshold", "trap", "reachability", notify.KindDigest}
)

// pick is the place of v among the choices, the first when it is none.
func pick(choices []string, v string) int { return max(0, slices.Index(choices, v)) }

// headersText is headersToText: a header a line, "Name: value", in the order
// Go writes a map, by name.
func headersText(h map[string]string) string {
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(h)) {
		lines = append(lines, k+": "+h[k])
	}
	return strings.Join(lines, "\n")
}

// textHeaders is textToHeaders: a line with no name before its colon is
// left out.
func textHeaders(s string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		i := strings.Index(line, ":")
		if i <= 0 {
			continue
		}
		if name := strings.TrimSpace(line[:i]); name != "" {
			out[name] = strings.TrimSpace(line[i+1:])
		}
	}
	return out
}

var plaintextURL = regexp.MustCompile(`(?i)^http://`)

// isPlaintextURL is isPlaintextURL: an address in clear HTTP.
func isPlaintextURL(url string) bool { return plaintextURL.MatchString(strings.TrimSpace(url)) }

type sinkEditor struct {
	// base is the destination as it is kept, and was as the form showed it when it was
	// opened, by which what was changed is known.
	base, was notify.SinkConfig
	hasSecret bool
	dlg       kit.Dialog
	list      widget.List
	saving    bool

	name                                          widget.Editor
	address, facility                             widget.Editor
	url, headers                                  widget.Editor
	host, port, username, from, to                widget.Editor
	caCert, serverName, clientCert, secret        widget.Editor
	protocol, detail, method, payload, bodyFormat kit.Select
	encryption, auth, format                      kit.Select
	insecure, plaintext, enabled, redact          widget.Bool
	clearSecret, test, cancel, save               widget.Clickable

	tpl     templateForm
	trap    trapSinkForm
	program programForm
}

// templateForm is TemplateEditor.svelte's state.
type templateForm struct {
	subject, body widget.Editor
	// last is the field a variable goes into: the one focused last.
	last       *widget.Editor
	vars       []notify.VariableDoc
	varClicks  []widget.Clickable
	showVars   bool
	toggle     widget.Clickable
	useDefault widget.Clickable
	kind       kit.Select
	preview    *engine.TemplatePreview
	// pending is what the preview would be asked now, asked what it was
	// asked last, since when: a preview is asked once typing has paused.
	pending, asked string
	since          time.Time
	seq            int
}

func (u *ui) openSinkEditor(s notify.SinkConfig) {
	e := &sinkEditor{base: s, hasSecret: s.HasSecret}
	e.list.Axis = layout.Vertical
	e.name.SetText(s.Name)
	e.enabled.Value, e.redact.Value = s.Enabled, s.Redact
	switch s.Kind {
	case "syslog":
		e.address.SetText(s.Syslog.Address)
		e.facility.SetText(strconv.Itoa(s.Syslog.Facility))
		e.protocol.Selected = pick(syslogProtocols, s.Syslog.Protocol)
		if s.Syslog.OmitStructuredData {
			e.detail.Selected = 1
		}
		e.caCert.SetText(s.Syslog.CACert)
		e.serverName.SetText(s.Syslog.ServerName)
		e.insecure.Value = s.Syslog.InsecureSkipVerify
		e.clientCert.SetText(s.Syslog.ClientCert)
	case "webhook":
		e.url.SetText(s.Webhook.URL)
		e.method.Selected = pick(webhookMethods, s.Webhook.Method)
		e.payload.Selected = pick(payloadModes, s.Webhook.PayloadMode)
		e.bodyFormat.Selected = pick(bodyFormats, s.Webhook.BodyFormat)
		e.headers.SetText(headersText(s.Webhook.Headers))
		e.plaintext.Value = s.Webhook.AllowPlaintextHTTP
		e.caCert.SetText(s.Webhook.CACert)
		e.serverName.SetText(s.Webhook.ServerName)
		e.insecure.Value = s.Webhook.InsecureSkipVerify
		e.secret.Mask = '•'
	case notify.SinkTrap:
		e.trap.load(s.Trap)
	case notify.SinkProgram:
		e.program.load(s.Program)
	default:
		e.host.SetText(s.Email.Host)
		e.port.SetText(strconv.Itoa(s.Email.Port))
		e.username.SetText(s.Email.Username)
		e.from.SetText(s.Email.From)
		e.to.SetText(strings.Join(s.Email.To, ", "))
		e.encryption.Selected = pick(encryptions, s.Email.Encryption)
		e.auth.Selected = pick(authMethods, s.Email.AuthMethod)
		e.format.Selected = pick(mailFormats, s.Email.Format)
		e.caCert.SetText(s.Email.CACert)
		e.serverName.SetText(s.Email.ServerName)
		e.insecure.Value = s.Email.InsecureSkipVerify
		e.secret.Mask = '•'
	}
	e.tpl.subject.SetText(s.Template.Subject)
	e.tpl.body.SetText(s.Template.Body)
	e.tpl.last = &e.tpl.body
	e.was = e.sink()
	f := &u.settings.notify
	f.sink = e
	if s.Kind == notify.SinkTrap {
		u.readOwnEngine(e)
		return
	}
	if s.Kind == notify.SinkProgram {
		return
	}
	src, gen := u.app, f.gen
	go func() {
		vars := src.NotifyTemplateVariables()
		u.m.post(func() {
			if f.gen == gen && f.sink == e {
				e.tpl.vars, e.tpl.varClicks = vars, make([]widget.Clickable, len(vars))
			}
		})
	}()
}

// numberOr is a number field read as the webview's: what is not one is the
// value the field was opened with.
func numberOr(ed *widget.Editor, was int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(ed.Text())); err == nil {
		return n
	}
	if strings.TrimSpace(ed.Text()) == "" {
		return 0
	}
	return was
}

// sink is the destination as the form describes it, every field it does not
// show kept.
func (e *sinkEditor) sink() notify.SinkConfig {
	s := e.base
	s.Name, s.Enabled, s.Redact = e.name.Text(), e.enabled.Value, e.redact.Value
	s.Secret, s.HasSecret = e.secret.Text(), e.hasSecret
	s.Template = notify.MessageTemplate{Subject: e.tpl.subject.Text(), Body: e.tpl.body.Text()}
	switch s.Kind {
	case "syslog":
		y := &s.Syslog
		y.Address, y.Protocol = e.address.Text(), syslogProtocols[e.protocol.Selected]
		y.Facility = numberOr(&e.facility, y.Facility)
		y.OmitStructuredData = e.detail.Selected == 1
		y.CACert, y.ServerName, y.InsecureSkipVerify = e.caCert.Text(), e.serverName.Text(), e.insecure.Value
		y.ClientCert = e.clientCert.Text()
	case "webhook":
		w := &s.Webhook
		w.URL, w.Method = e.url.Text(), webhookMethods[e.method.Selected]
		w.PayloadMode, w.BodyFormat = payloadModes[e.payload.Selected], bodyFormats[e.bodyFormat.Selected]
		w.Headers = textHeaders(e.headers.Text())
		w.AllowPlaintextHTTP = e.plaintext.Value
		w.CACert, w.ServerName, w.InsecureSkipVerify = e.caCert.Text(), e.serverName.Text(), e.insecure.Value
	case notify.SinkTrap:
		var typed notify.TrapSecret
		s.Trap, typed = e.trap.value()
		s.Secret = typed.String()
	case notify.SinkProgram:
		s.Program = e.program.value()
	default:
		m := &s.Email
		m.Host, m.Port = e.host.Text(), numberOr(&e.port, m.Port)
		m.Username, m.From = e.username.Text(), e.from.Text()
		m.To = splitList(e.to.Text(), recipientSeparators)
		m.Encryption, m.AuthMethod = encryptions[e.encryption.Selected], authMethods[e.auth.Selected]
		m.Format = mailFormats[e.format.Selected]
		m.CACert, m.ServerName, m.InsecureSkipVerify = e.caCert.Text(), e.serverName.Text(), e.insecure.Value
	}
	return s
}

// bodyFormatOf is bodyFormat: what the body is written in, or "" when it is
// prose.
func bodyFormatOf(s notify.SinkConfig) string {
	switch {
	case s.Kind == "webhook" && s.Webhook.PayloadMode == "template":
		return cmpOr(s.Webhook.BodyFormat, "json")
	case s.Kind == "email" && s.Email.Format == "html":
		return "html"
	}
	return ""
}

func (u *ui) updateSinkEditor(gtx C) {
	f := &u.settings.notify
	e := f.sink
	src, gen := u.app, f.gen
	if e.dlg.Dismissed(gtx) || e.cancel.Clicked(gtx) {
		f.sink = nil
		return
	}
	for _, s := range []*kit.Select{&e.protocol, &e.detail, &e.method, &e.payload, &e.bodyFormat, &e.encryption, &e.auth, &e.format} {
		n := map[*kit.Select]int{&e.protocol: 3, &e.detail: 2, &e.method: 3, &e.payload: 2, &e.bodyFormat: 4,
			&e.encryption: 3, &e.auth: 3, &e.format: 2}[s]
		s.Update(gtx, n)
	}
	if e.clearSecret.Clicked(gtx) && e.base.ID != "" {
		id := e.base.ID
		go func() {
			if err := src.NotifyClearSinkSecret(id); err != nil {
				u.failed(err)
				return
			}
			u.m.tell(message{key: "notify.secretCleared"}, kit.StateGood)
			u.m.post(func() {
				if f.sink == e {
					e.hasSecret = false
					for _, ed := range []*widget.Editor{&e.secret, &e.trap.community, &e.trap.authPass, &e.trap.privPass} {
						ed.SetText("")
					}
				}
			})
		}()
	}
	if e.test.Clicked(gtx) && f.testing != "new" {
		u.testSink(e.sink(), "new")
	}
	if e.save.Clicked(gtx) && !e.saving {
		cfg := e.sink()
		e.trap.tried = true
		if strings.TrimSpace(cfg.Name) == "" {
			u.m.tell(message{key: "notify.nameRequired"}, kit.StateBad)
		} else if cfg.Kind == notify.SinkProgram && cfg.Program.Path == "" {
			e.program.noPath = true
		} else if cfg.Kind != notify.SinkTrap || e.trap.check(e.hasSecret) {
			// A credential is bound to where it was stored against: pointing
			// a destination elsewhere unbinds it, and that is said.
			hadSecret := e.hasSecret && cfg.Secret == ""
			e.saving = true
			go func() {
				saved, err := src.SaveSink(e.was, cfg)
				u.m.post(func() {
					if f.gen != gen || f.sink != e {
						return
					}
					e.saving = false
					if err != nil {
						u.failed(err)
						return
					}
					f.sink = nil
					u.readNotify()
					u.m.tell(message{key: "notify.sinkSaved"}, kit.StateGood)
					if hadSecret && !saved.HasSecret {
						u.m.tell(message{key: "notify.secretUnbound"}, kit.StateValue)
					}
				})
			}()
		}
	}
	if e.base.Kind == notify.SinkTrap {
		u.updateTrapSink(gtx, e)
		return
	}
	if e.base.Kind == notify.SinkProgram {
		u.updateProgramSink(gtx, e)
		return
	}
	u.updateTemplate(gtx, e)
}

func (u *ui) updateTemplate(gtx C, e *sinkEditor) {
	t := &e.tpl
	f := &u.settings.notify
	src := u.app
	t.kind.Update(gtx, len(previewKinds))
	for _, ed := range []*widget.Editor{&t.subject, &t.body} {
		if gtx.Focused(ed) {
			t.last = ed
		}
	}
	if t.toggle.Clicked(gtx) {
		t.showVars = !t.showVars
	}
	for i := range t.varClicks {
		if t.varClicks[i].Clicked(gtx) && i < len(t.vars) {
			t.last.Insert("{{" + t.vars[i].Name + "}}")
			gtx.Execute(key.FocusCmd{Tag: t.last})
		}
	}
	cfg := e.sink()
	if t.useDefault.Clicked(gtx) {
		format := bodyFormatOf(cfg)
		go func() {
			if body := src.NotifyDefaultBody(format); body != "" {
				u.m.post(func() {
					if f.sink == e {
						t.body.SetText(body)
					}
				})
			}
		}()
	}
	// The preview is asked once typing pauses for 200 ms, and only the
	// latest answer is shown: previews overlap, and nothing orders them.
	kind := previewKinds[t.kind.Selected]
	raw, _ := json.Marshal(cfg)
	want := kind + "\x00" + string(raw)
	if want != t.pending {
		t.pending, t.since = want, gtx.Now
	}
	if t.pending == t.asked {
		return
	}
	if due := t.since.Add(200 * time.Millisecond); gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	t.asked = t.pending
	t.seq++
	seq := t.seq
	go func() {
		p := src.NotifyPreviewTemplate(cfg, kind)
		u.m.post(func() {
			if f.sink == e && t.seq == seq {
				t.preview = &p
			}
		})
	}()
}

// sinkEditorDialog draws the editor.
func (u *ui) sinkEditorDialog(gtx C) {
	f := &u.settings.notify
	e := f.sink
	th, tr := u.th, u.tr
	title := tr.T("notify.sinkEditor", "kind", e.base.Kind)
	if n := e.name.Text(); n != "" {
		title += " — " + n
	}
	glyph := "zap"
	if f.testing == "new" {
		glyph = "loader-circle"
	}
	beside, redact := u.templateEditor, func(gtx C) D {
		return layout.Inset{Right: 14}.Layout(gtx, th.Checkbox(&e.redact, tr.T("notify.redact")).Layout)
	}
	switch e.base.Kind { // these two are given what happened, as it is
	case notify.SinkTrap:
		beside, redact = u.trapSinkSends, func(C) D { return D{} }
	case notify.SinkProgram:
		beside, redact = u.programSinkGives, func(C) D { return D{} }
	}
	th.Dialog(&e.dlg, title).WithIcon("bell").Wide(1040).Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &e.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
					if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 820 {
						return u.rows(gtx, 16, u.sinkConfig, beside)
					}
					return layout.Flex{}.Layout(gtx,
						layout.Flexed(1, u.sinkConfig),
						layout.Rigid(layout.Spacer{Width: 20}.Layout),
						layout.Flexed(1, beside),
					)
				})
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Checkbox(&e.enabled, tr.T("notify.enabled")).Layout),
				layout.Rigid(layout.Spacer{Width: 14}.Layout),
				layout.Rigid(redact),
				layout.Rigid(th.Button(&e.test, kit.Tertiary, tr.T("notify.test")).WithIcon(glyph).Off(f.testing == "new").Layout),
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.save, kit.Primary, tr.T("common.save")).Off(e.saving).Layout),
			)
		})
}

// fld is .fld: a label over its field, and the small print under it.
func (u *ui) fld(label string, w layout.Widget, hint string) layout.Widget {
	return func(gtx C) D {
		return u.labelled(gtx, label, func(gtx C) D {
			if hint == "" {
				return w(gtx)
			}
			return u.rows(gtx, 4, w, u.sub(hint))
		})
	}
}

// grpHead is .grp-head: the title of a group of fields.
func (u *ui) grpHead(s string) layout.Widget {
	return u.th.Label(12, u.th.C.Muted, strings.ToUpper(s)).Bold().Layout
}

// side is a row of fields side by side, sharing the width.
func side(ws ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		var children []layout.FlexChild
		for i, w := range ws {
			if i > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Width: 12}.Layout))
			}
			children = append(children, layout.Flexed(1, w))
		}
		return layout.Flex{}.Layout(gtx, children...)
	}
}

// sinkConfig is .pane-config: the destination's own fields.
func (u *ui) sinkConfig(gtx C) D {
	f := &u.settings.notify
	e := f.sink
	th, tr := u.th, u.tr
	const pem = "-----BEGIN CERTIFICATE-----"
	secretHint := u.sub(tr.T("notify.secretHint", "backend", f.backend))
	clear := func(gtx C) D {
		if !e.hasSecret {
			return D{}
		}
		return th.Button(&e.clearSecret, kit.Tertiary, tr.T("notify.clearSecret")).Smaller().Layout(gtx)
	}
	onFile := func(otherwise string) string {
		if e.hasSecret {
			return tr.T("notify.secretOnFile")
		}
		return otherwise
	}
	insecure := func() []layout.Widget {
		out := []layout.Widget{th.Checkbox(&e.insecure, tr.T("notify.insecureSkipVerify")).Layout}
		if e.insecure.Value {
			out = append(out, u.note(tr.T("notify.insecureWarning"), true))
		}
		return out
	}
	trust := func(serverPlaceholder string) []layout.Widget {
		return append([]layout.Widget{
			u.fld(tr.T("notify.caCert"), th.Field(&e.caCert, pem).Rows(3).Code().Layout, tr.T("notify.caCertHint")),
			u.fld(tr.T("notify.serverName"), th.Field(&e.serverName, serverPlaceholder).Layout, tr.T("notify.serverNameHint")),
		}, insecure()...)
	}
	example := "NOC syslog"
	switch e.base.Kind {
	case notify.SinkTrap:
		example = "NMS"
	case notify.SinkProgram:
		example = "Ticket"
	}
	rows := []layout.Widget{u.fld(tr.T("notify.name"), th.Field(&e.name, example).Layout, "")}
	switch e.base.Kind {
	case "syslog":
		rows = append(rows, u.grpHead(tr.T("notify.grpConnection")),
			u.fld(tr.T("notify.address"), th.Field(&e.address, "10.0.0.50:514").Code().Layout, ""),
			side(
				u.fld(tr.T("notify.protocol"), th.Select(&e.protocol, "UDP", "TCP", "TLS (RFC 5425)").Layout, ""),
				u.fld(tr.T("notify.facility"), th.Field(&e.facility, "").Layout, ""),
				u.fld(tr.T("notify.syslogDetail"), th.Select(&e.detail, tr.T("notify.syslogDetailFull"), tr.T("notify.syslogDetailPlain")).Layout, tr.T("notify.syslogDetailHint")),
			))
		if syslogProtocols[e.protocol.Selected] == "tls" {
			rows = append(rows, u.grpHead(tr.T("notify.grpServerTrust")), u.note(tr.T("notify.tlsNote"), false))
			rows = append(rows, trust("collector.example.com")...)
			rows = append(rows, u.grpHead(tr.T("notify.grpClientAuth")),
				u.fld(tr.T("notify.clientCert"), th.Field(&e.clientCert, pem).Rows(3).Code().Layout, tr.T("notify.clientCertHint")),
				u.fld(tr.T("notify.clientKey"), th.Field(&e.secret, onFile("-----BEGIN PRIVATE KEY-----")).Rows(3).Code().Layout, ""),
				secretHint, clear)
		} else {
			rows = append(rows, u.note(tr.T("notify.udpNote"), false))
		}
	case "webhook":
		template := payloadModes[e.payload.Selected] == "template"
		payloadHint := tr.T("notify.payloadEnvelopeHint")
		if template {
			payloadHint = tr.T("notify.payloadTemplateHint")
		}
		rows = append(rows, u.grpHead(tr.T("notify.grpEndpoint")),
			u.fld("URL", th.Field(&e.url, "https://hooks.example.com/snmplens").Code().Layout, tr.T("notify.urlSecretHint")),
			side(
				u.fld(tr.T("notify.method"), th.Select(&e.method, webhookMethods...).Layout, ""),
				u.fld(tr.T("notify.token"), th.Field(&e.secret, onFile("")).Layout, ""),
			),
			clear, secretHint,
			u.grpHead(tr.T("notify.grpPayload")),
			u.fld(tr.T("notify.payloadMode"), th.Select(&e.payload, tr.T("notify.payloadEnvelope"), tr.T("notify.payloadTemplate")).Layout, payloadHint))
		if template {
			rows = append(rows, u.fld(tr.T("notify.bodyFormat"),
				th.Select(&e.bodyFormat, "JSON", tr.T("notify.bodyFormatText"), "XML", tr.T("notify.bodyFormatForm")).Layout,
				tr.T("notify.bodyFormatHint")))
		}
		rows = append(rows, u.grpHead(tr.T("notify.grpHeaders")),
			u.fld(tr.T("notify.headers"), th.Field(&e.headers, "X-Api-Key: "+secretPlaceholder).Rows(3).Code().Layout,
				tr.T("notify.headersHint", "placeholder", secretPlaceholder)),
			u.note(tr.T("notify.webhookNote"), false),
			u.grpHead(tr.T("notify.grpTransport")))
		if isPlaintextURL(e.url.Text()) {
			rows = append(rows, th.Checkbox(&e.plaintext, tr.T("notify.allowPlaintextHttp")).Layout,
				u.note(tr.T("notify.plaintextHttpWarning"), true))
		} else {
			rows = append(rows, trust("hooks.example.com")...)
		}
	case notify.SinkTrap:
		rows = append(rows, u.trapSinkConfig(e, secretHint, clear, onFile)...)
	case notify.SinkProgram:
		rows = append(rows, u.programSinkConfig(e)...)
	default:
		rows = append(rows, u.grpHead(tr.T("notify.grpSmtp")),
			func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, u.fld(tr.T("notify.host"), th.Field(&e.host, "smtp.example.com").Layout, "")),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(u.fld(tr.T("notify.port"), th.Field(&e.port, "").Wide(100).Layout, "")),
				)
			},
			side(
				u.fld(tr.T("notify.encryption"), th.Select(&e.encryption, "STARTTLS", "TLS", tr.T("notify.none")).Layout, ""),
				u.fld(tr.T("notify.authMethod"), th.Select(&e.auth, "PLAIN", "LOGIN", tr.T("notify.none")).Layout, ""),
			),
			u.grpHead(tr.T("notify.grpCredentials")),
			side(
				u.fld(tr.T("notify.username"), th.Field(&e.username, "").Layout, ""),
				u.fld(tr.T("notify.password"), th.Field(&e.secret, onFile("")).Layout, ""),
			),
			clear,
			u.grpHead(tr.T("notify.grpEnvelope")),
			u.fld(tr.T("notify.from"), th.Field(&e.from, "snmplens@example.com").Layout, ""),
			u.fld(tr.T("notify.to"), th.Field(&e.to, "noc@example.com, oncall@example.com").Layout, ""),
			u.fld(tr.T("notify.emailFormat"), th.Select(&e.format, tr.T("notify.emailFormatText"), "HTML").Layout, tr.T("notify.emailFormatHint")),
			u.note(tr.T("notify.secretHint", "backend", f.backend), false),
			u.grpHead(tr.T("notify.grpTrust")))
		if encryptions[e.encryption.Selected] != "none" {
			rows = append(rows, trust("smtp.example.com")...)
		} else {
			rows = append(rows, u.note(tr.T("notify.noEncryptionWarning"), true))
		}
	}
	return u.rows(gtx, 12, rows...)
}

// wireKeys is WIRE_LABEL: what the preview is titled, by what it shows.
var wireKeys = map[string]string{
	"syslog": "notify.previewSyslog",
	"email":  "notify.previewEmail",
	"json":   "notify.previewPayload",
	"xml":    "notify.previewPayload",
	"form":   "notify.previewPayload",
	"text":   "notify.templatePreview",
}

// templateEditor is TemplateEditor.svelte.
func (u *ui) templateEditor(gtx C) D {
	e := u.settings.notify.sink
	t := &e.tpl
	th, tr := u.th, u.tr
	c := th.C
	cfg := e.sink()
	format := bodyFormatOf(cfg)
	chevron := "chevron-down"
	if t.showVars {
		chevron = "chevron-up"
	}
	headButtons := []layout.FlexChild{layout.Flexed(1, th.Label(13, c.Text, tr.T("notify.templateTitle")).Bold().Layout)}
	if format == "json" || format == "html" {
		headButtons = append(headButtons, layout.Rigid(th.Button(&t.useDefault, kit.Secondary, tr.T("notify.useDefaultPayload")).Smaller().Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout))
	}
	headButtons = append(headButtons, layout.Rigid(th.Button(&t.toggle, kit.Secondary, tr.T("notify.insertVariable")).WithIcon(chevron).Folding(t.showVars).Smaller().Layout))
	rows := []layout.Widget{
		func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, headButtons...) },
		u.sub(tr.T("notify.templateHint")),
	}
	if t.showVars {
		rows = append(rows, u.templateVariables(cfg.Redact))
	}
	errorsFor := func(field string) []layout.Widget {
		var out []layout.Widget
		if t.preview == nil {
			return nil
		}
		for _, err := range t.preview.Errors {
			if err.Field != field {
				continue
			}
			msg := err.Message
			out = append(out, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 2, Right: 5}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "circle-x", 12, c.Bad) })
					}),
					layout.Flexed(1, th.Label(12, c.Bad, msg).Wrapped(4).Layout),
				)
			})
		}
		return out
	}
	rows = append(rows,
		u.fld(tr.T("notify.templateSubject"), func(gtx C) D {
			return u.rows(gtx, 4, append([]layout.Widget{th.Field(&t.subject, tr.T("notify.templateDefault")).Layout}, errorsFor("subject")...)...)
		}, ""),
		u.fld(tr.T("notify.templateBody"), func(gtx C) D {
			return u.rows(gtx, 4, append([]layout.Widget{th.Field(&t.body, tr.T("notify.templateDefault")).Rows(7).Code().Layout}, errorsFor("body")...)...)
		}, ""),
		u.templatePreview(cfg),
	)
	if format != "" && format != "text" {
		rows = append(rows, u.note(tr.T("notify.tplJsonNote"), true))
	}
	rows = append(rows, u.note(tr.T("notify.tplQueuedNote"), false), u.note(tr.T("notify.tplSharedNote"), false))
	return u.rows(gtx, 10, rows...)
}

// templateVariables is .vars: every variable, inserted where the cursor was.
func (u *ui) templateVariables(redact bool) layout.Widget {
	t := &u.settings.notify.sink.tpl
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		chips := make([]func(C) D, 0, len(t.vars))
		for i, v := range t.vars {
			if i >= len(t.varClicks) {
				break
			}
			chips = append(chips, func(gtx C) D {
				return t.varClicks[i].Layout(gtx, func(gtx C) D {
					return boxed(gtx, color.NRGBA{}, c.Border, 4, func(gtx C) D {
						return layout.Inset{Top: 3, Bottom: 3, Left: 7, Right: 7}.Layout(gtx, func(gtx C) D {
							parts := []func(C) D{th.Code(12, c.Accent, "{{"+v.Name+"}}").Layout, th.Label(11, c.Muted, v.Example).Layout}
							if redact && v.Redacted {
								parts = append(parts, th.Label(11, c.Warn, tr.T("notify.tplMasked")).Layout)
							}
							return kit.Flow(gtx, 5, parts...)
						})
					})
				})
			})
		}
		rows := []layout.Widget{
			func(gtx C) D { return kit.Flow(gtx, 5, chips...) },
			u.sub(tr.T("notify.tplParamsHint")),
		}
		if redact {
			rows = append(rows, u.note(tr.T("notify.tplRedactNote"), true))
		}
		return boxed(gtx, c.Cell, c.Cell, 4, func(gtx C) D {
			return layout.UniformInset(8).Layout(gtx, func(gtx C) D { return u.rows(gtx, 6, rows...) })
		})
	}
}

// templatePreview is .preview: what the destination will be sent, as Go
// renders it, with whether it parses and how big it is.
func (u *ui) templatePreview(cfg notify.SinkConfig) layout.Widget {
	t := &u.settings.notify.sink.tpl
	th, tr := u.th, u.tr
	c := th.C
	return func(gtx C) D {
		p := t.preview
		wire := "text"
		if p != nil && p.Format != "" {
			wire = p.Format
		}
		asPayload, checksShape := wire != "text", wire == "json" || wire == "xml"
		valid, invalid := "notify.jsonValid", "notify.jsonInvalid"
		if wire == "xml" {
			valid, invalid = "notify.xmlValid", "notify.xmlInvalid"
		}
		head := []layout.FlexChild{layout.Flexed(1, th.Label(12, c.TextLight, tr.T(cmpOr(wireKeys[wire], "notify.templatePreview"))).Medium().Layout)}
		if p != nil && p.ContentType != "" {
			head = append(head, layout.Rigid(th.Code(11, c.Muted, p.ContentType).Layout), layout.Rigid(layout.Spacer{Width: 8}.Layout))
		}
		switch {
		case p != nil && checksShape && p.JsonError != "":
			head = append(head, layout.Rigid(th.Label(11, c.Bad, tr.T(invalid)).Medium().Layout))
		case p != nil && checksShape:
			head = append(head, layout.Rigid(th.Label(11, c.Good, tr.T(valid, "bytes", p.Bytes)).Medium().Layout))
		case p != nil && asPayload:
			head = append(head, layout.Rigid(th.Label(11, c.Muted, tr.T("notify.previewBytes", "bytes", p.Bytes)).Layout))
		}
		head = append(head, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(th.Select(&t.kind,
			tr.T("events.category.threshold"), tr.T("events.category.trap"), tr.T("events.category.reachability"),
			tr.T("notify.pace.preview")).Wide(150).Layout))
		rows := []layout.Widget{func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, head...) }}
		if p != nil {
			if wire == "text" {
				rows = append(rows, th.Label(13, c.Text, p.Subject).Bold().Wrapped(3).Layout)
			}
			body := th.Label(12, c.Text, p.Body)
			if asPayload {
				body = th.Code(12, c.Text, p.Body)
			}
			rows = append(rows, body.Wrapped(60).Layout)
			if wire == "syslog" && cfg.Template.Subject != "" {
				rows = append(rows, u.sub(tr.T("notify.previewSyslogNoSubject")))
			}
			if p.JsonError != "" {
				rows = append(rows, th.Code(11, c.Bad, p.JsonError).Wrapped(4).Layout)
			}
		}
		return boxed(gtx, c.Card, c.Border, 5, func(gtx C) D {
			return layout.UniformInset(10).Layout(gtx, func(gtx C) D { return u.rows(gtx, 8, rows...) })
		})
	}
}

// boxed draws w over a rounded fill with a border, as a .list or a .preview
// is drawn; a colour left zero is not drawn.
func boxed(gtx C, fill, border color.NRGBA, radius unit.Dp, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	if fill.A > 0 {
		kit.Fill(gtx, fill, r, gtx.Dp(radius))
	}
	if border.A > 0 {
		kit.Outline(gtx, border, r, gtx.Dp(radius), gtx.Dp(1))
	}
	call.Add(gtx.Ops)
	return dims
}
