package directorytest

import (
	"crypto/tls"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"SnmpLens/pkg/directory"
)

// Base is where the people of every directory here are.
const Base = "DC=corp,DC=example"

// Who is in each of them (run.sh gives the same to those that run). Everybody has Right for a
// password but Reader, who reads the directory.
const (
	Right      = "Correct-horse-9"
	JaneMail   = "jane.doe@example.com" // what Jane comes in to Windows by, in an Active Directory
	ReaderPass = "Service-pass-7"

	Jane    = "jdoe"        // in net-admins
	Bob     = "bob"         // in paris-team, which is in net-operators, which is in net-readers
	Zoe     = "zoe"         // Zoé Müller, in lyon-team, which is in net-readers
	Odd     = "josé.o'neil" // José O'Neil (x*), in lyon-team as well
	Gone    = "gone"        // in lyon-team, and switched off
	Stale   = "stale"       // in lyon-team, and has to change their password
	NoGroup = "nogroup"     // in none
	// Primary is of an Active Directory alone: everybody-net is their main group, and
	// lyon-team's too is all-staff, which is in net-guests.
	Primary = "primary"

	Admins    = "net-admins"
	Operators = "net-operators"
	Readers   = "net-readers"
	Paris     = "paris-team"
	Lyon      = "lyon-team"
	Everybody = "everybody-net"
	Guests    = "net-guests"
)

// Bench is a directory a test is given.
type Bench struct {
	directory.Config
	Password string
	// Server is the one in memory, nil for one that runs elsewhere.
	Server *Server
}

// Directory is it, to be asked.
func (b *Bench) Directory() *directory.Directory {
	return &directory.Directory{Config: b.Config, Password: b.Password}
}

// Each runs a test on a directory of each kind: those in memory, and those that run.
func Each(t *testing.T, test func(t *testing.T, b *Bench)) {
	for _, kind := range []directory.Kind{directory.ActiveDirectory, directory.Other} {
		t.Run(string(kind)+" in memory", func(t *testing.T) { test(t, New(t, kind)) })
		t.Run(string(kind)+" that runs", func(t *testing.T) {
			at := os.Getenv("SNMPLENS_TEST_DIRECTORIES")
			if at == "" {
				t.Skip("SNMPLENS_TEST_DIRECTORIES names no directory that runs (run.sh)")
			}
			raw, err := os.ReadFile(filepath.Join(at, string(kind)+".json"))
			b := &Bench{Password: ReaderPass}
			if err == nil {
				err = json.Unmarshal(raw, &b.Config)
			}
			if err != nil {
				t.Fatal(err)
			}
			ca, err := os.ReadFile(filepath.Join(at, "ca.pem"))
			if err != nil {
				t.Fatal(err)
			}
			b.Authorities = string(ca)
			test(t, b)
		})
	}
}

// New starts one in memory.
func New(t testing.TB, kind directory.Kind) *Bench { return start(t, kind, false) }

// NewStartTLS is New of one that begins in clear.
func NewStartTLS(t testing.TB, kind directory.Kind) *Bench { return start(t, kind, true) }

func start(t testing.TB, kind directory.Kind, startTLS bool) *Bench {
	t.Helper()
	own, ca := certificate(t)
	s := &Server{t: t, kind: kind, config: &tls.Config{Certificates: []tls.Certificate{own}}, startTLS: startTLS, conns: map[net.Conn]bool{}}
	b := &Bench{Password: ReaderPass, Server: s, Config: directory.Config{StartTLS: startTLS, Authorities: ca}}
	if kind == directory.ActiveDirectory {
		s.fillAD()
		b.Reader = "CN=svc-snmplens,OU=People," + Base
	} else {
		s.fillOther()
		b.Reader = "uid=svc,OU=People," + Base
	}
	s.listen("127.0.0.1:0")
	t.Cleanup(s.Down)
	b.Addresses = []string{s.socket.Addr().String()}
	return b
}

var people = []struct{ name, called string }{{Jane, "Jane Doe"}, {Bob, "Bob Martin"}, {Zoe, "Zoé Müller"}, {Odd, "José O'Neil (x*)"},
	{Gone, "Gone Away"}, {Stale, "Stale Pass"}, {NoGroup, "No Group"}}

func (s *Server) fillAD() {
	s.add(Base, "", map[string][]string{"objectClass": {"domain"}, "lockoutThreshold": {"5"}})
	sid := func(n int) string {
		return "\x01\x05\x00\x00\x00\x00\x00\x05\x15\x00\x00\x00domain-of-it" + string([]byte{byte(n), byte(n >> 8), 0, 0})
	}
	n := 1100
	person := func(name, called, main string) *entry {
		n++
		return s.add("CN="+called+",OU=People,"+Base, Right, map[string][]string{"objectClass": {"top", "person", "user"}, "objectCategory": {"person"},
			"sAMAccountName": {name}, "displayName": {called}, "cn": {called}, "objectGUID": {number(n)}, "objectSid": {sid(n)}, "primaryGroupID": {main},
			"pwdLastSet": {"134427716992715804"}, "userAccountControl": {"512"}, "accountExpires": {"9223372036854775807"}})
	}
	for _, p := range people {
		of := person(p.name, p.called, "513")
		of.attributes["userPrincipalName"] = []string{p.name + "@corp.example"}
		if p.name == Jane {
			of.attributes["userPrincipalName"] = []string{JaneMail}
		}
	}
	person(Primary, "Primary Only", "1200")
	person("svc-snmplens", "svc-snmplens", "513").password = ReaderPass
	of := func(names ...string) (dns []string) {
		for _, name := range names {
			dns = append(dns, s.dnOf(name))
		}
		return dns
	}
	group := func(name string, number int, members ...string) {
		s.add("CN="+name+",OU=Groups,"+Base, "", map[string][]string{"objectClass": {"top", "group"}, "objectCategory": {"group"}, "cn": {name}, "sAMAccountName": {name},
			"objectGUID": {guidOf(number)}, "objectSid": {sid(number)}, "member": members})
	}
	group("all-staff", 513)
	group(Admins, 1201, of(Jane)...)
	group(Paris, 1202, of(Bob)...)
	group(Lyon, 1203, of(Zoe, Odd, Gone, Stale)...)
	group(Operators, 1204, of(Paris)...)
	group(Readers, 1205, of(Lyon, Operators)...)
	group(Everybody, 1200)
	group(Guests, 1206, of("all-staff")...)
	s.Close(Gone, directory.Disabled)
	s.Close(Stale, directory.Password)
}

func guidOf(n int) string { return number(n + 5000) }

func (s *Server) dnOf(name string) (dn string) {
	s.change(name, func(e *entry) { dn = e.dn })
	return dn
}

func (s *Server) fillOther() {
	s.add(Base, "", map[string][]string{"objectClass": {"organization"}})
	n := 1100
	uuid := func() string { n++; return "e87fc476-958a-1041-8222-" + number(n)[4:] }
	s.add("cn=default,ou=policies,"+Base, "", map[string][]string{"objectClass": {"pwdPolicy"}, "pwdLockout": {"TRUE"}, "pwdMaxFailure": {"5"}})
	for _, p := range people {
		s.add("uid="+p.name+",ou=People,"+Base, Right, map[string][]string{"objectClass": {"inetOrgPerson", "person"}, "uid": {p.name}, "cn": {p.called},
			"entryUUID": {uuid()}, "pwdChangedTime": {"20261226151541Z"}})
	}
	s.add("uid=svc,OU=People,"+Base, ReaderPass, map[string][]string{"objectClass": {"account"}, "uid": {"svc"}, "entryUUID": {uuid()}})
	group := func(name, class, of string, members ...string) {
		if of != "memberUid" {
			for i, m := range members {
				members[i] = s.dnOf(m)
			}
		}
		s.add("cn="+name+",ou=Groups,"+Base, "", map[string][]string{"objectClass": {class}, "cn": {name}, "entryUUID": {uuid()}, of: members})
	}
	group(Admins, "groupOfNames", "member", Jane)
	group(Paris, "groupOfNames", "member", Bob)
	group(Lyon, "groupOfUniqueNames", "uniqueMember", Zoe, Odd, Gone, Stale)
	group(Operators, "groupOfNames", "member", Paris)
	group(Readers, "groupOfUniqueNames", "uniqueMember", Lyon, Operators)
	group(Everybody, "posixGroup", "memberUid", NoGroup)
	s.Close(Gone, directory.Disabled)
	s.Close(Stale, directory.Password)
}

// Silent is one that takes a connection and says nothing.
func Silent(t testing.TB) *Bench {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return &Bench{Password: "x", Config: directory.Config{Addresses: []string{l.Addr().String()}, Reader: "x"}}
}
