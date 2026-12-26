package openid

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Words are what a browser shows once it came back, in the words of whoever is at the window.
type Words struct{ Language, Title, Text string }

// Browser is somebody at this computer being asked who they are by a provider, in their
// browser, which comes back here (RFC 8252, 7.3).
type Browser struct {
	// URL is where it goes.
	URL string

	at    string
	state string
	words Words
	on    []net.Listener
	serve *http.Server
	came  chan Back
}

// Listen begins to wait at an address of this computer for the answer to a question.
func Listen(question string, words Words) (*Browser, error) {
	u, err := url.Parse(question)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		// It is about to be opened, and comes from elsewhere.
		return nil, errors.New("this is no address of a provider")
	}
	b := &Browser{words: words, came: make(chan Back, 1)}
	port := 0
	if b.on, port, err = listen(); err != nil {
		return nil, fmt.Errorf("the browser would have nowhere to come back to: %w", err)
	}
	// The providers know this one address, whatever its port, and without a slash.
	b.at = "http://localhost:" + strconv.Itoa(port)
	ask := u.Query()
	b.state = ask.Get("state")
	ask.Set("redirect_uri", b.at)
	u.RawQuery = ask.Encode()
	b.URL = u.String()
	b.serve = &http.Server{Handler: b, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 32 << 10}
	for _, l := range b.on {
		go func() { _ = b.serve.Serve(l) }()
	}
	return b, nil
}

// listen takes one port on both addresses that "localhost" may be: were somebody else of this
// computer on the other, the browser might take the answer to them.
func listen() (on []net.Listener, port int, err error) {
	six := false
	if l, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		six = true
		l.Close()
	}
	for range 20 {
		var four, other net.Listener
		if four, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			return nil, 0, err
		}
		port = four.Addr().(*net.TCPAddr).Port
		if !six {
			return []net.Listener{four}, port, nil
		}
		if other, err = net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port))); err == nil {
			return []net.Listener{four, other}, port, nil
		}
		four.Close()
	}
	return nil, 0, err
}

// Wait is what the browser came back with.
func (b *Browser) Wait(ctx context.Context) (Back, error) {
	select {
	case back := <-b.came:
		return back, nil
	case <-ctx.Done():
		return Back{}, ctx.Err()
	}
}

// Close listens no more, once what was being shown is.
func (b *Browser) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if b.serve.Shutdown(ctx) != nil {
		b.serve.Close()
	}
}

var page = template.Must(template.New("").Parse(`<!DOCTYPE html>
<html lang="{{.Language}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Title}}</title>
<style>:root{color-scheme:light dark}body{font:16px/1.5 system-ui,sans-serif;max-width:32rem;margin:20vh auto;padding:0 1rem;text-align:center}h1{font-size:1.4rem}</style></head>
<body><h1>{{.Title}}</h1><p>{{.Text}}</p></body></html>
`))

func (b *Browser) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	said := r.URL.Query()
	// Any page the browser has open may send it here: what says something else than what was
	// asked is as if nobody had come.
	if r.Method != http.MethodGet || "http://"+r.Host != b.at || r.URL.Path != "/" || b.state == "" ||
		subtle.ConstantTimeCompare([]byte(said.Get("state")), []byte(b.state)) != 1 {
		http.NotFound(w, r)
		return
	}
	select {
	case b.came <- Back{At: b.at, State: b.state, Code: said.Get("code"), Issuer: said.Get("iss"), Error: said.Get("error"), Said: said.Get("error_description")}:
	default: // the page was loaded again
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, b.words)
}
