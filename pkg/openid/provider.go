package openid

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"SnmpLens/pkg/authority"
)

var (
	// ErrAway is a provider that does not answer.
	ErrAway = errors.New("the provider does not answer")
	// ErrNotOne is an address where there is none.
	ErrNotOne = errors.New("there is no OpenID Connect provider at this address")
	// ErrIssuer is one that says it is another.
	ErrIssuer = errors.New("the provider gives itself another address than this one")
	// ErrClient is one that does not know this server, or is not given the right secret.
	ErrClient = errors.New("the provider does not know this application, or its secret is not this one")
	// ErrOver is somebody it does not answer for any more, unless they sign in again.
	ErrOver = errors.New("the provider does not answer for them any more: they have to sign in again")
	// ErrWrong is an answer that is not one to what was asked.
	ErrWrong = errors.New("what came back is not an answer of the provider to what was asked")
	// ErrNotAgain is one that did not ask somebody who they are, and was asked to.
	ErrNotAgain = errors.New("the provider did not ask them again who they are")
)

// SaidNo is a provider that let nobody in, in its own words.
type SaidNo struct{ Code, Text string }

func (e *SaidNo) Error() string {
	if e.Text == "" {
		return "the provider said no: " + e.Code
	}
	return "the provider said no: " + e.Text
}

// How somebody is asked.
type How int

const (
	Simply How = iota
	// Another has them choose who they come in as, whoever their browser is signed in as.
	Another
	// Again has them say who they are, however lately they did.
	Again
)

// Question is somebody being asked who they are: what it takes to know the answer.
type Question struct {
	// URL is where their browser goes, once it was told where to come back (Browser).
	URL string

	state, nonce, verifier string
	how                    How
	asked                  time.Time
}

// Back is what a browser came back to its computer with.
type Back struct {
	// At is where it came back, as the provider was told it.
	At    string `json:"at"`
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
	// Issuer is which provider says that it answers (RFC 9207).
	Issuer string `json:"iss,omitempty"`
	// Error is why it let nobody in, and Said the same in its words.
	Error string `json:"error,omitempty"`
	Said  string `json:"said,omitempty"`
}

// Provider is one that is asked now and again.
type Provider struct {
	Config
	// Secret is what it knows this application by, "" for one that has none.
	Secret string
	// Wants are the claims somebody is let in by, looked for further when what is signed does
	// not have them.
	Wants []string

	mu     sync.Mutex
	is     *found
	client *http.Client
}

// found is what a provider says of itself.
type found struct {
	at time.Time
	*oidc.Provider
	says says
}

type says struct {
	Issuer     string   `json:"issuer"`
	Auth       string   `json:"authorization_endpoint"`
	Token      string   `json:"token_endpoint"`
	Keys       string   `json:"jwks_uri"`
	UserInfo   string   `json:"userinfo_endpoint"`
	Algorithms []string `json:"id_token_signing_alg_values_supported"`
	Scopes     []string `json:"scopes_supported"`
	Secrets    []string `json:"token_endpoint_auth_methods_supported"`
	Prompts    []string `json:"prompt_values_supported"`
	SaysIssuer bool     `json:"authorization_response_iss_parameter_supported"`
}

const (
	// answers is how long each thing asked of it may take, and maxBody how long its answer is.
	answers = 10 * time.Second
	maxBody = 1 << 20
	// stays is how long what it says of itself is good for.
	stays = time.Hour
)

// signs are the ways of signing that only the provider can do: with a secret that both sides
// have (HS256), whoever holds the application's would be whoever they like.
var signs = []string{oidc.RS256, oidc.RS384, oidc.RS512, oidc.ES256, oidc.ES384, oidc.ES512, oidc.PS256, oidc.PS384, oidc.PS512, oidc.EdDSA}

// guarded is a network where nothing is asked in clear, and no answer goes on for ever.
type guarded struct{ http.RoundTripper }

func (g guarded) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, fmt.Errorf("%s is not asked: it is not https", r.URL.Redacted())
	}
	a, err := g.RoundTripper.RoundTrip(r)
	if err != nil {
		if bad := authority.Of(err, r.URL.Host); bad != nil {
			return nil, bad
		}
		return nil, fmt.Errorf("%w: %w", ErrAway, err)
	}
	if a.StatusCode >= 500 || a.StatusCode == http.StatusTooManyRequests {
		a.Body.Close()
		return nil, fmt.Errorf("%w: %s says %s", ErrAway, r.URL.Host, a.Status)
	}
	a.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(a.Body, maxBody), a.Body}
	return a, nil
}

// asking is ctx, for what the libraries ask by it.
func (p *Provider) asking(ctx context.Context) (context.Context, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == nil {
		pool, err := authority.Pool(p.Authorities)
		if err != nil {
			return nil, err
		}
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
		p.client = &http.Client{Transport: guarded{t}, Timeout: answers,
			// What is asked holds a secret, and goes where it was sent.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return oidc.ClientContext(ctx, p.client), nil
}

// find is what it says of itself, as it said it lately.
func (p *Provider) find(ctx context.Context) (*found, error) {
	p.mu.Lock()
	is := p.is
	p.mu.Unlock()
	if is != nil && time.Since(is.at) < stays {
		return is, nil
	}
	now, err := p.discover(ctx)
	if err != nil {
		if is != nil && errors.Is(err, ErrAway) {
			return is, nil
		}
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.is = now
	return now, nil
}

func (p *Provider) discover(ctx context.Context) (*found, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	ctx, err := p.asking(ctx)
	if err != nil {
		return nil, err
	}
	ask, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(p.Issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	answer, err := p.client.Do(ask)
	if err != nil {
		return nil, inside(err)
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAway, err)
	}
	f := &found{at: time.Now()}
	if answer.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s says %s", ErrNotOne, ask.URL.Host, answer.Status)
	}
	if json.Unmarshal(body, &f.says) != nil || f.says.Issuer == "" {
		return nil, ErrNotOne
	}
	if f.says.Issuer != p.Issuer {
		return nil, fmt.Errorf("%w: %s", ErrIssuer, f.says.Issuer)
	}
	for what, at := range map[string]string{"where people sign in": f.says.Auth, "where codes are exchanged": f.says.Token, "its keys": f.says.Keys} {
		if u, err := url.Parse(at); err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, fmt.Errorf("%w: it gives %q for %s", ErrNotOne, at, what)
		}
	}
	f.Provider = (&oidc.ProviderConfig{IssuerURL: p.Issuer, AuthURL: f.says.Auth, TokenURL: f.says.Token, UserInfoURL: f.says.UserInfo, JWKSURL: f.says.Keys,
		Algorithms: slices.DeleteFunc(slices.Clone(f.says.Algorithms), func(a string) bool { return !slices.Contains(signs, a) })}).NewProvider(ctx)
	return f, nil
}

// inside is an error without the address that was asked, which may hold what is nobody's
// business.
func inside(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", ErrAway, err)
	}
	return err
}

func (p *Provider) by(f *found, back string) *oauth2.Config {
	c := &oauth2.Config{ClientID: p.Client, ClientSecret: p.Secret, RedirectURL: back, Scopes: p.scopes(f.says.Scopes),
		Endpoint: oauth2.Endpoint{AuthURL: f.says.Auth, TokenURL: f.says.Token, AuthStyle: oauth2.AuthStyleInHeader}}
	if p.Secret == "" || len(f.says.Secrets) > 0 && !slices.Contains(f.says.Secrets, "client_secret_basic") {
		c.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	return c
}

// Ask is somebody about to be asked who they are. who is what they are called, for the
// provider to begin with, "" when nobody knows.
func (p *Provider) Ask(ctx context.Context, how How, who string) (*Question, error) {
	f, err := p.find(ctx)
	if err != nil {
		return nil, err
	}
	q := &Question{state: rand.Text(), nonce: rand.Text(), verifier: oauth2.GenerateVerifier(), how: how, asked: time.Now()}
	more := []oauth2.AuthCodeOption{oidc.Nonce(q.nonce), oauth2.S256ChallengeOption(q.verifier)}
	set := func(name, value string) { more = append(more, oauth2.SetAuthURLParam(name, value)) }
	takes := func(prompt string) bool { return len(f.says.Prompts) == 0 || slices.Contains(f.says.Prompts, prompt) }
	if p.Issuer == google {
		set("access_type", "offline") // what others are asked by a scope
	}
	switch {
	case how == Again && p.Issuer == google:
		// It asks nobody for a password again, and says when it did if it is asked in this way.
		set("prompt", "select_account")
		set("claims", `{"id_token":{"auth_time":{"essential":true}}}`)
	case how == Again:
		if takes("login") {
			set("prompt", "login")
		}
		set("max_age", "0")
	case how == Another && (p.Issuer == google || takes("select_account")):
		set("prompt", "select_account")
	case how == Another:
		set("prompt", "login")
	}
	if who != "" && how != Another {
		set("login_hint", who)
	}
	q.URL = p.by(f, "").AuthCodeURL(q.state, more...)
	return q, nil
}

// goodBack is where a browser may have been sent: to this computer, whichever it is.
var goodBack = regexp.MustCompile(`^http://localhost:[1-9][0-9]{0,4}$`)

// Answered is who came back, in answer to a question.
func (p *Provider) Answered(ctx context.Context, q *Question, b Back) (*Person, error) {
	f, err := p.find(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case q == nil || subtle.ConstantTimeCompare([]byte(b.State), []byte(q.state)) != 1, !goodBack.MatchString(b.At):
		return nil, ErrWrong
	case b.Issuer != p.Issuer && (b.Issuer != "" || f.says.SaysIssuer):
		return nil, fmt.Errorf("%w: it says that it comes from %q", ErrWrong, b.Issuer)
	case b.Error != "":
		return nil, &SaidNo{Code: clean(b.Error, 100), Text: clean(b.Said, 500)}
	case b.Code == "":
		return nil, ErrWrong
	}
	ctx, err = p.asking(ctx)
	if err != nil {
		return nil, err
	}
	t, err := p.by(f, b.At).Exchange(ctx, b.Code, oauth2.VerifierOption(q.verifier))
	if err != nil {
		return nil, refusal(err)
	}
	signed, _ := t.Extra("id_token").(string)
	if signed == "" {
		return nil, fmt.Errorf("%w: it signs nothing", ErrWrong)
	}
	claims, id, err := p.reads(ctx, f, signed, t.AccessToken)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(q.nonce)) != 1 {
		return nil, fmt.Errorf("%w: it answers another question", ErrWrong)
	}
	who, err := p.whole(ctx, f, claims, t)
	if err != nil {
		return nil, err
	}
	who.Asked = whenAsked(claims)
	// By its own clock, which may not be this one's. One that does not say when is believed:
	// whoever chose it was told so.
	if q.how == Again && !who.Asked.IsZero() && id.IssuedAt.Sub(who.Asked) > time.Since(q.asked)+late {
		return nil, ErrNotAgain
	}
	return who, nil
}

// late is how much later than it asked a provider may sign.
const late = 10 * time.Second

func whenAsked(claims map[string]any) time.Time {
	n, _ := claims["auth_time"].(json.Number)
	if s, err := n.Int64(); err == nil && s > 0 {
		return time.Unix(s, 0)
	}
	return time.Time{}
}

// Renewed is somebody who came in before, as the provider knows them now: ErrOver when it does
// not any more. What renews it the next time may be another, and is to be kept first of all.
func (p *Provider) Renewed(ctx context.Context, id, by string) (*Person, error) {
	f, err := p.find(ctx)
	if err != nil {
		return nil, err
	}
	ctx, err = p.asking(ctx)
	if err != nil {
		return nil, err
	}
	t, err := p.by(f, "").TokenSource(ctx, &oauth2.Token{RefreshToken: by}).Token()
	if err != nil {
		return nil, refusal(err)
	}
	is := &Person{ID: id, Renews: t.RefreshToken}
	claims := map[string]any{"sub": id}
	if signed, _ := t.Extra("id_token").(string); signed != "" {
		if claims, _, err = p.reads(ctx, f, signed, t.AccessToken); err != nil {
			return is, err
		}
	} else if claims, err = p.asksOf(ctx, f, t, id); err != nil {
		return is, err
	}
	who, err := p.whole(ctx, f, claims, t)
	if err != nil {
		return is, err
	}
	if who.ID != id {
		return is, fmt.Errorf("%w: it answers for somebody else", ErrWrong)
	}
	return who, nil
}

// reads is what a provider signed, once it is known that it did, for this application and
// lately.
func (p *Provider) reads(ctx context.Context, f *found, signed, access string) (map[string]any, *oidc.IDToken, error) {
	id, err := f.VerifierContext(ctx, &oidc.Config{ClientID: p.Client}).Verify(ctx, signed)
	if err != nil {
		if errors.Is(err, ErrAway) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "fetching keys") {
			return nil, nil, fmt.Errorf("%w: %w", ErrAway, err)
		}
		return nil, nil, fmt.Errorf("%w: %w", ErrWrong, err)
	}
	if id.AccessTokenHash != "" {
		if err := id.VerifyAccessToken(access); err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrWrong, err)
		}
	}
	var raw json.RawMessage
	if err := id.Claims(&raw); err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrWrong, err)
	}
	claims, err := claimsOf(raw)
	if err != nil || id.Subject == "" {
		return nil, nil, fmt.Errorf("%w: it does not say of whom", ErrWrong)
	}
	if by, ok := claims["azp"]; ok && by != any(p.Client) {
		return nil, nil, fmt.Errorf("%w: it was signed for another application", ErrWrong)
	}
	return claims, id, nil
}

func claimsOf(raw []byte) (claims map[string]any, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber() // a group may be known by a number that has no exact float
	return claims, d.Decode(&claims)
}

// whole is who the claims are of, with those that are wanted and that only asking for them
// gives.
func (p *Provider) whole(ctx context.Context, f *found, claims map[string]any, t *oauth2.Token) (*Person, error) {
	who := p.person(claims)
	missing := func(claim string) bool { return at(claims, claim) == nil && !who.Overflows(claim) }
	if f.says.UserInfo != "" && (who.Name == "" || slices.ContainsFunc(p.Wants, missing)) {
		more, err := p.asksOf(ctx, f, t, who.ID)
		if err != nil {
			return nil, err
		}
		for name, v := range more {
			if _, ok := claims[name]; !ok {
				claims[name] = v
			}
		}
		who = p.person(claims)
	}
	who.Renews = t.RefreshToken
	return who, nil
}

// asksOf is what it says of somebody when it is asked (UserInfo).
func (p *Provider) asksOf(ctx context.Context, f *found, t *oauth2.Token, id string) (map[string]any, error) {
	info, err := f.Provider.UserInfo(ctx, oauth2.StaticTokenSource(t))
	if err != nil {
		if errors.Is(err, ErrAway) {
			return nil, inside(err)
		}
		return nil, fmt.Errorf("%w: what it says of somebody cannot be read: %w", ErrWrong, inside(err))
	}
	var raw json.RawMessage
	if err := info.Claims(&raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrWrong, err)
	}
	claims, err := claimsOf(raw)
	if err != nil || info.Subject != id {
		return nil, fmt.Errorf("%w: it answers for somebody else", ErrWrong)
	}
	return claims, nil
}

// refusal is why a code, or what renews a sign-in, was not taken.
func refusal(err error) error {
	var no *oauth2.RetrieveError
	if !errors.As(err, &no) {
		if err = inside(err); errors.Is(err, ErrAway) {
			return err
		}
		return fmt.Errorf("%w: %w", ErrWrong, err)
	}
	why := &SaidNo{Code: clean(no.ErrorCode, 100), Text: clean(no.ErrorDescription, 500)}
	switch {
	case no.ErrorCode == "invalid_client", no.ErrorCode == "unauthorized_client", no.Response != nil && no.Response.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("%w: %w", ErrClient, why)
	case slices.Contains([]string{"invalid_grant", "interaction_required", "login_required", "consent_required", "access_denied"}, no.ErrorCode):
		return fmt.Errorf("%w: %w", ErrOver, why)
	}
	return why
}

// clean is what somebody else wrote, as a line of text.
func clean(s string, most int) string {
	r := []rune(strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(r rune) bool { return r <= ' ' || r == 0x7f }), " "))
	return string(r[:min(len(r), most)])
}

// About is what a provider says of itself to whoever sets it.
type About struct {
	// Host is where people sign in.
	Host string `json:"host"`
	// Scopes are what it is asked, and Renews that one of them has a sign-in be renewed.
	Scopes []string `json:"scopes"`
	Renews bool     `json:"renews,omitempty"`
}

// Try asks it what it is, and whether it knows this application by its secret.
func (p *Provider) Try(ctx context.Context) (a About, err error) {
	f, err := p.discover(ctx)
	if err != nil {
		return a, err
	}
	u, _ := url.Parse(f.says.Auth)
	a.Host, a.Scopes = u.Host, p.scopes(f.says.Scopes)
	a.Renews = p.Issuer == google || slices.Contains(a.Scopes, offline)
	if ctx, err = p.asking(ctx); err != nil {
		return a, err
	}
	// A code nobody was given: what matters is what is wrong with it first.
	_, err = p.by(f, "http://localhost").Exchange(ctx, "none", oauth2.VerifierOption(oauth2.GenerateVerifier()))
	if err = refusal(err); errors.Is(err, ErrClient) || errors.Is(err, ErrAway) {
		return a, err
	}
	return a, nil
}
