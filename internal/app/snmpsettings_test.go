package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// profileCases is testdata/profiles.json, which tests/profiles.test.mjs reads
// too: the renderer's rules for a credential profile and Go's are one table.
type profileCases struct {
	Normalise []struct {
		Name string
		Raw  json.RawMessage
		Want json.RawMessage
	}
	Check []struct {
		Name     string
		Profile  json.RawMessage
		Profiles []json.RawMessage
		Errors   []ProfileProblem
		Warnings []ProfileProblem
	}
	TrapUsers []struct {
		Name     string
		Settings settingsDoc
		Want     []map[string]string
	}
	Changed []struct {
		Name          string
		Before, After settingsDoc
		Want          []string
	}
}

func readProfileCases(t *testing.T) profileCases {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "profiles.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c profileCases
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Normalise) == 0 || len(c.Check) == 0 || len(c.TrapUsers) == 0 || len(c.Changed) == 0 {
		t.Fatal("testdata/profiles.json has a section with no cases")
	}
	return c
}

// asProfile is a profile as the editor holds it, read from the renderer's
// JSON without normalising: validateProfile checks what it is given.
func asProfile(t *testing.T, raw json.RawMessage) CredentialProfile {
	t.Helper()
	var p struct {
		ID, Name, Version, Community string
		V3                           V3Block
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return CredentialProfile{ID: p.ID, Name: p.Name, Version: p.Version, Community: p.Community, V3: p.V3}
}

// storedShape is a profile as the document holds it, as JSON to compare.
func storedShape(p CredentialProfile) any {
	var v any
	var body []byte
	if p.Version == "v3" {
		body, _ = json.Marshal(storedV3{ID: p.ID, Name: p.Name, Version: p.Version, V3: p.V3, AcceptTraps: p.AcceptTraps})
	} else {
		body, _ = json.Marshal(storedCommunity{ID: p.ID, Name: p.Name, Version: p.Version, Community: p.Community})
	}
	_ = json.Unmarshal(body, &v)
	return v
}

// identifiersOf reads a case's settings as the section would, without the
// defaults a document is read over.
func identifiersOf(d settingsDoc) SnmpIdentifiers {
	ids := SnmpIdentifiers{AcceptDefaultUser: true}
	field(d, &ids.Community, "community")
	ids.V3 = V3Block{}.over(d["v3"])
	var accept *bool
	field(d, &accept, "traps", "acceptDefaultUser")
	if accept != nil {
		ids.AcceptDefaultUser = *accept
	}
	for _, p := range profilesOf(d) {
		ids.Profiles = append(ids.Profiles, CredentialProfile(p))
	}
	return ids
}

func TestAProfileIsHeldToTheRenderersRules(t *testing.T) {
	c := readProfileCases(t)
	for _, tc := range c.Normalise {
		doc := settingsDoc{"credentialProfiles": json.RawMessage("[" + string(tc.Raw) + "]")}
		got := profilesOf(doc)
		if string(tc.Want) == "null" {
			if len(got) != 0 {
				t.Errorf("%s: kept %+v", tc.Name, got)
			}
			continue
		}
		var want any
		_ = json.Unmarshal(tc.Want, &want)
		if len(got) != 1 || !reflect.DeepEqual(storedShape(CredentialProfile(got[0])), want) {
			t.Errorf("%s: %+v\nwant %s", tc.Name, got, tc.Want)
		}
	}
	for _, tc := range c.Check {
		p := asProfile(t, tc.Profile)
		var all []CredentialProfile
		for _, o := range tc.Profiles {
			all = append(all, asProfile(t, o))
		}
		got := CheckProfile(p, all)
		if !reflect.DeepEqual(got.Errors, orEmpty(tc.Errors)) || !reflect.DeepEqual(got.Warnings, orEmpty(tc.Warnings)) {
			t.Errorf("%s: %+v\nwant errors %+v, warnings %+v", tc.Name, got, tc.Errors, tc.Warnings)
		}
	}
	for _, tc := range c.TrapUsers {
		got := []map[string]string{}
		for _, u := range trapUsers(identifiersOf(tc.Settings)) {
			got = append(got, map[string]string{"user": u.User, "secLevel": u.SecLevel, "authProto": u.AuthProto,
				"authPass": u.AuthPass, "privProto": u.PrivProto, "privPass": u.PrivPass, "contextName": u.ContextName})
		}
		if !reflect.DeepEqual(got, orEmpty(tc.Want)) {
			t.Errorf("%s: %v\nwant %v", tc.Name, got, tc.Want)
		}
	}
	for _, tc := range c.Changed {
		var got []string
		for ref := range changedRefs(identifiersOf(tc.Before), identifiersOf(tc.After)) {
			got = append(got, ref)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.Want) {
			t.Errorf("%s: %v, want %v", tc.Name, got, tc.Want)
		}
	}
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// identifiersApp is an App with an engine, a settings key and a document
// holding sealed identifiers: the defaults, a v3 profile given to one target
// and a community profile to none.
func identifiersApp(t *testing.T) *App {
	t.Helper()
	a := newBackupApp(t)
	sealed, err := a.SettingsSeal([]string{"s3cr3t", "auth-pass-1", "priv-pass-1", "edge-ro"})
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"community": sealed[0],
		"targets":   "10.0.0.1\n10.0.0.2 # edge\n",
		"traps":     map[string]any{"persist": true},
		"credentialProfiles": []any{
			map[string]any{"id": "p-core01", "name": "Core", "version": "v3", "v3": map[string]any{
				"user": "ops", "secLevel": "AuthPriv", "authProto": "SHA", "authPass": sealed[1], "privProto": "AES", "privPass": sealed[2]}},
			map[string]any{"id": "p-edge01", "name": "Edge", "version": "v2c", "community": sealed[3]},
		},
		"targetOverrides": map[string]any{
			"10.0.0.1": map[string]any{"profile": "p-core01", "port": 1161},
			"10.0.0.2": map[string]any{"timeout": 9},
		},
		"theme": "dark",
	}
	body, _ := json.Marshal(doc)
	if err := a.StateSave("settings", string(body)); err != nil {
		t.Fatal(err)
	}
	return a
}

// The section is read opened, and written back sealed with every field it
// does not own kept; a profile is given to the targets ticked for it and
// taken from the others, and a new one gets an id.
func TestTheIdentifiersAreReadOpenedAndWrittenSealed(t *testing.T) {
	a := identifiersApp(t)
	ids, err := a.snmpIdentifiers()
	if err != nil {
		t.Fatal(err)
	}
	if ids.Community != "s3cr3t" || ids.Profiles[0].V3.AuthPass != "auth-pass-1" || ids.Profiles[1].Community != "edge-ro" ||
		!ids.AcceptDefaultUser || !ids.Profiles[0].AcceptTraps || ids.Assigned["10.0.0.1"] != "p-core01" || len(ids.Assigned) != 1 {
		t.Fatalf("read %+v", ids)
	}

	ids.Community = "rotated"
	ids.Profiles[1].Community = "edge-rw"
	ids.Profiles = append(ids.Profiles, CredentialProfile{Name: "Lab", Version: "v1", Community: "lab"})
	ids.Assigned = map[string]string{"10.0.0.2": "#2"}
	if _, err := a.saveSnmpIdentifiers(ids); err != nil {
		t.Fatal(err)
	}

	raw, _ := a.StateLoad()
	text := raw["settings"]
	for _, plain := range []string{"rotated", "edge-rw", `"lab"`, "auth-pass-1", "priv-pass-1"} {
		if strings.Contains(text, plain) {
			t.Errorf("%s is in the document in the clear", plain)
		}
	}
	d := a.loadSettings()
	var theme string
	var persist bool
	field(d, &theme, "theme")
	field(d, &persist, "traps", "persist")
	if theme != "dark" || !persist {
		t.Errorf("a field the section does not own was lost: theme %q, traps.persist %v", theme, persist)
	}
	book := readTargetBook(d)
	if book.Profile("10.0.0.1") != "" || !strings.HasPrefix(book.Profile("10.0.0.2"), "p-") {
		t.Errorf("assignments: %q, %q", book.Profile("10.0.0.1"), book.Profile("10.0.0.2"))
	}
	var port, timeout int
	_ = json.Unmarshal(book.override("10.0.0.1")["port"], &port)
	_ = json.Unmarshal(book.override("10.0.0.2")["timeout"], &timeout)
	if port != 1161 || timeout != 9 {
		t.Errorf("a target's transport was lost: port %d, timeout %d", port, timeout)
	}

	again, err := a.snmpIdentifiers()
	if err != nil {
		t.Fatal(err)
	}
	if again.Community != "rotated" || again.Profiles[1].Community != "edge-rw" || len(again.Profiles) != 3 ||
		again.Profiles[2].Community != "lab" || again.Assigned["10.0.0.2"] != again.Profiles[2].ID {
		t.Errorf("read back %+v", again)
	}
}

// A profile that is not valid saves nothing, and the identifiers are not
// edited at all over a store that cannot open them.
func TestNothingIsSavedThatCannotBe(t *testing.T) {
	a := identifiersApp(t)
	before, _ := a.StateLoad()
	ids, _ := a.snmpIdentifiers()
	ids.Profiles = append(ids.Profiles, CredentialProfile{Name: "core", Version: "v2c", Community: "x"})
	if _, err := a.saveSnmpIdentifiers(ids); !errors.Is(err, ErrProfileInvalid) || !strings.Contains(err.Error(), "nameTaken") {
		t.Errorf("a name taken: %v", err)
	}
	after, _ := a.StateLoad()
	if before["settings"] != after["settings"] {
		t.Error("a refused save wrote the document")
	}

	other := newBackupApp(t)
	other.dataDir = a.dataDir
	if _, err := other.snmpIdentifiers(); err == nil {
		t.Error("identifiers sealed with another key were read")
	}
	if _, err := other.saveSnmpIdentifiers(SnmpIdentifiers{Community: "blank"}); err == nil {
		t.Error("identifiers were written over a document they could not open")
	}
}

// A session built from a profile follows it — its own transport kept — and
// one on the defaults follows them in its own version; the trap listener is
// given the users it now accepts.
func TestTheSessionsAndTheListenerFollowTheIdentifiers(t *testing.T) {
	a := identifiersApp(t)
	st := a.localEngine().Storage()
	core, err := st.CreateSession("core", "1.3.6.1.2.1.1.3.0", []string{"10.0.0.1"}, 5000, "v3", "2026-12-01T00:00:00Z", nil,
		&storage.SessionConn{Port: 1161, TimeoutSec: 3, Retries: 2, Profile: "p-core01"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	def, err := st.CreateSession("defaults", "1.3.6.1.2.1.1.3.0", []string{"10.0.0.9"}, 5000, "v1", "2026-12-01T00:00:00Z", nil,
		&storage.SessionConn{Port: 161, TimeoutSec: 2, Retries: 1, Profile: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := a.snmpIdentifiers()
	ids.Profiles[0].V3.AuthPass = "auth-pass-2"
	ids.Community = "rotated"
	ids.Profiles[1].Name = "Edge, renamed"
	saved, err := a.saveSnmpIdentifiers(ids)
	if err != nil {
		t.Fatal(err)
	}
	if saved.SessionsUpdated != 2 || len(saved.SessionErrors) != 0 || saved.TrapError != "" {
		t.Errorf("saved %+v", saved)
	}
	sessions, _ := a.MonitorLoadSessions()
	for _, s := range sessions {
		secret, _ := a.secrets.Get(secrets.SessionRef(s.ID))
		switch s.ID {
		case core:
			if s.Conn.Port != 1161 || s.Conn.Retries != 2 || s.SnmpVersion != "v3" || !strings.Contains(secret, "auth-pass-2") {
				t.Errorf("core: %+v %+v, secret %s", s, s.Conn, secret)
			}
		case def:
			if s.SnmpVersion != "v1" || !strings.Contains(secret, "rotated") {
				t.Errorf("defaults: %+v, secret %s", s, secret)
			}
		}
	}
	users, _ := a.secrets.Get(secrets.TrapUsersRef())
	var remembered []snmp.V3Params
	_ = json.Unmarshal([]byte(users), &remembered)
	if len(remembered) != 1 || remembered[0].User != "ops" || remembered[0].AuthPass != "auth-pass-2" {
		t.Errorf("the listener accepts %+v", remembered)
	}
}

// The window's Start listens on the settings' port and hears the v3 users
// the settings accept, opened; identifiers that cannot be opened start
// nothing.
func TestTheWindowListensWithTheSettingsUsers(t *testing.T) {
	a := identifiersApp(t)
	life := &Lifecycle{a: a}
	port := freeUDPPort(t)
	if err := a.setSetting(port, "trapPort"); err != nil {
		t.Fatal(err)
	}
	info, err := life.ListenForTraps()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.StopTrapListener)
	if info.Users != 1 || len(info.Refused) != 0 || !life.TrapListenerRunning() {
		t.Errorf("listening %v with %+v", life.TrapListenerRunning(), info)
	}
	users, _ := a.secrets.Get(secrets.TrapUsersRef())
	if !strings.Contains(users, `"User":"ops"`) || !strings.Contains(users, "auth-pass-1") {
		t.Errorf("the listener accepts %s", users)
	}
	a.StopTrapListener()

	docs, _ := a.StateLoad()
	if err := a.StateSave("settings", strings.Replace(docs["settings"], `"community":"enc:`, `"community":"enc:AAAA`, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := life.ListenForTraps(); err == nil || life.TrapListenerRunning() {
		t.Errorf("started over identifiers that cannot be opened: %v", err)
	}
}

// A copy is named as uniqueName names it: the base, else the first number
// free, within the bound.
func TestACopyGetsAFreeName(t *testing.T) {
	list := []CredentialProfile{{ID: "p-a", Name: "Core"}, {ID: "p-b", Name: "core 2"}}
	for _, c := range []struct{ base, except, want string }{
		{"Edge", "", "Edge"},
		{" core ", "", "core 3"},
		{"Core", "p-a", "Core"},
		{strings.Repeat("x", 70), "", strings.Repeat("x", 64)},
	} {
		if got := UniqueName(c.base, list, c.except); got != c.want {
			t.Errorf("%q: %q, want %q", c.base, got, c.want)
		}
	}
	long := []CredentialProfile{{ID: "p-a", Name: strings.Repeat("x", 64)}}
	if got := UniqueName(strings.Repeat("x", 64), long, ""); got != strings.Repeat("x", 62)+" 2" {
		t.Errorf("long: %q", got)
	}
	if id := NewProfileID(list); !profileID.MatchString(id) {
		t.Errorf("new id %q", id)
	}
}

// Identifiers being edited are tested over the defaults' transport, or the
// target's own; a port the address names wins either way.
func TestIdentifiersAreTestedOverTheTransportAsked(t *testing.T) {
	a := identifiersApp(t)
	v3 := V3Block{User: "draft", SecLevel: "NoAuthNoPriv"}
	got := a.testRequest(TestedIdentifiers{Target: "10.0.0.1", Version: "v3", V3: v3})
	if got.Port != 161 || got.Version != "v3" || got.V3.User != "draft" || got.Community != "" {
		t.Errorf("over the defaults: %+v", got)
	}
	if got := a.testRequest(TestedIdentifiers{Target: "10.0.0.1", Version: "v2c", Community: "typed", OwnTransport: true}); got.Port != 1161 || got.Community != "typed" {
		t.Errorf("over the target's: %+v", got)
	}
	if got := a.testRequest(TestedIdentifiers{Target: "10.0.0.2:2161", Version: "v1", Community: "c"}); got.Port != 2161 || got.Timeout != 5 {
		t.Errorf("a port named: %+v", got)
	}
	if got := a.testRequest(TestedIdentifiers{Target: "10.0.0.2", Version: "v1", Community: "c", OwnTransport: true}); got.Timeout != 9 {
		t.Errorf("the target's timeout: %+v", got)
	}
}
