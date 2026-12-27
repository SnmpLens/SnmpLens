package ipscan

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Service is what an open port says of itself to whoever connects.
type Service struct {
	Port int `json:"port"`
	// Kind is the protocol, told by what was said and never by the port's number: ""
	// when nothing was, or nothing known.
	Kind string `json:"kind,omitempty"`
	// Says is what it opens with, or what a web server says it is.
	Says string `json:"says,omitempty"`
	// Title is a page's, and To where it sends whoever asks for it.
	Title string `json:"title,omitempty"`
	To    string `json:"to,omitempty"`
	// Names are those of the certificate shown over TLS, Issuer who signed it, "" for one
	// that signed itself, and Until when it ends.
	TLS    bool      `json:"tls,omitempty"`
	Names  []string  `json:"names,omitempty"`
	Issuer string    `json:"issuer,omitempty"`
	Until  time.Time `json:"until,omitzero"`
}

// Bounds of what is read from a port.
const (
	askTimeout = 3 * time.Second
	// idle is how long a banner that has begun may pause: a login prompt ends with no line.
	idle       = 400 * time.Millisecond
	maxBanner  = 4 << 10
	maxPage    = 32 << 10
	maxSaid    = 200
	maxNames   = 20
	maxRefused = 60
)

// What is said to a port goes by its number, because one that is not known is sent nothing:
// a printer prints whatever comes to its port 9100.
var (
	webPorts = []int{80, 81, 591, 631, 2080, 3000, 5000, 5985, 7080, 8000, 8001, 8008, 8080, 8081, 8088, 8090, 8880, 8888, 9000, 9080, 9090, 9200, 10000}
	webTLS   = []int{443, 4443, 5001, 5986, 7443, 8006, 8443, 9443, 10443}
	// Over TLS, and then the server speaks first, or nobody does.
	saysTLS   = []int{465, 990, 993, 995}
	otherTLS  = []int{636, 853, 2083, 3269, 5061, 6514, 8883}
	neverSays = []int{53, 88, 135, 139, 389, 445, 515, 3389, 9100}
)

// way is how a port is asked what it is.
type way struct {
	never, tls, web bool
	// quiet is one that says nothing once the certificate is seen.
	quiet bool
}

func wayOf(port int) way {
	in := func(list []int) bool { return slices.Contains(list, port) }
	return way{never: in(neverSays), tls: in(webTLS) || in(saysTLS) || in(otherTLS), web: in(webTLS) || in(webPorts), quiet: in(otherTLS)}
}

// ask is what a port says to a connection of its own.
func ask(ctx context.Context, a netip.Addr, port int, how way) Service {
	s := Service{Port: port}
	if how.never {
		return s
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	at := net.JoinHostPort(a.String(), strconv.Itoa(port))
	c, err := new(net.Dialer).DialContext(ctx, "tcp", at)
	if err != nil {
		return s
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	end, _ := ctx.Deadline()
	_ = c.SetDeadline(end)
	if how.tls {
		t := tls.Client(c, looking())
		if t.HandshakeContext(ctx) != nil {
			return s
		}
		s.shown(t.ConnectionState())
		c = t
		if how.quiet {
			return s
		}
	}
	if how.web {
		s.web(c, at)
	} else {
		s.banner(c, end)
	}
	return s
}

// looking reads a certificate to say what is in it, whoever signed it: nothing is sent that
// anybody could want, and nothing that comes back is believed. What a device of twenty years
// speaks is taken as well.
func looking() *tls.Config {
	suites := tls.CipherSuites()
	suites = append(suites, tls.InsecureCipherSuites()...)
	ids := make([]uint16, len(suites))
	for i, c := range suites {
		ids[i] = c.ID
	}
	return &tls.Config{
		InsecureSkipVerify: true, // #nosec G402 -- see above
		MinVersion:         tls.VersionTLS10,
		CipherSuites:       ids,
	}
}

func (s *Service) shown(c tls.ConnectionState) {
	s.TLS = true
	if len(c.PeerCertificates) == 0 {
		return
	}
	leaf := c.PeerCertificates[0]
	s.Until = leaf.NotAfter.UTC()
	names := leaf.DNSNames
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	if len(names) == 0 {
		names = []string{leaf.Subject.CommonName}
	}
	for _, n := range names[:min(len(names), maxNames)] {
		if n = said(n); n != "" {
			s.Names = append(s.Names, n)
		}
	}
	if leaf.Issuer.String() != leaf.Subject.String() {
		org := ""
		if len(leaf.Issuer.Organization) > 0 {
			org = leaf.Issuer.Organization[0]
		}
		s.Issuer = said(cmp.Or(leaf.Issuer.CommonName, org))
	}
}

var titled = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title`)

// An IMAP server lists what it can do before it says what it is.
var capabilities = regexp.MustCompile(`^\s*\[CAPABILITY[^\]]*\]`)
var realm = regexp.MustCompile(`(?i)realm="([^"]*)"`)

// web asks for the page, and reads as much of it as holds a title.
func (s *Service) web(c net.Conn, host string) {
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: "+host+"\r\nUser-Agent: SnmpLens\r\nAccept: text/html, */*\r\nConnection: close\r\n\r\n"); err != nil {
		return
	}
	res, err := http.ReadResponse(bufio.NewReader(io.LimitReader(c, maxPage)), nil)
	if err != nil {
		return
	}
	defer res.Body.Close()
	s.Kind, s.Says, s.To = "http", said(res.Header.Get("Server")), said(res.Header.Get("Location"))
	if s.To != "" {
		return // the page of one that sends elsewhere says only that
	}
	var page []byte
	// Read as it comes: a device may never end its page.
	for buf := make([]byte, 4096); len(page) < maxPage; {
		n, err := res.Body.Read(buf)
		page = append(page, buf[:n]...)
		if m := titled.FindSubmatch(page); m != nil {
			s.Title = said(html.UnescapeString(text(m[1])))
			return
		}
		if err != nil {
			break
		}
	}
	// A device that wants a password first often says what it is there.
	if m := realm.FindStringSubmatch(res.Header.Get("WWW-Authenticate")); m != nil {
		s.Title = said(m[1])
	}
}

// banner reads what a server that speaks first says.
func (s *Service) banner(c net.Conn, end time.Time) {
	var got []byte
	for buf := make([]byte, 1024); len(got) < maxBanner; {
		n, err := c.Read(buf)
		got = append(got, buf[:n]...)
		// Some telnet servers say nothing until each option was answered: none is wanted.
		if no := refusals(buf[:n]); no != nil {
			_, _ = c.Write(no)
		}
		if err != nil {
			if len(got) == 0 && !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrDeadlineExceeded) {
				return
			}
			break
		}
		if wait := time.Now().Add(idle); wait.Before(end) {
			_ = c.SetReadDeadline(wait)
		}
	}
	s.read(got)
}

// read tells the protocol by what it opens with.
func (s *Service) read(got []byte) {
	if v, ok := mysql(got); ok {
		s.Kind, s.Says = "mysql", said(v)
		return
	}
	negotiates := len(got) > 1 && got[0] == telnetIAC && got[1] >= telnetSE
	if negotiates {
		got = withoutTelnet(got)
	}
	all := text(got)
	first, _, _ := strings.Cut(strings.TrimLeft(all, "\r\n"), "\n")
	s.Says = said(first)
	switch upper := strings.ToUpper(first); {
	case negotiates:
		s.Kind, s.Says = "telnet", said(all)
	case strings.HasPrefix(first, "SSH-"):
		s.Kind = "ssh"
		// "SSH-2.0-" says nothing that its being SSH does not.
		if parts := strings.SplitN(first, "-", 3); len(parts) == 3 {
			s.Says = said(parts[2])
		}
	case strings.HasPrefix(first, "RFB "):
		s.Kind = "vnc"
	case strings.HasPrefix(first, "+OK"):
		s.Kind, s.Says = "pop3", said(first[3:])
	case strings.HasPrefix(first, "* OK"), strings.HasPrefix(first, "* PREAUTH"):
		s.Kind, s.Says = "imap", said(capabilities.ReplaceAllString(first[4:], ""))
	case strings.HasPrefix(first, "220") && strings.Contains(upper, "SMTP"):
		s.Kind, s.Says = "smtp", said(first[4:])
	case strings.HasPrefix(first, "220") && len(first) > 4:
		s.Kind, s.Says = "ftp", said(first[4:])
		if slices.Contains([]int{25, 465, 587}, s.Port) {
			s.Kind = "smtp"
		}
	case strings.HasPrefix(first, "HTTP/"):
		s.Kind = "http"
	case s.Port == 23 && s.Says != "":
		s.Kind, s.Says = "telnet", said(all)
	}
}

// mysql reads the greeting of MySQL and MariaDB, whose packet is binary.
func mysql(b []byte) (string, bool) {
	if len(b) < 6 || b[3] != 0 || int(b[0])|int(b[1])<<8|int(b[2])<<16 > maxBanner {
		return "", false
	}
	switch b[4] {
	case 10:
		v, _, found := strings.Cut(string(b[5:min(len(b), 5+maxRefused)]), "\x00")
		// MariaDB says it is a MySQL first, for what was written before it.
		return strings.TrimPrefix(v, "5.5.5-"), found && v != "" && v[0] >= '0' && v[0] <= '9'
	case 0xff:
		// It is there, and does not let this computer in.
		return string(b[min(len(b), 7):]), len(b) > 8 && b[6] >= 4 && b[6] <= 5
	}
	return "", false
}

// telnet's commands (RFC 854).
const (
	telnetSE, telnetSB, telnetWill, telnetWont, telnetDo, telnetDont, telnetIAC = 240, 250, 251, 252, 253, 254, 255
)

// refusals answers no to each option a telnet server offers or asks for, nil when it is no
// telnet that spoke.
func refusals(b []byte) []byte {
	if len(b) < 3 || b[0] != telnetIAC {
		return nil
	}
	var out []byte
	for i := 0; i+2 < len(b); i++ {
		if b[i] != telnetIAC {
			continue
		}
		switch b[i+1] {
		case telnetDo:
			out = append(out, telnetIAC, telnetWont, b[i+2])
		case telnetWill:
			out = append(out, telnetIAC, telnetDont, b[i+2])
		}
		i++
	}
	return out
}

// withoutTelnet takes the options a telnet server negotiates out of what it says.
func withoutTelnet(b []byte) []byte {
	var out []byte
	for i := 0; i < len(b); i++ {
		if b[i] != telnetIAC {
			out = append(out, b[i])
			continue
		}
		if i++; i >= len(b) {
			break
		}
		switch {
		case b[i] == telnetIAC:
			out = append(out, telnetIAC)
		case b[i] == telnetSB:
			for i++; i < len(b) && b[i] != telnetSE; i++ {
			}
		case b[i] >= telnetWill:
			i++
		}
	}
	return out
}

// text is what came as UTF-8, or taken for Latin-1, which any octets are.
func text(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// said is a text from the network as one line that can be shown.
func said(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r), unicode.IsControl(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1 // among them, what turns the direction of the text around it
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxSaid {
		return string(r[:maxSaid]) + "…"
	}
	return s
}

// Is is a service in the few words that say the most of it: a page's title, or what it says
// it is.
func (s Service) Is() string { return cmp.Or(s.Title, s.Says, s.To) }
