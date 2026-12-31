package app

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// A backup made from a window drawn without the webview carries what the
// renderer's half carries (utils/backupState.js), read from the documents Go
// keeps: the settings with their credentials taken out, and the stores a
// person builds up. A restore writes them back as applyRendererState does.

// carriedDocs is CARRIED: the documents a backup carries beside the
// settings, each with the kind it must be.
var carriedDocs = map[string]string{
	"snmplens_saved_queries":        "array",
	"snmplens_favorites":            "array",
	"snmplens_paths":                "object",
	"snmplens.mibEditor.mutedRules": "array",
	"snmplens_mib_sources":          "object",
	"snmpMonitorView":               "object",
	"snmplens_native_wol":           "array",
	"snmplens_native_maps":          "object",
	"snmplens_native_plans":         "object",
	"snmplens_native_cables":        "object",
	repeatsKey:                      "object",
}

// jsonKind is kindOf, null being an object as typeof says.
func jsonKind(v any) string {
	switch v.(type) {
	case []any:
		return "array"
	case map[string]any, nil:
		return "object"
	case string:
		return "string"
	case bool:
		return "boolean"
	}
	return "number"
}

// credentialSlot is one credential of the settings, by the key crypto.js's
// fields() gives it.
type credentialSlot struct {
	key string
	get func() any
	set func(string)
}

// kind is which of the three a slot is for: community, authPass or privPass.
func (s credentialSlot) kind() string { return s.key[strings.LastIndexByte(s.key, '.')+1:] }

// credentialSlots is fields(): the default identifiers' three, then each
// override's and each profile's, only those it has.
func credentialSlots(settings map[string]any) []credentialSlot {
	var out []credentialSlot
	nested := func(path ...string) credentialSlot {
		return credentialSlot{
			key: strings.Join(path, "."),
			get: func() any {
				var cur any = settings
				for _, p := range path {
					m, ok := cur.(map[string]any)
					if !ok {
						return nil
					}
					cur = m[p]
				}
				return cur
			},
			set: func(v string) {
				cur := settings
				for _, p := range path[:len(path)-1] {
					next, ok := cur[p].(map[string]any)
					if !ok {
						next = map[string]any{}
						cur[p] = next
					}
					cur = next
				}
				cur[path[len(path)-1]] = v
			},
		}
	}
	out = append(out, nested("community"), nested("v3", "authPass"), nested("v3", "privPass"))
	own := func(prefix string, m map[string]any) {
		if _, ok := m["community"]; ok {
			out = append(out, credentialSlot{prefix + ".community", func() any { return m["community"] }, func(v string) { m["community"] = v }})
		}
		v3, ok := m["v3"].(map[string]any)
		if !ok {
			return
		}
		for _, f := range []string{"authPass", "privPass"} {
			if _, ok := v3[f]; ok {
				out = append(out, credentialSlot{prefix + ".v3." + f, func() any { return v3[f] }, func(v string) { v3[f] = v }})
			}
		}
	}
	if overrides, ok := settings["targetOverrides"].(map[string]any); ok {
		// Object.keys keeps the order the document was written in; a key
		// says which slot is which, so the order here changes nothing.
		for _, addr := range slices.Sorted(maps.Keys(overrides)) {
			if ov, ok := overrides[addr].(map[string]any); ok {
				own("o:"+addr, ov)
			}
		}
	}
	if profiles, ok := settings["credentialProfiles"].([]any); ok {
		for _, p := range profiles {
			if m, ok := p.(map[string]any); ok {
				if id, ok := m["id"].(string); ok {
					own("p:"+id, m)
				}
			}
		}
	}
	return out
}

// takeCredentials is takeSecrets over settings whose credentials are
// opened: they are blanked in place and returned by key.
func takeCredentials(settings map[string]any) map[string]string {
	secrets := map[string]string{}
	for _, s := range credentialSlots(settings) {
		v, ok := s.get().(string)
		if !ok {
			continue
		}
		if v != "" && !strings.HasPrefix(v, settingsPrefix) {
			secrets[s.key] = v
		}
		s.set("")
	}
	return secrets
}

// rendererBackup is collectRendererState over Go's documents: the settings,
// their credentials opened and taken out, and the carried stores.
func (a *App) rendererBackup() (json.RawMessage, map[string]string, error) {
	docs, err := a.StateLoad()
	if err != nil {
		return nil, nil, err
	}
	settings := map[string]any{}
	if raw, ok := docs["settings"]; ok {
		var v any
		if json.Unmarshal([]byte(raw), &v) == nil {
			if m, ok := v.(map[string]any); ok {
				settings = m
			}
		}
	}
	// Opened as the renderer opens them, in one batch; one that cannot be
	// leaves every credential blank, as the renderer's memory holds them.
	slots := credentialSlots(settings)
	values := make([]string, len(slots))
	for i, s := range slots {
		values[i], _ = s.get().(string)
	}
	opened, err := a.SettingsOpen(values)
	for i, s := range slots {
		if _, ok := s.get().(string); !ok {
			continue
		}
		switch {
		case err == nil:
			s.set(opened[i])
		case strings.HasPrefix(values[i], settingsPrefix):
			s.set("")
		}
	}
	secrets := takeCredentials(settings)
	stores := map[string]any{}
	for key, kind := range carriedDocs {
		raw, ok := docs[key]
		if !ok {
			continue
		}
		var v any
		if json.Unmarshal([]byte(raw), &v) == nil && jsonKind(v) == kind {
			stores[key] = v
		}
	}
	state, err := json.Marshal(map[string]any{"version": 1, "settings": settings, "stores": stores})
	return state, secrets, err
}

// VersionsStay is said with the problems of a restore: a version of SNMP that is off here
// and not in the backup stays off.
const VersionsStay = "versionsStay"

// applyRendererBackup is applyRendererState: the stores written, then the
// settings with the backup's credentials sealed under this machine's key,
// or without them when it cannot seal, never in the clear. It returns the
// problems as i18n key suffixes, and what could not be written as Go says
// it.
func (a *App) applyRendererBackup(state json.RawMessage, secrets map[string]string) (problems, failed []string) {
	var s map[string]any
	if json.Unmarshal(state, &s) != nil || s == nil || s["version"] != float64(1) {
		return []string{"rendererUnreadable"}, nil
	}
	if stores, ok := s["stores"].(map[string]any); ok {
		for _, key := range slices.Sorted(maps.Keys(carriedDocs)) {
			v, ok := stores[key]
			if !ok || jsonKind(v) != carriedDocs[key] {
				continue
			}
			raw, _ := json.Marshal(v)
			if err := a.StateSave(key, string(raw)); err != nil {
				failed = append(failed, err.Error())
			}
		}
	}
	settings, ok := s["settings"].(map[string]any)
	if !ok {
		return problems, failed
	}
	st := a.SettingsKeyStatus()
	canSeal := st.Available && st.Error == ""
	if len(secrets) > 0 && !canSeal {
		problems = append(problems, "notSealed")
	}
	slots := credentialSlots(settings)
	for _, sl := range slots {
		if v, ok := secrets[sl.key]; ok && canSeal {
			sl.set(v)
		}
	}
	values := make([]string, len(slots))
	for i, sl := range slots {
		values[i], _ = sl.get().(string)
	}
	if canSeal {
		sealed, err := a.SettingsSeal(values)
		if err != nil {
			takeCredentials(settings)
			if len(secrets) > 0 {
				problems = append(problems, "notSealed")
			}
		} else {
			for i, sl := range slots {
				if values[i] != "" || sealed[i] != "" {
					sl.set(sealed[i])
				}
			}
		}
	}
	raw, err := json.Marshal(settings)
	if err == nil {
		a.settingsMu.Lock()
		if d, bad := settingsText(string(raw)); bad == nil && a.versionsOff()&^versionsOffOf(d) != 0 {
			problems = append(problems, VersionsStay)
		}
		a.next.restoring(func() { err = a.StateSave("settings", string(raw)) })
		a.settingsMu.Unlock()
	}
	if err != nil {
		failed = append(failed, err.Error())
	}
	return problems, failed
}

// RestoreReport is what a restore found, as the webview keeps it across the
// reload that applies it.
type RestoreReport struct {
	// Problems are Go's, as it wrote them; Renderer the window's half's, as
	// keys under backup.problem.
	Problems        []string
	Renderer        []string
	SecretsRestored bool
}

// ExportBackup is BackupSettings' export: the renderer's half read from Go's
// documents, the credentials carried only when asked.
func (l *Lifecycle) ExportBackup(includeSecrets bool, passphrase string, includeMibs bool) (BackupExportResult, error) {
	renderer, secrets, err := l.a.rendererBackup()
	if err != nil {
		return BackupExportResult{}, err
	}
	if !includeSecrets {
		secrets, passphrase = map[string]string{}, ""
	}
	return l.a.BackupExport(BackupExportRequest{
		Renderer: renderer, RendererSecrets: secrets,
		IncludeSecrets: includeSecrets, Passphrase: passphrase, IncludeMibs: includeMibs,
	})
}

// RestoreBackup restores the backup chosen last, the configuration as it
// stands saved first, then writes the renderer's half back; the trap
// listener then hears the users the restored settings accept, as the
// renderer's reload has it told.
func (l *Lifecycle) RestoreBackup(token, passphrase string) (RestoreReport, error) {
	current, secrets, err := l.a.rendererBackup()
	if err != nil {
		return RestoreReport{}, err
	}
	res, err := l.a.BackupRestore(BackupRestoreRequest{
		Token: token, Passphrase: passphrase,
		CurrentRenderer: current, CurrentRendererSecrets: secrets,
	})
	if err != nil {
		return RestoreReport{}, err
	}
	report := RestoreReport{Problems: res.Problems, SecretsRestored: res.SecretsRestored}
	if len(res.Renderer) > 0 {
		var failed []string
		report.Renderer, failed = l.a.applyRendererBackup(res.Renderer, res.RendererSecrets)
		report.Problems = append(report.Problems, failed...)
	}
	if ids, err := l.a.snmpIdentifiers(); err == nil {
		_, _ = l.a.UpdateTrapUsers(trapUsers(ids))
	}
	return report, nil
}
