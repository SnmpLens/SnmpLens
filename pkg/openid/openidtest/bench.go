// Package openidtest gives a test an OpenID Connect provider, and somebody at a browser who
// signs in to it: one in memory, and the Keycloak that run.sh starts when
// SNMPLENS_TEST_PROVIDER names what it wrote. The same people are in each, so the same tests
// are run on both (Each).
package openidtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/openid"
)

// Who is in each of them. Everybody has Right for a password.
const (
	Right = "Correct-horse-9"

	Jane    = "jdoe" // in net-admins
	Bob     = "bob"  // in net-operators and net-readers
	Zoe     = "zoe"  // Zoé Müller, in net-readers
	NoGroup = "nogroup"
	Gone    = "gone" // in net-readers, and switched off

	Admins    = "net-admins"
	Operators = "net-operators"
	Readers   = "net-readers"

	client = "snmplens"
	secret = "client-secret-of-the-tests"
	// open is the same application without a secret, as one of a computer is.
	open = "snmplens-open"
)

type somebody struct {
	Name, First, Last, Mail string
	Checked, Closed         bool
	Groups                  []string
}

var everybody = []somebody{
	{Name: Jane, First: "Jane", Last: "Doe", Mail: "jane.doe@example.com", Checked: true, Groups: []string{Admins}},
	{Name: Bob, First: "Bob", Last: "Martin", Mail: "bob@example.com", Checked: true, Groups: []string{Operators, Readers}},
	{Name: Zoe, First: "Zoé", Last: "Müller", Mail: "zoe@example.com", Checked: true, Groups: []string{Readers}},
	{Name: NoGroup, First: "Nobody", Last: "There", Mail: "nogroup@example.com"},
	{Name: Gone, First: "Gone", Last: "Away", Mail: "gone@example.com", Checked: true, Closed: true, Groups: []string{Readers}},
}

// Bench is a provider a test is given.
type Bench struct {
	openid.Config
	Secret string
	// Server is the one in memory, nil for one that runs.
	Server *Server
	kc     *keycloak
}

// Open is what it knows the same application by without a secret.
func (b *Bench) Open() openid.Config {
	c := b.Config
	c.Client = open
	return c
}

// Provider is it, to be asked for the groups people are in.
func (b *Bench) Provider() *openid.Provider {
	return &openid.Provider{Config: b.Config, Secret: b.Secret, Wants: []string{"groups"}}
}

// New is the one in memory.
func New(t testing.TB) *Bench {
	s := newServer(t)
	return &Bench{Config: openid.Config{Issuer: s.http.URL, Client: client, Authorities: s.authority()}, Secret: secret, Server: s}
}

// Each runs a test on the one in memory, and on the one that runs.
func Each(t *testing.T, test func(t *testing.T, b *Bench)) {
	t.Run("in memory", func(t *testing.T) { test(t, New(t)) })
	t.Run("a Keycloak", func(t *testing.T) {
		at := os.Getenv("SNMPLENS_TEST_PROVIDER")
		if at == "" {
			t.Skip("SNMPLENS_TEST_PROVIDER names no provider that runs (run.sh)")
		}
		test(t, realm(t, at))
	})
}

// Put changes what is known of somebody: the groups they are in, and whether they are switched
// off.
func (b *Bench) Put(t testing.TB, name string, closed bool, groups ...string) {
	t.Helper()
	if b.kc != nil {
		b.kc.put(t, name, closed, groups)
		return
	}
	b.Server.Change(func(s *Server) { s.people[name].closed, s.people[name].groups = closed, groups })
}

// Rename has somebody be called something else.
func (b *Bench) Rename(t testing.TB, was, is string) {
	t.Helper()
	if b.kc != nil {
		b.kc.change(t, was, map[string]any{"username": is})
		return
	}
	b.Server.Change(func(s *Server) {
		s.people[is] = s.people[was]
		delete(s.people, was)
		for _, g := range s.renews {
			if g.name == was {
				g.name = is
			}
		}
	})
}

// --- Somebody at a browser ---

// Person is somebody at a browser, which stays signed in as one does.
type Person struct {
	b    *Bench
	http *http.Client
}

// Somebody is one whose browser is signed in to nothing.
func (b *Bench) Somebody(t testing.TB) *Person {
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(b.Authorities))
	jar, _ := cookiejar.New(nil)
	return &Person{b, &http.Client{Timeout: 30 * time.Second, Jar: jar, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}},
		CheckRedirect: func(r *http.Request, _ []*http.Request) error {
			if r.URL.Hostname() == "localhost" && r.URL.Scheme == "http" {
				return http.ErrUseLastResponse
			}
			return nil
		}}}
}

var form = regexp.MustCompile(`<form[^>]*action="([^"]+)"`)

// ErrStuck is a page that goes nowhere: a wrong password, an account that is switched off, or
// an address the provider does not know.
var ErrStuck = errors.New("the provider's page goes nowhere")

// Visits opens an address, signs in there as name when it asks, and gives where the browser
// was sent back to. Without a name, whoever it is signed in as goes on, or cancels.
func (p *Person) Visits(address, name string) (*url.URL, error) {
	r, err := p.http.Get(address)
	for n := 0; err == nil; n++ {
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode/100 == 3 {
			return r.Location()
		}
		m := form.FindSubmatch(body)
		if m == nil || n > 0 {
			return nil, fmt.Errorf("%w: %s", ErrStuck, r.Status)
		}
		fields := url.Values{"username": {name}, "password": {Right}}
		if name == "" {
			fields = url.Values{"cancel": {"yes"}}
		}
		to, wrong := r.Request.URL.Parse(html.UnescapeString(string(m[1])))
		if wrong != nil {
			return nil, wrong
		}
		r, err = p.http.PostForm(to.String(), fields)
	}
	return nil, err
}

// Answers has them sign in for a question as name, and come back to this computer with the
// answer.
func (p *Person) Answers(t testing.TB, question, name string) openid.Back {
	t.Helper()
	b, err := openid.Listen(question, openid.Words{Language: "en", Title: "That is all", Text: "Go back <to> SnmpLens."})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	at, err := p.Visits(b.URL, name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.Get(at.String())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if body, _ := io.ReadAll(r.Body); r.StatusCode != 200 || !strings.Contains(string(body), "Go back &lt;to&gt; SnmpLens.") {
		t.Fatalf("the browser was shown %s: %s", r.Status, body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	back, err := b.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return back
}

// --- The one that runs ---

// keycloak is a realm of its own in the one that runs, for one test.
type keycloak struct {
	at, realm, token string
	http             *http.Client
}

func realm(t testing.TB, dir string) *Bench {
	var is struct{ At, Admin, Password string }
	raw, err := os.ReadFile(filepath.Join(dir, "keycloak.json"))
	if err == nil {
		err = json.Unmarshal(raw, &is)
	}
	ca, wrong := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err = errors.Join(err, wrong); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	k := &keycloak{at: is.At, realm: "corp-" + strings.ToLower(rand.Text()[:8]),
		http: &http.Client{Timeout: time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}}
	r, err := k.http.PostForm(k.at+"/realms/master/protocol/openid-connect/token", url.Values{"grant_type": {"password"}, "client_id": {"admin-cli"}, "username": {is.Admin}, "password": {is.Password}})
	if err != nil {
		t.Fatal(err)
	}
	var token struct {
		Access string `json:"access_token"`
	}
	err = json.NewDecoder(r.Body).Decode(&token)
	r.Body.Close()
	if err != nil || token.Access == "" {
		t.Fatalf("no administrator of the Keycloak: %s, %v", r.Status, err)
	}
	k.token = token.Access

	application := func(id, secret string) map[string]any {
		return map[string]any{"clientId": id, "enabled": true, "protocol": "openid-connect", "standardFlowEnabled": true, "publicClient": secret == "", "secret": secret,
			// As it is asked of an administrator: no port, and no slash.
			"redirectUris": []string{"http://localhost"}, "attributes": map[string]string{"pkce.code.challenge.method": "S256"},
			"protocolMappers": []any{map[string]any{"name": "groups", "protocol": "openid-connect", "protocolMapper": "oidc-group-membership-mapper",
				"config": map[string]string{"claim.name": "groups", "full.path": "false", "id.token.claim": "true", "userinfo.token.claim": "true"}}}}
	}
	var people []any
	for _, p := range everybody {
		people = append(people, map[string]any{"username": p.Name, "firstName": p.First, "lastName": p.Last, "email": p.Mail, "emailVerified": p.Checked, "enabled": !p.Closed,
			"groups": p.Groups, "realmRoles": []string{"offline_access"}, "credentials": []any{map[string]any{"type": "password", "value": Right}}})
	}
	k.do(t, http.MethodPost, "", map[string]any{"realm": k.realm, "enabled": true, "sslRequired": "all", "editUsernameAllowed": true,
		"groups": []any{map[string]string{"name": Admins}, map[string]string{"name": Operators}, map[string]string{"name": Readers}},
		"users":  people, "clients": []any{application(client, secret), application(open, "")}}, nil)
	t.Cleanup(func() { k.do(t, http.MethodDelete, "/"+k.realm, nil, nil) })
	return &Bench{Config: openid.Config{Issuer: k.at + "/realms/" + k.realm, Client: client, Authorities: string(ca)}, Secret: secret, kc: k}
}

func (k *keycloak) do(t testing.TB, method, path string, send, get any) {
	t.Helper()
	var body io.Reader
	if send != nil {
		raw, _ := json.Marshal(send)
		body = bytes.NewReader(raw)
	}
	ask, err := http.NewRequest(method, k.at+"/admin/realms"+path, body)
	if err != nil {
		t.Fatal(err)
	}
	ask.Header.Set("Authorization", "Bearer "+k.token)
	ask.Header.Set("Content-Type", "application/json")
	r, err := k.http.Do(ask)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode/100 != 2 {
		said, _ := io.ReadAll(r.Body)
		t.Fatalf("%s %s: %s: %s", method, path, r.Status, said)
	}
	if get != nil {
		if err := json.NewDecoder(r.Body).Decode(get); err != nil {
			t.Fatal(err)
		}
	}
}

type named struct{ ID, Name string }

func (k *keycloak) id(t testing.TB, name string) string {
	var list []named
	k.do(t, http.MethodGet, "/"+k.realm+"/users?exact=true&username="+url.QueryEscape(name), nil, &list)
	if len(list) != 1 {
		t.Fatalf("%d are called %s", len(list), name)
	}
	return list[0].ID
}

func (k *keycloak) change(t testing.TB, name string, what map[string]any) {
	at := "/" + k.realm + "/users/" + k.id(t, name)
	is := map[string]any{}
	k.do(t, http.MethodGet, at, nil, &is)
	for n, v := range what {
		is[n] = v
	}
	k.do(t, http.MethodPut, at, is, nil)
}

func (k *keycloak) put(t testing.TB, name string, closed bool, groups []string) {
	k.change(t, name, map[string]any{"enabled": !closed})
	at := "/" + k.realm + "/users/" + k.id(t, name) + "/groups"
	var all, in []named
	k.do(t, http.MethodGet, "/"+k.realm+"/groups", nil, &all)
	k.do(t, http.MethodGet, at, nil, &in)
	for _, g := range in {
		k.do(t, http.MethodDelete, at+"/"+g.ID, nil, nil)
	}
	for _, g := range all {
		for _, want := range groups {
			if g.Name == want {
				k.do(t, http.MethodPut, at+"/"+g.ID, map[string]any{}, nil)
			}
		}
	}
}
