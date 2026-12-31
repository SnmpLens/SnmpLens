package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/snmp"
)

// The SNMP section of the settings for a window drawn in Go: the default
// identifiers, the credential profiles and which targets each is given, read
// opened and written sealed, as SnmpSettings.svelte, CredentialProfiles.svelte
// and settingsStore.save do it in the renderer. The rules a profile is held to
// are utils/credentialProfiles.js's, held to it by one table of cases both
// tests read (testdata/profiles.json, tests/profiles.test.mjs).

// The bounds of credentialProfiles.js.
const (
	MaxProfileName = 64
	// MaxUser is usmUserName's: an SnmpAdminString (SIZE(1..32)), in octets.
	MaxUser = 32
	// MinPassphrase is net-snmp's, which most agents follow.
	MinPassphrase = 8
)

// CredentialProfile is a credential profile, opened: a community (v1 or v2c)
// or an SNMPv3 user, with the version it is spoken in.
type CredentialProfile struct {
	// ID is "" for a profile not saved yet; saving gives it one.
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Version   string  `json:"version"`
	Community string  `json:"community"`
	V3        V3Block `json:"v3"`
	// AcceptTraps is whether the trap listener hears this v3 user.
	AcceptTraps bool `json:"acceptTraps"`
}

// SnmpIdentifiers is what the SNMP section edits, opened.
type SnmpIdentifiers struct {
	// Community and V3 are the default identifiers, which every target
	// without a profile or overrides of its own is asked with.
	Community string  `json:"community"`
	V3        V3Block `json:"v3"`
	// AcceptDefaultUser is whether the trap listener hears the default v3
	// user.
	AcceptDefaultUser bool                `json:"acceptDefaultUser"`
	Profiles          []CredentialProfile `json:"profiles"`
	// Assigned is the profile each target is given, by address; a profile
	// not saved yet is named by its index in Profiles, as "#2".
	Assigned map[string]string `json:"assigned"`
	// VersionsOff are the versions of SNMP neither spoken nor heard, whoever asks and
	// whatever a profile or a target says (snmpversions.go).
	VersionsOff []string `json:"versionsOff"`
}

// ProfileProblem is one thing wrong with a profile, or worth knowing about
// it: the field it belongs to and the message's i18n key, with its values.
type ProfileProblem struct {
	Field  string         `json:"field"`
	Key    string         `json:"key"`
	Values map[string]int `json:"values,omitempty"`
}

// ProfileCheck is validateProfile's answer: errors block saving, warnings
// describe what a real network may still need — an agent that knows only MD5
// and DES is a reason to monitor it, not to refuse.
type ProfileCheck struct {
	Errors   []ProfileProblem `json:"errors"`
	Warnings []ProfileProblem `json:"warnings"`
}

// utf16Len is a string's length as JavaScript counts it, which is what the
// renderer's bounds count.
func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// cutUTF16 is s.slice(0, n), never splitting a character.
func cutUTF16(s string, n int) string {
	units := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// CheckProfile is validateProfile: what is wrong with p among profiles, and
// what is merely worth knowing. Every message is an i18n key.
func CheckProfile(p CredentialProfile, profiles []CredentialProfile) ProfileCheck {
	c := ProfileCheck{Errors: []ProfileProblem{}, Warnings: []ProfileProblem{}}
	bad := func(field, key string, values map[string]int) {
		c.Errors = append(c.Errors, ProfileProblem{Field: field, Key: key, Values: values})
	}
	warn := func(field, key string, values map[string]int) {
		c.Warnings = append(c.Warnings, ProfileProblem{Field: field, Key: key, Values: values})
	}
	name := strings.TrimSpace(p.Name)
	switch {
	case name == "":
		bad("name", "profiles.err.nameRequired", nil)
	case utf16Len(name) > MaxProfileName:
		bad("name", "profiles.err.nameTooLong", map[string]int{"max": MaxProfileName})
	case slices.ContainsFunc(profiles, func(o CredentialProfile) bool {
		return o.ID != p.ID && strings.EqualFold(strings.TrimSpace(o.Name), name)
	}):
		bad("name", "profiles.err.nameTaken", nil)
	}
	if p.Version != "v3" {
		if p.Community == "" {
			bad("community", "profiles.err.communityRequired", nil)
		}
		return c
	}
	v := p.V3
	switch {
	case v.User == "":
		bad("user", "profiles.err.userRequired", nil)
	case len(v.User) > MaxUser:
		bad("user", "profiles.err.userTooLong", map[string]int{"max": MaxUser})
	}
	if UsesAuth(v.SecLevel) {
		switch {
		case v.AuthPass == "":
			bad("authPass", "profiles.err.authPassRequired", nil)
		case utf16Len(v.AuthPass) < MinPassphrase:
			warn("authPass", "profiles.warn.shortPass", map[string]int{"min": MinPassphrase})
		}
		if v.AuthProto == "MD5" {
			warn("authProto", "profiles.warn.md5", nil)
		}
	}
	if UsesPriv(v.SecLevel) {
		switch {
		case v.PrivPass == "":
			bad("privPass", "profiles.err.privPassRequired", nil)
		case utf16Len(v.PrivPass) < MinPassphrase:
			warn("privPass", "profiles.warn.shortPass", map[string]int{"min": MinPassphrase})
		}
		if v.PrivProto == "DES" {
			warn("privProto", "profiles.warn.des", nil)
		}
	}
	return c
}

// Normalised is normaliseProfile: the profile as it may be stored. A
// CredentialProfile is the document's profile, opened, field for field.
func (p CredentialProfile) Normalised() CredentialProfile {
	return CredentialProfile(profile(p).normalised())
}

// NewV3 is what a new SNMPv3 profile starts as: authenticated and encrypted,
// with the most widely supported pair that is not broken.
var NewV3 = V3Block{SecLevel: "AuthPriv", AuthProto: "SHA", PrivProto: "AES"}

// NewProfileID is newProfileId: "p-" and ten characters drawn as the
// renderer draws them, base 36, none of profiles'.
func NewProfileID(profiles []CredentialProfile) string {
	for {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		var sb strings.Builder
		for _, x := range b {
			s := strconv.FormatInt(int64(x), 36)
			if len(s) < 2 {
				s = "0" + s
			}
			sb.WriteString(s)
		}
		id := "p-" + sb.String()[:10]
		if !slices.ContainsFunc(profiles, func(p CredentialProfile) bool { return p.ID == id }) {
			return id
		}
	}
}

// UniqueName is uniqueName: base, or base with the first number that makes
// it a name no other profile than except has, within MaxProfileName.
func UniqueName(base string, profiles []CredentialProfile, except string) string {
	taken := map[string]bool{}
	for _, p := range profiles {
		if p.ID != except {
			taken[strings.ToLower(strings.TrimSpace(p.Name))] = true
		}
	}
	root := cutUTF16(strings.TrimSpace(base), MaxProfileName)
	if !taken[strings.ToLower(root)] {
		return root
	}
	for n := 2; ; n++ {
		suffix := " " + strconv.Itoa(n)
		candidate := cutUTF16(root, MaxProfileName-len(suffix)) + suffix
		if !taken[strings.ToLower(candidate)] {
			return candidate
		}
	}
}

// Identity is what p makes a request say: its version and only the
// credential that version uses (profileIdentity).
func (p CredentialProfile) Identity() (version, community string, v3 V3Block) {
	if p.Version == "v3" {
		return "v3", "", p.V3
	}
	return p.Version, p.Community, V3Block{SecLevel: "NoAuthNoPriv"}
}

// TestedIdentifiers are identifiers a device is asked with before they are saved,
// given opened.
type TestedIdentifiers struct {
	Target, Version, Community string
	V3                         V3Block
	// OwnTransport asks with the port, the timeout and the retries of the target,
	// as the profile editor does, and not with the default ones, as the section
	// does. A port the address names wins either way.
	OwnTransport bool
}

func (a *App) testRequest(t TestedIdentifiers) snmp.TestRequest {
	d := a.loadSettings()
	id := defaultIdentity(d)
	if t.OwnTransport {
		id = targetIdentity(d, t.Target)
	} else if _, port := netaddr.SplitTarget(t.Target, 0); port != 0 {
		id.Port = port
	}
	id.SnmpVersion, id.Community, id.V3 = t.Version, t.Community, t.V3
	return id.request(t.Target)
}

// snmpIdentifiers reads the section's fields and opens them with the
// settings' key. Opening that fails is an error: the window must then edit
// nothing, since saving blanks would overwrite the credentials sealed.
func (a *App) snmpIdentifiers() (SnmpIdentifiers, error) {
	ids := sealedIdentifiers(a.loadSettings())
	if err := a.openIdentifiers(&ids); err != nil {
		return SnmpIdentifiers{}, err
	}
	return ids, nil
}

func (a *App) openIdentifiers(ids *SnmpIdentifiers) error {
	sealed := ids.secrets()
	plain, err := a.SettingsOpen(sealed.values())
	if err != nil {
		return fmt.Errorf("the stored identifiers cannot be opened: %w", err)
	}
	sealed.put(plain)
	return nil
}

// sealedIdentifiers are the section's fields as the document holds them.
func sealedIdentifiers(d settingsDoc) SnmpIdentifiers {
	def := defaultIdentity(d)
	ids := SnmpIdentifiers{Community: def.Community, V3: def.V3, AcceptDefaultUser: true, Assigned: map[string]string{}, VersionsOff: versionsOffOf(d).Names()}
	var accept *bool
	field(d, &accept, "traps", "acceptDefaultUser")
	if accept != nil {
		ids.AcceptDefaultUser = *accept
	}
	for _, p := range profilesOf(d) {
		ids.Profiles = append(ids.Profiles, CredentialProfile(p))
	}
	book := readTargetBook(d)
	for _, t := range book.List {
		if pid := book.Profile(t.Address); pid != "" && slices.ContainsFunc(ids.Profiles, func(p CredentialProfile) bool { return p.ID == pid }) {
			ids.Assigned[t.Address] = pid
		}
	}
	return ids
}

// secretSlot is one sensitive field, by whose it is: a profile's go by its ID,
// wherever it is in the list.
type secretSlot struct {
	of string
	at *string
}

// secretSlots are the sensitive fields of ids, in one order, to seal or open
// in one batch.
type secretSlots []secretSlot

func (s secretSlots) values() []string {
	out := make([]string, len(s))
	for i, p := range s {
		out[i] = *p.at
	}
	return out
}

// kind is which of the three it is: community, authPass or privPass.
func (s secretSlot) kind() string { return s.of[strings.LastIndexByte(s.of, ' ')+1:] }

func (s secretSlots) put(values []string) {
	for i, p := range s {
		*p.at = values[i]
	}
}

func (ids *SnmpIdentifiers) secrets() secretSlots {
	slots := secretSlots{{"community", &ids.Community}, {"authPass", &ids.V3.AuthPass}, {"privPass", &ids.V3.PrivPass}}
	for i := range ids.Profiles {
		p := &ids.Profiles[i]
		slots = append(slots, secretSlot{p.ID + " community", &p.Community}, secretSlot{p.ID + " authPass", &p.V3.AuthPass}, secretSlot{p.ID + " privPass", &p.V3.PrivPass})
	}
	return slots
}

// sealIdentifiers seals next, but for what is as it was: that stays sealed as it is
// in was, so that a save changes in the document what the person changed, and those
// a server tells of it are told of no more.
func (a *App) sealIdentifiers(next, before, was *SnmpIdentifiers) error {
	type kept struct{ plain, sealed string }
	held := map[string]kept{}
	sealed := was.secrets()
	for i, s := range before.secrets() {
		held[s.of] = kept{*s.at, *sealed[i].at}
	}
	slots := next.secrets()
	values := slots.values()
	out, err := a.SettingsSeal(values)
	if err != nil {
		return fmt.Errorf("the identifiers cannot be sealed, so nothing was saved: %w", err)
	}
	for i, s := range slots {
		if k, ok := held[s.of]; ok && k.plain == values[i] && a.sealedNow(k.sealed) {
			out[i] = k.sealed
		}
	}
	slots.put(out)
	return nil
}

// ErrProfileInvalid is a profile saving refuses, its first error named.
var ErrProfileInvalid = errors.New("a credential profile is not valid")

// SnmpSaved is what saving the identifiers set in motion: the monitoring
// sessions given the new credentials, and the trap listener's users.
type SnmpSaved struct {
	SessionsUpdated int
	// SessionErrors are the sessions that could not be given them.
	SessionErrors []string
	Trap          snmp.TrapListenerInfo
	TrapError     string
	// VersionsError is why the supervision could not be told which versions are off.
	VersionsError string
}

// storedCommunity and storedV3 are a profile as credentialProfiles.js writes
// it, by kind.
type storedCommunity struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Community string `json:"community"`
}

type storedV3 struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Version     string  `json:"version"`
	V3          V3Block `json:"v3"`
	AcceptTraps bool    `json:"acceptTraps"`
}

// saveSnmpIdentifiers writes the section: the profiles normalised and each
// held to CheckProfile, a new one given an id, every credential sealed
// before anything is written — sealing that fails writes nothing, never the
// plaintext — and the targets given the profiles Assigned names, a target
// whose profile is gone back on the defaults. Then what was built from the
// identifiers follows them: the sessions whose identifiers changed are given
// the new ones, keeping their transport, and the trap listener the users it
// now accepts.
func (a *App) saveSnmpIdentifiers(next SnmpIdentifiers) (SnmpSaved, error) {
	was := sealedIdentifiers(a.loadSettings())
	before := was
	before.Profiles = slices.Clone(was.Profiles)
	if err := a.openIdentifiers(&before); err != nil {
		return SnmpSaved{}, err
	}
	next = next.identified()
	saved := next
	saved.Profiles = nil
	for _, p := range next.Profiles {
		if !profileID.MatchString(p.ID) || slices.ContainsFunc(saved.Profiles, func(o CredentialProfile) bool { return o.ID == p.ID }) {
			return SnmpSaved{}, fmt.Errorf("%w: %q is not an id a profile can have", ErrProfileInvalid, p.ID)
		}
		if !slices.Contains(ProfileVersions, p.Version) {
			return SnmpSaved{}, fmt.Errorf("%w: %q is not an SNMP version", ErrProfileInvalid, p.Version)
		}
		saved.Profiles = append(saved.Profiles, p.Normalised())
	}
	for _, p := range saved.Profiles {
		if c := CheckProfile(p, saved.Profiles); len(c.Errors) > 0 {
			return SnmpSaved{}, fmt.Errorf("%w: %s, %s", ErrProfileInvalid, p.Name, c.Errors[0].Key)
		}
	}
	assigned := map[string]string{}
	for address, id := range next.Assigned {
		if slices.ContainsFunc(saved.Profiles, func(p CredentialProfile) bool { return p.ID == id }) {
			assigned[address] = id
		}
	}
	saved.Assigned = assigned

	sealed := saved
	sealed.Profiles = slices.Clone(saved.Profiles)
	if err := a.sealIdentifiers(&sealed, &before, &was); err != nil {
		return SnmpSaved{}, err
	}

	err := a.changeSettings(func(d settingsDoc) error {
		if err := d.set(sealed.Community, "community"); err != nil {
			return err
		}
		if err := d.set(sealed.V3, "v3"); err != nil {
			return err
		}
		if err := d.set(sealed.AcceptDefaultUser, "traps", "acceptDefaultUser"); err != nil {
			return err
		}
		off := snmp.VersionsOf(sealed.VersionsOff)
		if _, said := d[versionsField]; said || off != 0 {
			if err := d.set(off.Names(), versionsField); err != nil {
				return err
			}
		}
		list := make([]any, 0, len(sealed.Profiles))
		for _, p := range sealed.Profiles {
			if p.Version == "v3" {
				list = append(list, storedV3{ID: p.ID, Name: p.Name, Version: p.Version, V3: p.V3, AcceptTraps: p.AcceptTraps})
			} else {
				list = append(list, storedCommunity{ID: p.ID, Name: p.Name, Version: p.Version, Community: p.Community})
			}
		}
		if err := d.set(list, "credentialProfiles"); err != nil {
			return err
		}
		book := readTargetBook(d)
		var addresses []string
		for _, t := range book.List {
			addresses = append(addresses, t.Address)
		}
		for address := range book.overrides {
			addresses = append(addresses, address)
		}
		for _, address := range addresses {
			if book.Profile(address) != assigned[address] {
				book.AssignProfile(address, assigned[address])
			}
		}
		return book.write(d)
	})
	if err != nil {
		return SnmpSaved{}, err
	}
	err = a.followVersions(false)
	r := a.followIdentifiers(before, saved)
	if err != nil {
		r.VersionsError = err.Error()
	}
	return r, nil
}

// identityKey is a set of identifiers as one comparable string, field by
// field: a session restarted for a change of key order would lose the samples
// its rates are derived from.
func identityKey(version, community string, v V3Block) string {
	return strings.Join([]string{version, community, v.User, v.SecLevel, v.AuthProto, v.AuthPass, v.PrivProto, v.PrivPass, v.ContextName}, "\x00")
}

// changedRefs is changedCredentialRefs: "default" when the default
// identifiers changed, and every profile whose version or credentials did. A
// deleted profile is not a change.
func changedRefs(before, after SnmpIdentifiers) map[string]bool {
	refs := map[string]bool{}
	if identityKey("", before.Community, before.V3) != identityKey("", after.Community, after.V3) {
		refs["default"] = true
	}
	for _, p := range after.Profiles {
		i := slices.IndexFunc(before.Profiles, func(o CredentialProfile) bool { return o.ID == p.ID })
		if i < 0 {
			continue
		}
		if identityKey(before.Profiles[i].Identity()) != identityKey(p.Identity()) {
			refs[p.ID] = true
		}
	}
	return refs
}

// trapUsers is trapUsers: every v3 user the trap listener accepts — the
// default one, then each v3 profile, each unless opted out — reduced to what
// receiving uses.
func trapUsers(ids SnmpIdentifiers) []snmp.V3Params {
	var out []snmp.V3Params
	add := func(v V3Block) {
		if v.User == "" {
			return
		}
		level := v.SecLevel
		if level == "" {
			level = "NoAuthNoPriv"
		}
		u := snmp.V3Params{User: v.User, SecLevel: level}
		if UsesAuth(level) {
			u.AuthProto, u.AuthPass = v.AuthProto, v.AuthPass
		}
		if UsesPriv(level) {
			u.PrivProto, u.PrivPass = v.PrivProto, v.PrivPass
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	if ids.AcceptDefaultUser {
		add(ids.V3)
	}
	for _, p := range ids.Profiles {
		if p.Version == "v3" && p.AcceptTraps {
			add(p.V3)
		}
	}
	return out
}

// followIdentifiers is pollingStore.followCredentials and trapStore's
// syncTrapUsers: each session built from identifiers that changed is given
// the new ones with its own transport kept — the defaults carry no version,
// so a session on them keeps its own — and the listener the users it accepts.
func (a *App) followIdentifiers(before, after SnmpIdentifiers) SnmpSaved {
	var r SnmpSaved
	if refs := changedRefs(before, after); len(refs) > 0 {
		sessions, err := a.MonitorLoadSessions()
		if err != nil {
			r.SessionErrors = append(r.SessionErrors, err.Error())
		}
		for _, s := range sessions {
			if s.Conn == nil || !refs[s.Conn.Profile] {
				continue
			}
			id := identity{Port: s.Conn.Port, Timeout: s.Conn.TimeoutSec, Retries: s.Conn.Retries, Ref: s.Conn.Profile}
			if s.Conn.Profile == "default" {
				id.SnmpVersion, id.Community, id.V3 = s.SnmpVersion, after.Community, after.V3
			} else {
				i := slices.IndexFunc(after.Profiles, func(p CredentialProfile) bool { return p.ID == s.Conn.Profile })
				if i < 0 {
					continue
				}
				id.SnmpVersion, id.Community, id.V3 = after.Profiles[i].Identity()
			}
			version, conn := id.connection()
			if err := a.MonitorUpdateConnection(s.ID, version, conn); err != nil {
				r.SessionErrors = append(r.SessionErrors, err.Error())
				continue
			}
			r.SessionsUpdated++
		}
	}
	info, err := a.UpdateTrapUsers(trapUsers(after))
	r.Trap = info
	if err != nil {
		r.TrapError = err.Error()
	}
	return r
}
