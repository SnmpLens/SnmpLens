package syslog

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// The ways to a collector.
const (
	UDP = "udp"
	TCP = "tcp"
	// TLS is RFC 5425: the only one of the three that protects a line on its way. The others
	// send names, addresses and values in clear across whatever is between here and there.
	TLS = "tls"
)

// ports are those of each way when none is said: IANA's for TLS, and for the others the one
// collectors listen on.
var ports = map[string]string{UDP: "514", TCP: "514", TLS: "6514"}

// Collector is where lines go.
type Collector struct {
	Protocol string
	// Address is its host, with a port or the usual one.
	Address string
	// Authorities are the certificates, in PEM, that its own is signed by, "" for those this
	// computer trusts, and Name the one its certificate is for when it is not that of Address.
	Authorities, Name string
	// Certificate and Key are those this side shows, in PEM, "" for none.
	Certificate, Key string
	// Unchecked takes any certificate.
	Unchecked bool
}

// Parse reads the address of a collector, as tls://logs.example.com:6514 is one.
func Parse(address string) (Collector, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || ports[u.Scheme] == "" || u.Hostname() == "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.User != nil {
		return Collector{}, fmt.Errorf("%q is no address of a syslog collector, as tls://logs.example.com:6514, tcp://logs.example.com:514 and udp://logs.example.com:514 are", address)
	}
	return Collector{Protocol: u.Scheme, Address: u.Host}, nil
}

// String is what Parse reads.
func (c Collector) String() string { return c.Protocol + "://" + c.At() }

// At is its address with a port, so that "logs.example.com" is one.
func (c Collector) At() string {
	address := strings.TrimSpace(c.Address)
	if address == "" {
		return address
	}
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address
	}
	// An IPv6 literal without its brackets is the one case SplitHostPort refuses that adding a
	// port would not mend.
	if strings.Count(address, ":") > 1 && !strings.HasPrefix(address, "[") {
		return "[" + address + "]:" + ports[c.Protocol]
	}
	return net.JoinHostPort(strings.Trim(address, "[]"), ports[c.Protocol])
}

// TLS is how its certificate is looked at.
//
// The defaults are the strict ones: the authorities this computer trusts, TLS 1.2 or better,
// and the name of the certificate checked against the host that is dialled. All that loosens
// them is asked for by a name that says what it does: a collector reached over TLS that takes
// any certificate has the look of a protected line and none of the substance.
func (c Collector) TLS() (*tls.Config, error) {
	name := strings.TrimSpace(c.Name)
	if name == "" {
		// The name alone, and not host:port.
		host, _, err := net.SplitHostPort(c.Address)
		if err != nil {
			host = c.Address
		}
		name = strings.Trim(host, "[]")
	}
	out := &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12,
		InsecureSkipVerify: c.Unchecked, // #nosec G402 -- asked for, named, and documented
	}
	// A private authority is the normal case for a collector of a company's own, and asks for
	// nothing to be installed on the computer.
	if ca := strings.TrimSpace(c.Authorities); ca != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ca)) {
			return nil, errors.New("the CA certificate is not valid PEM")
		}
		out.RootCAs = pool
	}
	cert, key := strings.TrimSpace(c.Certificate), strings.TrimSpace(c.Key)
	switch {
	case cert != "" && key != "":
		pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
		if err != nil {
			return nil, fmt.Errorf("client certificate and key do not form a valid pair: %w", err)
		}
		out.Certificates = []tls.Certificate{pair}
	case cert != "":
		return nil, errors.New("a client certificate was configured but its private key is missing")
	case key != "":
		return nil, errors.New("a client private key was configured but its certificate is missing")
	}
	return out, nil
}

// Dial opens the way to it, the handshake within the same timeout: one that takes the
// connection and never ends the handshake would otherwise hold whoever waits for it.
func (c Collector) Dial(timeout time.Duration) (net.Conn, error) {
	at := c.At()
	if c.Protocol != TLS {
		return net.DialTimeout(c.Protocol, at, timeout) // whose error says where
	}
	config, err := c.TLS()
	if err != nil {
		return nil, fmt.Errorf("syslog TLS configuration: %w", err)
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: timeout}, "tcp", at, config)
	var unreached *net.OpError
	if errors.As(err, &unreached) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("dial tls %s: %w", at, err)
	}
	return conn, nil
}
