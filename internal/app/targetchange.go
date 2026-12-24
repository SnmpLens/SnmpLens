package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/snmp"
)

// What the native window's Targets dialog asks beside one change at a time:
// what a target is asked with, one change for several of them, several added at
// once with the identifiers each accepts, and whether each answers.

// TargetAccess is what a target is asked with, without the credentials.
type TargetAccess struct {
	// Ref is whose identifiers they are: "default", a profile's ID, or "" for
	// the target's own. Name is the profile's.
	Ref, Name string
	Version   string
	// Port is the one the address names, when it names one (PortInAddress).
	Port, Timeout, Retries int
	PortInAddress          bool
	// Own says that the port, the timeout or the retries are the target's.
	Own bool
}

// Access says what a target is asked with, by the rule its requests are sent
// by (targetIdentity).
func (b *TargetBook) Access(address string) TargetAccess {
	base, profiles := b.base, b.profiles
	if base.Port == 0 { // a book read from no document
		base, profiles = identityDefaults, nil
		base.Ref = "default"
		for _, p := range b.Profiles {
			profiles = append(profiles, profile{ID: p.ID, Name: p.Name, Version: p.Version})
		}
	}
	ov := b.override(address)
	id := resolveIdentity(base, profiles, ov, address)
	out := TargetAccess{Ref: id.Ref, Version: id.SnmpVersion, Port: id.Port, Timeout: id.Timeout, Retries: id.Retries}
	for _, p := range b.Profiles {
		if p.ID == id.Ref {
			out.Name = p.Name
		}
	}
	_, port := netaddr.SplitTarget(address, 0)
	out.PortInAddress = port != 0
	for _, k := range []string{"port", "timeout", "retries"} {
		if _, ok := ov[k]; ok && (k != "port" || !out.PortInAddress) {
			out.Own = true
		}
	}
	return out
}

// UseDefaults gives a target the default identifiers: its profile and the
// credentials of its own go, its port, timeout and retries stay.
func (b *TargetBook) UseDefaults(address string) {
	b.editOverride(address, func(ov map[string]json.RawMessage) {
		for _, k := range []string{"profile", "community", "snmpVersion", "v3"} {
			delete(ov, k)
		}
	})
}

// editOverride changes a target's override as its fields; one left with none
// goes.
func (b *TargetBook) editOverride(address string, edit func(map[string]json.RawMessage)) {
	b.maps()
	ov := b.override(address)
	if ov == nil {
		ov = map[string]json.RawMessage{}
	}
	edit(ov)
	if len(ov) == 0 {
		delete(b.overrides, address)
		return
	}
	b.overrides[address], _ = json.Marshal(ov)
}

// TargetsChange is one change for several targets: a field left nil, or empty
// in Place, is left as each has it.
type TargetsChange struct {
	Group *string
	// Profile is a profile's ID, "" for the default identifiers.
	Profile                *string
	Port, Timeout, Retries *int
	Place                  TargetPlace
}

// Change writes c to every one of these targets, or to none.
func (b *TargetBook) Change(c TargetsChange, addresses ...string) error {
	for _, l := range []struct {
		n    *int
		l    Limit
		name string
	}{{c.Port, PortLimit, "the port"}, {c.Timeout, TimeoutLimit, "the timeout"}, {c.Retries, RetriesLimit, "the retries"}} {
		if l.n != nil {
			if err := l.l.check(l.name, *l.n); err != nil {
				return err
			}
		}
	}
	if c.Profile != nil && *c.Profile != "" && !slices.ContainsFunc(b.Profiles, func(p ProfileRef) bool { return p.ID == *c.Profile }) {
		return ErrProfileInvalid
	}
	for _, a := range addresses {
		if b.index(a) < 0 {
			continue
		}
		if c.Group != nil {
			b.Move(a, *c.Group)
		}
		switch {
		case c.Profile == nil:
		case *c.Profile == "":
			b.UseDefaults(a)
		default:
			b.AssignProfile(a, *c.Profile)
		}
		if c.Port != nil || c.Timeout != nil || c.Retries != nil {
			_, named := netaddr.SplitTarget(a, 0)
			b.editOverride(a, func(ov map[string]json.RawMessage) {
				for k, n := range map[string]*int{"port": c.Port, "timeout": c.Timeout, "retries": c.Retries} {
					// A port the address names is the one used: never overridden.
					if n != nil && (k != "port" || named == 0) {
						ov[k], _ = json.Marshal(*n)
					}
				}
			})
		}
		b.SetPlace(a, b.Place(a).over(c.Place))
	}
	return nil
}

// NewTarget is a target about to be added: its address, the name typed for it,
// and the profile it is given, "" for the default identifiers.
type NewTarget struct {
	Address, Label, Profile string
}

// maxNewTargets bounds what is read of a list, pasted or from a file.
const maxNewTargets = 20000

// ParseNewTargets reads a list of addresses, one a line, each with its name
// after it if there is one: after a "#" as the list itself is written, a comma,
// a semicolon or a tab as a spreadsheet writes it, or a space. An address given
// twice is read once, and a line that begins with "#" or "//" is a comment.
func ParseNewTargets(text string) []NewTarget {
	var out []NewTarget
	seen := map[string]bool{}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		address, label := line, ""
		if i := strings.IndexFunc(line, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("#,;", r) }); i >= 0 {
			address, label = line[:i], line[i:]
			// Another column follows a second separator of the same kind.
			between := ""
			if t := strings.TrimLeft(label, " "); strings.ContainsRune("#,;\t", rune(t[0])) {
				between, label = t[:1], t[1:]
			}
			if between != "" {
				label, _, _ = strings.Cut(label, between)
			}
			// The list keeps "address # name", and no "#" in the name.
			label, _, _ = strings.Cut(label, "#")
			label = strings.TrimSpace(strings.Trim(strings.TrimSpace(label), `"`))
			if between != "" && len(out) == 0 && slices.Contains([]string{"address", "ip", "host", "hostname", "target"}, strings.ToLower(address)) {
				continue // the titles of a spreadsheet's columns
			}
		}
		address = strings.Trim(address, `"`)
		if address == "" || seen[address] {
			continue
		}
		seen[address] = true
		if out = append(out, NewTarget{Address: address, Label: label}); len(out) == maxNewTargets {
			break
		}
	}
	return out
}

// ValidTargetAddress says whether an address can be asked at all: an IP
// address or a host name, with or without a port.
func ValidTargetAddress(address string) bool {
	host, _ := netaddr.SplitTarget(address, 0)
	return netaddr.ValidTarget(host) == nil
}

// AddAll puts targets at the end of the list, in one group and with one place,
// and says which it added: one the list holds is left as it is.
func (b *TargetBook) AddAll(list []NewTarget, group string, place TargetPlace) (added []string) {
	for _, t := range list {
		if b.Add(t.Address, t.Label, group, t.Profile) != nil {
			continue
		}
		address := strings.TrimSpace(t.Address)
		b.SetPlace(address, place)
		added = append(added, address)
	}
	return added
}

// TargetCheck is whether a target answered, when it was last asked, and what
// it says of itself.
type TargetCheck struct {
	At    time.Time
	Took  time.Duration
	Error string
	// Name and Location are its sysName and its sysLocation.
	Name, Location string
}

// checkTarget asks a target its system group with its own identifiers, once
// and once again, as TestConnection does.
func (a *App) checkTarget(ctx context.Context, address string) TargetCheck {
	const (
		sysDescr    = "1.3.6.1.2.1.1.1.0"
		sysName     = "1.3.6.1.2.1.1.5.0"
		sysLocation = "1.3.6.1.2.1.1.6.0"
	)
	req, err := a.targetRequest(address)
	if err != nil {
		return TargetCheck{At: time.Now(), Error: err.Error()}
	}
	list := a.snmpClient.GetMany(ctx, []string{address}, []string{sysDescr, sysName, sysLocation},
		req.Community, req.Version, req.Port, req.Timeout, 1, req.V3)
	out := TargetCheck{At: time.Now()}
	if len(list) == 0 {
		out.Error = "no response"
		return out
	}
	m := list[0]
	out.Took = time.Duration(m.ResponseTimeMs) * time.Millisecond
	if len(m.Results) == 0 {
		out.Error = m.Errors[sysDescr]
		return out
	}
	text := func(oid string) string {
		if r := m.Results[oid]; r != nil {
			if s, ok := r.Value.(string); ok {
				return strings.Join(strings.Fields(s), " ")
			}
		}
		return ""
	}
	out.Name, out.Location = text(sysName), text(sysLocation)
	return out
}

// FoundTarget is what an address said when it was asked who it is, and the
// presets that claim it, the closest first, by their files.
type FoundTarget struct {
	snmp.DiscoveryResult
	Presets []string
}

// detectTargets asks each address what it is, with one set of identifiers when
// profile names one ("" for the defaults), or, when it is nil, with every one
// the person keeps: the defaults, then each profile. found is told each as its
// fate is known.
func (a *App) detectTargets(ctx context.Context, addresses []string, profile *string, found func(FoundTarget)) error {
	d := a.loadSettings()
	ids := []string{""}
	if profile != nil {
		ids[0] = *profile
	} else {
		for _, p := range profilesOf(d) {
			ids = append(ids, p.ID)
		}
	}
	base := defaultIdentity(d)
	creds, port, err := a.discoverCredentials("", ids, base.Timeout)
	if err != nil {
		return err
	}
	if len(addresses) == 0 {
		return errors.New("no address to ask")
	}
	list := a.ListPresets()
	a.snmpClient.FindTargets(ctx, addresses, creds, port, base.Timeout, func(r snmp.DiscoveryResult) {
		f := FoundTarget{DiscoveryResult: r}
		if r.Reachable {
			ranked, n := rankForDevice(slices.Clone(list), r.SysObjectID)
			for _, p := range ranked[:min(n, len(ranked))] {
				if p.Problems == 0 {
					f.Presets = append(f.Presets, p.File)
				}
			}
		}
		found(f)
	})
	return nil
}
