// Package directorytest gives a test a directory: one in memory that speaks LDAP over TLS, as
// an Active Directory or as another does, and those that run.sh starts when
// SNMPLENS_TEST_DIRECTORIES names what it wrote. The same people are in each, so the same
// tests are run on all (Each).
package directorytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"

	"SnmpLens/pkg/directory"
)

// Server is a directory in memory.
type Server struct {
	t        testing.TB
	kind     directory.Kind
	config   *tls.Config
	socket   net.Listener
	startTLS bool

	mu      sync.Mutex
	entries []*entry
	conns   map[net.Conn]bool
	// Binds are the names somebody tried a password for, in order.
	binds []string
}

type entry struct {
	dn       string
	password string
	// attributes are by name as they are written; hidden are those only given to who asks.
	attributes map[string][]string
	closed     directory.Why
}

func (e *entry) values(name string) []string {
	for n, v := range e.attributes {
		if strings.EqualFold(n, name) {
			return v
		}
	}
	return nil
}

func (s *Server) listen(address string) {
	l, err := net.Listen("tcp", address)
	if err != nil {
		s.t.Fatal(err)
	}
	s.mu.Lock()
	s.socket = l
	s.mu.Unlock()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
}

// certificate is one for this computer, by an authority of its own.
func certificate(t testing.TB) (tls.Certificate, string) {
	t.Helper()
	make := func(of, by *x509.Certificate, key, with *ecdsa.PrivateKey) []byte {
		der, err := x509.CreateCertificate(rand.Reader, of, by, &key.PublicKey, with)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	ca, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Example Corp Root CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	signed := make(root, root, ca, ca)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	own := make(&x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "dc1.corp.example"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}, root, key, ca)
	return tls.Certificate{Certificate: [][]byte{own, signed}, PrivateKey: key}, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: signed}))
}

func (s *Server) serve(c net.Conn) {
	raw := c
	s.mu.Lock()
	s.conns[raw] = true
	s.mu.Unlock()
	defer func() {
		raw.Close()
		s.mu.Lock()
		delete(s.conns, raw)
		s.mu.Unlock()
	}()
	secure := !s.startTLS
	if secure {
		c = tls.Server(c, s.config)
	}
	who := "" // nobody
	for {
		p, err := ber.ReadPacket(c)
		if err != nil || len(p.Children) < 2 {
			return
		}
		id, _ := p.Children[0].Value.(int64)
		op := p.Children[1]
		answer := func(tag int, code uint16, text string, more ...*ber.Packet) {
			r := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ber.Tag(tag), nil, "")
			r.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, uint64(code), ""))
			r.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
			r.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, text, ""))
			send(c, id, r, more...)
		}
		switch int(op.Tag) {
		case ldap.ApplicationBindRequest:
			dn, _ := op.Children[1].Value.(string)
			password := op.Children[2].Data.String()
			if !secure {
				answer(ldap.ApplicationBindResponse, ldap.LDAPResultStrongAuthRequired, "in clear")
				continue
			}
			code, text, control := s.bind(dn, password)
			if who = ""; code == ldap.LDAPResultSuccess {
				who = dn
			}
			answer(ldap.ApplicationBindResponse, code, text, control...)
		case ldap.ApplicationUnbindRequest:
			return
		case ldap.ApplicationExtendedRequest:
			if secure {
				answer(ldap.ApplicationExtendedResponse, ldap.LDAPResultProtocolError, "")
				continue
			}
			answer(ldap.ApplicationExtendedResponse, ldap.LDAPResultSuccess, "")
			c, secure = tls.Server(c, s.config), true
		case ldap.ApplicationSearchRequest:
			found, code := s.search(op, who)
			for _, e := range found {
				send(c, id, e)
			}
			if s.kind == directory.ActiveDirectory && who != "" {
				ref := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultReference, nil, "")
				ref.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "ldap://corp.example/CN=Configuration,"+Base, ""))
				send(c, id, ref)
			}
			answer(ldap.ApplicationSearchResultDone, code, "")
		default:
			s.t.Errorf("the directory was asked to do %d, which writes in it or is not expected", op.Tag)
			return
		}
	}
}

func send(c io.Writer, id int64, p *ber.Packet, controls ...*ber.Packet) {
	e := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
	e.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, ""))
	e.AppendChild(p)
	if len(controls) > 0 {
		of := ber.Encode(ber.ClassContext, ber.TypeConstructed, 0, nil, "")
		for _, x := range controls {
			of.AppendChild(x)
		}
		e.AppendChild(of)
	}
	_, _ = c.Write(e.Bytes())
}

func (s *Server) at(dn string) *entry {
	for _, e := range s.entries {
		if strings.EqualFold(e.dn, dn) {
			return e
		}
	}
	return nil
}

func (s *Server) bind(dn, password string) (code uint16, text string, controls []*ber.Packet) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binds = append(s.binds, dn)
	if password == "" {
		return ldap.LDAPResultSuccess, "", nil // as nobody, which is what makes it dangerous
	}
	no := func(data string) (uint16, string, []*ber.Packet) {
		if s.kind != directory.ActiveDirectory {
			return ldap.LDAPResultInvalidCredentials, "", nil
		}
		return ldap.LDAPResultInvalidCredentials, "80090308: LdapErr: DSID-0C0903A9, comment: AcceptSecurityContext error, data " + data + ", v1db1", nil
	}
	e := s.at(dn)
	switch {
	case e != nil && e.closed == directory.Locked:
		return no("775")
	case e == nil || e.password == "" || e.password != password:
		return no("52e")
	case s.kind != directory.ActiveDirectory && e.closed == directory.Password:
		// It lets them in, to change it and do nothing else.
		v := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
		v.AppendChild(ber.NewInteger(ber.ClassContext, ber.TypePrimitive, 1, int64(ldap.BeheraChangeAfterReset), ""))
		control := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
		control.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, ldap.ControlTypeBeheraPasswordPolicy, ""))
		control.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, string(v.Bytes()), ""))
		return ldap.LDAPResultSuccess, "", []*ber.Packet{control}
	case e.closed == directory.Password:
		return no("773")
	case e.closed == directory.Disabled:
		return no("533")
	case e.closed == directory.Over:
		return no("701")
	}
	return ldap.LDAPResultSuccess, "", nil
}

func (s *Server) search(op *ber.Packet, who string) (found []*ber.Packet, code uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base, _ := op.Children[0].Value.(string)
	scope, _ := op.Children[1].Value.(int64)
	most, _ := op.Children[3].Value.(int64)
	var asked []string
	for _, a := range op.Children[7].Children {
		name, _ := a.Value.(string)
		asked = append(asked, name)
	}
	give := func(dn string, e *entry) {
		p := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultEntry, nil, "")
		p.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, dn, ""))
		all := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
		for _, name := range slices.Sorted(maps.Keys(e.attributes)) {
			if !slices.ContainsFunc(asked, func(a string) bool { return strings.EqualFold(a, name) }) {
				continue
			}
			one := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
			one.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, name, ""))
			set := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
			for _, v := range e.attributes[name] {
				set.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, v, ""))
			}
			one.AppendChild(set)
			all.AppendChild(one)
		}
		p.AppendChild(all)
		found = append(found, p)
	}
	if base == "" && scope == ldap.ScopeBaseObject {
		give("", s.root())
		return found, ldap.LDAPResultSuccess
	}
	if who == "" {
		return nil, ldap.LDAPResultInsufficientAccessRights
	}
	if s.at(base) == nil {
		return nil, ldap.LDAPResultNoSuchObject
	}
	for _, e := range s.entries {
		under := strings.HasSuffix(strings.ToLower(","+e.dn), strings.ToLower(","+base))
		if scope == ldap.ScopeBaseObject {
			under = strings.EqualFold(e.dn, base)
		}
		if !under || !s.matches(e, op.Children[6]) {
			continue
		}
		if most > 0 && len(found) == int(most) {
			return found, ldap.LDAPResultSizeLimitExceeded
		}
		give(e.dn, e)
	}
	return found, ldap.LDAPResultSuccess
}

func (s *Server) root() *entry {
	if s.kind == directory.ActiveDirectory {
		return &entry{attributes: map[string][]string{"defaultNamingContext": {Base}, "namingContexts": {"CN=Configuration," + Base, Base},
			"supportedCapabilities": {"1.2.840.113556.1.4.800", "1.2.840.113556.1.4.1670"}}}
	}
	return &entry{attributes: map[string][]string{"namingContexts": {"cn=config", Base}}}
}

// matches is a filter (RFC 4511, 4.5.1.7).
func (s *Server) matches(e *entry, f *ber.Packet) bool {
	each := func(p *ber.Packet) bool { return s.matches(e, p) }
	str := func(p *ber.Packet) string { return p.Data.String() }
	switch f.Tag {
	case ldap.FilterAnd:
		return !slices.ContainsFunc(f.Children, func(p *ber.Packet) bool { return !each(p) })
	case ldap.FilterOr:
		return slices.ContainsFunc(f.Children, each)
	case ldap.FilterNot:
		return !each(f.Children[0])
	case ldap.FilterPresent:
		return strings.EqualFold(str(f), "objectClass") || len(e.values(str(f))) > 0
	case ldap.FilterEqualityMatch:
		return slices.ContainsFunc(e.values(str(f.Children[0])), func(v string) bool { return strings.EqualFold(v, str(f.Children[1])) })
	case ldap.FilterSubstrings:
		return slices.ContainsFunc(e.values(str(f.Children[0])), func(v string) bool {
			v = strings.ToLower(v)
			return !slices.ContainsFunc(f.Children[1].Children, func(p *ber.Packet) bool { return !strings.Contains(v, strings.ToLower(str(p))) })
		})
	case ldap.FilterExtensibleMatch:
		rule, value := "", ""
		for _, c := range f.Children {
			switch c.Tag {
			case ldap.MatchingRuleAssertionMatchingRule:
				rule = str(c)
			case ldap.MatchingRuleAssertionMatchValue:
				value = str(c)
			}
		}
		if s.kind != directory.ActiveDirectory || rule != "1.2.840.113556.1.4.1941" {
			s.t.Errorf("the directory was asked by the rule %q, which it has not", rule)
			return false
		}
		return s.chained(e.dn, value, 0)
	}
	s.t.Errorf("the directory was asked by a filter of kind %d", f.Tag)
	return false
}

func (s *Server) chained(dn, group string, depth int) bool {
	g := s.at(group)
	if g == nil || depth > 10 {
		return false
	}
	return slices.ContainsFunc(g.values("member"), func(m string) bool { return strings.EqualFold(m, dn) || s.chained(dn, m, depth+1) })
}

// --- What a test does to it ---

func (s *Server) change(name string, do func(*entry)) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if slices.ContainsFunc(append(e.values("sAMAccountName"), append(e.values("uid"), e.values("cn")...)...), func(v string) bool { return strings.EqualFold(v, name) }) {
			do(e)
			return
		}
	}
	s.t.Fatalf("nobody and nothing is called %s in the directory", name)
}

// Close has somebody not let in any more, and "" has them be again.
func (s *Server) Close(name string, why directory.Why) {
	s.change(name, func(e *entry) {
		e.closed = why
		if s.kind == directory.ActiveDirectory {
			e.attributes["userAccountControl"] = []string{map[bool]string{true: "514", false: "512"}[why == directory.Disabled]}
			e.attributes["accountExpires"] = []string{map[bool]string{true: "134000000000000000", false: "9223372036854775807"}[why == directory.Over]}
			return
		}
		if delete(e.attributes, "pwdAccountLockedTime"); why == directory.Disabled {
			e.attributes["pwdAccountLockedTime"] = []string{"000001010000Z"}
		}
	})
}

// Password changes somebody's.
func (s *Server) Password(name, password string) {
	s.change(name, func(e *entry) {
		e.password = password
		for _, of := range []string{"pwdLastSet", "pwdChangedTime"} {
			if v := e.attributes[of]; v != nil {
				n, _ := strconv.ParseInt(strings.TrimSuffix(v[0], "Z"), 10, 64)
				e.attributes[of] = []string{strconv.FormatInt(n+1, 10) + v[0][len(strings.TrimSuffix(v[0], "Z")):]}
			}
		}
	})
}

// Joins puts somebody in a group, and Leaves takes them out of it.
func (s *Server) Joins(name, group string)  { s.member(name, group, true) }
func (s *Server) Leaves(name, group string) { s.member(name, group, false) }

func (s *Server) member(name, group string, in bool) {
	dn := ""
	s.change(name, func(e *entry) { dn = e.dn })
	s.change(group, func(g *entry) {
		for _, of := range []string{"member", "uniqueMember"} {
			if v, ok := g.attributes[of]; ok {
				v = slices.DeleteFunc(slices.Clone(v), func(m string) bool { return strings.EqualFold(m, dn) })
				if in {
					v = append(v, dn)
				}
				g.attributes[of] = v
			}
		}
	})
}

// Rename has a group, or somebody, be called otherwise.
func (s *Server) Rename(name, to string) {
	was, is := "", ""
	s.change(name, func(e *entry) {
		was = e.dn
		attribute, rest, _ := strings.Cut(e.dn, "=")
		_, rest, _ = strings.Cut(rest, ",")
		e.dn = attribute + "=" + to + "," + rest
		for _, of := range []string{"cn", "uid", "sAMAccountName"} {
			if _, ok := e.attributes[of]; ok {
				e.attributes[of] = []string{to}
			}
		}
		is = e.dn
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		for _, of := range []string{"member", "uniqueMember"} {
			for i, m := range e.attributes[of] {
				if m == was {
					e.attributes[of][i] = is
				}
			}
		}
	}
}

// Removes takes somebody or something away, and New puts somebody there who was not.
func (s *Server) Removes(name string) {
	dn := ""
	s.change(name, func(e *entry) { dn = e.dn })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = slices.DeleteFunc(s.entries, func(e *entry) bool { return e.dn == dn })
}

// Down has it answer nobody any more, and Up answer again where it did.
func (s *Server) Down() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.socket.Close()
	for c := range s.conns {
		c.Close()
	}
}

func (s *Server) Up() { s.listen(s.socket.Addr().String()) }

// Tried is how many times a password was tried for somebody.
func (s *Server) Tried(name string) (n int) {
	dn := ""
	s.change(name, func(e *entry) { dn = e.dn })
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.binds {
		if strings.EqualFold(b, dn) {
			n++
		}
	}
	return n
}

func (s *Server) add(dn, password string, attributes map[string][]string) *entry {
	e := &entry{dn: dn, password: password, attributes: attributes}
	s.entries = append(s.entries, e)
	return e
}

func number(n int) string { return fmt.Sprintf("%016d", n) }
