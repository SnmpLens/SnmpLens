package native

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/simulator"
)

// The device editor's form as utils/simulator.js reads it: what the fields
// hold (simDraft), what is wrong with it (simProblems, deviceProblems), and
// the device it saves (payload, devicePayload). Pure, so that it is tested
// without a window.

var simVersions = []string{"v1", "v2c", "v3"}

const (
	simMinPassphrase  = 8
	simMaxEvery       = 86400
	simMaxDests       = 8
	simMaxSchedules   = 8
	simMaxOverrides   = 64
	simMaxLatencyMs   = 10000
	simDefaultTrapPrt = 162
)

// simOverrideTypes are OVERRIDE_TYPES, the SMI types a value of its own
// may have.
var simOverrideTypes = []string{
	"OctetString", "Integer", "Counter32", "Gauge32", "TimeTicks", "Counter64", "ObjectIdentifier", "IpAddress", "Opaque",
}

var simNumericTypes = []string{"Integer", "Counter32", "Gauge32", "TimeTicks", "Counter64"}

// simAgentSubtrees are AGENT_SUBTREES: what the agent counts itself.
var simAgentSubtrees = []string{"1.3.6.1.2.1.11", "1.3.6.1.6.3"}

// simTabs are EDITOR_TABS: each tab and the problems shown on it.
var simTabs = []struct {
	id, key string
	fields  []string
}{
	{"identity", "simulator.tab.identity", []string{"name", "port"}},
	{"access", "simulator.tab.access", []string{"versions", "community", "writeCommunity", "noUser", "users"}},
	{"traps", "simulator.tab.traps", []string{"destinations", "schedules"}},
	{"data", "simulator.tab.data", []string{"params", "overrides"}},
	{"faults", "simulator.tab.faults", nil},
}

type simDraftUser struct {
	User, SecLevel, AuthProto, AuthPass, PrivProto, PrivPass string
	Write                                                    bool
}

type simDraftDest struct {
	ID, Host, Port, Version, Community, User, EngineID string
	Inform                                             bool
}

type simDraftSchedule struct {
	Notification, Every string
	Irregular           bool
}

type simDraftOverride struct {
	OID, Type, Value string
	Hex              bool
}

// simDraft is the form: numbers as they are typed.
type simDraft struct {
	ID, Name, Model, Address, Port string
	Versions                       []string
	Community, WriteCommunity      string
	Users                          []simDraftUser
	Location, Contact              string
	AutoStart                      bool
	Params                         map[string]string
	Overrides                      []simDraftOverride
	Dests                          []simDraftDest
	OnStart, OnAuthFailure         bool
	Schedules                      []simDraftSchedule
}

// simProblems are deviceProblems' answers, keyed by where they are shown:
// "name", "users.0.authPass", "destinations.1.host", "params.ports".
type simProblems map[string]string

// tabs is tabsWithProblems: the tabs a problem is on.
func (p simProblems) tabs() map[string]bool {
	out := map[string]bool{}
	for key := range p {
		head, _, _ := strings.Cut(key, ".")
		for _, t := range simTabs {
			if slices.Contains(t.fields, head) {
				out[t.id] = true
			}
		}
	}
	return out
}

func usesCommunity(versions []string) bool {
	return slices.Contains(versions, "v1") || slices.Contains(versions, "v2c")
}

// jsNumber is Number(s) for what a field holds: "" is 0, and what does not
// read as a number is NaN.
func jsNumber(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

// wholeIn is Number.isInteger(n) && lo <= n <= hi.
func wholeIn(s string, lo, hi float64) bool {
	n := jsNumber(s)
	return n == math.Trunc(n) && n >= lo && n <= hi
}

var (
	oidPattern      = regexp.MustCompile(`^\d+(\.\d+)+$`)
	engineIDPattern = regexp.MustCompile(`^([0-9a-f]{2}){5,32}$`)
	signedWhole     = regexp.MustCompile(`^-?\d+$`)
	unsignedWhole   = regexp.MustCompile(`^\d+$`)
	engineIDNoise   = regexp.MustCompile(`[\s:]`)
)

// normalOid is normalOid: dotted numbers, the leading dot dropped, or "".
func normalOid(s string) string {
	t := strings.TrimPrefix(strings.TrimSpace(s), ".")
	if oidPattern.MatchString(t) {
		return t
	}
	return ""
}

// engineIDOf is engineIdOf: hex, without 0x, colons or spaces, lower case.
func engineIDOf(s string) string {
	t := strings.TrimSpace(s)
	if len(t) >= 2 && strings.EqualFold(t[:2], "0x") {
		t = t[2:]
	}
	return strings.ToLower(engineIDNoise.ReplaceAllString(t, ""))
}

func hostOf(host string) string {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	return h
}

// problems is deviceProblems.
func (d simDraft) problems(model *simulator.ModelInfo) simProblems {
	p := simProblems{}
	if strings.TrimSpace(d.Name) == "" {
		p["name"] = "nameRequired"
	}
	if !wholeIn(d.Port, 1, 65535) {
		p["port"] = "port"
	}
	if len(d.Versions) == 0 {
		p["versions"] = "versionRequired"
	}
	if usesCommunity(d.Versions) && d.Community == "" {
		p["community"] = "communityRequired"
	}
	if usesCommunity(d.Versions) && d.WriteCommunity != "" && d.WriteCommunity == d.Community {
		p["writeCommunity"] = "writeSameAsRead"
	}
	answersV3 := slices.Contains(d.Versions, "v3")
	var names []string
	if answersV3 {
		if len(d.Users) == 0 {
			p["noUser"] = "userRequired"
		}
		count := map[string]int{}
		for _, u := range d.Users {
			count[strings.TrimSpace(u.User)]++
		}
		for i, u := range d.Users {
			at := "users." + strconv.Itoa(i) + "."
			name := strings.TrimSpace(u.User)
			names = append(names, name)
			if name == "" {
				p[at+"user"] = "userRequired"
			} else if count[name] > 1 {
				p[at+"user"] = "userDuplicate"
			}
			if app.UsesAuth(u.SecLevel) && len([]rune(u.AuthPass)) < simMinPassphrase {
				p[at+"authPass"] = "passphraseShort"
			}
			if app.UsesPriv(u.SecLevel) && len([]rune(u.PrivPass)) < simMinPassphrase {
				p[at+"privPass"] = "passphraseShort"
			}
		}
	}
	for i, t := range d.Dests {
		at := "destinations." + strconv.Itoa(i) + "."
		if hostOf(t.Host) == "" {
			p[at+"host"] = "hostRequired"
		}
		if !wholeIn(t.Port, 1, 65535) {
			p[at+"port"] = "port"
		}
		if t.Version == "v3" {
			if !answersV3 {
				p[at+"user"] = "trapNeedsV3"
			} else if !slices.Contains(names, strings.TrimSpace(t.User)) {
				p[at+"user"] = "trapUser"
			}
			if t.Inform && t.EngineID != "" && !engineIDPattern.MatchString(engineIDOf(t.EngineID)) {
				p[at+"engineId"] = "engineId"
			}
		} else if t.Community == "" {
			p[at+"community"] = "communityRequired"
		}
	}
	for i, s := range d.Schedules {
		if !wholeIn(s.Every, 1, simMaxEvery) {
			p["schedules."+strconv.Itoa(i)+".every"] = "every"
		}
	}
	if model != nil {
		for _, m := range model.Params {
			v := strings.TrimSpace(d.Params[m.Name])
			if v != "" && !wholeIn(v, float64(m.Min), float64(m.Max)) {
				p["params."+m.Name] = "paramRange"
			}
		}
	}
	oids := make([]string, len(d.Overrides))
	for i, o := range d.Overrides {
		oids[i] = normalOid(o.OID)
	}
	for i, o := range d.Overrides {
		at := "overrides." + strconv.Itoa(i) + "."
		switch oid := oids[i]; {
		case oid == "":
			p[at+"oid"] = "overrideOid"
		case slices.ContainsFunc(simAgentSubtrees, func(s string) bool { return oid == s || strings.HasPrefix(oid, s+".") }):
			p[at+"oid"] = "overrideAgent"
		case slices.Index(oids, oid) != i:
			p[at+"oid"] = "overrideDuplicate"
		}
		value := strings.TrimSpace(o.Value)
		if slices.Contains(simNumericTypes, o.Type) {
			whole := unsignedWhole
			if o.Type == "Integer" {
				whole = signedWhole
			}
			if !whole.MatchString(value) {
				p[at+"value"] = "overrideNumber"
			}
		}
	}
	return p
}

// payload is devicePayload: the device as Go saves it, each version's
// credentials only where it is answered, the engine left to Go.
func (d simDraft) payload() simulator.Device {
	var versions []string
	for _, v := range simVersions {
		if slices.Contains(d.Versions, v) {
			versions = append(versions, v)
		}
	}
	out := simulator.Device{
		ID: d.ID, Name: strings.TrimSpace(d.Name), Model: d.Model, Address: strings.TrimSpace(d.Address),
		Port: int(jsNumber(d.Port)), Versions: versions,
		Location: strings.TrimSpace(d.Location), Contact: strings.TrimSpace(d.Contact), AutoStart: d.AutoStart,
		Params: map[string]int{}, Users: []simulator.User{}, Overrides: []simulator.Override{},
	}
	if usesCommunity(versions) {
		out.Community, out.WriteCommunity = d.Community, d.WriteCommunity
	}
	if slices.Contains(versions, "v3") {
		for _, u := range d.Users {
			out.Users = append(out.Users, simulator.User{Name: strings.TrimSpace(u.User), SecLevel: u.SecLevel,
				AuthProto: u.AuthProto, AuthPass: u.AuthPass, PrivProto: u.PrivProto, PrivPass: u.PrivPass, Write: u.Write})
		}
	}
	for name, v := range d.Params {
		if strings.TrimSpace(v) != "" {
			out.Params[name] = int(jsNumber(v))
		}
	}
	for _, o := range d.Overrides {
		out.Overrides = append(out.Overrides, simulator.Override{OID: strings.TrimSpace(o.OID), Type: o.Type, Value: o.Value,
			Hex: o.Type == "OctetString" && o.Hex})
	}
	out.Traps = simulator.Traps{OnStart: d.OnStart, OnAuthFailure: d.OnAuthFailure,
		Destinations: []simulator.Destination{}, Schedules: []simulator.Schedule{}}
	for _, t := range d.Dests {
		v3, inform := t.Version == "v3", t.Version != "v1" && t.Inform
		dest := simulator.Destination{ID: t.ID, Host: hostOf(t.Host), Port: int(jsNumber(t.Port)), Version: t.Version, Inform: inform}
		if v3 {
			dest.User = strings.TrimSpace(t.User)
			if inform {
				dest.EngineID = engineIDOf(t.EngineID)
			}
		} else {
			dest.Community = t.Community
		}
		out.Traps.Destinations = append(out.Traps.Destinations, dest)
	}
	for _, s := range d.Schedules {
		out.Traps.Schedules = append(out.Traps.Schedules, simulator.Schedule{Notification: s.Notification,
			Every: int(jsNumber(s.Every)), Irregular: s.Irregular})
	}
	return out
}

// preview is previewPayload: the device without a secret, for the Data
// tab's preview.
func (d simDraft) preview() simulator.Device {
	p := d.payload()
	p.Community, p.WriteCommunity = "", ""
	for i := range p.Users {
		p.Users[i].AuthPass, p.Users[i].PrivPass = "", ""
	}
	for i := range p.Traps.Destinations {
		p.Traps.Destinations[i].Community = ""
	}
	return p
}

func blankSimUser(n int) simDraftUser {
	name := "simulator"
	if n > 1 {
		name = "user" + strconv.Itoa(n)
	}
	return simDraftUser{User: name, SecLevel: "AuthPriv", AuthProto: "SHA256", PrivProto: "AES"}
}

// blankSimDraft is blankDevice: a new device of model, where Go suggests.
func blankSimDraft(model string, at app.SimulatorAddress) simDraft {
	d := simDraft{Model: model, Address: "127.0.0.2", Port: "1161", Versions: []string{"v2c"}, Community: "public",
		Users: []simDraftUser{blankSimUser(1)}, Params: map[string]string{}}
	if at.Address != "" {
		d.Address = at.Address
	}
	if at.Port != 0 {
		d.Port = strconv.Itoa(at.Port)
	}
	return d
}

// editableSim is editableDevice: a listed device and its secrets, as the
// form holds them.
func editableSim(v app.SimulatedDevice, creds simulator.DeviceSecrets) simDraft {
	d := simDraft{ID: v.ID, Name: v.Name, Model: v.Model, Address: v.Address, Port: strconv.Itoa(v.Port),
		Versions: slices.Clone(v.Versions), Community: creds.Community, WriteCommunity: creds.WriteCommunity,
		Location: v.Location, Contact: v.Contact, AutoStart: v.AutoStart, Params: map[string]string{},
		OnStart: v.Traps.OnStart, OnAuthFailure: v.Traps.OnAuthFailure}
	for _, u := range v.Users {
		s := creds.Users[u.Name]
		d.Users = append(d.Users, simDraftUser{User: u.Name, SecLevel: u.SecLevel, AuthProto: cmpOr(u.AuthProto, "SHA256"),
			AuthPass: s.AuthPass, PrivProto: cmpOr(u.PrivProto, "AES"), PrivPass: s.PrivPass, Write: u.Write})
	}
	if len(d.Users) == 0 {
		d.Users = []simDraftUser{blankSimUser(1)}
	}
	for name, n := range v.Params {
		d.Params[name] = strconv.Itoa(n)
	}
	for _, o := range v.Overrides {
		d.Overrides = append(d.Overrides, simDraftOverride{OID: o.OID, Type: o.Type, Value: o.Value, Hex: o.Hex})
	}
	for _, t := range v.Traps.Destinations {
		d.Dests = append(d.Dests, simDraftDest{ID: t.ID, Host: t.Host, Port: strconv.Itoa(t.Port), Version: t.Version,
			Inform: t.Inform, Community: creds.Destinations[t.ID], User: t.User, EngineID: t.EngineID})
	}
	for _, s := range v.Traps.Schedules {
		d.Schedules = append(d.Schedules, simDraftSchedule{Notification: s.Notification, Every: strconv.Itoa(s.Every),
			Irregular: s.Irregular})
	}
	return d
}

// blankSimDest is blankDestination: SnmpLens on this machine, at its trap
// port.
func blankSimDest(trapPort int) simDraftDest {
	if trapPort == 0 {
		trapPort = simDefaultTrapPrt
	}
	return simDraftDest{Host: "127.0.0.1", Port: strconv.Itoa(trapPort), Version: "v2c", Community: "public"}
}
