package openidtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Server is a provider in memory, whose people sign in on a page as those of a real one do.
type Server struct {
	t    testing.TB
	http *httptest.Server
	key  *ecdsa.PrivateKey

	mu     sync.Mutex
	people map[string]*person
	codes  map[string]*grant // which are good once
	renews map[string]*grant

	// Says changes what it says of itself, Signs what it signs, and With how: each is what one
	// that is wrong, or another one, does otherwise.
	Says  func(map[string]any)
	Signs func(map[string]any)
	With  func(claims []byte) string
	// OnlyAsked has the groups be said to whoever asks for them, and not signed; Unsigned has
	// it sign nothing when it renews, as Google does; and Silent has it not say when somebody
	// signed in.
	OnlyAsked, Unsigned, Silent bool
	// Lazy has it not ask again somebody who is signed in, whatever it is asked.
	Lazy bool
	// Away has it answer nothing of use.
	Away bool
}

type person struct {
	id, called, mail string
	checked, closed  bool
	groups           []string
}

type grant struct {
	who                        *person
	name, back, challenge, one string
	signed                     time.Time
	offline                    bool
}

// newServer is one with the people of everybody.
func newServer(t testing.TB) *Server {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{t: t, key: key, people: map[string]*person{}, codes: map[string]*grant{}, renews: map[string]*grant{}}
	for _, p := range everybody {
		s.people[p.Name] = &person{id: rand.Text(), called: p.First + " " + p.Last, mail: p.Mail, checked: p.Checked, closed: p.Closed, groups: p.Groups}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", s.itself)
	mux.HandleFunc("GET /auth", s.asks)
	mux.HandleFunc("POST /auth", s.asks)
	mux.HandleFunc("POST /token", s.gives)
	mux.HandleFunc("GET /userinfo", s.tells)
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, 200, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "one", Algorithm: "ES256", Use: "sig"}}})
	})
	s.http = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.Away {
			http.Error(w, "not now", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(s.http.Close)
	return s
}

// Change does something to it while nobody is asking.
func (s *Server) Change(do func(*Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	do(s)
}

func (s *Server) authority() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.http.Certificate().Raw}))
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) itself(w http.ResponseWriter, _ *http.Request) {
	is := map[string]any{"issuer": s.http.URL, "authorization_endpoint": s.http.URL + "/auth", "token_endpoint": s.http.URL + "/token", "jwks_uri": s.http.URL + "/keys",
		"userinfo_endpoint": s.http.URL + "/userinfo", "id_token_signing_alg_values_supported": []string{"HS256", "ES256"}, "scopes_supported": []string{"openid", "profile", "email", "offline_access"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"}, "authorization_response_iss_parameter_supported": true}
	if s.Says != nil {
		s.Says(is)
	}
	answer(w, 200, is)
}

// asks is the page people sign in on.
func (s *Server) asks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || back.Hostname() != "localhost" || back.Path != "" || q.Get("client_id") != client && q.Get("client_id") != open {
		http.Error(w, "Invalid parameter: redirect_uri", 400)
		return
	}
	goes := func(with url.Values) {
		with.Set("state", q.Get("state"))
		with.Set("iss", s.http.URL)
		http.Redirect(w, r, back.String()+"?"+with.Encode(), http.StatusFound)
	}
	name, signed := "", time.Now()
	if c, err := r.Cookie("signed-in"); err == nil && (s.Lazy || q.Get("prompt") == "" && q.Get("max_age") == "") {
		var at int64
		who, when, _ := strings.Cut(c.Value, "|")
		fmt.Sscan(when, &at)
		name, signed = who, time.Unix(at, 0)
	}
	if r.Method == http.MethodPost {
		if r.PostFormValue("cancel") != "" {
			goes(url.Values{"error": {"access_denied"}, "error_description": {"They pressed\ncancel."}})
			return
		}
		if p := s.people[r.PostFormValue("username")]; p != nil && !p.closed && r.PostFormValue("password") == Right {
			name = r.PostFormValue("username")
			http.SetCookie(w, &http.Cookie{Name: "signed-in", Value: fmt.Sprint(name, "|", signed.Unix()), Secure: true})
		}
	}
	p := s.people[name]
	if p == nil {
		fmt.Fprintf(w, `<form method="post" action="%s"><input name="username"><input name="password" type="password"></form>`, html.EscapeString(r.URL.String()))
		return
	}
	if q.Get("code_challenge_method") != "S256" || !strings.Contains(" "+q.Get("scope")+" ", " openid ") {
		goes(url.Values{"error": {"invalid_request"}})
		return
	}
	code := rand.Text()
	s.codes[code] = &grant{who: p, name: name, back: back.String(), challenge: q.Get("code_challenge"), one: q.Get("nonce"), signed: signed,
		offline: strings.Contains(q.Get("scope"), "offline_access")}
	goes(url.Values{"code": {code}})
}

// gives exchanges a code, or what renews a sign-in.
func (s *Server) gives(w http.ResponseWriter, r *http.Request) {
	no := func(code int, what, why string) {
		answer(w, code, map[string]string{"error": what, "error_description": why})
	}
	id, with, ok := r.BasicAuth()
	if !ok {
		id, with = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	}
	if id != open && (id != client || with != secret) {
		no(401, "invalid_client", "Invalid client credentials")
		return
	}
	var g *grant
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		g = s.codes[r.PostFormValue("code")]
		delete(s.codes, r.PostFormValue("code"))
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if g == nil || g.back != r.PostFormValue("redirect_uri") || g.challenge != base64.RawURLEncoding.EncodeToString(sum[:]) {
			no(400, "invalid_grant", "Code not valid")
			return
		}
	case "refresh_token":
		if g = s.renews[r.PostFormValue("refresh_token")]; g != nil {
			delete(s.renews, r.PostFormValue("refresh_token"))
			g.one = ""
		}
		if g == nil || g.who.closed || s.people[g.name] != g.who {
			no(400, "invalid_grant", "User disabled")
			return
		}
	}
	access := rand.Text()
	out := map[string]any{"access_token": access + "." + g.name, "token_type": "Bearer", "expires_in": 300}
	if g.offline {
		renew := rand.Text()
		s.renews[renew], out["refresh_token"] = g, renew
	}
	if g.one != "" || !s.Unsigned {
		now := time.Now()
		sum := sha256.Sum256([]byte(access + "." + g.name))
		claims := s.of(g)
		maps.Copy(claims, map[string]any{"iss": s.http.URL, "aud": id, "azp": id, "exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix(), "at_hash": base64.RawURLEncoding.EncodeToString(sum[:16])})
		if g.one != "" {
			claims["nonce"] = g.one
		}
		if !s.Silent {
			claims["auth_time"] = g.signed.Unix()
		}
		if s.OnlyAsked {
			delete(claims, "groups")
		}
		if s.Signs != nil {
			s.Signs(claims)
		}
		out["id_token"] = s.sign(claims)
	}
	answer(w, 200, out)
}

func (s *Server) sign(claims map[string]any) string {
	raw, _ := json.Marshal(claims)
	if s.With != nil {
		return s.With(raw)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: jose.JSONWebKey{Key: s.key, KeyID: "one"}}, nil)
	if err != nil {
		s.t.Error(err)
		return ""
	}
	return serialized(s.t, signer, raw)
}

func serialized(t testing.TB, signer jose.Signer, raw []byte) string {
	signed, err := signer.Sign(raw)
	if err != nil {
		t.Error(err)
		return ""
	}
	text, err := signed.CompactSerialize()
	if err != nil {
		t.Error(err)
	}
	return text
}

// BySecret signs with the secret of the application, and ByNobody does not sign.
func BySecret(claims []byte) string {
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims)
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(head))
	return head + "." + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func ByNobody(claims []byte) string {
	return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims) + "."
}

// ByAnother signs with a key that is not its own, under the name of the one that is.
func ByAnother(t testing.TB) func([]byte) string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: jose.JSONWebKey{Key: key, KeyID: "one"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return func(claims []byte) string { return serialized(t, signer, claims) }
}

func (s *Server) of(g *grant) map[string]any {
	c := map[string]any{"sub": g.who.id, "preferred_username": g.name, "name": g.who.called, "email": g.who.mail, "email_verified": g.who.checked}
	if len(g.who.groups) > 0 {
		c["groups"] = slices.Clone(g.who.groups)
	}
	return c
}

func (s *Server) tells(w http.ResponseWriter, r *http.Request) {
	_, name, _ := strings.Cut(r.Header.Get("Authorization"), ".")
	p := s.people[name]
	if p == nil {
		answer(w, 401, map[string]string{"error": "invalid_token"})
		return
	}
	answer(w, 200, s.of(&grant{who: p, name: name}))
}
