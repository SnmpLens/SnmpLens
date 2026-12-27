package team

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/remote"
	"SnmpLens/pkg/netaddr"
)

// Protocol is what the two sides say they speak, before anything else: what
// connects by mistake is turned away without a word being read.
const Protocol = "snmplens"

// How often each side says that it is there, and how long the other waits before
// it takes it for gone: a window longer than a phone's network takes to change
// mast, a server longer still, since coming back costs a window more.
const (
	Beat          = 10 * time.Second
	windowSilence = 25 * time.Second
	ServerSilence = time.Minute
)

// Server is where a server is, and who comes to it.
type Server struct {
	// Address is a host and a port.
	Address string
	// Trust is the certificate it is known by, as it is sent: a server makes its
	// own, which no authority knows. Without one, the computer's authorities are
	// asked, as for any site.
	Trust []byte
	// Known says that this computer came to it before, one way or the other.
	Known          bool
	User, Password string
	// Token takes the place of the password once the server has given one, and
	// Keep asks for one that lasts longer than this window.
	Token string
	Keep  bool
	// Invite lets this computer in where only those that are known come in.
	Invite string
	// Browser has a provider say who they are, in their browser, and Another has them choose
	// there who they come in as.
	Browser, Another bool
	// Locked has the server ask who is there, whatever the token says.
	Locked bool
	// Holds keeps the connection of a server this window cannot talk to, which gives it its
	// update all the same (VersionError).
	Holds bool
	// Answer goes on from what the server asked for after the password.
	Answer Answer
	// From is what this computer is called, and Computer its key (NewComputer), by which the
	// server knows it again. Without one it is another computer each time.
	From, Computer string
	// Dial reaches it, the network when nil: a test puts a distance there.
	Dial func(ctx context.Context, address string) (net.Conn, error)
	// authorities are the computer's when nil: a test has its own.
	authorities *x509.CertPool
}

// Fingerprint is a certificate's, as a person compares it with the one the
// server says: its SHA-256, in pairs.
func Fingerprint(certificate []byte) string {
	sum := sha256.Sum256(certificate)
	pairs := make([]string, len(sum))
	for i, b := range sum {
		pairs[i] = hex.EncodeToString([]byte{b})
	}
	return strings.ToUpper(strings.Join(pairs, ":"))
}

// Untrusted is a server that shows a certificate it is not known by. A person
// compares its Fingerprint with what the server says, and it is known by Trust from
// then on.
type Untrusted struct {
	// Shown is the certificate.
	Shown []byte
	// Changed says that the server was known by something else: by another
	// certificate, or by the authorities of this computer.
	Changed bool
	// Vouched says that those authorities vouch for this one.
	Vouched bool
	// Why is what is wrong with it, when it could not be trusted whatever anybody
	// says of it.
	Why error
}

// Trust is what the server is known by once a person said that it is the one: the
// certificate itself, or nothing when an authority vouches for it, as it will for the
// one that takes its place in some weeks.
func (u *Untrusted) Trust() []byte {
	if u.Vouched {
		return nil
	}
	return u.Shown
}

func (u *Untrusted) Error() string {
	switch {
	case u.Why != nil:
		return "the server's certificate cannot be used: " + u.Why.Error()
	case u.Changed:
		return "the server does not show the certificate it is known by, but " + Fingerprint(u.Shown)
	}
	return "nobody has vouched for the server's certificate, " + Fingerprint(u.Shown)
}

func (*Untrusted) ErrorCode() string { return "untrusted" }

// VersionError is a server this window cannot talk to.
type VersionError struct {
	Server, Window string
	// Newer says that it is this window that is behind.
	Newer bool
	// Client is the connection, for whoever asked to hold it (Server.Holds) and closes it:
	// UpdateOffer and UpdatePart are all it answers.
	Client *remote.Client
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("the server runs SnmpLens %s, which this window, %s, cannot talk to: install %s here", e.Server, e.Window, e.Server)
}
func (*VersionError) ErrorCode() string { return Other.Code }

// Is has it be Other, whatever the versions.
func (*VersionError) Is(target error) bool { return target == error(Other) }

func (s Server) config(host string) (*tls.Config, error) {
	mine, err := shows(s.Computer)
	if err != nil {
		return nil, err
	}
	c := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{Protocol}, ServerName: host, RootCAs: s.authorities, Certificates: []tls.Certificate{mine}}
	if s.Trust == nil {
		return c, nil
	}
	known, err := x509.ParseCertificate(s.Trust)
	if err != nil {
		return nil, fmt.Errorf("the certificate kept for this server cannot be read: %w", err)
	}
	// It is its own authority, and the only one; the name it goes by is its own,
	// whatever address it is reached at.
	c.RootCAs = x509.NewCertPool()
	c.RootCAs.AddCert(known)
	switch {
	case len(known.DNSNames) > 0:
		c.ServerName = strings.Replace(known.DNSNames[0], "*", "any", 1)
	case len(known.IPAddresses) > 0:
		c.ServerName = known.IPAddresses[0].String()
	}
	return c, nil
}

// connect reaches the server and checks that it is the one: nothing has been
// said to it of anybody yet.
func (s Server) connect(ctx context.Context) (net.Conn, error) {
	host, _, err := net.SplitHostPort(s.Address)
	if err != nil {
		return nil, err
	}
	config, err := s.config(host)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dial := s.Dial
	if dial == nil {
		dial = func(ctx context.Context, address string) (net.Conn, error) {
			return (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", address)
		}
	}
	raw, err := dial(ctx, s.Address)
	if err != nil {
		return nil, unreached(err, false)
	}
	conn := tls.Client(remote.Watched(raw, windowSilence), config)
	err = conn.HandshakeContext(ctx)
	if err != nil && (s.Known || s.Trust != nil) && (errors.Is(err, io.EOF) || netaddr.Reset(err)) {
		// It was the server the last time, and what is there said nothing at all: one
		// that stops, or has too many at its door.
		raw.Close()
		return nil, &notReached{Away, err}
	}
	if err == nil && conn.ConnectionState().NegotiatedProtocol != Protocol {
		// A web server an authority vouches for would be told the password.
		err = errors.New("it speaks another protocol")
	}
	if err != nil {
		raw.Close()
		var bad *tls.CertificateVerificationError
		if !errors.As(err, &bad) || len(bad.UnverifiedCertificates) == 0 {
			return nil, unreached(err, true)
		}
		return nil, s.untrusted(host, bad.UnverifiedCertificates)
	}
	return conn, nil
}

// Reach says whether the server is there, and is the one, without saying who asks.
func (s Server) Reach(ctx context.Context) error {
	conn, err := s.connect(ctx)
	if err == nil {
		conn.Close()
	}
	return err
}

// notReached is a server nothing was said to: why, for a person, and what it came as.
type notReached struct {
	*Refusal
	err error
}

func (n *notReached) Error() string { return n.Text + ": " + n.err.Error() }
func (n *notReached) Unwrap() error { return n.err }

// unreached is why there is no connection, answered saying that something did answer.
func unreached(err error, answered bool) error {
	var name *net.DNSError
	var late net.Error
	why := Away
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &name):
		if name.IsNotFound {
			why = NoName
		}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &late) && late.Timeout():
		why = Silent
	case answered:
		why = NotServer
	case netaddr.Refused(err):
		why = NotListening
	}
	return &notReached{why, err}
}

// untrusted says what is known of a certificate the server is not known by, which it
// showed with those that lead to an authority.
func (s Server) untrusted(host string, shown []*x509.Certificate) *Untrusted {
	seen := shown[0]
	u := &Untrusted{Shown: seen.Raw, Changed: (s.Known || s.Trust != nil) && !bytes.Equal(seen.Raw, s.Trust)}
	if s.Trust != nil {
		// Only that one was asked about.
		between := x509.NewCertPool()
		for _, c := range shown[1:] {
			between.AddCert(c)
		}
		_, err := seen.Verify(x509.VerifyOptions{Roots: s.authorities, Intermediates: between, DNSName: host})
		if u.Vouched = err == nil; u.Vouched {
			return u
		}
	}
	// What nobody can vouch for: one that is over, or that says no name.
	c, err := (Server{Trust: seen.Raw}).config(host)
	if err == nil {
		_, err = seen.Verify(x509.VerifyOptions{Roots: c.RootCAs, DNSName: c.ServerName})
	}
	u.Why = err
	return u
}

// Come connects to the server, and says who is there only once it is known to be
// the one. say gives the words of an error by its code, nil for those it comes
// with.
func (s Server) Come(ctx context.Context, version string, onEvent func(string, []json.RawMessage), say func(code string) string) (*remote.Client, Welcome, error) {
	conn, err := s.connect(ctx)
	if err != nil {
		return nil, Welcome{}, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var shown []byte
	if t, ok := conn.(*tls.Conn); ok {
		shown = t.ConnectionState().PeerCertificates[0].Raw
	}
	words := func(code, text string, more json.RawMessage) error {
		if say != nil {
			if w := say(code); w != "" {
				text = w
			}
		}
		no := &Refusal{Code: code, Text: text}
		var m More
		if more != nil && json.Unmarshal(more, &m) == nil {
			if m.Ask != nil {
				m.Ask.Shown = shown
			}
			return &Held{no, m}
		}
		return no
	}
	login := Login{Team: Number, Version: version, From: s.From, User: s.User, Password: s.Password, Token: s.Token, Keep: s.Keep, Invite: s.Invite, Browser: s.Browser, Another: s.Another, Locked: s.Locked, Answer: s.Answer}
	c, err := remote.Join(conn, login, onEvent, words, words(Away.Code, Away.Text, nil))
	if err != nil {
		return nil, Welcome{}, errors.Join(err, ctx.Err())
	}
	var w Welcome
	if err := json.Unmarshal(c.Hello().Guest, &w); err != nil {
		c.Close()
		return nil, w, fmt.Errorf("the server does not say who it let in: %w", err)
	}
	if w.Team != Number {
		other := &VersionError{Server: c.Hello().Version, Window: version, Newer: w.Team > Number}
		if s.Holds {
			c.Beat(Beat)
			other.Client = c
		} else {
			c.Close()
		}
		return nil, w, other
	}
	w.Shown = shown
	c.Beat(Beat)
	return c, w, nil
}

// State is where a Link is.
type State struct {
	Connected bool
	// Since is when it was connected, or lost; Come that it has been connected
	// since it was opened.
	Since time.Time
	Come  bool
	// Welcome is what the server last said of who is here, Version what it runs.
	Welcome
	Version string
	// Err is why it is not connected, and Next when it is tried again. With
	// none it is not: somebody has something to do first (Blocked).
	Err  error
	Next time.Time
	// Locked says that nothing is to be shown until somebody said who they are: they locked
	// the window or left it alone, whether or not the server could be told yet.
	Locked bool
}

// Blocked says that trying again changes nothing until a person has.
func (s State) Blocked() bool { return !s.Connected && s.Err != nil && s.Next.IsZero() }

// Link is a window's connection to its server, made again each time it is lost.
type Link struct {
	Version string
	// Event is told what the server says, in order. Arrived is given each
	// connection, and reads what this window shows before anybody is told that
	// there is one. Changed is told
	// of each change of the state; Kept of a token to come back with, "" for one
	// that is worth nothing any more. Say gives the words of an error's code.
	Event   func(name string, data []json.RawMessage)
	Arrived func(ctx context.Context, c *remote.Client, w Welcome) error
	Changed func(State)
	Kept    func(token string)
	Say     func(code string) string

	mu    sync.Mutex
	at    Server
	state State
	now   *remote.Client
	// held is the connection of a server this window cannot talk to (Updates).
	held  *remote.Client
	wake  chan struct{}
	stop  context.CancelFunc
	ended chan struct{}
}

// Open begins to connect to s, and goes on until Close, after which it can be opened again.
func (l *Link) Open(s Server) {
	ctx, stop := context.WithCancel(context.Background())
	l.mu.Lock()
	l.at, l.state = s, State{Since: time.Now()}
	l.mu.Unlock()
	l.stop, l.ended, l.wake = stop, make(chan struct{}), make(chan struct{}, 1)
	go func() {
		defer close(l.ended)
		l.run(ctx)
	}()
}

// Close leaves the server.
func (l *Link) Close() {
	l.stop()
	<-l.ended
	l.hold(nil)
	// It is ended by what was just stopped too, but a moment later, and would be given for a
	// connection meanwhile.
	l.mu.Lock()
	c := l.now
	l.now = nil
	l.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

// hold keeps the connection of a server this window cannot talk to in the place of the one
// there was.
func (l *Link) hold(c *remote.Client) {
	l.mu.Lock()
	was := l.held
	l.held = c
	l.mu.Unlock()
	if was != nil && was != c {
		was.Close()
	}
}

// Updates is a connection that UpdateOffer and UpdatePart are asked by: the one there is,
// or the one of a server this window cannot talk to, made again when it ended meanwhile.
func (l *Link) Updates(ctx context.Context) (*remote.Client, error) {
	l.mu.Lock()
	at, connected := l.at, l.state.Connected
	here := []*remote.Client{l.held}
	if connected {
		here = []*remote.Client{l.now}
	}
	l.mu.Unlock()
	for _, c := range here {
		if c != nil && c.Err() == nil {
			return c, nil
		}
	}
	if connected || !errors.Is(l.State().Err, Other) {
		return nil, l.Words(Away)
	}
	at.Holds = true
	c, _, err := at.Come(ctx, l.Version, nil, l.Say)
	var other *VersionError
	if errors.As(err, &other) {
		l.hold(other.Client)
		return other.Client, nil
	}
	if err == nil {
		// It was changed for one this window can talk to.
		c.Close()
		l.Retry()
		return nil, l.Words(Away)
	}
	return nil, err
}

// State is where it is now.
func (l *Link) State() State {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

// Retry tries now rather than when it was going to.
func (l *Link) Retry() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// SignIn tries again with a password: after a token that is worth nothing any
// more, or a password that was refused. invite is the code that lets this computer in, ""
// without one.
func (l *Link) SignIn(user, password, invite string, keep bool) {
	l.mu.Lock()
	l.at.User, l.at.Password, l.at.Token, l.at.Invite, l.at.Keep, l.at.Answer = user, password, "", invite, keep, Answer{}
	l.at.Browser = false
	l.mu.Unlock()
	l.Retry()
}

// SignInByBrowser is SignIn without a name nor a password: the server gives an address where
// a provider asks who they are, and another has them choose who they come in as.
func (l *Link) SignInByBrowser(another bool, invite string, keep bool) {
	l.mu.Lock()
	l.at.User, l.at.Password, l.at.Token, l.at.Invite, l.at.Keep, l.at.Answer = "", "", "", invite, keep, Answer{}
	l.at.Browser, l.at.Another = true, another
	l.mu.Unlock()
	// What stood in the way is over, and what comes next is to have their browser opened.
	l.set(func(s *State) { s.Err, s.Next = nil, time.Time{} })
	l.Retry()
}

// Lock shuts the window until the server was told who is there: at once, whether or not it
// can be reached.
func (l *Link) Lock() {
	l.mu.Lock()
	l.at.Locked, l.state.Locked = true, true
	c := l.now
	l.mu.Unlock()
	if c != nil {
		c.Close()
	}
	l.Retry()
}

// Reply tries again with what the server asked for.
func (l *Link) Reply(a Answer) {
	l.mu.Lock()
	l.at.Password, l.at.Browser, l.at.Answer = "", false, a // and not the token, which a window that is locked has
	l.mu.Unlock()
	l.Retry()
}

// ComeBackBy takes the token a server gave for the one this connection came in by,
// which is worth nothing any more: its owner has changed their password.
func (l *Link) ComeBackBy(token string) {
	l.mu.Lock()
	was := l.at.Token
	l.mu.Unlock()
	l.keep(was, token)
}

// Trust tries again a server that shows another certificate than the one it is
// known by, once a person has said that it is the one.
func (l *Link) Trust(certificate []byte) {
	l.mu.Lock()
	l.at.Trust = certificate
	l.mu.Unlock()
	l.Retry()
}

// Words is a refusal in the words of whoever is at the window.
func (l *Link) Words(r *Refusal) error {
	if l.Say != nil {
		if w := l.Say(r.Code); w != "" {
			return &Refusal{r.Code, w}
		}
	}
	return r
}

func (l *Link) set(change func(*State)) {
	l.mu.Lock()
	change(&l.state)
	now := l.state
	l.mu.Unlock()
	if l.Changed != nil {
		l.Changed(now)
	}
}

// After a connection was lost it is tried a second later, then twice as long
// after each failure, none of them at the very moment the others are: every
// window of a server that starts again is trying.
const (
	firstRetry = time.Second
	lastRetry  = 30 * time.Second
	slowRetry  = time.Minute
)

func (l *Link) run(ctx context.Context) {
	wait := time.Duration(0)
	for ctx.Err() == nil {
		done, err := l.come(ctx)
		if err == nil {
			wait = 0
			select {
			case <-done:
			case <-ctx.Done():
			}
			err = l.Words(Away)
		}
		wait = min(max(2*wait, firstRetry), lastRetry)
		next := time.Now().Add(wait + rand.N(wait))
		if errors.Is(err, TooMany) {
			next = time.Now().Add(slowRetry)
		}
		if blocks(err) {
			next = time.Time{}
		}
		if errors.Is(err, TooLate) && l.resumes() {
			next = time.Now() // what they were asked is asked again
		}
		if ctx.Err() != nil {
			return
		}
		// Whoever is signed in is asked nothing, unless their window is locked.
		locked := AskOf(err) != nil && l.resumes() || errors.Is(err, IsLocked)
		l.set(func(s *State) {
			if s.Connected {
				s.Connected, s.Since = false, time.Now()
			}
			s.Err, s.Next = err, next
			s.Locked = s.Locked || locked
		})
		var due <-chan time.Time
		if !next.IsZero() {
			due = time.After(time.Until(next))
		}
		select {
		case <-due:
		case <-l.wake:
		case <-ctx.Done():
		}
	}
}

// resumes says that this computer is signed in, as far as it knows.
func (l *Link) resumes() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.at.Token != ""
}

// blocks says a person has something to do before it is worth trying again.
func blocks(err error) bool {
	var u *Untrusted
	if errors.As(err, &u) {
		return true
	}
	if AskOf(err) != nil {
		return true
	}
	for _, r := range []*Refusal{Refused, Disabled, SignedOut, Locked, TooLate, NotKnown, BadInvite, Other, NoGroup, PasswordThere, ClosedThere,
		// Their browser is not opened by itself some minutes later.
		NoProvider, ProviderAway, ProviderSaidNo, NoAnswerOfIt, NotAsked, SomebodyElse, NoClaim, TooManyClaims, Nameless, NameTaken} {
		if errors.Is(err, r) {
			return true
		}
	}
	return false
}

// come connects, reads what the window shows, and says that it is there.
func (l *Link) come(ctx context.Context) (<-chan struct{}, error) {
	l.mu.Lock()
	at := l.at
	l.at.Answer = Answer{} // which is good once
	l.mu.Unlock()
	if at.Token == "" && at.Password == "" && !at.Browser && at.Answer.Ticket == "" {
		// Nothing to come in with, which the server need not be told.
		return nil, l.Words(SignedOut)
	}
	at.Holds = true
	c, w, err := at.Come(ctx, l.Version, l.Event, l.Say)
	var other *VersionError
	if errors.As(err, &other) {
		l.hold(other.Client)
	} else {
		l.hold(nil)
	}
	if err != nil {
		if errors.Is(err, SignedOut) && at.Token != "" {
			l.keep(at.Token, "")
		}
		return nil, err
	}
	stop := context.AfterFunc(ctx, c.Close)
	if w.Token != "" {
		l.keep(at.Token, w.Token)
	}
	l.mu.Lock()
	locked := l.at.Locked && !at.Locked // while this was on its way
	if !locked {
		l.now, l.at.Invite, l.at.Locked = c, "", false
	}
	l.mu.Unlock()
	if locked {
		stop()
		c.Close()
		return nil, l.Words(IsLocked)
	}
	if l.Arrived != nil {
		if err := l.Arrived(ctx, c, w); err != nil {
			stop()
			c.Close()
			return nil, err
		}
	}
	l.set(func(s *State) {
		*s = State{Connected: true, Come: true, Since: time.Now(), Welcome: w, Version: c.Hello().Version, Locked: l.at.Locked}
	})
	return c.Done(), nil
}

// keep has the next coming in be by token, and not by the password, which is
// forgotten: was is the one it takes the place of, unless somebody has signed in
// otherwise meanwhile.
func (l *Link) keep(was, token string) {
	l.mu.Lock()
	if l.at.Token != was {
		l.mu.Unlock()
		return
	}
	l.at.Token = token
	if token != "" {
		l.at.Password, l.at.Browser = "", false
	}
	l.mu.Unlock()
	if l.Kept != nil {
		l.Kept(token)
	}
}
