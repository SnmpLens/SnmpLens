package app

import (
	"encoding/json"
	"fmt"
	"slices"

	"SnmpLens/pkg/netaddr"
)

// A target's overrides, as TargetOverrideForm.svelte edits them: where its
// identity comes from — the defaults, a credential profile, or identifiers of
// its own — and its transport.

// TargetOverride is one target's overrides, opened. A field left nil is not
// overridden, and falls back on the default; so is a field of V3 left empty.
type TargetOverride struct {
	// Profile is the credential profile the target is given, "" for none.
	// Given one, the identifiers of its own are not kept.
	Profile     string   `json:"profile"`
	Community   *string  `json:"community"`
	SnmpVersion *string  `json:"snmpVersion"`
	V3          *V3Block `json:"v3"`
	Port        *int     `json:"port"`
	Timeout     *int     `json:"timeout"`
	Retries     *int     `json:"retries"`
	Repetitions *int     `json:"walkRepetitions"`
}

// TargetOverrides is what the form shows for one target: its overrides, and
// what each field falls back on.
type TargetOverrides struct {
	Own TargetOverride
	// The default identifiers, opened, and the default transport.
	Community   string
	SnmpVersion string
	V3          V3Block
	Port        int
	Timeout     int
	Retries     int
	Repetitions int
	// Profiles are the credential profiles, without their secrets: the form
	// names them, and a profile's own secrets are the SNMP section's.
	Profiles []CredentialProfile
	// PortInAddress is the port the target's address names, 0 for none: it
	// wins over every port field, so the form offers none.
	PortInAddress int
}

// targetOverrides reads what the form shows for address, its credentials
// opened; refused whole when they cannot be.
func (a *App) targetOverrides(address string) (TargetOverrides, error) {
	ids, err := a.snmpIdentifiers()
	if err != nil {
		return TargetOverrides{}, err
	}
	d := a.loadSettings()
	def := defaultIdentity(d)
	out := TargetOverrides{
		Community: ids.Community, SnmpVersion: def.SnmpVersion, V3: ids.V3,
		Port: def.Port, Timeout: def.Timeout, Retries: def.Retries, Repetitions: def.Repetitions,
	}
	for _, p := range ids.Profiles {
		p.Community, p.V3.AuthPass, p.V3.PrivPass = "", "", ""
		out.Profiles = append(out.Profiles, p)
	}
	if _, port := netaddr.SplitTarget(address, 0); port != 0 {
		out.PortInAddress = port
	}
	ov := readTargetBook(d).override(address)
	own := &out.Own
	if raw, ok := ov["profile"]; ok {
		own.Profile = stringOf(raw)
	}
	if raw, ok := ov["community"]; ok {
		s := stringOf(raw)
		own.Community = &s
	}
	if raw, ok := ov["snmpVersion"]; ok {
		s := stringOf(raw)
		own.SnmpVersion = &s
	}
	if raw, ok := ov["v3"]; ok {
		v := V3Block{}.over(raw)
		own.V3 = &v
	}
	for k, p := range map[string]**int{"port": &own.Port, "timeout": &own.Timeout, "retries": &own.Retries, "walkRepetitions": &own.Repetitions} {
		var n int
		if raw, ok := ov[k]; ok && json.Unmarshal(raw, &n) == nil {
			*p = &n
		}
	}
	var community, authPass, privPass string
	if own.Community != nil {
		community = *own.Community
	}
	if own.V3 != nil {
		authPass, privPass = own.V3.AuthPass, own.V3.PrivPass
	}
	plain, err := a.SettingsOpen([]string{community, authPass, privPass})
	if err != nil {
		return TargetOverrides{}, fmt.Errorf("the stored identifiers cannot be opened: %w", err)
	}
	if own.Community != nil {
		*own.Community = plain[0]
	}
	if own.V3 != nil {
		own.V3.AuthPass, own.V3.PrivPass = plain[1], plain[2]
	}
	return out, nil
}

// fields is the override as the document writes it, its credentials as
// given: a field nil or empty is left out, as saveOverride's clean leaves it,
// and so is a v3 field left empty; the port when the address names one.
func (o TargetOverride) fields(address string) map[string]any {
	m := map[string]any{}
	if o.Profile != "" {
		m["profile"] = o.Profile
	}
	if o.Community != nil && *o.Community != "" {
		m["community"] = *o.Community
	}
	if o.SnmpVersion != nil && *o.SnmpVersion != "" {
		m["snmpVersion"] = *o.SnmpVersion
	}
	if o.V3 != nil {
		v3 := map[string]string{}
		for k, v := range map[string]string{
			"user": o.V3.User, "secLevel": o.V3.SecLevel, "authProto": o.V3.AuthProto, "authPass": o.V3.AuthPass,
			"privProto": o.V3.PrivProto, "privPass": o.V3.PrivPass, "contextName": o.V3.ContextName,
		} {
			if v != "" {
				v3[k] = v
			}
		}
		if len(v3) > 0 {
			m["v3"] = v3
		}
	}
	if _, port := netaddr.SplitTarget(address, 0); o.Port != nil && port == 0 {
		m["port"] = *o.Port
	}
	if o.Timeout != nil {
		m["timeout"] = *o.Timeout
	}
	if o.Retries != nil {
		m["retries"] = *o.Retries
	}
	if o.Repetitions != nil {
		m["walkRepetitions"] = *o.Repetitions
	}
	return m
}

// setTargetOverride replaces a target's overrides with o, its credentials
// sealed before anything is written; no override at all takes the target's
// entry away. A profile given takes the place of the identifiers of its own,
// which are not kept, and one that names no profile is refused.
func (a *App) setTargetOverride(address string, o TargetOverride) error {
	raw, err := a.sealedOverride(address, o)
	if err != nil {
		return err
	}
	return a.changeTargets(func(b *TargetBook) error {
		b.maps()
		if raw == nil {
			delete(b.overrides, address)
		} else {
			b.overrides[address] = raw
		}
		return nil
	})
}

// sealedOverride is o as the settings document keeps it, checked and its
// credentials sealed; nil when it overrides nothing.
func (a *App) sealedOverride(address string, o TargetOverride) (json.RawMessage, error) {
	if o.Profile != "" {
		o.Community, o.SnmpVersion, o.V3 = nil, nil, nil
		if !slices.ContainsFunc(profilesOf(a.loadSettings()), func(p profile) bool { return p.ID == o.Profile }) {
			return nil, fmt.Errorf("%w: no profile %q", ErrProfileInvalid, o.Profile)
		}
	}
	for _, l := range []struct {
		n    *int
		l    Limit
		name string
	}{{o.Port, PortLimit, "the port"}, {o.Timeout, TimeoutLimit, "the timeout"}, {o.Retries, RetriesLimit, "the retries"},
		{o.Repetitions, RepetitionsLimit, "the values a walk asks for at once"}} {
		if l.n != nil {
			if err := l.l.check(l.name, *l.n); err != nil {
				return nil, err
			}
		}
	}
	if o.Community != nil || o.V3 != nil {
		var community string
		var v3 V3Block
		if o.Community != nil {
			community = *o.Community
		}
		if o.V3 != nil {
			v3 = *o.V3
		}
		sealed, err := a.SettingsSeal([]string{community, v3.AuthPass, v3.PrivPass})
		if err != nil {
			return nil, fmt.Errorf("the identifiers cannot be sealed, so nothing was saved: %w", err)
		}
		if o.Community != nil {
			o.Community = &sealed[0]
		}
		if o.V3 != nil {
			v3.AuthPass, v3.PrivPass = sealed[1], sealed[2]
			o.V3 = &v3
		}
	}
	fields := o.fields(address)
	if len(fields) == 0 {
		return nil, nil
	}
	return json.Marshal(fields)
}

// saveTargetAsProfile is the form's "Save as a profile": p joins the
// credential profiles and the target is given it, its transport as given —
// what the identifiers' save sets in motion with it, the trap listener's
// users among them.
func (a *App) saveTargetAsProfile(address string, p CredentialProfile, transport TargetOverride) (SnmpSaved, error) {
	a.forms.Lock()
	defer a.forms.Unlock()
	saved, err := a.rewriteIdentifiersLocked(func(ids *SnmpIdentifiers) error {
		p.ID = NewProfileID(ids.Profiles)
		ids.Profiles = append(ids.Profiles, p)
		ids.Assigned[address] = p.ID
		return nil
	})
	if err != nil {
		return SnmpSaved{}, err
	}
	// The profile and the target given it are one write, the transport the
	// form says a second: in between, the target has its profile and the
	// transport it had.
	transport.Profile, transport.Community, transport.SnmpVersion, transport.V3 = p.ID, nil, nil, nil
	return saved, a.setTargetOverride(address, transport)
}
