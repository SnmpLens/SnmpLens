package notify

import (
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/syslog"
)

// SyslogConfig describes one syslog destination.
type SyslogConfig struct {
	Address  string `json:"address"`  // host:port; the port may be omitted for TLS
	Protocol string `json:"protocol"` // "udp", "tcp" or "tls" (RFC5425)
	Facility int    `json:"facility"` // 0-23; 16 (local0) is the usual choice
	Hostname string `json:"hostname"` // ours; empty means ask the OS
	AppName  string `json:"appName"`  // defaults to SnmpLens
	Timeout  int    `json:"timeout"`  // seconds; 0 means 5
	// OmitStructuredData drops the [snmplens@0 …] element and sends NILVALUE.
	//
	// Phrased as an OMISSION rather than as "include", so the zero value keeps
	// what every existing sink already sends. Some collectors index structured
	// data and some log the whole line as text, where it is forty characters of
	// noise in front of the message — and a few older relays reject the element
	// outright. Losing it costs the per-event id a collector deduplicates
	// retries by, which is why it is off by default.
	OmitStructuredData bool `json:"omitStructuredData,omitempty"`

	// --- TLS, used when Protocol is "tls" ---

	// CACert is a PEM bundle trusting a private CA. Empty means the system
	// trust store, which is right for a publicly-signed collector.
	CACert string `json:"caCert,omitempty"`
	// ServerName overrides the name checked against the certificate, for a
	// collector reached by IP or through a load balancer.
	ServerName string `json:"serverName,omitempty"`
	// InsecureSkipVerify disables certificate verification entirely. It is
	// offered because a lab collector with a self-signed certificate is a real
	// situation, and named so nobody can enable it by accident.
	InsecureSkipVerify bool `json:"insecureSkipVerify,omitempty"`
	// ClientCert is the PEM certificate for mutual TLS. It is public and lives
	// with the config; its private key is a credential and travels through
	// SinkConfig.Secret into pkg/secrets, hence json:"-" below.
	ClientCert string `json:"clientCert,omitempty"`
	// ClientKey is the PEM private key, supplied at Build time from secure
	// storage and never serialised. See EmailConfig.Password for the reasoning.
	ClientKey string `json:"-"`
}

// FormatRFC5424 renders one event as a syslog line.
//
// <PRI>1 TIMESTAMP HOSTNAME APP-NAME PROCID MSGID STRUCTURED-DATA MSG
//
// MSGID carries the event kind and the structured data carries the event UUID,
// so a collector can deduplicate across retries: delivery is at-least-once.
func FormatRFC5424(cfg SyslogConfig, e events.Event, message string) string {
	facility := cfg.Facility
	if facility < 0 || facility > 23 {
		facility = 16 // local0
	}
	severity := events.ParseSeverity(e.Severity).Syslog()

	hostname := cfg.Hostname
	if hostname == "" {
		hostname, _ = osHostname()
	}
	appName := cfg.AppName
	if appName == "" {
		appName = "SnmpLens"
	}

	// RFC5424 wants its own timestamp shape; fall back to now if the event's is
	// unparseable, because a malformed header would break the whole line.
	stamp := time.Now().UTC()
	if parsed, err := time.Parse(time.RFC3339, e.Ts); err == nil {
		stamp = parsed.UTC()
	}

	if message == "" {
		message = e.Summary
	}
	m := syslog.Message{Facility: facility, Severity: severity, At: stamp, Host: hostname, App: appName, ID: e.Kind, Text: message}
	if !cfg.OmitStructuredData {
		m.Data = []syslog.Param{{Name: "id", Value: e.ID}, {Name: "category", Value: e.Category}, {Name: "severity", Value: e.Severity}, {Name: "state", Value: e.State}}
		if e.Source != "" {
			m.Data = append(m.Data, syslog.Param{Name: "source", Value: e.Source})
		}
		if e.OID != "" {
			m.Data = append(m.Data, syslog.Param{Name: "oid", Value: e.OID})
		}
		if e.Test {
			m.Data = append(m.Data, syslog.Param{Name: "test", Value: "1"})
		}
	}
	return m.String()
}

// SyslogSink delivers to a syslog collector.
type SyslogSink struct {
	Config SyslogConfig
}

// Send writes one message. A new connection per message keeps the sink
// stateless: a desktop app can be suspended, moved between networks or offline
// for hours, and a long-lived socket would simply be dead by then.
func (s SyslogSink) Send(e events.Event, subject, body string) error {
	timeout := time.Duration(s.Config.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	conn, err := s.Config.collector(s.Config.ClientKey).Dial(timeout)
	if err != nil {
		return err
	}
	defer conn.Close()

	conn.SetWriteDeadline(time.Now().Add(timeout))
	line := FormatRFC5424(s.Config, e, body)
	if normaliseProtocol(s.Config.Protocol) != SyslogUDP {
		line = syslog.Framed(line)
	}
	_, err = conn.Write([]byte(line))
	return err
}

// Describe names the destination for the delivery log.
func (s SyslogSink) Describe() string {
	return "syslog " + normaliseProtocol(s.Config.Protocol) + "://" + s.Config.Address
}
