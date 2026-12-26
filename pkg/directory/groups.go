package directory

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// Group is a group of a directory.
type Group struct {
	ID    string `json:"id"`
	DN    string `json:"dn"`
	Name  string `json:"name"`
	About string `json:"about,omitempty"`
	sid   []byte
}

const (
	// asOnce is how many things are asked for in one question.
	asOnce = 50
	// mostGroups and deepest bound what is followed from group to group.
	mostGroups = 5000
	deepest    = 20
)

func (c Config) groups() string {
	if c.Kind == ActiveDirectory {
		return "(objectCategory=group)"
	}
	return "(|(objectClass=groupOfNames)(objectClass=groupOfUniqueNames)(objectClass=posixGroup)(objectClass=groupOfMembers)(objectClass=ipaUserGroup))"
}

func groupOf(e *ldap.Entry) Group {
	return Group{ID: idOf(e), DN: e.DN, Name: cmp.Or(first(e, []string{"cn"}), e.DN), About: first(e, []string{"description"}), sid: raw(e, "objectSid")}
}

var ofGroup = append([]string{"cn", "description", "objectSid"}, identities...)

// Groups are those whose name has some text in it, by name, at most so many: more says that
// there are others.
func (s *Session) Groups(text string, most int) (list []Group, more bool, err error) {
	like := ""
	if text = strings.TrimSpace(text); text != "" {
		like = "(cn=*" + ldap.EscapeFilter(text) + "*)"
	}
	entries, more, err := s.search(s.Base, ldap.ScopeWholeSubtree, "(&"+s.groups()+like+")", most, ofGroup...)
	if err != nil {
		return nil, false, err
	}
	for _, e := range entries {
		if g := groupOf(e); g.ID != "" {
			list = append(list, g)
		}
	}
	slices.SortFunc(list, func(a, b Group) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return list, more, nil
}

// known are the groups of these IDs that there still are, wherever they went.
func (s *Session) known(ids []string) (list []Group, err error) {
	for some := range slices.Chunk(ids, asOnce) {
		var any strings.Builder
		for _, id := range some {
			match, _ := byID(id)
			any.WriteString(match)
		}
		if any.Len() == 0 {
			continue
		}
		entries, _, err := s.search(s.Base, ldap.ScopeWholeSubtree, "(&"+s.groups()+"(|"+any.String()+"))", 0, ofGroup...)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			list = append(list, groupOf(e))
		}
	}
	return list, nil
}

// In says which of the groups of these IDs p is in, be it by another group.
func (s *Session) In(p *Person, ids []string) ([]string, error) {
	groups, err := s.known(ids)
	if err != nil || len(groups) == 0 {
		return nil, err
	}
	in := s.lists
	if s.Kind == ActiveDirectory {
		in = s.chained
	}
	is, err := in(p, groups)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range ids {
		if slices.ContainsFunc(groups, func(g Group) bool { return g.ID == id && is[g.DN] }) {
			out = append(out, id)
		}
	}
	return out, nil
}

// chained asks an Active Directory, which follows the groups itself. The main group of an
// account is not among those it is said to be in, nor what that one is in: they are asked
// apart.
func (s *Session) chained(p *Person, groups []Group) (map[string]bool, error) {
	is, err := s.follows(p.DN, groups)
	if err != nil || p.primary == nil {
		return is, err
	}
	main, of := string(p.primary), string(p.primary)
	for _, g := range groups {
		of += "\n" + g.DN
	}
	by := s.chains[of]
	if by == nil {
		by = map[string]bool{}
		list, _, err := s.search(s.Base, ldap.ScopeWholeSubtree, "(&"+s.groups()+"(objectSid="+escaped(p.primary)+"))", 0)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			if by, err = s.follows(e.DN, groups); err != nil {
				return nil, err
			}
		}
		for _, g := range groups {
			by[g.DN] = by[g.DN] || string(g.sid) == main
		}
		s.chains[of] = by
	}
	for dn, ok := range by {
		is[dn] = is[dn] || ok
	}
	return is, nil
}

// inChain is LDAP_MATCHING_RULE_IN_CHAIN: member of it, or of what is.
const inChain = "1.2.840.113556.1.4.1941"

func (s *Session) follows(dn string, groups []Group) (map[string]bool, error) {
	is := map[string]bool{}
	for _, g := range groups {
		list, _, err := s.search(dn, ldap.ScopeBaseObject, fmt.Sprintf("(memberOf:%s:=%s)", inChain, ldap.EscapeFilter(g.DN)), 0)
		if err != nil {
			return nil, err
		}
		is[g.DN] = len(list) > 0
	}
	return is, nil
}

// lists follows the groups from the lists they keep of their members. What an entry says of
// itself (memberOf, gidNumber) is not taken for it: not every directory fills it in, and in
// some it is for its owner to write.
func (s *Session) lists(p *Person, groups []Group) (map[string]bool, error) {
	is, left := map[string]bool{}, map[string]string{}
	for _, g := range groups {
		left[fold(g.DN)] = g.DN
	}
	seen := map[string]bool{}
	match := member(p.DN) + "(memberUid=" + ldap.EscapeFilter(p.Name) + ")"
	next := []string{match}
	for depth := 0; len(next) > 0 && len(left) > 0; depth++ {
		if depth == deepest {
			return nil, fmt.Errorf("the groups %s is in are %d deep or more, and were not followed further", p.DN, deepest)
		}
		var found []string
		for some := range slices.Chunk(next, asOnce) {
			list, more, err := s.search(s.Base, ldap.ScopeWholeSubtree, "(&"+s.groups()+"(|"+strings.Join(some, "")+"))", 0)
			if err != nil {
				return nil, err
			}
			if more {
				return nil, fmt.Errorf("the directory does not give all the groups %s is in at once: let the account that reads it have more", p.DN)
			}
			for _, e := range list {
				at := fold(e.DN)
				if seen[at] {
					continue
				}
				if seen[at] = true; len(seen) > mostGroups {
					return nil, fmt.Errorf("%s is in more than %d groups, which were not all followed", p.DN, mostGroups)
				}
				if dn, ok := left[at]; ok {
					is[dn] = true
					delete(left, at)
				}
				found = append(found, member(e.DN))
			}
		}
		next = found
	}
	return is, nil
}

func member(dn string) string {
	dn = ldap.EscapeFilter(dn)
	return "(member=" + dn + ")(uniqueMember=" + dn + ")"
}

// fold is a DN as two are compared.
func fold(dn string) string {
	d, err := ldap.ParseDN(dn)
	if err != nil {
		return strings.ToLower(dn)
	}
	return strings.ToLower(d.String())
}
