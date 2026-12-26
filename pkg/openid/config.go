// Package openid asks an OpenID Connect provider who somebody is, by their browser: Microsoft
// Entra ID, Google, a Keycloak (design/server.md, "OpenID Connect"). The server draws what is
// asked and looks at what is signed (Provider); the window only opens an address and hears what
// comes back to this computer (Listen), and no token ever reaches it.
package openid

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"SnmpLens/pkg/authority"
)

// Config is where a provider is, and what it knows this server by.
type Config struct {
	// Issuer is its address, as it gives it of itself.
	Issuer string `json:"issuer,omitempty"`
	// Client is what it knows this server by.
	Client string `json:"client,omitempty"`
	// Scopes are what is asked of it, none for those it is usually asked.
	Scopes []string `json:"scopes,omitempty"`
	// Login is the claim people are called by here, "" for the usual ones.
	Login string `json:"login,omitempty"`
	// Authorities are the certificates that its own is signed by, in PEM, "" for those that
	// this computer trusts.
	Authorities string `json:"authorities,omitempty"`
}

const maxText = 1000

// Check says what is wrong with it, before anything is asked.
func (c Config) Check() error {
	u, err := url.Parse(c.Issuer)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || len(c.Issuer) > maxText {
		return fmt.Errorf("%q is no address of a provider, as https://sso.example.com/realms/corp is one", c.Issuer)
	}
	if c.Client == "" || len(c.Client) > maxText || strings.TrimSpace(c.Client) != c.Client {
		return fmt.Errorf("%q is not what a provider knows an application by", c.Client)
	}
	if len(c.Login) > maxText || len(c.Scopes) > 50 {
		return fmt.Errorf("the claims or the scopes are too many, or too long")
	}
	for _, s := range c.Scopes {
		// RFC 6749, 3.3.
		if s == "" || len(s) > 200 || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' || r == '"' || r == '\\' }) {
			return fmt.Errorf("%q is no scope", s)
		}
	}
	_, err = authority.Pool(c.Authorities)
	return err
}

// Way is where the secret of the application goes, and whose it is. One that was given for a
// way is not to go another.
func (c Config) Way() string {
	raw, _ := json.Marshal([]string{c.Issuer, c.Client, c.Authorities}) // which has no error
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// google does some things its own way.
const google = "https://accounts.google.com"

// anybodys are the providers where whoever wants an account makes one: Google, what Microsoft
// has for people who are of no company, and GitLab.
var anybodys = []string{google, "https://login.microsoftonline.com/9188040d-6c67-4c5b-b112-36a304b66dad/v2.0", "https://gitlab.com", "https://appleid.apple.com"}

// Anybodys says that it is one of those.
func (c Config) Anybodys() bool { return slices.Contains(anybodys, c.Issuer) }

// scopes are those it is asked.
func (c Config) scopes(supported []string) []string {
	if len(c.Scopes) > 0 {
		if slices.Contains(c.Scopes, "openid") {
			return c.Scopes
		}
		return append([]string{"openid"}, c.Scopes...)
	}
	list := []string{"openid", "profile", "email"}
	if slices.Contains(supported, offline) {
		list = append(list, offline)
	}
	return list
}

// offline has it give what somebody's sign-in is renewed by.
const offline = "offline_access"
