package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A target's own identifiers are read opened and written sealed, in the
// document's shape the webview writes: only what is given, the v3 fields
// left empty left out.
func TestATargetsOverridesAreReadOpenedAndWrittenSealed(t *testing.T) {
	a := identifiersApp(t)
	got, err := a.targetOverrides("10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	if got.Community != "s3cr3t" || got.Port != 161 || got.Own.Timeout == nil || *got.Own.Timeout != 9 || got.Own.Community != nil ||
		len(got.Profiles) != 2 || got.Profiles[0].V3.AuthPass != "" || got.Profiles[1].Community != "" {
		t.Fatalf("read %+v", got)
	}

	community, version, retries, repeats := "edge-private", "v1", 3, 10
	if err := a.setTargetOverride("10.0.0.2", TargetOverride{
		Community: &community, SnmpVersion: &version, Retries: &retries, Repetitions: &repeats,
		V3: &V3Block{User: "ops2", AuthPass: "auth-pass-2"},
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := a.StateLoad()
	for _, plain := range []string{"edge-private", "auth-pass-2"} {
		if strings.Contains(raw["settings"], plain) {
			t.Errorf("%s is in the document in the clear", plain)
		}
	}
	var ov map[string]any
	_ = json.Unmarshal(readTargetBook(a.loadSettings()).overrides["10.0.0.2"], &ov)
	v3, _ := ov["v3"].(map[string]any)
	if len(ov) != 5 || ov["snmpVersion"] != "v1" || ov["retries"] != 3.0 || ov["walkRepetitions"] != 10.0 || len(v3) != 2 || v3["user"] != "ops2" ||
		!strings.HasPrefix(ov["community"].(string), "enc:") {
		t.Errorf("written %v", ov)
	}
	id, err := a.open(targetIdentity(a.loadSettings(), "10.0.0.2"))
	if err != nil || id.Community != "edge-private" || id.SnmpVersion != "v1" || id.V3.User != "ops2" || id.V3.AuthPass != "auth-pass-2" ||
		id.V3.SecLevel != "NoAuthNoPriv" || id.Retries != 3 || id.Repetitions != 10 || id.Timeout != 5 || id.Ref != "" {
		t.Errorf("resolved %+v, %v", id, err)
	}
	again, err := a.targetOverrides("10.0.0.2")
	if err != nil || *again.Own.Community != "edge-private" || again.Own.V3.AuthPass != "auth-pass-2" || again.Own.Timeout != nil {
		t.Errorf("read back %+v, %v", again.Own, err)
	}

	// A profile given leaves the identifiers of its own behind; one that
	// names nothing is refused; nothing at all takes the entry away.
	if err := a.setTargetOverride("10.0.0.2", TargetOverride{Profile: "p-edge01", Community: &community}); err != nil {
		t.Fatal(err)
	}
	if ov := readTargetBook(a.loadSettings()).override("10.0.0.2"); len(ov) != 1 || stringOf(ov["profile"]) != "p-edge01" {
		t.Errorf("with a profile: %v", ov)
	}
	if err := a.setTargetOverride("10.0.0.2", TargetOverride{Profile: "p-gone00"}); !errors.Is(err, ErrProfileInvalid) {
		t.Errorf("a profile that is not there: %v", err)
	}
	bad := 0
	if err := a.setTargetOverride("10.0.0.2", TargetOverride{Timeout: &bad}); err == nil {
		t.Error("a timeout of 0 was written")
	}
	if err := a.setTargetOverride("10.0.0.2", TargetOverride{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := readTargetBook(a.loadSettings()).overrides["10.0.0.2"]; ok {
		t.Error("cleared, the entry is still there")
	}

	// A port the address names wins, so the override has none.
	port := 2161
	if err := a.setTargetOverride("10.0.0.9:1161", TargetOverride{Port: &port, Retries: &retries}); err != nil {
		t.Fatal(err)
	}
	if ov := readTargetBook(a.loadSettings()).override("10.0.0.9:1161"); len(ov) != 1 || ov["port"] != nil {
		t.Errorf("a port beside the address's: %v", ov)
	}
	if got, _ := a.targetOverrides("10.0.0.9:1161"); got.PortInAddress != 1161 {
		t.Errorf("the address's port: %d", got.PortInAddress)
	}
}

// "Save as a profile" makes a profile of what the target authenticates with
// and gives it the target, with the transport the form says.
func TestATargetsIdentifiersBecomeAProfile(t *testing.T) {
	a := identifiersApp(t)
	timeout := 12
	if _, err := a.saveTargetAsProfile("10.0.0.2", CredentialProfile{Name: "From edge", Version: "v2c", Community: "edge-private"}, TargetOverride{Timeout: &timeout}); err != nil {
		t.Fatal(err)
	}
	d := a.loadSettings()
	ps := profilesOf(d)
	if len(ps) != 3 || ps[2].Name != "From edge" || !strings.HasPrefix(ps[2].Community, "enc:") {
		t.Fatalf("profiles %+v", ps)
	}
	book := readTargetBook(d)
	ov := book.override("10.0.0.2")
	if book.Profile("10.0.0.2") != ps[2].ID || len(ov) != 2 || string(ov["timeout"]) != "12" {
		t.Errorf("the target: %v", ov)
	}
	id, err := a.open(targetIdentity(d, "10.0.0.2"))
	if err != nil || id.Community != "edge-private" || id.Ref != ps[2].ID || id.Timeout != 12 {
		t.Errorf("resolved %+v, %v", id, err)
	}

	// A profile that is not valid is refused, and nothing is written.
	before, _ := a.StateLoad()
	if _, err := a.saveTargetAsProfile("10.0.0.2", CredentialProfile{Name: "From edge", Version: "v2c", Community: "x"}, TargetOverride{}); !errors.Is(err, ErrProfileInvalid) {
		t.Errorf("a name taken: %v", err)
	}
	if after, _ := a.StateLoad(); after["settings"] != before["settings"] {
		t.Error("a refused profile changed the document")
	}
}
