package notify

import (
	"strings"

	"SnmpLens/pkg/syslog"
)

// Syslog transports.
const (
	SyslogUDP = syslog.UDP
	SyslogTCP = syslog.TCP
	SyslogTLS = syslog.TLS
)

// normaliseProtocol maps whatever was stored onto the three we support.
func normaliseProtocol(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case SyslogTLS, "ssl", "syslog-tls":
		return SyslogTLS
	case SyslogTCP:
		return SyslogTCP
	default:
		return SyslogUDP
	}
}

// collector is where a syslog sink sends, with the private key that is kept apart from it.
func (cfg SyslogConfig) collector(clientKeyPEM string) syslog.Collector {
	return syslog.Collector{Protocol: normaliseProtocol(cfg.Protocol), Address: cfg.Address, Authorities: cfg.CACert, Name: cfg.ServerName,
		Certificate: cfg.ClientCert, Key: clientKeyPEM, Unchecked: cfg.InsecureSkipVerify}
}

// ValidateTLSMaterial checks a syslog sink's certificates and key without
// dialling anything.
//
// NotifySaveSink gates the message template and the webhook payload precisely
// so a broken sink is not discovered at 03:00 — and never checked any of this.
// Measured, all four surface only at send: a client certificate whose key does
// not match gives "tls: private key does not match public key"; a stored secret
// that is not PEM gives "failed to find any PEM data in key input"; a cleared
// certificate with the key still in pkg/secrets gives "a client private key was
// configured but its certificate is missing"; a malformed CA bundle gives "the
// CA certificate is not valid PEM". Permanent() is false for every one, so each
// routed event retried six times and dead-lettered.
func ValidateTLSMaterial(cfg SyslogConfig, clientKeyPEM string) error {
	if !strings.EqualFold(strings.TrimSpace(cfg.Protocol), "tls") {
		return nil
	}
	_, err := cfg.collector(clientKeyPEM).TLS()
	return err
}
