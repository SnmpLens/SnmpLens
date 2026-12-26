// Package directory asks a company's directory who somebody is: Active Directory, or another
// one that speaks LDAP (design/server.md, "A directory"). It finds a person by the name they
// come in by, asks whether a password is theirs, and says which groups they are in, whatever
// group is in which. It writes nothing there, and keeps nothing.
package directory

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-ldap/ldap/v3"
	"golang.org/x/text/unicode/norm"

	"SnmpLens/pkg/netaddr"
)

// Kind is what a directory is: what a person and a group are called in it follows.
type Kind string

const (
	ActiveDirectory Kind = "ad"
	Other           Kind = "ldap"
)

// Config is where a directory is, and how one finds somebody in it.
type Config struct {
	// Addresses are its servers, HOST or HOST:PORT, the first that answers being asked.
	Addresses []string `json:"addresses"`
	// StartTLS asks for TLS on the port of what is said in clear, before anything is said. TLS
	// from the first byte otherwise: one or the other, always.
	StartTLS bool `json:"startTls,omitempty"`
	// Authorities are the certificates that its own is signed by, in PEM, "" for those that
	// this computer trusts.
	Authorities string `json:"authorities,omitempty"`
	// Reader is the account that reads it.
	Reader string `json:"reader"`

	// Kind and Base, where its people are, are what it says of itself (Session.Root) unless
	// somebody said otherwise.
	Kind Kind   `json:"kind,omitempty"`
	Base string `json:"base,omitempty"`
	// Login is the attribute that people come in by, "" for the usual one.
	Login string `json:"login,omitempty"`
	// Only is a filter whoever comes in has to match, "" for none.
	Only string `json:"only,omitempty"`
}

const (
	maxAddresses = 10
	maxText      = 1000
)

// Check says what is wrong with it, before anything is asked.
func (c Config) Check() error {
	if len(c.Addresses) == 0 || len(c.Addresses) > maxAddresses {
		return fmt.Errorf("a directory has between one and %d addresses", maxAddresses)
	}
	for _, a := range c.Addresses {
		host, _, err := c.at(a)
		if err != nil {
			return err
		}
		if err := netaddr.ValidTarget(host); err != nil {
			return fmt.Errorf("%q is no address of a directory, which is HOST or HOST:PORT: %w", a, err)
		}
	}
	for what, s := range map[string]string{"the account that reads it": c.Reader, "where its people are": c.Base, "the name people come in by": c.Login, "who may come in": c.Only} {
		if len(s) > maxText {
			return fmt.Errorf("%s: too long", what)
		}
	}
	if c.Kind != "" && c.Kind != ActiveDirectory && c.Kind != Other {
		return fmt.Errorf("%q is no kind of directory: %q or %q", c.Kind, ActiveDirectory, Other)
	}
	if c.Base != "" {
		if _, err := ldap.ParseDN(c.Base); err != nil {
			return fmt.Errorf("%q names no place in a directory, as DC=corp,DC=example does: %w", c.Base, err)
		}
	}
	if c.Login != "" && !isAttribute(c.Login) {
		return fmt.Errorf("%q is no attribute", c.Login)
	}
	if c.Only != "" {
		if _, err := ldap.CompileFilter(c.Only); err != nil {
			return fmt.Errorf("%q is no filter, as (department=Network) is one: %w", c.Only, err)
		}
	}
	_, err := c.authorities()
	return err
}

func isAttribute(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
}

// Way is where the password of the reader goes: which servers, how they are known, and whose it
// is. One that was given for a way is not to go another.
func (c Config) Way() string {
	raw, _ := json.Marshal([]any{c.Addresses, c.StartTLS, c.Authorities, c.Reader}) // which has no error
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// at is the host of an address, and the address with its port.
func (c Config) at(address string) (host, at string, err error) {
	port := "636"
	if c.StartTLS {
		port = "389"
	}
	address = strings.TrimSpace(address)
	host = strings.Trim(address, "[]")
	if h, p, err := net.SplitHostPort(address); err == nil {
		host, port = h, p
	} else if strings.Count(address, ":") == 1 {
		return "", "", fmt.Errorf("%q is no address of a directory: HOST, or HOST:PORT", address)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", "", fmt.Errorf("%q is no address of a directory: HOST, or HOST:PORT", address)
	}
	return host, net.JoinHostPort(host, port), nil
}

func (c Config) authorities() (*x509.CertPool, error) {
	if strings.TrimSpace(c.Authorities) == "" {
		return nil, nil
	}
	pool := x509.NewCertPool()
	if len(c.Authorities) > 1<<20 || !pool.AppendCertsFromPEM([]byte(c.Authorities)) {
		return nil, errors.New("this is no certificate: one begins with -----BEGIN CERTIFICATE-----")
	}
	return pool, nil
}

// accountName is what an Active Directory calls the name of an account.
const accountName = "sAMAccountName"

// login is the attribute people come in by.
func (c Config) login() string {
	switch {
	case c.Login != "":
		return c.Login
	case c.Kind == ActiveDirectory:
		return accountName
	}
	return "uid"
}

// NameOf is what somebody typed as the name they come in by, as an account of theirs is
// called: CORP\jane and jane@corp.example are jane. It is "" for what is no name.
func (c Config) NameOf(typed string) string {
	name := plain(typed)
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "" // some directories read a name as far as the first of these
	}
	if i := strings.IndexByte(name, '\\'); i >= 0 {
		name = name[i+1:]
	}
	if strings.EqualFold(c.login(), accountName) {
		if i := strings.LastIndexByte(name, '@'); i > 0 && name[i+1:] == c.domain() {
			name = name[:i]
		}
	}
	return name
}

// domain is the name of an Active Directory's, from where its people are.
func (c Config) domain() string {
	dn, err := ldap.ParseDN(c.Base)
	if err != nil {
		return ""
	}
	var parts []string
	for _, r := range dn.RDNs {
		for _, a := range r.Attributes {
			if strings.EqualFold(a.Type, "DC") {
				parts = append(parts, a.Value)
			}
		}
	}
	return plain(strings.Join(parts, "."))
}

func plain(s string) string { return strings.ToLower(norm.NFC.String(strings.TrimSpace(s))) }
