package notify

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/events"
)

// SecretPlaceholder can be used in a custom header value, or in the URL, to
// inject the sink's stored credential.
//
// Custom headers are stored with the configuration, in the clear, because they
// are ordinarily routing metadata rather than secrets. A receiver that
// authenticates with something other than a bearer token — X-API-Key is the
// common one — would otherwise force the operator to type a credential into a
// field that gets written to monitoring.db. Writing {{secret}} there keeps it
// in pkg/secrets with everything else.
//
// The URL matters for the same reason and more sharply: Slack, Teams and
// Discord — the exact receivers PayloadMode "template" was built for —
// authenticate by the URL alone, so for those receivers there is no bearer
// token to store and the address itself IS the credential. Without this it went
// into the notify_sinks config blob in the clear, and a copied monitoring.db
// handed over a working post-anything-to-that-channel capability.
const SecretPlaceholder = "{{secret}}"

// WebhookConfig describes an HTTP destination.
type WebhookConfig struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`  // defaults to POST
	Headers map[string]string `json:"headers"` // extra headers, e.g. a custom auth scheme
	// Token is json:"-": see EmailConfig.Password. It is supplied from
	// pkg/secrets, never persisted alongside the sink configuration.
	Token   string `json:"-"`       // sent as "Authorization: Bearer <token>"
	Timeout int    `json:"timeout"` // seconds; 0 means 10

	// PayloadMode chooses what is actually POSTed:
	//
	//   "envelope" (default) — the fixed JSON object below, with the rendered
	//     text in its body field. Predictable, and what every existing sink
	//     already receives.
	//   "template" — the sink's message template IS the payload, sent as
	//     written. This is how you talk to Slack, Teams or Alertmanager, which
	//     all want their own shape rather than ours.
	PayloadMode string `json:"payloadMode,omitempty"`

	// BodyFormat is what the template mode WRITES: "json" (the default),
	// "text", "xml" or "form". Ignored in envelope mode, which is always our
	// JSON object.
	//
	// It drives four things together, and that is the whole point of it being
	// one setting rather than a Content-Type field. The header the receiver
	// sees; the escaping applied to substituted values; whether the rendered
	// body is checked for well-formedness before it is posted; and the same
	// check at save time.
	//
	// A bare Content-Type override was already possible through Headers, and it
	// was the worst of both: an operator could declare application/xml while
	// values were still escaped as JSON — so the first trap OID containing a
	// quote produced a document that was neither — and the save-time check went
	// on demanding valid JSON, so the sink could not be saved at all.
	//
	// There is deliberately no "yaml". Escaping a value for YAML is not a
	// character substitution: whether a string needs quoting depends on its
	// content, its indentation and its position, and a naive escape produces a
	// document that parses as something else for one value in a thousand. A
	// wrong payload that parses is worse than one that does not.
	BodyFormat string `json:"bodyFormat,omitempty"`

	// AllowPlaintextHTTP permits sending the credential over http://.
	// Without it, a sink with a credential refuses a plaintext URL: a bearer
	// token on the wire in the clear is exactly what the rest of this package
	// goes to some length to avoid. Loopback is always allowed.
	AllowPlaintextHTTP bool `json:"allowPlaintextHttp,omitempty"`

	// --- TLS, matching the syslog and email sinks ---

	// CACert is a PEM bundle trusting a private CA, for an internal receiver.
	CACert string `json:"caCert,omitempty"`
	// ServerName overrides the name checked against the certificate.
	ServerName string `json:"serverName,omitempty"`
	// InsecureSkipVerify disables certificate verification entirely.
	InsecureSkipVerify bool `json:"insecureSkipVerify,omitempty"`
}

// WebhookSink posts the event as JSON.
//
// This is also the escape hatch for logic the fixed-field rules cannot express:
// route broadly to a webhook and decide on your own side. It uses the default
// proxy configuration, so it honours HTTP_PROXY/HTTPS_PROXY — which makes it
// the sink most likely to work at all inside a locked-down corporate network.
type WebhookSink struct {
	Config WebhookConfig
}

type webhookBody struct {
	Event   events.Event `json:"event"`
	Subject string       `json:"subject"`
	Body    string       `json:"body"`
	Sender  string       `json:"sender"`
	// Test is there when nothing happened (AsTest).
	Test bool `json:"test,omitempty"`
}

// isLoopback reports whether the URL points at this machine, where a plaintext
// credential never leaves the host.
func isLoopback(host string) bool {
	h := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		h = parsed
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// resolvedURL is the address to actually request, with {{secret}} expanded.
//
// Substituted BEFORE parsing, or the braces are percent-encoded and the
// placeholder is requested literally — measured, a URL ending in
// "/services/{{secret}}" reached the receiver as "/services/%7B%7Bsecret%7D%7D"
// — and validate would then be checking an address that is not the one sent.
//
// The credential goes in verbatim, not percent-escaped: a Slack token is
// "T000/B000/xxxx" and escaping its slashes would address a path that does not
// exist.
func (w WebhookSink) resolvedURL() string {
	raw := strings.TrimSpace(w.Config.URL)
	if w.Config.Token == "" {
		return raw
	}
	return strings.ReplaceAll(raw, SecretPlaceholder, w.Config.Token)
}

// validate checks the destination before anything is sent.
func (w WebhookSink) validate() (*url.URL, error) {
	raw := w.resolvedURL()
	if raw == "" {
		return nil, fmt.Errorf("webhook URL is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("webhook URL is not valid: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return nil, fmt.Errorf("webhook URL must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("webhook URL has no host")
	}

	if strings.EqualFold(u.Scheme, "http") && w.carriesCredential() &&
		!w.Config.AllowPlaintextHTTP && !isLoopback(u.Host) {
		return nil, fmt.Errorf(
			"refusing to send the webhook credential over plaintext http to %s; use https, or enable the plaintext option explicitly", u.Host)
	}
	return u, nil
}

// carriesCredential reports whether this request would carry a secret.
func (w WebhookSink) carriesCredential() bool {
	if w.Config.Token != "" {
		return true
	}
	for _, v := range w.Config.Headers {
		if strings.Contains(v, SecretPlaceholder) {
			return true
		}
	}
	return false
}

// tlsConfig builds the transport security settings.
func (w WebhookSink) tlsConfig() (*tls.Config, error) {
	out := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		ServerName:         strings.TrimSpace(w.Config.ServerName),
		InsecureSkipVerify: w.Config.InsecureSkipVerify, // #nosec G402 -- opt-in and named for what it does
	}
	if ca := strings.TrimSpace(w.Config.CACert); ca != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ca)) {
			return nil, fmt.Errorf("the CA certificate is not valid PEM")
		}
		out.RootCAs = pool
	}
	return out, nil
}

// client builds the HTTP client.
//
// Redirects are deliberately NOT followed. Go rewrites a redirected POST as a
// GET and drops the body, so a receiver behind a 302 would answer 200 having
// received nothing at all — and this sink would report the alert as delivered.
// Silent loss is the worst outcome an alerting path can have, so a redirect is
// surfaced as an error instead. It also stops custom auth headers from being
// forwarded to whatever host the redirect names.
func (w WebhookSink) client(timeout time.Duration) (*http.Client, error) {
	tlsCfg, err := w.tlsConfig()
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsCfg

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

// Send posts one event.
func (w WebhookSink) Send(e events.Event, subject, body string) (err error) {
	// Scrubbed on EVERY path, not on the ones somebody remembered.
	//
	// Four returns above the transport were unscrubbed, and the first of them
	// is the one that matters: validate parses the SUBSTITUTED URL, so
	// url.Parse's error quotes it — token and all — and that text goes into
	// notify_outbox.last_error and into the dead-letter event, which is then
	// routed to every OTHER destination. A credential written to the database
	// in the clear and forwarded off the machine, from a URL with a stray
	// character in it.
	//
	// The same shape as email.go's deferred scrub, and for the same reason: a
	// rule each return statement has to remember is a rule that will be
	// forgotten by the next one added.
	defer func() { err = w.scrub(err) }()

	if _, err := w.validate(); err != nil {
		return err
	}

	payload, err := w.payload(e, subject, body)
	if err != nil {
		return err
	}

	method := strings.ToUpper(strings.TrimSpace(w.Config.Method))
	if method == "" {
		method = http.MethodPost
	}

	timeout := time.Duration(w.Config.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	req, err := http.NewRequest(method, w.resolvedURL(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	// Set before the operator's own headers below, so an explicit Content-Type
	// there still wins — but it is now the right default rather than always
	// application/json regardless of what the body actually is.
	req.Header.Set("Content-Type", w.Config.ContentType())
	req.Header.Set("User-Agent", "SnmpLens")
	// The stable event id lets the receiver deduplicate: delivery is
	// at-least-once, never exactly-once.
	req.Header.Set("X-SnmpLens-Event-Id", e.ID)
	for k, v := range w.Config.Headers {
		req.Header.Set(k, strings.ReplaceAll(v, SecretPlaceholder, w.Config.Token))
	}
	if e.Test {
		req.Header.Set("X-SnmpLens-Test", "1")
	}
	if w.Config.Token != "" {
		req.Header.Set("Authorization", "Bearer "+w.Config.Token)
	}

	client, err := w.client(timeout)
	if err != nil {
		return err
	}
	// The client is this delivery's alone, so nobody will use its connection
	// again: kept, it stayed open a minute and a half, and a storm of alerts held
	// a thousand of them at both ends.
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return w.scrub(err)
	}
	defer resp.Body.Close()
	// A little of the body, so that the error message says something useful.
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// Which host, and not the address: it is the sink's own when all that
		// changes is http for https.
		to := "somewhere"
		if u, err := resp.Location(); err == nil {
			to = u.Scheme + "://" + u.Host
		}
		return fmt.Errorf(
			"webhook returned a redirect (%s) to %s; redirects are not followed because they would drop the request body — point the sink at the final URL",
			resp.Status, to)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return w.scrub(&HTTPStatusError{
			Code: resp.StatusCode,
			Msg: fmt.Sprintf("webhook returned %s: %s", resp.Status,
				strings.TrimSpace(string(snippet))),
		})
	}
	return nil
}

// HTTPStatusError carries the status a receiver actually returned.
//
// Whether a delivery is retried used to be decided by searching the error TEXT,
// and that text ends with a snippet of the receiver's response body — which the
// receiver writes. A 503 from a load balancer whose error page says "invalid
// upstream" was classified permanent and the alert was thrown away on the first
// attempt; a proxy quoting "returned 401 from origin" did the same. The code is
// the only part of the answer we can trust to mean what it says.
type HTTPStatusError struct {
	Code int
	Msg  string
}

func (e *HTTPStatusError) Error() string { return e.Msg }

// scrub removes the sink's credential from an error before it is returned.
//
// The error is stored in notify_outbox.last_error and surfaced in the event
// journal, so it outlives the request. A receiver that echoes the request
// headers back in its error body — debug endpoints routinely do — would
// otherwise write the bearer token into monitoring.db in the clear, undoing
// the point of keeping it in pkg/secrets at all.
//
// The address goes too: for Slack, Teams and Discord it is the credential, Go
// quotes it in whatever goes wrong with a request, and the journal is read by
// more people than the destinations are.
func (w WebhookSink) scrub(err error) error {
	if err == nil {
		return nil
	}
	said := err.Error()
	clean := said
	if u := (*url.Error)(nil); errors.As(err, &u) {
		clean = strings.ReplaceAll(clean, u.Error(), u.Err.Error())
	}
	for _, part := range w.addressForms() {
		clean = strings.ReplaceAll(clean, part, "[redacted]")
	}
	if clean != said {
		err = &scrubbedError{msg: clean, err: err}
	}
	return scrubSecret(err, w.Config.Token)
}

// addressForms are the parts of the address that are nobody's to read, the longest
// first: a receiver that knows no such path says which one it was asked for.
func (w WebhookSink) addressForms() []string {
	raw := w.resolvedURL()
	forms := []string{raw}
	if u, err := url.Parse(raw); err == nil {
		forms = append(forms, u.RequestURI(), u.EscapedPath(), u.Path, u.RawQuery)
		for _, v := range u.Query() {
			forms = append(forms, v...)
		}
		for part := range strings.SplitSeq(u.Path, "/") {
			// "services" and "webhook" are words, and in what a receiver says.
			if len(part) >= 16 {
				forms = append(forms, part)
			}
		}
	}
	// One that is short is in other words as well.
	return slices.DeleteFunc(forms, func(s string) bool { return len(s) < 8 })
}

// PayloadTemplate is the mode where the template writes the whole body.
const PayloadTemplate = "template"

// Body formats for the template mode.
const (
	BodyJSON = "json"
	BodyText = "text"
	BodyXML  = "xml"
	BodyForm = "form"
)

// BodyFormat is the configured format, normalised. Anything unrecognised is
// JSON, which is what every sink written before this setting existed sends.
func (c WebhookConfig) bodyFormat() string {
	switch strings.ToLower(strings.TrimSpace(c.BodyFormat)) {
	case BodyText:
		return BodyText
	case BodyXML:
		return BodyXML
	case BodyForm:
		return BodyForm
	default:
		return BodyJSON
	}
}

// ContentType is the header the receiver is told to expect.
//
// Exported because the preview shows it: the header and the body have to agree,
// and an operator who has just switched the format needs to see that they do.
// Envelope mode is always our JSON object whatever the format says.
func (c WebhookConfig) ContentType() string {
	if !strings.EqualFold(strings.TrimSpace(c.PayloadMode), PayloadTemplate) {
		return "application/json"
	}
	switch c.bodyFormat() {
	case BodyText:
		return "text/plain; charset=utf-8"
	case BodyXML:
		return "application/xml; charset=utf-8"
	case BodyForm:
		return "application/x-www-form-urlencoded"
	default:
		return "application/json"
	}
}

// escapeFor is how a substituted value is written in this format.
func (c WebhookConfig) escapeFor() escapeFunc {
	switch c.bodyFormat() {
	case BodyText:
		return noEscape
	case BodyXML:
		return xmlEscape
	case BodyForm:
		return formEscape
	default:
		return jsonEscape
	}
}

// RenderWebhookTemplate renders a template with the escaping its body format
// requires, and falls back to a default that IS that format when the template is
// empty.
//
// Only JSON has a default worth having: DefaultJSONPayload. For the others an
// empty template falls through to the built-in prose rendering, which is valid
// text, is not well-formed XML, and is caught at save time with a message saying
// so — rather than being papered over with an invented document nobody asked
// for.
func RenderWebhookTemplate(cfg WebhookConfig, e events.Event, sinkName string, tpl MessageTemplate) (subject, body string) {
	if cfg.bodyFormat() == BodyJSON && strings.TrimSpace(tpl.Body) == "" {
		tpl.Body = DefaultJSONPayload
	}
	return renderWith(e, sinkName, tpl, cfg.escapeFor())
}

// wellFormed reports whether a rendered body is acceptable in its own format.
//
// Text and form bodies have no shape to be wrong: any bytes are a legal
// text/plain body, and a form body that names a field the receiver does not
// know is the receiver's business rather than ours.
func (c WebhookConfig) wellFormed(body string) error {
	switch c.bodyFormat() {
	case BodyJSON:
		if !json.Valid([]byte(body)) {
			return fmt.Errorf("the rendered payload is not valid JSON; check the quotes and commas in the message template")
		}
	case BodyXML:
		if err := wellFormedXML(body); err != nil {
			return fmt.Errorf("the rendered payload is not well-formed XML: %w", err)
		}
	}
	return nil
}

// payload builds the request body.
func (w WebhookSink) payload(e events.Event, subject, body string) ([]byte, error) {
	if strings.EqualFold(strings.TrimSpace(w.Config.PayloadMode), PayloadTemplate) {
		trimmed := strings.TrimSpace(body)
		if trimmed == "" {
			return nil, fmt.Errorf("this webhook sends its message template as the payload, but the template rendered nothing")
		}
		// Refuse to post something malformed rather than let the receiver
		// reject it with a message nobody will see. The template was rendered
		// with values escaped FOR THIS FORMAT, so a failure here is the
		// operator's punctuation rather than the event's content.
		if err := w.Config.wellFormed(trimmed); err != nil {
			return nil, err
		}
		return []byte(trimmed), nil
	}
	return json.Marshal(webhookBody{Event: e, Subject: subject, Body: body, Sender: "SnmpLens", Test: e.Test})
}

// Describe names the destination for the delivery log.
func (w WebhookSink) Describe() string {
	return "webhook " + w.Config.URL
}

// PreviewPayload returns the exact bytes a webhook would POST.
//
// Exported so the settings editor can show what will be sent rather than an
// approximation of it. In envelope mode that is the fixed object with the
// rendered text inside — showing only the text would hide the shape the
// receiver actually gets, which is the thing being configured.
func PreviewPayload(cfg WebhookConfig, e events.Event, subject, body string) ([]byte, error) {
	return WebhookSink{Config: cfg}.payload(e, subject, body)
}

// wellFormedXML requires ONE root element and nothing but whitespace outside it.
//
// The decoder alone is not enough, which the test caught: xml.Decoder streams,
// so it happily reads a document with no element in it at all and reports EOF
// without an error. Plain prose therefore passed as XML, and an empty template
// falling back to the built-in prose rendering would have been posted under an
// application/xml header.
func wellFormedXML(body string) error {
	dec := xml.NewDecoder(strings.NewReader(body))
	depth := 0
	roots := 0

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			// Text outside the root is not part of any element. Whitespace is
			// allowed there; anything else means the document is prose with a
			// tag in it rather than a document.
			if depth == 0 && strings.TrimSpace(string(t)) != "" {
				return fmt.Errorf("text outside the root element")
			}
		}
	}

	switch {
	case roots == 0:
		return fmt.Errorf("no element found")
	case roots > 1:
		return fmt.Errorf("%d root elements; XML allows one", roots)
	case depth != 0:
		return fmt.Errorf("an element is not closed")
	}
	return nil
}

// PreviewBodyFormat names the format the editor is showing, for its label.
//
// Envelope mode is reported as JSON whatever BodyFormat says, because that is
// what it sends: the format setting only governs the template mode, and telling
// the operator "xml" over a body that is plainly our JSON object would be a
// second bug of the same kind as the one this replaced.
func PreviewBodyFormat(cfg WebhookConfig) string {
	if !strings.EqualFold(strings.TrimSpace(cfg.PayloadMode), PayloadTemplate) {
		return BodyJSON
	}
	return cfg.bodyFormat()
}

// ValidatePayloadTemplate checks a webhook whose template IS its payload.
//
// Rendered against a sample event, because the shape can only be wrong once
// values are in it: a template that looks like JSON with the placeholders still
// in place can stop being JSON the moment one of them expands.
func ValidatePayloadTemplate(cfg SinkConfig) error {
	if cfg.Kind != SinkWebhook {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(cfg.Webhook.PayloadMode), PayloadTemplate) {
		return nil
	}
	// An empty template is fine in JSON: it falls back to DefaultJSONPayload, so
	// that mode always produces valid JSON. In XML it is not, and the check
	// below says so.
	// System events are routable like any other, and they are the ones with the
	// most fields EMPTY: a dead letter carries no source, no session and no
	// value. A template naming those saved cleanly and then produced invalid
	// JSON the first time a delivery failed — which is exactly when the
	// operator needs it to work.
	for _, kind := range []string{
		events.CategoryThreshold, events.CategoryTrap,
		events.CategoryReachability, events.CategorySystem, KindDigest,
	} {
		_, body := RenderFor(cfg, SampleEvent(kind))
		if err := cfg.Webhook.wellFormed(strings.TrimSpace(body)); err != nil {
			return fmt.Errorf("%w — once a %s event is rendered into it", err, kind)
		}
	}
	return nil
}
