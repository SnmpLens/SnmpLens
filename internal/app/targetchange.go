package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"

	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/snmp"

	"github.com/gosnmp/gosnmp"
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
	// Own says that the port, the timeout, the retries or what a walk asks for at
	// once are the target's.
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
	for _, k := range []string{"port", "timeout", "retries", "walkRepetitions"} {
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
	// Repetitions is how many values a request of a walk asks for.
	Repetitions *int
	Place       TargetPlace
}

// Change writes c to every one of these targets, or to none.
func (b *TargetBook) Change(c TargetsChange, addresses ...string) error {
	for _, l := range []struct {
		n    *int
		l    Limit
		name string
	}{{c.Port, PortLimit, "the port"}, {c.Timeout, TimeoutLimit, "the timeout"}, {c.Retries, RetriesLimit, "the retries"},
		{c.Repetitions, RepetitionsLimit, "the values a walk asks for at once"}} {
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
		if c.Port != nil || c.Timeout != nil || c.Retries != nil || c.Repetitions != nil {
			_, named := netaddr.SplitTarget(a, 0)
			b.editOverride(a, func(ov map[string]json.RawMessage) {
				for k, n := range map[string]*int{"port": c.Port, "timeout": c.Timeout, "retries": c.Retries, "walkRepetitions": c.Repetitions} {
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
	At time.Time
	// Took is what the first question took, which every agent answers.
	Took  time.Duration
	Error string
	devicesheet.Who
}

// checkTarget asks a target what it is with its own identifiers, once and once
// again, as TestConnection does.
func (a *App) checkTarget(ctx context.Context, address string) TargetCheck {
	req, err := a.snmpRequest(targetIdentity(a.loadSettings(), address), []string{address})
	if err != nil {
		return TargetCheck{At: time.Now(), Error: err.Error()}
	}
	req.Retries = 1
	asked := devicesheet.AsksWho()
	first := a.askObjects(ctx, req, asked)
	out := TargetCheck{At: time.Now()}
	if first == nil {
		out.Error = "no response"
		return out
	}
	out.Took = time.Duration(first.ResponseTimeMs) * time.Millisecond
	if len(first.Results) == 0 {
		out.Error = first.Errors[asked[0]]
		return out
	}
	answer := devicesheet.Answer{At: out.At, Objects: objectsOf(first)}
	// It answers: what it does not say of the rest is not a failure.
	more := devicesheet.AsksWhoMore(answer)
	then := devicesheet.Answer{Objects: objectsOf(a.askObjects(ctx, req, more.Objects))}
	for _, t := range more.Tables {
		rows, _, _ := a.snmpClient.TableRows(ctx, req, t.Columns, "", t.Max)
		then.Tables = append(then.Tables, sheetRows(rows))
	}
	out.Who = devicesheet.ReadWho(answer.Add(then))
	out.Name, out.Location, out.Model, out.Vendor = oneLine(out.Name), oneLine(out.Location), shortLine(out.Model), shortLine(out.Vendor)
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// askObjects reads objects of the one device of a request, nil when it was not asked.
func (a *App) askObjects(ctx context.Context, req snmp.SnmpRequest, oids []string) *snmp.MultiResult {
	for _, m := range a.snmpClient.GetMany(ctx, req.Targets, oids, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3) {
		return m
	}
	return nil
}

// objectsOf are the objects a device has, as a sheet reads them.
func objectsOf(m *snmp.MultiResult) map[string]gosnmp.SnmpPDU {
	out := map[string]gosnmp.SnmpPDU{}
	if m == nil {
		return out
	}
	for oid, r := range m.Results {
		if p, ok := r.PDU(); ok {
			out[strings.TrimPrefix(oid, ".")] = p
		}
	}
	return out
}
