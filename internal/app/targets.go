package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/snmp"
)

// The targets as the settings document holds them, for the window drawn
// without the webview: the list (TargetManager.svelte's parseTargets and
// serializeTargets), the groups and which group each target is in, and the
// identifiers a request to each is sent with (utils/targets.js's
// getEffectiveSettings, held to it by testdata/effective.json, which both
// tests read).
//
// A change writes the fields the targets are (targets, targetGroups,
// targetGroupAssignments, targetOverrides, targetLocations, targetAssets, targetSince) and nothing
// else.
// An override is kept as written — its community and passphrases are sealed —
// except where a change is about it: moved with its target, removed with it, or
// given a profile, which drops the credentials of its own as assignProfile
// does.

// Target is one line of the list: "address # label", with "//" ahead when it
// is switched off.
type Target struct {
	Address string `json:"address"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

// TargetGroup is a tab of the Targets dialog. "default" always exists and
// cannot be renamed or removed.
type TargetGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ProfileRef is what the dialog shows of a credential profile: never its
// credentials.
type ProfileRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

const defaultGroup = "default"

// TargetBook is the targets, their groups and their overrides, read from the
// document to be shown or changed. Profiles is read-only here: the SNMP
// section of the settings changes them.
type TargetBook struct {
	List        []Target
	Groups      []TargetGroup
	Assignments map[string]string
	Profiles    []ProfileRef
	// overrides are kept as written: their credentials are sealed.
	overrides map[string]json.RawMessage
	// places are where the targets are (targetplace.go).
	places map[string]TargetPlace
	assets map[string]string
	// since is when each was added and changed (targetsince.go), renamed which were
	// given another address by the change under way, by the new one.
	since   map[string]TargetSince
	renamed map[string]string
	// From is how those a change adds came, FromHand when it does not say.
	From string
	// base and profiles are the identifiers a target may be asked with,
	// sealed: what Access is worked out from.
	base     identity
	profiles []profile
}

func parseTargets(s string) []Target {
	var out []Target
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		t := Target{Enabled: true}
		if rest, off := strings.CutPrefix(line, "//"); off {
			t.Enabled, line = false, strings.TrimSpace(rest)
		}
		// The address is what comes before the first #, the label what comes
		// after it up to the next one, as split('#') reads it.
		parts := strings.Split(line, "#")
		t.Address = strings.TrimSpace(parts[0])
		if len(parts) > 1 {
			t.Label = strings.TrimSpace(parts[1])
		}
		out = append(out, t)
	}
	return out
}

func serializeTargets(list []Target) string {
	lines := make([]string, len(list))
	for i, t := range list {
		line := t.Address
		if !t.Enabled {
			line = "//" + line
		}
		if t.Label != "" {
			line += " # " + t.Label
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func readTargetBook(d settingsDoc) *TargetBook {
	b := &TargetBook{Assignments: map[string]string{}, overrides: map[string]json.RawMessage{}}
	list := windowDefaults.Targets
	field(d, &list, "targets")
	b.List = parseTargets(list)
	var groups []TargetGroup
	field(d, &groups, "targetGroups")
	for _, g := range groups {
		if g.ID != "" {
			b.Groups = append(b.Groups, g)
		}
	}
	if len(b.Groups) == 0 {
		b.Groups = []TargetGroup{{ID: defaultGroup, Name: "Default"}}
	}
	field(d, &b.Assignments, "targetGroupAssignments")
	if b.Assignments == nil {
		b.Assignments = map[string]string{}
	}
	field(d, &b.overrides, "targetOverrides")
	if b.overrides == nil {
		b.overrides = map[string]json.RawMessage{}
	}
	b.places, b.assets, b.since = placesOf(d, b.List), assetsOf(d, b.List), sinceOf(d, b.List)
	b.base, b.profiles = defaultIdentity(d), profilesOf(d)
	for _, p := range b.profiles {
		b.Profiles = append(b.Profiles, ProfileRef{ID: p.ID, Name: p.Name, Version: p.Version})
	}
	return b
}

func (b *TargetBook) write(d settingsDoc) error {
	// A document that never held a place is not given an empty list of them.
	if _, had := d["targetLocations"]; had || len(b.places) > 0 {
		if err := d.set(b.places, "targetLocations"); err != nil {
			return err
		}
	}
	if _, had := d[assetsField]; had || len(b.assets) > 0 {
		if err := d.set(b.assets, assetsField); err != nil {
			return err
		}
	}
	if _, had := d[TargetSinceField]; had || len(b.since) > 0 {
		if err := d.set(b.since, TargetSinceField); err != nil {
			return err
		}
	}
	for _, f := range []struct {
		v   any
		key string
	}{
		{serializeTargets(b.List), "targets"},
		{b.Groups, "targetGroups"},
		{b.Assignments, "targetGroupAssignments"},
		{b.overrides, "targetOverrides"},
	} {
		if err := d.set(f.v, f.key); err != nil {
			return err
		}
	}
	return nil
}

// GroupOf is the group a target is in.
func (b *TargetBook) GroupOf(address string) string {
	if g := b.Assignments[address]; g != "" {
		return g
	}
	return defaultGroup
}

// override is a target's override as its fields, nil when it has none.
func (b *TargetBook) override(address string) map[string]json.RawMessage {
	var ov map[string]json.RawMessage
	if raw, ok := b.overrides[address]; ok && json.Unmarshal(raw, &ov) == nil {
		return ov
	}
	return nil
}

// Profile is the id of a target's credential profile, "" for none.
func (b *TargetBook) Profile(address string) string {
	var id string
	if raw, ok := b.override(address)["profile"]; ok {
		_ = json.Unmarshal(raw, &id)
	}
	return id
}

// HasOverrides says whether a target has overrides other than a profile, as
// the dialog's badge does.
func (b *TargetBook) HasOverrides(address string) bool {
	for k := range b.override(address) {
		if k != "profile" {
			return true
		}
	}
	return false
}

// OwnIdentifiers says whether a target carries credentials of its own
// rather than a profile (hasCustomCredentials).
func (b *TargetBook) OwnIdentifiers(address string) bool {
	ov := b.override(address)
	_, community := ov["community"]
	_, version := ov["snmpVersion"]
	_, v3 := ov["v3"]
	return b.Profile(address) == "" && (community || version || v3)
}

// maps makes the maps a change writes into, for a book that was not read
// from a document.
func (b *TargetBook) maps() {
	if b.Assignments == nil {
		b.Assignments = map[string]string{}
	}
	if b.overrides == nil {
		b.overrides = map[string]json.RawMessage{}
	}
}

func (b *TargetBook) index(address string) int {
	return slices.IndexFunc(b.List, func(t Target) bool { return t.Address == address })
}

// ErrDuplicateTarget is a target added or renamed to an address the list
// already holds; the error returned is a DuplicateTargetError naming it.
var ErrDuplicateTarget = errors.New("the list already holds this address")

// DuplicateTargetError names the address the list already holds.
type DuplicateTargetError struct{ Address string }

func (e *DuplicateTargetError) Error() string { return e.Address + ": " + ErrDuplicateTarget.Error() }
func (e *DuplicateTargetError) Unwrap() error { return ErrDuplicateTarget }

// Add puts a target at the end of the list, in group (the default one when
// empty), with profile's identifiers when one is named. An address the list
// holds is refused.
func (b *TargetBook) Add(address, label, group, profile string) error {
	b.maps()
	address = strings.TrimSpace(address)
	if address == "" {
		return errors.New("a target needs an address")
	}
	if b.index(address) >= 0 {
		return &DuplicateTargetError{address}
	}
	b.List = append(b.List, Target{Address: address, Label: strings.TrimSpace(label), Enabled: true})
	if group == "" {
		group = defaultGroup
	}
	b.Assignments[address] = group
	if profile != "" {
		b.AssignProfile(address, profile)
	}
	return nil
}

// AssignProfile gives a target a profile, or takes it away (""): given one,
// its own community, version and v3 block go, as assignProfile drops them;
// its port, timeout and retries stay.
func (b *TargetBook) AssignProfile(address, profile string) {
	b.editOverride(address, func(ov map[string]json.RawMessage) {
		if profile == "" {
			delete(ov, "profile")
			return
		}
		delete(ov, "community")
		delete(ov, "snmpVersion")
		delete(ov, "v3")
		ov["profile"], _ = json.Marshal(profile)
	})
}

// Remove takes targets out of the list, with their overrides, their place in
// a group and where they are.
func (b *TargetBook) Remove(addresses ...string) {
	gone := map[string]bool{}
	for _, a := range addresses {
		gone[a] = true
		delete(b.overrides, a)
		delete(b.Assignments, a)
		delete(b.places, a)
		delete(b.assets, a)
		delete(b.since, a)
	}
	b.List = slices.DeleteFunc(b.List, func(t Target) bool { return gone[t.Address] })
}

// SetEnabled switches a target on or off; SetLabel names it.
func (b *TargetBook) SetEnabled(address string, on bool) {
	if i := b.index(address); i >= 0 {
		b.List[i].Enabled = on
	}
}

// SetEnabledAll is SetEnabled for several, and says how many it changed.
func (b *TargetBook) SetEnabledAll(on bool, addresses ...string) int {
	of := make(map[string]bool, len(addresses))
	for _, a := range addresses {
		of[a] = true
	}
	changed := 0
	for i := range b.List {
		if t := &b.List[i]; of[t.Address] && t.Enabled != on {
			t.Enabled = on
			changed++
		}
	}
	return changed
}

func (b *TargetBook) SetLabel(address, label string) {
	if i := b.index(address); i >= 0 {
		b.List[i].Label = strings.TrimSpace(label)
	}
}

// Rename changes a target's address, carrying its overrides, its group and
// where it is, all kept by address. The same address, or an empty one, changes
// nothing.
func (b *TargetBook) Rename(from, to string) error {
	b.maps()
	to = strings.TrimSpace(to)
	i := b.index(from)
	if i < 0 || to == "" || to == from {
		return nil
	}
	if b.index(to) >= 0 {
		return &DuplicateTargetError{to}
	}
	b.List[i].Address = to
	if ov, ok := b.overrides[from]; ok {
		b.overrides[to] = ov
		delete(b.overrides, from)
	}
	if g, ok := b.Assignments[from]; ok {
		b.Assignments[to] = g
		delete(b.Assignments, from)
	}
	if p, ok := b.places[from]; ok {
		b.places[to] = p
		delete(b.places, from)
	}
	if id, ok := b.assets[from]; ok {
		b.assets[to] = id
		delete(b.assets, from)
	}
	if s, ok := b.since[from]; ok {
		b.since[to] = s
		delete(b.since, from)
	}
	if b.renamed == nil {
		b.renamed = map[string]string{}
	}
	first := from
	if was, again := b.renamed[from]; again {
		first = was
		delete(b.renamed, from)
	}
	b.renamed[to] = first
	return nil
}

// AddGroup makes a group and returns its id.
func (b *TargetBook) AddGroup(name string, now time.Time) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("a group needs a name")
	}
	id := fmt.Sprintf("grp-%d", now.UnixMilli())
	for b.hasGroup(id) {
		id += "x"
	}
	b.Groups = append(b.Groups, TargetGroup{ID: id, Name: name})
	return id, nil
}

func (b *TargetBook) hasGroup(id string) bool {
	return slices.ContainsFunc(b.Groups, func(g TargetGroup) bool { return g.ID == id })
}

// RenameGroup names a group again; the default one keeps its name.
func (b *TargetBook) RenameGroup(id, name string) {
	name = strings.TrimSpace(name)
	if id == defaultGroup || name == "" {
		return
	}
	for i := range b.Groups {
		if b.Groups[i].ID == id {
			b.Groups[i].Name = name
		}
	}
}

// RemoveGroup removes a group, its targets going back to the default one.
func (b *TargetBook) RemoveGroup(id string) {
	if id == defaultGroup {
		return
	}
	for a, g := range b.Assignments {
		if g == id {
			b.Assignments[a] = defaultGroup
		}
	}
	b.Groups = slices.DeleteFunc(b.Groups, func(g TargetGroup) bool { return g.ID == id })
}

// Move puts a target in a group.
func (b *TargetBook) Move(address, group string) {
	b.maps()
	if b.hasGroup(group) {
		b.Assignments[address] = group
	}
}

// targetBook reads the targets from the document.
func (a *App) targetBook() *TargetBook { return readTargetBook(a.loadSettings()) }

// changeTargets reads the targets, applies change and writes them back, as
// one change of the document.
func (a *App) changeTargets(change func(*TargetBook) error) error {
	return a.changeSettings(func(d settingsDoc) error {
		b := readTargetBook(d)
		if err := b.Dated(change, time.Now()); err != nil {
			return err
		}
		return b.write(d)
	})
}

// --- The identifiers a request to a target is sent with ---

// identity is the settings a request to one target is built from, as
// getEffectiveSettings returns them: who the request says it is, and how it
// reaches the device. Credentials as the document holds them: sealed.
type identity struct {
	Community   string
	SnmpVersion string
	Port        int
	Timeout     int
	Retries     int
	// Repetitions is how many values a request of a walk asks for.
	Repetitions int
	V3          V3Block
	// Ref is which identifiers these are: "default", a profile's id, or ""
	// for the target's own overrides.
	Ref string
}

// V3Block is a v3 block as the document writes it: an SNMPv3 USM user, sealed
// as the document holds it or opened.
type V3Block struct {
	User        string `json:"user"`
	SecLevel    string `json:"secLevel"`
	AuthProto   string `json:"authProto"`
	AuthPass    string `json:"authPass"`
	PrivProto   string `json:"privProto"`
	PrivPass    string `json:"privPass"`
	ContextName string `json:"contextName"`
}

// over writes the fields of the object raw names over b, a field of another
// type left as it was: { ...b, ...raw }.
func (b V3Block) over(raw json.RawMessage) V3Block {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return b
	}
	for k, p := range map[string]*string{
		"user": &b.User, "secLevel": &b.SecLevel, "authProto": &b.AuthProto, "authPass": &b.AuthPass,
		"privProto": &b.PrivProto, "privPass": &b.PrivPass, "contextName": &b.ContextName,
	} {
		if r, ok := m[k]; ok {
			*p = stringOf(r)
		}
	}
	return b
}

// stringOf is a JSON value as a string field takes it across the bridge: a
// string as it is, null and anything else empty.
func stringOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// The defaults of settingsStore.js for the identifiers, held to it by
// TestTheWindowReadsTheWebviewsDefaults.
var identityDefaults = identity{
	Community: "public", SnmpVersion: "v2c", Port: 161, Timeout: 5, Retries: 1, Repetitions: 50,
	V3: V3Block{AuthProto: "MD5", PrivProto: "DES", SecLevel: "NoAuthNoPriv"},
}

// defaultIdentity is the default identifiers and transport as the document
// gives them over the defaults, withDefaults's merge: v3 one level deep.
func defaultIdentity(d settingsDoc) identity {
	id := identityDefaults
	field(d, &id.Community, "community")
	field(d, &id.SnmpVersion, "snmpVersion")
	field(d, &id.Port, "port")
	field(d, &id.Timeout, "timeout")
	field(d, &id.Retries, "retries")
	field(d, &id.Repetitions, "walkRepetitions")
	if raw, ok := d["v3"]; ok {
		id.V3 = id.V3.over(raw)
	}
	id.Ref = "default"
	return id
}

// profile is a credential profile as normaliseProfile keeps it.
type profile struct {
	ID        string
	Name      string
	Version   string
	Community string
	V3        V3Block
	// AcceptTraps is whether the trap listener hears this v3 user: absent
	// means yes, so opting out is written on purpose.
	AcceptTraps bool
}

// The choices of utils/snmpSecurity.js, in its order, and the versions a
// profile may carry.
var (
	SecLevels       = []string{"NoAuthNoPriv", "AuthNoPriv", "AuthPriv"}
	AuthProtocols   = []string{"MD5", "SHA", "SHA224", "SHA256", "SHA384", "SHA512"}
	PrivProtocols   = []string{"DES", "AES", "AES192C", "AES256C", "AES192", "AES256"}
	ProfileVersions = []string{"v1", "v2c", "v3"}
)

var profileID = regexp.MustCompile(`^p-[a-z0-9]{4,32}$`)

// profilesOf is the document's profiles, normaliseProfiles's: a malformed
// entry and a repeated id dropped, and in each what no request will send.
func profilesOf(d settingsDoc) []profile {
	var raws []json.RawMessage
	field(d, &raws, "credentialProfiles")
	var out []profile
	seen := map[string]bool{}
	for _, raw := range raws {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m == nil {
			continue
		}
		var id, version string
		if json.Unmarshal(m["id"], &id) != nil || !profileID.MatchString(id) || seen[id] {
			continue
		}
		if json.Unmarshal(m["version"], &version) != nil || !slices.Contains(ProfileVersions, version) {
			continue
		}
		p := profile{ID: id, Name: stringOf(m["name"]), Version: version, Community: stringOf(m["community"])}
		if version == "v3" {
			p.V3 = V3Block{}.over(m["v3"])
			p.AcceptTraps = strings.TrimSpace(string(m["acceptTraps"])) != "false"
		}
		seen[id] = true
		out = append(out, p.normalised())
	}
	return out
}

// normalised is normaliseProfile: the name cut to 64, the credential of the
// other kind dropped, a v3 block's choices made valid and every passphrase
// above its level dropped, so nothing is kept that no request will send.
func (p profile) normalised() profile {
	p.Name = cutUTF16(p.Name, MaxProfileName)
	if p.Version != "v3" {
		p.V3, p.AcceptTraps = V3Block{}, false
		return p
	}
	p.Community = ""
	v := &p.V3
	if !slices.Contains(SecLevels, v.SecLevel) {
		v.SecLevel = "AuthPriv"
	}
	if !slices.Contains(AuthProtocols, v.AuthProto) {
		v.AuthProto = "SHA"
	}
	if !slices.Contains(PrivProtocols, v.PrivProto) {
		v.PrivProto = "AES"
	}
	if !UsesAuth(v.SecLevel) {
		v.AuthPass = ""
	}
	if !UsesPriv(v.SecLevel) {
		v.PrivPass = ""
	}
	return p
}

// UsesAuth and UsesPriv say what a security level asks for.
func UsesAuth(level string) bool { return level == "AuthNoPriv" || level == "AuthPriv" }
func UsesPriv(level string) bool { return level == "AuthPriv" }

// withProfile is the identity a profile gives over base: its version and
// only the credential that version uses (profileIdentity).
func (p profile) over(base identity) identity {
	id := base
	id.SnmpVersion = p.Version
	id.Community = ""
	id.V3 = V3Block{SecLevel: "NoAuthNoPriv"}
	if p.Version == "v3" {
		id.V3 = p.V3
	} else {
		id.Community = p.Community
	}
	id.Ref = p.ID
	return id
}

// overrideOf is what a target has of its own, nil for nothing.
func overrideOf(d settingsDoc, address string) map[string]json.RawMessage {
	return overridesOf(d)(address)
}

// overridesOf gives each target's overrides, the document read once: an override is a
// few fields, and all of them are read to find one.
func overridesOf(d settingsDoc) func(address string) map[string]json.RawMessage {
	var overrides map[string]json.RawMessage
	field(d, &overrides, "targetOverrides")
	return func(address string) map[string]json.RawMessage {
		var ov map[string]json.RawMessage
		if raw, ok := overrides[address]; ok {
			_ = json.Unmarshal(raw, &ov)
		}
		return ov
	}
}

// targetIdentity is getEffectiveSettings: the identity from exactly one
// place — the target's profile, its own overrides, or the defaults — then
// its transport, and a port the address names over every other.
func targetIdentity(d settingsDoc, address string) identity {
	return identitiesOf(d)(address)
}

// identitiesOf is targetIdentity for whoever asks it of many targets: the document is
// read once, where reading it for each of five hundred took 0.3 s.
func identitiesOf(d settingsDoc) func(address string) identity {
	base, profiles, overrides := defaultIdentity(d), profilesOf(d), overridesOf(d)
	return func(address string) identity {
		return resolveIdentity(base, profiles, overrides(address), address)
	}
}

// resolveIdentity is targetIdentity over what was read of the document: the
// default identifiers, the profiles and what the target has of its own.
func resolveIdentity(base identity, profiles []profile, ov map[string]json.RawMessage, address string) identity {
	id := base
	if ov != nil {
		var pid string
		if raw, ok := ov["profile"]; ok {
			_ = json.Unmarshal(raw, &pid)
		}
		i := slices.IndexFunc(profiles, func(p profile) bool { return pid != "" && p.ID == pid })
		_, community := ov["community"]
		_, version := ov["snmpVersion"]
		_, v3 := ov["v3"]
		switch {
		case i >= 0:
			id = profiles[i].over(base)
		case community || version || v3:
			if community {
				id.Community = stringOf(ov["community"])
			}
			if version {
				id.SnmpVersion = stringOf(ov["snmpVersion"])
			}
			if v3 {
				id.V3 = base.V3.over(ov["v3"])
			}
			id.Ref = ""
		}
		for k, p := range map[string]*int{"port": &id.Port, "timeout": &id.Timeout, "retries": &id.Retries, "walkRepetitions": &id.Repetitions} {
			if raw, ok := ov[k]; ok {
				_ = json.Unmarshal(raw, p)
			}
		}
	}
	if _, port := netaddr.SplitTarget(address, 0); port != 0 {
		id.Port = port
	}
	return id
}

// open opens the identity's sealed credentials with the settings' key.
func (a *App) open(id identity) (identity, error) {
	plain, err := a.SettingsOpen([]string{id.Community, id.V3.AuthPass, id.V3.PrivPass})
	if err != nil {
		return id, fmt.Errorf("the stored identifiers cannot be opened: %w", err)
	}
	id.Community, id.V3.AuthPass, id.V3.PrivPass = plain[0], plain[1], plain[2]
	return id, nil
}

func (id identity) v3() snmp.V3Params {
	return snmp.V3Params{
		User: id.V3.User, AuthProto: id.V3.AuthProto, AuthPass: id.V3.AuthPass, PrivProto: id.V3.PrivProto,
		PrivPass: id.V3.PrivPass, SecLevel: id.V3.SecLevel, ContextName: id.V3.ContextName,
	}
}

// request is buildTestRequest.
func (id identity) request(target string) snmp.TestRequest {
	return snmp.TestRequest{Target: target, Community: id.Community, Version: id.SnmpVersion, Port: id.Port, Timeout: id.Timeout, V3: id.v3()}
}

// connection is buildMonitorConnection, with the version a session is bound
// in.
func (id identity) connection() (string, engine.MonitorConnection) {
	version := id.SnmpVersion
	if version == "" {
		version = "v2c"
	}
	return version, engine.MonitorConnection{
		Port: id.Port, TimeoutSec: id.Timeout, Retries: id.Retries, Community: id.Community, V3: id.v3(), Profile: id.Ref,
	}
}

// targetRequest is the request testing target is sent as, its credentials
// opened.
func (a *App) targetRequest(target string) (snmp.TestRequest, error) {
	id, err := a.open(targetIdentity(a.loadSettings(), target))
	if err != nil {
		return snmp.TestRequest{}, err
	}
	return id.request(target), nil
}

// targetConnection is what a preset is bound to target with.
func (a *App) targetConnection(target string) (string, engine.MonitorConnection, error) {
	id, err := a.open(targetIdentity(a.loadSettings(), target))
	if err != nil {
		return "", engine.MonitorConnection{}, err
	}
	version, conn := id.connection()
	return version, conn, nil
}
