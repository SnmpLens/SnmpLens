package directory

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
	"golang.org/x/text/unicode/norm"
)

// Person is somebody of a directory.
type Person struct {
	// ID is what the directory never changes of them, with the name of the attribute it is.
	ID string `json:"id"`
	DN string `json:"dn"`
	// Name is what they come in by, and Called what people call them.
	Name   string `json:"name"`
	Called string `json:"called,omitempty"`
	// Closed is why they do not come in anywhere, "" for somebody who does.
	Closed Why `json:"closed,omitempty"`
	// Stamp changes with their password, "" where the directory does not say.
	Stamp string `json:"-"`
	// sid is what an Active Directory knows them by, and primary the same of their main group.
	sid, primary []byte
}

// Why is why the directory does not let somebody in whose password is right.
type Why string

const (
	Disabled Why = "disabled"
	Over     Why = "over"     // the account was for a time
	Password Why = "password" // which they have to change there first
	Hours    Why = "hours"    // not now, or not from here
	Locked   Why = "locked"   // said whether the password is right or not
)

// ClosedError is a password that may be right and lets nobody in.
type ClosedError struct{ Why Why }

func (e *ClosedError) Error() string {
	switch e.Why {
	case Disabled:
		return "this account is switched off in the directory"
	case Over:
		return "this account is over in the directory"
	case Password:
		return "the directory wants this password changed first, which is done there"
	case Hours:
		return "the directory does not let this account in now, or from this server"
	case Locked:
		return "this account is locked in the directory"
	}
	return "the directory does not let this account in"
}

// What never changes of an entry, by who made the directory: the first of them it has.
var identities = []string{"objectGUID", "entryUUID", "nsUniqueId", "ipaUniqueID", "GUID"}

// When a password was changed, the same way.
var stamps = []string{"pwdLastSet", "pwdChangedTime", "krbLastPwdChange", "sambaPwdLastSet", "shadowLastChange"}

var ofPerson = slices.Concat(identities, stamps, []string{"displayName", "cn", "objectSid", "primaryGroupID",
	"userAccountControl", "accountExpires", "nsAccountLock", "pwdAccountLockedTime"})

// people is a filter that only people match, and those who may come in.
func (c Config) people() string {
	is := "(|(objectClass=person)(objectClass=posixAccount))"
	if c.Kind == ActiveDirectory {
		is = "(objectCategory=person)(objectClass=user)"
	}
	return is + c.Only
}

// Find is whoever comes in by a name, nil when nobody does.
func (s *Session) Find(typed string) (*Person, error) {
	name := s.NameOf(typed)
	if name == "" {
		return nil, nil
	}
	if typed = plain(typed); s.Kind == ActiveDirectory && strings.EqualFold(s.login(), accountName) && strings.Contains(typed, "@") {
		// What they come in to Windows by, which has not always to do with the rest: it comes
		// first, as it does there.
		if p, err := s.person("(&" + s.people() + "(userPrincipalName=" + ldap.EscapeFilter(typed) + "))"); p != nil || err != nil {
			return p, err
		}
	}
	return s.person(fmt.Sprintf("(&%s(%s=%s))", s.people(), s.login(), ldap.EscapeFilter(name)))
}

// Again is somebody as they are now, nil when they are no more, or are none of those who may
// come in.
func (s *Session) Again(id string) (*Person, error) {
	match, ok := byID(id)
	if !ok {
		return nil, nil
	}
	return s.person("(&" + s.people() + match + ")")
}

func (s *Session) person(filter string) (*Person, error) {
	list, more, err := s.search(s.Base, ldap.ScopeWholeSubtree, filter, 2, append([]string{s.login()}, ofPerson...)...)
	switch {
	case isCode(err, ldap.LDAPResultNoSuchObject):
		return nil, fmt.Errorf("%w: %s", ErrNowhere, s.Base)
	case err != nil:
		return nil, err
	case more || len(list) > 1:
		return nil, ErrSeveral
	case len(list) == 0:
		return nil, nil
	}
	e := list[0]
	p := &Person{ID: idOf(e), DN: e.DN, Stamp: first(e, stamps), Closed: closed(e, time.Now()), sid: raw(e, "objectSid")}
	// One who has several names comes in by one of them, always the same.
	if names := e.GetEqualFoldAttributeValues(s.login()); len(names) > 0 {
		p.Name = plain(slices.Min(names))
	}
	p.Called = norm.NFC.String(strings.TrimSpace(cmp.Or(first(e, []string{"displayName", "cn"}), p.Name)))
	if n, err := strconv.ParseUint(first(e, []string{"primaryGroupID"}), 10, 32); err == nil && len(p.sid) >= 12 {
		// The groups of a domain are known by its own SID, and a number.
		p.primary = slices.Clone(p.sid)
		for i := range 4 {
			p.primary[len(p.primary)-4+i] = byte(n >> (8 * i))
		}
	}
	if p.ID == "" || p.Name == "" {
		return nil, fmt.Errorf("the directory shows nothing to know %s by: the account that reads it may not see %s", e.DN, strings.Join(identities, ", "))
	}
	return p, nil
}

func raw(e *ldap.Entry, name string) []byte {
	if v := e.GetEqualFoldRawAttributeValues(name); len(v) > 0 {
		return v[0]
	}
	return nil
}

func first(e *ldap.Entry, names []string) string {
	for _, name := range names {
		if v := e.GetEqualFoldAttributeValue(name); v != "" {
			return v
		}
	}
	return ""
}

// idOf is what never changes of an entry, as it is kept: the attribute, and its value in hex.
func idOf(e *ldap.Entry) string {
	for _, name := range identities {
		if v := raw(e, name); len(v) > 0 {
			return name + ":" + hex.EncodeToString(v)
		}
	}
	return ""
}

// byID is the filter that what is known by this matches.
func byID(id string) (filter string, ok bool) {
	name, value, _ := strings.Cut(id, ":")
	v, err := hex.DecodeString(value)
	if err != nil || len(v) == 0 || !slices.Contains(identities, name) {
		return "", false
	}
	return "(" + name + "=" + escaped(v) + ")", true
}

// escaped is any octets in a filter.
func escaped(v []byte) string {
	var b strings.Builder
	for _, c := range v {
		fmt.Fprintf(&b, `\%02x`, c)
	}
	return b.String()
}

const (
	accountDisable = 0x2 // userAccountControl
	// accountExpires is in tenths of microseconds since 1601, and never as one of two numbers.
	never     = 1<<63 - 1
	since1601 = 11_644_473_600 // seconds, to 1970
)

// closed is why an entry is one of nobody who comes in now. A password that is too old is not
// said here: it is no matter to somebody who is in already.
func closed(e *ldap.Entry, now time.Time) Why {
	if n, err := strconv.ParseInt(first(e, []string{"userAccountControl"}), 10, 64); err == nil && n&accountDisable != 0 {
		return Disabled
	}
	if n, err := strconv.ParseInt(first(e, []string{"accountExpires"}), 10, 64); err == nil && n > 0 && n != never &&
		!now.Before(time.Unix(n/10_000_000-since1601, 0)) {
		return Over
	}
	// FreeIPA and 389, then OpenLDAP, where that time is one of nobody's but whoever closes it.
	if strings.EqualFold(first(e, []string{"nsAccountLock"}), "TRUE") || first(e, []string{"pwdAccountLockedTime"}) == "000001010000Z" {
		return Disabled
	}
	return ""
}

// Proves asks the directory whether a password is that of p: nil when it is, ErrRefused, or a
// *ClosedError.
func (s *Session) Proves(p *Person, password string) error {
	// LDAP takes nothing for a password as somebody who does not say who they are, and lets
	// them in as nobody (RFC 4513, 5.1.2).
	if password == "" || p.DN == "" {
		return ErrRefused
	}
	q := ldap.NewSimpleBindRequest(p.DN, password, nil)
	if s.Kind != ActiveDirectory {
		q.Controls = []ldap.Control{ldap.NewControlBeheraPasswordPolicy()}
	}
	r, err := s.conn.SimpleBind(q)
	why := Why("")
	if err != nil {
		why = said(err)
	}
	if r != nil {
		if c, ok := ldap.FindControl(r.Controls, ldap.ControlTypeBeheraPasswordPolicy).(*ldap.ControlBeheraPasswordPolicy); ok {
			switch c.Error {
			case ldap.BeheraPasswordExpired, ldap.BeheraChangeAfterReset:
				why = Password
			case ldap.BeheraAccountLocked:
				why = Locked
			}
		}
	}
	// What is asked next is asked by the reader again.
	if back := s.asReader(); back != nil && (err == nil || isCode(err, ldap.LDAPResultInvalidCredentials)) {
		return back
	}
	switch {
	case why != "":
		return &ClosedError{why}
	case err == nil:
		return nil
	case isCode(err, ldap.LDAPResultInvalidCredentials, ldap.LDAPResultNoSuchObject, ldap.LDAPResultInappropriateAuthentication, ldap.LDAPResultUnwillingToPerform, ldap.ErrorEmptyPassword):
		return ErrRefused
	}
	return s.asked(err)
}

// ProvesNobody takes as long as Proves, for a name that nobody has.
func (s *Session) ProvesNobody(password string) error {
	return cmp.Or(s.Proves(&Person{DN: "CN=nobody at all," + s.Base}, password), ErrRefused)
}

// said is why an Active Directory lets nobody in, which it writes in words that are not meant
// for a program and have not changed since 2000. Those but the last are only said to whoever
// gave the right password.
func said(err error) Why {
	var e *ldap.Error
	if !errors.As(err, &e) || e.ResultCode != ldap.LDAPResultInvalidCredentials || e.Err == nil {
		return ""
	}
	_, rest, _ := strings.Cut(e.Err.Error(), ", data ")
	code, _, _ := strings.Cut(rest, ",")
	switch strings.TrimSpace(code) {
	case "530", "531":
		return Hours
	case "532", "773":
		return Password
	case "533":
		return Disabled
	case "701":
		return Over
	case "775":
		return Locked
	}
	return ""
}
