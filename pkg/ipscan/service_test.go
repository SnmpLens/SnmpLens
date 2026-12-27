package ipscan

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

// speaks is a server that says something to whoever connects, and keeps the line open.
func speaks(t *testing.T, says string) netip.AddrPort {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte(says))
			t.Cleanup(func() { c.Close() })
		}
	}()
	return netip.MustParseAddrPort(l.Addr().String())
}

// A protocol is told by what it opens with, whatever the port.
func TestAPortSaysWhatItIs(t *testing.T) {
	for says, want := range map[string]Service{
		"SSH-2.0-OpenSSH_9.6p1 Debian-3\r\n\x00\x00\x05\x1c\x0a\x14": {Kind: "ssh", Says: "OpenSSH_9.6p1 Debian-3"},
		"220 mail.example ESMTP Postfix\r\n":                         {Kind: "smtp", Says: "mail.example ESMTP Postfix"},
		"220 (vsFTPd 3.0.5)\r\n":                                     {Kind: "ftp", Says: "(vsFTPd 3.0.5)"},
		"+OK Dovecot ready.\r\n":                                     {Kind: "pop3", Says: "Dovecot ready."},
		"* OK [CAPABILITY IMAP4rev1] ready\r\n":                      {Kind: "imap", Says: "ready"},
		"RFB 003.008\n":                                              {Kind: "vnc", Says: "RFB 003.008"},
		"\xff\xfd\x18\xff\xfa\x18\x01\xff\xf0\r\nUser Access Verification\r\n\r\nUsername: ": {Kind: "telnet", Says: "User Access Verification Username:"},
		"\x4a\x00\x00\x00\x0a5.5.5-10.11.6-MariaDB\x00\x01\x02\x03":                          {Kind: "mysql", Says: "10.11.6-MariaDB"},
		"\x20\x00\x00\x00\xff\x6a\x04Host '10.0.0.9' is not allowed to connect":              {Kind: "mysql", Says: "Host '10.0.0.9' is not allowed to connect"},
		"hello\x1b[31m\u202eevil\r\nand more":                                                {Says: "hello [31mevil"},
		"":                                                                                   {},
	} {
		at := speaks(t, says)
		want.Port = int(at.Port())
		if got := ask(t.Context(), at.Addr(), want.Port, way{}); got.Kind != want.Kind || got.Says != want.Says || got.Port != want.Port {
			t.Errorf("%q:\n got %+v\nwant %+v", says, got, want)
		}
	}
}

// A telnet server is told no to each option, and to nothing else.
func TestTelnetOptionsAreRefused(t *testing.T) {
	if got := refusals([]byte("\xff\xfd\x18\xff\xfb\x01\xff\xfa\x18\x01\xff\xf0")); string(got) != "\xff\xfc\x18\xff\xfe\x01" {
		t.Errorf("%q", got)
	}
	for _, s := range []string{"", "\xff", "SSH-2.0-x\r\n\xff\xfd\x18", "220 x"} {
		if got := refusals([]byte(s)); got != nil {
			t.Errorf("%q: %q", s, got)
		}
	}
}

// A page gives its title, a device that wants a password what it says it is there, one that
// sends elsewhere where, and a certificate its names whoever signed it.
func TestAWebServerSaysWhatItIs(t *testing.T) {
	h := http.NewServeMux()
	h.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "lighttpd/1.4")
		_, _ = w.Write([]byte("<html><head><TITLE lang=en>\n Printer &amp; scanner\n</TITLE>" + strings.Repeat("x", 1<<20)))
	})
	plain := httptest.NewServer(h)
	defer plain.Close()
	at := netip.MustParseAddrPort(plain.Listener.Addr().String())
	if s := ask(t.Context(), at.Addr(), int(at.Port()), way{web: true}); s.Kind != "http" || s.Title != "Printer & scanner" || s.Says != "lighttpd/1.4" || s.TLS || s.Is() != s.Title {
		t.Errorf("%+v", s)
	}
	closed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="NETGEAR GS108T"`)
		w.WriteHeader(401)
	}))
	defer closed.Close()
	at = netip.MustParseAddrPort(closed.Listener.Addr().String())
	s := ask(t.Context(), at.Addr(), int(at.Port()), way{web: true, tls: true})
	if s.Title != "NETGEAR GS108T" || !s.TLS || !slices.Contains(s.Names, "example.com") || s.Until.IsZero() {
		t.Errorf("%+v", s)
	}
	moved := httptest.NewServer(http.RedirectHandler("https://nas.example/", http.StatusFound))
	defer moved.Close()
	at = netip.MustParseAddrPort(moved.Listener.Addr().String())
	if s := ask(t.Context(), at.Addr(), int(at.Port()), way{web: true}); s.To != "https://nas.example/" || s.Is() != s.To {
		t.Errorf("%+v", s)
	}
}

// What is sent goes by the port: a printer prints whatever comes to its 9100, and one that
// is not known is listened to alone.
func TestNothingIsSentToAPortNobodyKnows(t *testing.T) {
	for port, want := range map[int]way{9100: {never: true}, 22: {}, 12345: {}, 80: {web: true}, 443: {web: true, tls: true}, 993: {tls: true}, 636: {tls: true, quiet: true}} {
		if got := wayOf(port); got != want {
			t.Errorf("%d: %+v", port, got)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	heard := make(chan int, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		n, _ := c.Read(make([]byte, 100))
		heard <- n
	}()
	at := netip.MustParseAddrPort(l.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if s := ask(ctx, at.Addr(), int(at.Port()), way{}); s.Kind != "" || s.Says != "" {
		t.Errorf("%+v", s)
	}
	if n := <-heard; n != 0 {
		t.Errorf("%d octets were sent", n)
	}
}

// A server that takes the connection and never answers holds nobody up.
func TestAPortThatHangsIsLeft(t *testing.T) {
	at := speaks(t, "")
	for _, how := range []way{{web: true}, {tls: true, web: true}, {}} {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		began := time.Now()
		ask(ctx, at.Addr(), int(at.Port()), how)
		cancel()
		if took := time.Since(began); took > 10*time.Second {
			t.Errorf("%+v took %v", how, took)
		}
	}
}

func TestACertificateOfOldEquipmentIsRead(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS10, CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_128_CBC_SHA}}
	srv.StartTLS()
	defer srv.Close()
	at := netip.MustParseAddrPort(srv.Listener.Addr().String())
	if s := ask(t.Context(), at.Addr(), int(at.Port()), way{tls: true, quiet: true}); !s.TLS || len(s.Names) == 0 {
		t.Errorf("%+v", s)
	}
}

func FuzzWhatAPortSays(f *testing.F) {
	for _, s := range []string{"SSH-2.0-x\r\n", "\xff\xfa\x18", "\xff", "\x4a\x00\x00\x00\x0a5\x00", "\x07\x00\x00\x00\xff\x6a\x04", "220", "* OK", "+OK", "\r\n\r\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		s := Service{Port: 23}
		refusals(b)
		s.read(b)
		if len([]rune(s.Says)) > maxSaid+1 || strings.ContainsAny(s.Says, "\r\n\x00\x1b") {
			t.Errorf("%q", s.Says)
		}
	})
}
