package directory

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-ldap/ldap/v3"
)

var (
	// ErrAway is a directory that does not answer.
	ErrAway = errors.New("the directory does not answer")
	// ErrReader is one that does not let in the account that reads it.
	ErrReader = errors.New("the directory refuses the account that reads it, or its password")
	// ErrNoTLS is one that would only be spoken to in clear.
	ErrNoTLS = errors.New("the directory does not speak TLS there")
	// ErrNowhere is one that has nothing where its people were said to be.
	ErrNowhere = errors.New("there is nothing in the directory where its people are said to be")
	// ErrRefused is a password that is not theirs.
	ErrRefused = errors.New("the directory says that this name and this password do not go together")
	// ErrSeveral is a name that several people have.
	ErrSeveral = errors.New("several people of the directory have this name")
)

// UnknownCertificate is a directory that shows a certificate nobody this computer trusts has
// signed: Shown is the last one it shows, which is the nearest there is to who did.
type UnknownCertificate struct {
	At    string
	Shown *x509.Certificate
	Err   error
}

func (e *UnknownCertificate) Error() string {
	return fmt.Sprintf("%s shows a certificate that nobody this computer trusts has signed: %v", e.At, e.Err)
}
func (e *UnknownCertificate) Unwrap() error { return e.Err }

const (
	// reach is how long one of its servers has to answer before the next is tried, and
	// answers how long each thing asked of it may take.
	reach   = 3 * time.Second
	answers = 10 * time.Second
)

// Directory is one that is asked now and again: the server that answered last is asked first.
type Directory struct {
	Config
	Password string

	mu   sync.Mutex
	last string
}

// Session is a directory being asked, as the account that reads it.
type Session struct {
	Config
	// Address is the server that answered.
	Address  string
	password string
	conn     *ldap.Conn
	stop     func() bool
	// chains are which groups whoever has a main group is in by it, by its SID and those asked.
	chains map[string]map[string]bool
}

// Open reaches one of its servers and says who is asking. It lasts until ctx ends, or Close.
func (d *Directory) Open(ctx context.Context) (*Session, error) {
	if err := d.Check(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	addresses := slices.Clone(d.Addresses)
	if i := slices.Index(addresses, d.last); i > 0 {
		addresses = slices.Insert(slices.Delete(addresses, i, i+1), 0, d.last)
	}
	d.mu.Unlock()
	var failed []error
	for _, a := range addresses {
		s, err := d.open(ctx, a)
		if err == nil {
			d.mu.Lock()
			d.last = a
			d.mu.Unlock()
			return s, nil
		}
		if errors.Is(err, ErrReader) {
			// Nor would the next, and an account that is refused often enough is locked.
			return nil, err
		}
		if failed = append(failed, err); ctx.Err() != nil {
			break
		}
	}
	return nil, errors.Join(failed...)
}

func (d *Directory) open(ctx context.Context, address string) (*Session, error) {
	host, at, err := d.at(address)
	if err != nil {
		return nil, err
	}
	pool, err := d.authorities()
	if err != nil {
		return nil, err
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: pool}
	soon, cancel := context.WithTimeout(ctx, reach)
	defer cancel()
	away := func(err error) error { return fmt.Errorf("%s: %w: %w", at, ErrAway, err) }
	raw, err := (&net.Dialer{}).DialContext(soon, "tcp", at)
	if err != nil {
		return nil, away(err)
	}
	// What a server that says nothing any more is waited for by is the deadline of the
	// connection, since the library has none for a TLS it begins itself.
	deadline, _ := soon.Deadline()
	_ = raw.SetDeadline(deadline)
	var conn *ldap.Conn
	if d.StartTLS {
		conn = ldap.NewConn(raw, false)
		conn.Start()
		err = conn.StartTLS(config)
	} else {
		over := tls.Client(raw, config)
		if err = over.HandshakeContext(soon); err == nil {
			conn = ldap.NewConn(over, true)
			conn.Start()
		}
	}
	if err != nil {
		if conn != nil {
			conn.Close()
		}
		raw.Close()
		return nil, notOver(err, at)
	}
	end := time.Time{}
	if until, ok := ctx.Deadline(); ok {
		end = until
	}
	_ = raw.SetDeadline(end)
	conn.SetTimeout(answers)
	s := &Session{Config: d.Config, Address: at, password: d.Password, conn: conn, chains: map[string]map[string]bool{}}
	s.stop = context.AfterFunc(ctx, func() { raw.Close() })
	if err := s.asReader(); err != nil {
		s.Close()
		return nil, err
	}
	if s.Kind == "" || s.Base == "" {
		root, err := s.Root()
		if err != nil {
			s.Close()
			return nil, err
		}
		if s.Kind == "" {
			s.Kind = root.Kind
		}
		if s.Base == "" {
			s.Base = root.Base
		}
	}
	return s, nil
}

// notOver says why TLS did not begin.
func notOver(err error, at string) error {
	var bad *tls.CertificateVerificationError
	if errors.As(err, &bad) && len(bad.UnverifiedCertificates) > 0 {
		var unknown x509.UnknownAuthorityError
		if errors.As(err, &unknown) {
			return &UnknownCertificate{At: at, Shown: bad.UnverifiedCertificates[len(bad.UnverifiedCertificates)-1], Err: bad.Err}
		}
		return fmt.Errorf("%s: %w", at, bad)
	}
	var not tls.RecordHeaderError
	if errors.As(err, &not) || isCode(err, ldap.LDAPResultProtocolError, ldap.LDAPResultUnavailable, ldap.LDAPResultUnwillingToPerform) {
		return fmt.Errorf("%s: %w: %w", at, ErrNoTLS, err)
	}
	return fmt.Errorf("%s: %w: %w", at, ErrAway, err)
}

// Close lets it go.
func (s *Session) Close() {
	s.stop()
	s.conn.Close()
}

func isCode(err error, codes ...uint16) bool {
	var e *ldap.Error
	return errors.As(err, &e) && slices.Contains(codes, e.ResultCode)
}

// Gone says that it does not answer any more.
func (s *Session) Gone(err error) bool { return s.conn.IsClosing() || errors.Is(err, ErrAway) }

// Looks says why nobody would be found where its people are said to be.
func (s *Session) Looks() error {
	_, _, err := s.search(s.Base, ldap.ScopeBaseObject, "(objectClass=*)", 1)
	if isCode(err, ldap.LDAPResultNoSuchObject, ldap.LDAPResultInvalidDNSyntax) {
		return fmt.Errorf("%w: %s", ErrNowhere, s.Base)
	}
	return err
}

// asked is an error of the directory's, said as one that is away when nothing came back.
func (s *Session) asked(err error) error {
	if err == nil {
		return nil
	}
	if s.conn.IsClosing() || isCode(err, ldap.ErrorNetwork, ldap.LDAPResultBusy, ldap.LDAPResultUnavailable, ldap.LDAPResultTimeout, ldap.LDAPResultTimeLimitExceeded) {
		return fmt.Errorf("%s: %w: %w", s.Address, ErrAway, err)
	}
	return fmt.Errorf("%s: %w", s.Address, err)
}

func (s *Session) asReader() error {
	if s.password == "" {
		return fmt.Errorf("%w: it has none", ErrReader) // which would be nobody, and let in as such
	}
	err := s.conn.Bind(s.Reader, s.password)
	if isCode(err, ldap.LDAPResultInvalidCredentials, ldap.LDAPResultInvalidDNSyntax, ldap.LDAPResultNoSuchObject, ldap.LDAPResultInappropriateAuthentication) {
		return fmt.Errorf("%s: %w: %w", s.Address, ErrReader, err)
	}
	return s.asked(err)
}

// search gives what matches, at most so many: more says that there were others.
func (s *Session) search(base string, scope int, filter string, most int, attributes ...string) (list []*ldap.Entry, more bool, err error) {
	// 1.1 is no attribute at all (RFC 4511, 4.5.1.8).
	if len(attributes) == 0 {
		attributes = []string{"1.1"}
	}
	r, err := s.conn.Search(ldap.NewSearchRequest(base, scope, ldap.NeverDerefAliases, most, int(answers/time.Second), false, filter, attributes, nil))
	if isCode(err, ldap.LDAPResultSizeLimitExceeded) && r != nil {
		return r.Entries, true, nil
	}
	if err != nil {
		return nil, false, s.asked(err)
	}
	if most > 0 && len(r.Entries) > most {
		return r.Entries[:most], true, nil // Samba gives them all
	}
	return r.Entries, false, nil
}

// --- What it says of itself ---

// Root is what a directory says of itself.
type Root struct {
	Kind Kind   `json:"kind"`
	Base string `json:"base"`
	// Vendor is who made it, when it says.
	Vendor string `json:"vendor,omitempty"`
	// Locks is after how many wrong passwords it locks somebody out, 0 when it does not say.
	Locks int `json:"locks,omitempty"`
}

const activeDirectory = "1.2.840.113556.1.4.800" // LDAP_CAP_ACTIVE_DIRECTORY_OID

// Root reads it.
func (s *Session) Root() (Root, error) {
	list, _, err := s.search("", ldap.ScopeBaseObject, "(objectClass=*)", 0, "supportedCapabilities", "defaultNamingContext", "namingContexts", "vendorName")
	if err != nil {
		return Root{}, err
	}
	r := Root{Kind: Other}
	if len(list) == 0 {
		return r, nil
	}
	e := list[0]
	r.Vendor = e.GetAttributeValue("vendorName")
	r.Base = e.GetAttributeValue("defaultNamingContext")
	if slices.Contains(e.GetAttributeValues("supportedCapabilities"), activeDirectory) {
		r.Kind = ActiveDirectory
	}
	if r.Base == "" {
		for _, at := range e.GetAttributeValues("namingContexts") {
			if !strings.HasPrefix(strings.ToLower(at), "cn=") {
				r.Base = at
				break
			}
		}
	}
	return r, nil
}

// Locks is after how many wrong passwords the directory locks somebody out, 0 when it does not
// or does not say.
func (s *Session) Locks() int {
	least := 0
	add := func(v string) {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && (least == 0 || n < least) {
			least = n
		}
	}
	if s.Kind == ActiveDirectory {
		if list, _, err := s.search(s.Base, ldap.ScopeBaseObject, "(objectClass=*)", 0, "lockoutThreshold"); err == nil && len(list) > 0 {
			add(list[0].GetAttributeValue("lockoutThreshold"))
		}
		return least
	}
	if list, _, err := s.search(s.Base, ldap.ScopeWholeSubtree, "(&(objectClass=pwdPolicy)(pwdLockout=TRUE))", 100, "pwdMaxFailure"); err == nil {
		for _, e := range list {
			add(e.GetAttributeValue("pwdMaxFailure"))
		}
	}
	return least
}
