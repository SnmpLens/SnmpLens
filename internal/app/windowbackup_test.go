package app

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

// sealedSettings writes a settings document whose credentials are sealed,
// as the renderer leaves it, beside two stores and one of the wrong kind.
func sealedSettings(t *testing.T, a *App) {
	t.Helper()
	plain := []string{"PUBLIC", "AUTH", "OV", "PROF"}
	sealed, err := a.SettingsSeal(plain)
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"targets": "10.0.0.1,10.0.0.2", "community": sealed[0], "theme": "dark",
		"v3": map[string]any{"user": "ops", "authPass": sealed[1], "privPass": ""},
		"targetOverrides": map[string]any{
			"10.0.0.1": map[string]any{"port": 1161},
			"10.0.0.2": map[string]any{"community": sealed[2]},
		},
		"credentialProfiles": []any{map[string]any{"id": "p1", "name": "ro", "community": sealed[3]}, "junk"},
	}
	raw, _ := json.Marshal(doc)
	for key, value := range map[string]string{
		"settings":           string(raw),
		"snmplens_favorites": `["1.3.6.1.2.1.1.1.0"]`,
		"snmplens_paths":     `{"enabledMibs":{"IF-MIB":true}}`,
		"snmpMonitorView":    `["not","an","object"]`,
		CablesKey:            `{"10.0.0.1|gi1":{"id":"LY-1","type":"OM4"}}`,
	} {
		if err := a.StateSave(key, value); err != nil {
			t.Fatal(err)
		}
	}
}

// A window drawn without the webview backs up what the renderer's half
// carries, read from Go's documents: the settings, the credentials opened and
// taken out by the keys crypto.js gives them, and the stores of their kind.
func TestTheWindowsBackupCarriesWhatTheRenderersDoes(t *testing.T) {
	src := newBackupApp(t)
	sealedSettings(t, src)
	state, secrets, err := src.rendererBackup()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"community": "PUBLIC", "v3.authPass": "AUTH", "o:10.0.0.2.community": "OV", "p:p1.community": "PROF"}
	if !maps.Equal(secrets, want) {
		t.Errorf("secrets %v, want %v", secrets, want)
	}
	if strings.Contains(string(state), "enc:") || strings.Contains(string(state), "PUBLIC") {
		t.Errorf("a credential left in the state: %s", state)
	}
	var got struct {
		Version  int
		Settings map[string]any
		Stores   map[string]json.RawMessage
	}
	if err := json.Unmarshal(state, &got); err != nil {
		t.Fatal(err)
	}
	if ov := got.Settings["targetOverrides"].(map[string]any)["10.0.0.1"].(map[string]any); len(ov) != 1 {
		t.Errorf("an override given a community it never had: %v", ov)
	}
	if keys := slices.Sorted(maps.Keys(got.Stores)); got.Version != 1 || !slices.Equal(keys, []string{"snmplens_favorites", CablesKey, "snmplens_paths"}) {
		t.Errorf("version %d, stores %v", got.Version, keys)
	}

	// Restored on another machine: the credentials sealed under its key.
	dst := newBackupApp(t)
	data, _, err := src.buildBackup(BackupExportRequest{Renderer: state, RendererSecrets: secrets, IncludeSecrets: true,
		Passphrase: backupPassphrase})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := dst.holdBackup("x.snmplens", data, "")
	if err != nil {
		t.Fatal(err)
	}
	report, err := (&Lifecycle{a: dst}).RestoreBackup(sum.Token, backupPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) > 0 || len(report.Renderer) > 0 || !report.SecretsRestored {
		t.Fatalf("report %+v", report)
	}
	docs, _ := dst.StateLoad()
	if docs["snmplens_favorites"] != `["1.3.6.1.2.1.1.1.0"]` {
		t.Errorf("favourites %q", docs["snmplens_favorites"])
	}
	if got := ReadCableNotes(docs[CablesKey]); got["10.0.0.1|gi1"] != (CableNote{Type: "OM4", ID: "LY-1"}) {
		t.Errorf("the cables %q", docs[CablesKey])
	}
	_, opened, err := dst.rendererBackup()
	if err != nil || !maps.Equal(opened, want) {
		t.Errorf("the credentials on the other machine: %v %v", opened, err)
	}
	if strings.Contains(docs["settings"], "PUBLIC") || !strings.Contains(docs["settings"], `"theme":"dark"`) {
		t.Errorf("settings written %s", docs["settings"])
	}

	if p, _ := dst.applyRendererBackup(json.RawMessage(`{"version":2}`), nil); !slices.Equal(p, []string{"rendererUnreadable"}) {
		t.Errorf("an unreadable state: %v", p)
	}
}
