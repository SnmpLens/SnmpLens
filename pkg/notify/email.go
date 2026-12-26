package notify

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
)

// Body formats for an email sink.
const (
	EmailFormatText = "text"
	EmailFormatHTML = "html"
)

// EmailConfig describes an SMTP destination.
type EmailConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	// Password is json:"-" ON PURPOSE. SaveSink marshals the whole SinkConfig
	// into the notify_sinks row, so any serialisable field lands in
	// monitoring.db in the clear. The credential travels in SinkConfig.Secret
	// (write-only) and is stored by pkg/secrets instead.
	Password string   `json:"-"`
	From     string   `json:"from"`
	To       []string `json:"to"`
	// Encryption: "starttls" (587, the usual), "tls" (465, implicit) or "none".
	Encryption string `json:"encryption"`
	// Format is "text" (the default) or "html".
	//
	// One part, not multipart/alternative. A text alternative would have to be
	// DERIVED from the operator's markup, and every way of doing that guesses:
	// strip the tags and a table becomes a run-on sentence. The body is whatever
	// they wrote, declared as what it is.
	//
	// Switching this changes how substituted values are escaped, not only the
	// header — see App.renderForSink. A summary arriving from the network with a
	// "<" in it would otherwise end the paragraph and take the rest of the mail
	// with it.
	Format string `json:"format,omitempty"`
	// AuthMethod: "plain", "login" (on-prem Exchange) or "none".
	AuthMethod string `json:"authMethod"`
	// CACert is a PEM bundle trusting a private CA, which is what an internal
	// relay actually needs. Without it the only way to reach such a relay was
	// to disable verification altogether — the insecure setting, for a
	// situation that has a secure answer.
	CACert string `json:"caCert,omitempty"`
	// ServerName overrides the name checked against the certificate, for a
	// relay reached by IP or through a load balancer.
	ServerName         string `json:"serverName,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify"`
	Timeout            int    `json:"timeout"` // seconds; 0 means 20
}

// tlsConfig builds the client TLS settings for the relay.
func (cfg EmailConfig) tlsConfig() (*tls.Config, error) {
	serverName := strings.TrimSpace(cfg.ServerName)
	if serverName == "" {
		serverName = cfg.Host
	}
	out := &tls.Config{
		ServerName:         serverName,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify, // #nosec G402 -- opt-in and named for what it does
	}
	if ca := strings.TrimSpace(cfg.CACert); ca != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ca)) {
			return nil, fmt.Errorf("the CA certificate is not valid PEM")
		}
		out.RootCAs = pool
	}
	return out, nil
}

// loginAuth implements the non-standard but widely required AUTH LOGIN, which
// stdlib net/smtp does not provide and which on-prem Exchange commonly demands.
type loginAuth struct {
	username, password string
	host               string
	tlsOK              bool
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	// Never hand credentials to an unauthenticated or plaintext server.
	if !server.TLS && !a.tlsOK {
		return "", nil, errors.New("refusing to send AUTH LOGIN credentials over an unencrypted connection")
	}
	if server.Name != a.host {
		return "", nil, errors.New("smtp: server name does not match the configured host")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(fromServer))) {
	case "username:":
		return []byte(a.username), nil
	case "password:":
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("smtp: unexpected AUTH LOGIN challenge %q", fromServer)
	}
}

// EmailSink delivers by SMTP.
//
// It deliberately dials with an explicit timeout and sets deadlines on the
// connection before handing it to net/smtp: the stdlib client has no context
// support, so a relay that accepts a connection and then goes silent would
// otherwise block the dispatcher goroutine for as long as the OS allows.
type EmailSink struct {
	Config EmailConfig
}

// Send delivers one message.
//
// Every error leaves through scrubSecret: the password is in the AUTH
// exchange, an SMTP server chooses its own error text, and whatever it says
// is stored in notify_outbox.last_error where it outlives the request. The
// webhook sink has scrubbed for that reason since it was written; this one
// did not, which is the same exposure with none of the protection.
func (m EmailSink) Send(e events.Event, subject, body string) (err error) {
	defer func() { err = scrubSecret(err, m.Config.Password) }()

	cfg := m.Config
	if cfg.Host == "" || cfg.From == "" || len(cfg.To) == 0 {
		return fmt.Errorf("email sink is incomplete (host, from and at least one recipient are required)")
	}
	port := cfg.Port
	if port == 0 {
		port = 587
	}
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}

	addr := net.JoinHostPort(cfg.Host, fmt.Sprint(port))
	encryption := strings.ToLower(strings.TrimSpace(cfg.Encryption))

	tlsConfig, err := cfg.tlsConfig()
	if err != nil {
		return err
	}

	var conn net.Conn
	dialer := &net.Dialer{Timeout: timeout}
	if encryption == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}
	defer conn.Close()
	// The deadline that net/smtp cannot give us.
	deadline := time.Now().Add(timeout)
	conn.SetDeadline(deadline)

	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer client.Close()

	usingTLS := encryption == "tls"
	if encryption == "starttls" || encryption == "" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return fmt.Errorf("starttls: %w", err)
			}
			usingTLS = true
		} else if encryption == "starttls" {
			return fmt.Errorf("server does not offer STARTTLS")
		}
	}

	switch strings.ToLower(strings.TrimSpace(cfg.AuthMethod)) {
	case "", "plain":
		if cfg.Username != "" {
			auth := smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
			if err := client.Auth(auth); err != nil {
				return fmt.Errorf("smtp auth: %w", err)
			}
		}
	case "login":
		auth := &loginAuth{username: cfg.Username, password: cfg.Password, host: cfg.Host, tlsOK: usingTLS}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth (login): %w", err)
		}
	case "none":
		// no authentication
	default:
		return fmt.Errorf("unknown SMTP auth method %q", cfg.AuthMethod)
	}

	if err := client.Mail(cfg.From); err != nil {
		return fmt.Errorf("MAIL FROM: %w", err)
	}
	// A refused recipient loses that recipient, not the alert.
	//
	// This used to return on the first refusal, so a `To:` list of the on-call
	// team plus one colleague who has left delivered to NOBODY — and 550 is
	// permanent, so it was dead-lettered without a single retry. The one dead
	// mailbox that a mail admin will get round to is exactly the kind of thing
	// that is still there at 03:00.
	var accepted int
	var refused error
	for _, to := range cfg.To {
		to = strings.TrimSpace(to)
		if err := client.Rcpt(to); err != nil {
			if refused == nil {
				refused = fmt.Errorf("RCPT TO %s: %w", to, err)
			}
			logs.Warnf("notify: %s refused %s: %v", cfg.Host, to, err)
			continue
		}
		accepted++
	}
	if accepted == 0 {
		// Nobody is left to deliver to. Reporting success would hide a mail
		// path that is entirely dead.
		if refused != nil {
			return refused
		}
		return fmt.Errorf("no recipients")
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if _, err := w.Write([]byte(buildMessage(cfg, e, subject, body))); err != nil {
		w.Close()
		return fmt.Errorf("write message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("close message: %w", err)
	}

	// Past this point the relay OWNS the message: w.Close is what reads the 250
	// after the terminating dot. A QUIT that then fails — the relay closing the
	// socket instead of answering, a 500, or simply the last of the connection
	// deadline being spent on a slow DATA acknowledgement — used to be returned
	// as a Send failure, and the retry delivered a SECOND copy of the alert.
	if err := client.Quit(); err != nil {
		logs.Warnf("notify: %s accepted the message but QUIT failed: %v", cfg.Host, err)
	}
	return nil
}

// buildMessage renders the RFC5322 message. The subject is MIME-encoded so a
// non-ASCII summary does not arrive as mojibake.
// foldAddressList writes a recipient list as one header field, wrapped.
//
// RFC 5322 2.1.1 caps a line at 998 octets and a large on-call rota went out
// as one line well past it — some relays reject the message, others fold it
// themselves wherever they like. Folding is a CRLF followed by whitespace, so
// the field still parses as one value.
//
// headerValue runs on each address, not on the joined string: it is what stops
// a CR or LF in an address starting a header of its own, and the fold we add
// here must be the only line break in the field.
func foldAddressList(to []string) string {
	// 78 is the RFC 5322 SHOULD; 998 is the MUST. Folding at the softer limit
	// keeps the header readable and leaves no address near the hard one.
	const softLimit = 78

	var b strings.Builder
	line := len("To: ")
	for i, addr := range to {
		addr = headerValue(strings.TrimSpace(addr))
		if addr == "" {
			continue
		}
		if i > 0 {
			b.WriteString(",")
			line++
			if line+1+len(addr) > softLimit {
				b.WriteString("\r\n" + " ")
				line = 1
			} else {
				b.WriteString(" ")
				line++
			}
		}
		b.WriteString(addr)
		line += len(addr)
	}
	return b.String()
}

func buildMessage(cfg EmailConfig, e events.Event, subject, body string) string {
	if subject == "" {
		subject = "[SnmpLens] " + e.Summary
	}
	if body == "" {
		body = e.Summary
	}

	var b strings.Builder
	b.WriteString("From: " + headerValue(cfg.From) + "\r\n")
	b.WriteString("To: " + foldAddressList(cfg.To) + "\r\n")
	// QEncoding encodes every byte below 0x20, so a CR or LF in the subject
	// becomes =0D=0A rather than starting a new header. That is what stops an
	// event summary from injecting a Bcc, so it is pinned by a test: the
	// safety of this line lives in the standard library, not here.
	b.WriteString("Subject: " + capEncodedSubject(subject) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: " + contentType(cfg) + "; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	// A stable id so a mail client threads retries instead of showing copies.
	if e.ID != "" {
		b.WriteString("Message-ID: <" + headerValue(e.ID) + "@snmplens>\r\n")
		b.WriteString("X-SnmpLens-Event-Id: " + headerValue(e.ID) + "\r\n")
	}
	if e.Test {
		b.WriteString("X-SnmpLens-Test: 1\r\n")
	}
	// What ties an alert to its end, and to what repeats it, ties the messages:
	// a client shows those that name one ancestor as one conversation, whether
	// it has the ancestor or not.
	if e.CorrID != "" {
		thread := "<" + headerValue(e.CorrID) + "@snmplens>"
		b.WriteString("In-Reply-To: " + thread + "\r\n")
		b.WriteString("References: " + thread + "\r\n")
	}
	b.WriteString("\r\n")
	b.WriteString(normaliseLines(body))
	b.WriteString("\r\n")
	return b.String()
}

// contentType is the MIME type the body is declared as. Anything unrecognised
// falls back to text/plain: a mail declared text/html whose body is prose
// renders as one unbroken paragraph, which is a worse failure than the reverse.
func contentType(cfg EmailConfig) string {
	if strings.EqualFold(strings.TrimSpace(cfg.Format), EmailFormatHTML) {
		return "text/html"
	}
	return "text/plain"
}

// PreviewMessage renders the message exactly as Send would put it on the wire,
// headers and all.
//
// Exported for the settings preview, which used to show the rendered subject and
// body as two pieces of text — which is not what an email IS. An operator
// configuring the From address, the recipient list and now the body format had
// no way to see any of them until something arrived in a mailbox.
func PreviewMessage(cfg EmailConfig, e events.Event, subject, body string) string {
	return buildMessage(cfg, e, subject, body)
}

// maxSubjectOctets leaves headroom under the RFC5322 998-octet line limit,
// after "Subject: " and the trailing CRLF.
const maxSubjectOctets = 900

// capEncodedSubject MIME-encodes the subject and keeps it to one legal line.
//
// The cap is measured on the ENCODED form because that is what goes on the
// wire, and the two lengths are not proportional: Q-encoding expands non-ASCII
// text by up to three times. It matters too that Go joins its encoded-words
// with a plain space and never a CRLF, so an over-long subject becomes one very
// long line rather than a folded one, and nothing downstream would bring it
// back under the limit.
// capEncodedSubject keeps the subject inside maxSubjectOctets once encoded,
// leaving as much of it as fits.
//
// The old loop cut `over / 4` runes at a time with no overshoot check and
// stopped the moment the result fitted, so one oversized cut was never walked
// back. Measured on delivered mail (accented characters in, runes out):
// 100->118, 150->113, 200->72, 250->31, 300->1, 400->1, 2000->1. From 300
// characters up the operator received a bare ellipsis — 21 octets where 900
// were available — for any summary carrying UTF-8: a device sysDescr, a
// hostname, a translated subject template.
//
// A binary search over the rune count has no overshoot to walk back: encoding
// is monotonic in the number of runes kept, so the largest prefix that fits is
// the answer.
func capEncodedSubject(subject string) string {
	encoded := mime.QEncoding.Encode("utf-8", subject)
	if len(encoded) <= maxSubjectOctets {
		return encoded
	}

	runes := []rune(subject)
	fits := func(n int) (string, bool) {
		enc := mime.QEncoding.Encode("utf-8", string(runes[:n])+"…")
		return enc, len(enc) <= maxSubjectOctets
	}

	lo, hi := 0, len(runes)
	best, _ := fits(0)
	for lo <= hi {
		mid := (lo + hi) / 2
		enc, ok := fits(mid)
		if ok {
			best = enc
			lo = mid + 1
			continue
		}
		hi = mid - 1
	}
	return best
}

// headerValue strips CR and LF from a header value.
//
// The subject goes through MIME encoding, which handles this, but these fields
// do not: a sender address pasted with a stray newline would end the header and
// let whatever followed be read as one of its own.
func headerValue(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

// dotStuff prepares the body for the DATA phase.
//
// Two things have to be right, and only one of them used to be. First the body
// must use CRLF: Render emits bare LFs, so the previous rule — replacing the
// exact sequence "\r\n.\r\n" — never matched anything it produced. Second,
// RFC5321 section 4.5.2 requires an extra dot on EVERY line starting with one,
// not only on a line that is nothing but a dot.
//
// This matters because event text is not all ours. A trap arrives from the
// network unauthenticated, and its trap OID value reaches the rendered body; a
// line beginning with a dot in it would end DATA early, truncating the alert
// and handing the remainder to the relay as SMTP commands — through a
// connection this application has already authenticated.
// normaliseLines puts the body on CRLF without doubling the ones already there.
//
// It used to dot-stuff as well, and that was one escaping too many: net/smtp
// already does it. client.Data() returns a dataCloser wrapping textproto's
// DotWriter, which escapes a leading dot and converts a lone LF to CRLF — so a
// body line reading "." went on the wire as "..." and the receiver, removing
// one dot per RFC 5321 4.5.2, left ".." in the mailbox. Templated bodies and
// trap-derived text were altered in delivery.
//
// The safety property is unchanged: DotWriter alone is what stops a lone dot
// truncating the message, and injection_test.go pins that.
func normaliseLines(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	return strings.ReplaceAll(body, "\n", "\r\n")
}

// Describe names the destination for the delivery log.
func (m EmailSink) Describe() string {
	return "email " + m.Config.Host + " -> " + strings.Join(m.Config.To, ",")
}
