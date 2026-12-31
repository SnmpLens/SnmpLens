package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
)

// A server's documents, as its windows have them (design/server.md). Each writing of
// a shared one is told to all of them, whoever made it: a window, the identifiers'
// save, the server itself. None of them is given a credential: in its place is a name
// for it (keptNames), which says that there is one and whether it is still the same,
// and which a change may carry to another place.

// served are the server's own documents, told of as they are written.
type served struct {
	*tabled
	tell func(*rewritten)

	// mu is held while one is written and told of: they are told of in the order
	// they were written in.
	mu      sync.Mutex
	version int
	// listed are the addresses of the targets, nil until somebody asks.
	listed atomic.Pointer[map[string]bool]
}

// lists says that an address is one of the team's targets: no session asks another.
func (s *served) lists(address string) bool {
	list := s.listed.Load()
	if list == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		text, _, err := s.get(settingsKey)
		if err != nil {
			return true // a server does not start without them
		}
		list = s.list(text)
	}
	return (*list)[address]
}

// list keeps which addresses are targets by some settings.
func (s *served) list(settings string) *map[string]bool {
	of := map[string]bool{}
	d, _ := settingsText(settings)
	for _, t := range readTargetBook(d).List {
		of[t.Address] = true
	}
	s.listed.Store(&of)
	return &of
}

// rewritten is one writing of a shared document: what it was and what it is, for
// each person to be told what changed of what they see of it.
type rewritten struct {
	version      int
	key, was, is string

	mu   sync.Mutex
	told map[string]team.Edited
}

func (s *served) save(key, was, is string) error {
	if _, shared := teamDocuments[key]; !shared {
		return s.tabled.save(key, was, is)
	}
	_, err := s.write(key, is)
	return err
}

// write writes a shared document, tells of it, and gives the writing it is.
func (s *served) write(key, is string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, _, err := s.get(key)
	if err != nil || was == is {
		return s.version, err
	}
	if err := s.tabled.save(key, was, is); err != nil {
		return s.version, err
	}
	if is, _, err = s.get(key); err != nil || was == is {
		return s.version, err
	}
	s.version++
	if key == settingsKey {
		s.list(is)
	}
	if s.tell != nil {
		s.tell(&rewritten{version: s.version, key: key, was: was, is: is})
	}
	return s.version, nil
}

// all are the shared documents and the writing they are of.
func (s *served) all() (int, map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	docs := map[string]string{}
	for key := range teamDocuments {
		text, ok, err := s.get(key)
		if err != nil {
			return s.version, nil, err
		}
		if ok {
			docs[key] = text
		}
	}
	return s.version, docs, nil
}

// adopt leaves in the shared documents what is a team's: a directory somebody used
// for themselves holds what is theirs as well, and has the places of the view they
// were looking at where a team has none.
func (s *served) adopt() error {
	_, docs, err := s.all()
	if err != nil {
		return err
	}
	for key, text := range docs {
		is, err := teamPart(key, text)
		if err != nil {
			return err
		}
		if err := s.save(key, text, is); err != nil {
			return err
		}
	}
	return nil
}

// keptNames is the key the names of the credentials are made with: one says nothing
// of the credential to whoever has not this key.
type keptNames []byte

var keptName = regexp.MustCompile(`^kept:[A-Za-z0-9_-]{22}$`)

// KeptByServer says that what is in the place of a credential is the name of one a
// server keeps. Given back as it is, it leaves the credential there.
func KeptByServer(v string) bool { return keptName.MatchString(v) }

// ErrNotThrough is a credential a change of the documents carries: they are given
// through what seals them.
var ErrNotThrough = errors.New("identifiers are not changed through this")

func (a *App) keptNames() (keptNames, error) {
	key, err := a.settingsKey()
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte("snmplens kept names 1"))
	return m.Sum(nil), nil
}

// of is the name of a credential, for one kind of place: the last word of a slot's key. One
// that is given as another would leave as that one does, and a community leaves in clear.
func (k keptNames) of(kind, sealed string) string {
	m := hmac.New(sha256.New, k)
	m.Write([]byte(kind + " " + sealed))
	return "kept:" + base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

// hide puts names in the place of the credentials of a settings document, and takes
// out whom the devices are asked as unless users says to leave them.
func (k keptNames) hide(doc map[string]any, users bool) {
	for _, s := range credentialSlots(doc) {
		switch v := s.get().(type) {
		case nil:
		case string:
			if v != "" {
				s.set(k.of(s.kind(), v))
			}
		default:
			s.set("")
		}
	}
	// What is sealed and is in no place a credential is known to be in: a profile
	// that is not whole.
	var walk func(v any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			if strings.HasPrefix(v, settingsPrefix) {
				return k.of("", v)
			}
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			for name, x := range v {
				if v3, ok := x.(map[string]any); ok && name == "v3" && !users {
					delete(v3, "user")
					delete(v3, "contextName")
				}
				v[name] = walk(x)
			}
		}
		return v
	}
	walk(doc)
}

// keep puts back in is, which was was before a change, the credentials it has the
// names of.
func (k keptNames) keep(was, is map[string]any) error {
	type held struct{ kind, v string }
	there, named := map[held]bool{}, map[held]string{}
	for _, s := range credentialSlots(was) {
		if v, _ := s.get().(string); v != "" {
			there[held{s.kind(), v}], named[held{s.kind(), k.of(s.kind(), v)}] = true, v
		}
	}
	for _, s := range credentialSlots(is) {
		if v, _ := s.get().(string); named[held{s.kind(), v}] != "" {
			s.set(named[held{s.kind(), v}])
		}
	}
	// Looked at wherever one may be, and not where one is known to be: a profile that is
	// not whole would carry its own in clear.
	ok := true
	var walk func(v any, each func(held, bool))
	walk = func(v any, each func(held, bool)) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x, each)
			}
		case map[string]any:
			for name, x := range v {
				if name == "community" || name == "authPass" || name == "privPass" {
					text, isText := x.(string)
					each(held{name, text}, isText || x == nil)
				}
				walk(x, each)
			}
		}
	}
	walk(was, func(h held, _ bool) { there[h] = true })
	walk(is, func(h held, isText bool) { ok = ok && isText && (h.v == "" || there[h]) })
	if !ok {
		return ErrNotThrough
	}
	return nil
}

// sealed are the credentials of the settings by their names, each of which says its kind.
func (k keptNames) sealed(text string) (map[string]string, error) {
	doc, err := team.Read(text)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, s := range credentialSlots(doc) {
		if v, _ := s.get().(string); v != "" {
			out[s.kind()+" "+k.of(s.kind(), v)] = v
		}
	}
	return out, nil
}

// sight is what of the team's documents somebody sees.
type sight struct {
	// users says that they see whom the devices are asked as: the administrators.
	users bool
	// groups are those of targets they are held to, none for all of them.
	groups []string
}

func sightOf(p team.Person) sight {
	if p.Role == accounts.Admin {
		return sight{users: true}
	}
	if p.Scoped() {
		return sight{groups: p.Groups}
	}
	return sight{}
}

// name is what tells a sight from the others: a group may have any ID.
func (s sight) name() string {
	if s.users {
		return "users"
	}
	return "groups\x00" + strings.Join(s.groups, "\x00")
}

// see is a document as sight has it, when the settings are those.
func (t *TeamServer) see(key, text, settings string, s sight) (string, error) {
	doc, err := team.Read(text)
	if err != nil {
		return "", err
	}
	var theirs map[string]bool
	if s.groups != nil {
		theirs = targetsOf(settings, s.groups)
	}
	switch {
	case key == settingsKey:
		t.names.hide(doc, s.users)
		if theirs != nil {
			cutSettings(doc, theirs, s.groups)
		}
	case theirs != nil && key == plansKey:
		cutPlans(doc, theirs, s.groups)
	case theirs != nil && key == cablesKey:
		keepOnly(doc, func(port string) bool { return theirs[cableOfDevice(port)] })
	case theirs != nil:
		cutMaps(doc, theirs)
	}
	return team.Write(doc)
}

// told is what somebody is told of a writing.
func (t *TeamServer) told(r *rewritten, s sight) team.Edited {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := s.name()
	if e, ok := r.told[name]; ok {
		return e
	}
	e := team.Edited{Version: r.version}
	was, is := r.was, r.is
	if r.key != settingsKey {
		was, _, _ = t.docs.get(settingsKey)
		is = was
	}
	before, err := t.see(r.key, r.was, was, s)
	if err == nil {
		var after string
		if after, err = t.see(r.key, r.is, is, s); err == nil {
			e.Edits, err = teamDocuments[r.key].shape.Diff(before, after)
		}
	}
	// Whose targets are no longer the same has other maps as well, and other
	// sessions: they read everything again.
	if moved := s.groups != nil && !maps.Equal(targetsOf(was, s.groups), targetsOf(is, s.groups)); err != nil || moved {
		e.Edits = nil
		e.Key = r.key
	}
	if len(e.Edits) > 0 {
		e.Key = r.key
	}
	if r.told == nil {
		r.told = map[string]team.Edited{}
	}
	r.told[name] = e
	return e
}

// --- What somebody held to some groups of targets sees ---

// targetsOf are the targets of some groups.
func targetsOf(settings string, groups []string) map[string]bool {
	of := map[string]bool{}
	for _, g := range groups {
		of[g] = true
	}
	out := map[string]bool{}
	d, _ := settingsText(settings)
	b := readTargetBook(d)
	for _, x := range b.List {
		if of[b.GroupOf(x.Address)] {
			out[x.Address] = true
		}
	}
	return out
}

// changesSight says that a writing of the settings changes which targets somebody held
// to some groups sees: what is in a group is then who may look at it.
func (t *TeamServer) changesSight(was, is string) (bool, error) {
	if t.Held == nil {
		return false, nil
	}
	held, err := t.Held()
	return slices.ContainsFunc(held, func(groups []string) bool {
		return !maps.Equal(targetsOf(was, groups), targetsOf(is, groups))
	}), err
}

func keepOnly(m any, keep func(string) bool) {
	if m, ok := m.(map[string]any); ok {
		maps.DeleteFunc(m, func(k string, _ any) bool { return !keep(k) })
	}
}

func filterList(v any, keep func(any) bool) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	out := []any{}
	for _, x := range list {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

// cutSettings leaves of the settings what is of some targets.
func cutSettings(doc map[string]any, theirs map[string]bool, groups []string) {
	is := func(address string) bool { return theirs[address] }
	list := windowDefaults.Targets
	if text, ok := doc["targets"].(string); ok {
		list = text
	}
	var lines []Target
	for _, t := range parseTargets(list) {
		if theirs[t.Address] {
			lines = append(lines, t)
		}
	}
	doc["targets"] = serializeTargets(lines)
	for _, k := range []string{"targetGroupAssignments", "targetOverrides", "targetLocations", assetsField, TargetSinceField} {
		keepOnly(doc[k], is)
	}
	if _, ok := doc["targetGroups"]; ok {
		doc["targetGroups"] = filterList(doc["targetGroups"], func(g any) bool {
			m, _ := g.(map[string]any)
			id, _ := m["id"].(string)
			return id == defaultGroup || slices.Contains(groups, id)
		})
	}
	// What the devices added next are given is not theirs to see.
	delete(doc, nextModelsField)
	// The profiles their targets are given, and no other's name.
	used := map[string]bool{}
	if overrides, ok := doc["targetOverrides"].(map[string]any); ok {
		for _, ov := range overrides {
			if m, ok := ov.(map[string]any); ok {
				id, _ := m["profile"].(string)
				used[id] = true
			}
		}
	}
	if _, ok := doc["credentialProfiles"]; ok {
		doc["credentialProfiles"] = filterList(doc["credentialProfiles"], func(p any) bool {
			m, _ := p.(map[string]any)
			id, _ := m["id"].(string)
			return used[id]
		})
	}
}

// cutPlans leaves of the plans the devices that are of their targets, or that are to be of
// one of their groups, and the cables between those. A plan of nothing of theirs is not told
// of.
func cutPlans(doc map[string]any, theirs map[string]bool, groups []string) {
	text := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	for id, m := range doc {
		m, _ := m.(map[string]any)
		plan, _ := m["plan"].(map[string]any)
		is := map[string]bool{}
		devices := filterList(plan["devices"], func(v any) bool {
			d, _ := v.(map[string]any)
			at, group := text(d, "target"), text(d, "group")
			mine := theirs[at] || at == "" && group != "" && slices.Contains(groups, group)
			if mine {
				is[text(d, "id")] = true
			}
			return mine
		})
		if len(is) == 0 {
			delete(doc, id)
			continue
		}
		plan["devices"] = devices
		plan["cables"] = filterList(plan["cables"], func(v any) bool {
			c, _ := v.(map[string]any)
			return is[text(c, "a")] && is[text(c, "b")]
		})
		keepOnly(m["spots"], func(id string) bool { return is[id] })
	}
}

// cutMaps leaves of the maps what is of some targets: the places of the others say
// that they are there, and the names given to networks and sites are those of others'
// too, but for the networks their targets are on.
func cutMaps(doc map[string]any, theirs map[string]bool) {
	address := func(v any) bool { s, ok := v.(string); return ok && theirs[s] }
	var at []netip.Addr
	for a := range theirs {
		if ip, err := netip.ParseAddr(literalHost(a)); err == nil {
			at = append(at, ip.Unmap())
		}
	}
	keepOnly(doc["names"], func(prefix string) bool {
		p, err := netip.ParsePrefix(prefix)
		if err != nil {
			return false
		}
		for _, ip := range at {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	})
	keepOnly(doc["speeds"], func(port string) bool {
		return theirs[cableOfDevice(port)]
	})
	// One that is a part of another is what is behind a device, or a group: theirs
	// when that device is. One of chosen devices is theirs when one of them is.
	doc["maps"] = filterList(doc["maps"], func(m any) bool {
		if m, ok := m.(map[string]any); ok {
			if part, ok := m["part"].(map[string]any); ok {
				if !address(part["up"]) {
					delete(part, "up")
				}
				return address(part["id"])
			}
			if chosen, ok := m["devices"].([]any); ok && len(chosen) > 0 {
				return slices.ContainsFunc(chosen, address)
			}
		}
		return true
	})
	list, _ := doc["maps"].([]any)
	for _, m := range list {
		m, ok := m.(map[string]any)
		if !ok {
			continue
		}
		for _, k := range []string{"devices", "followed", "starts"} {
			if _, ok := m[k]; ok {
				m[k] = filterList(m[k], address)
			}
		}
		others, _ := m["others"].(map[string]any)
		for _, o := range others {
			o, ok := o.(map[string]any)
			if !ok {
				continue
			}
			keepOnly(o["spots"], func(id string) bool { return theirs[id] })
			if _, ok := o["from"]; ok {
				o["from"] = filterList(o["from"], address)
			}
		}
	}
}
