package native

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/simulator"
)

// fakeSimulator is the application's simulated devices, held in memory, and
// what the simulator's dialog asked of them.
type fakeSimulator struct {
	simMu      sync.Mutex
	simDevices []app.SimulatedDevice
	simModels  []simulator.ModelInfo
	simLinks   []simulator.Link
	simSecrets map[string]simulator.DeviceSecrets
	simSaved   []simulator.Device
	simAsked   []string
	simPreview []simulator.Device
	// simNetwork is the network a making makes, once simHold is closed.
	simNetwork []app.SimulatedDevice
	simHold    chan struct{}
}

func (f *fakeSimulator) noteSim(s string) {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	f.simAsked = append(f.simAsked, s)
}

func (f *fakeSimulator) simCalls() []string {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	return slices.Clone(f.simAsked)
}

func (f *fakeSimulator) ListSimulatedDevices() []app.SimulatedDevice {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	return slices.Clone(f.simDevices)
}

func (f *fakeSimulator) ListSimulatorModels() []simulator.ModelInfo {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	return slices.Clone(f.simModels)
}

func (f *fakeSimulator) ListSimulatorModelIcons() []app.SimulatorModelIcon { return nil }

func (f *fakeSimulator) ListSimulatorLinks() []simulator.Link {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	return slices.Clone(f.simLinks)
}

func (f *fakeSimulator) SimulatorSaveDevice(d simulator.Device) (app.SimulatedDevice, error) {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	f.simSaved = append(f.simSaved, d)
	v := app.SimulatedDevice{ID: d.ID, Name: d.Name, Model: d.Model, Address: d.Address, Port: d.Port, Versions: d.Versions}
	if v.ID == "" {
		v.ID = "new-" + d.Name
		f.simDevices = append(f.simDevices, v)
	} else if i := slices.IndexFunc(f.simDevices, func(x app.SimulatedDevice) bool { return x.ID == d.ID }); i >= 0 {
		f.simDevices[i] = v
	}
	return v, nil
}

func (f *fakeSimulator) setRunning(id string, on bool) {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	for i := range f.simDevices {
		if f.simDevices[i].ID == id {
			f.simDevices[i].Running = on
		}
	}
}

func (f *fakeSimulator) SimulatorDeleteDevice(id string) error {
	f.noteSim("delete " + id)
	f.simMu.Lock()
	defer f.simMu.Unlock()
	f.simDevices = slices.DeleteFunc(f.simDevices, func(x app.SimulatedDevice) bool { return x.ID == id })
	return nil
}

func (f *fakeSimulator) SimulatorStartDevice(id string) error {
	f.noteSim("start " + id)
	if id == "broken" {
		return errors.New("address in use")
	}
	f.setRunning(id, true)
	return nil
}

func (f *fakeSimulator) SimulatorStopDevice(id string) error {
	f.noteSim("stop " + id)
	f.setRunning(id, false)
	return nil
}

func (f *fakeSimulator) SimulatorRestartDevice(id string) error {
	f.noteSim("restart " + id)
	return nil
}

func (f *fakeSimulator) SimulatorDuplicateDevice(id, name string) (app.SimulatedDevice, error) {
	f.noteSim("duplicate " + id + " " + name)
	return app.SimulatedDevice{ID: id + "-copy", Name: name}, nil
}

func (f *fakeSimulator) SimulatorDeviceCredentials(id string) (simulator.DeviceSecrets, error) {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	return f.simSecrets[id], nil
}

func (f *fakeSimulator) SimulatorSuggestAddress() app.SimulatorAddress {
	return app.SimulatorAddress{Address: "127.0.0.9", Port: 161}
}

func (f *fakeSimulator) SimulatorSendTrap(id, notification string) ([]simulator.Delivery, error) {
	f.noteSim("send " + id + " " + notification)
	return []simulator.Delivery{{ID: "d1", Destination: "127.0.0.1:162"}}, nil
}

func (f *fakeSimulator) SimulatorSetFaults(id string, v simulator.Faults) error {
	raw, _ := json.Marshal(v)
	f.noteSim("faults " + id + " " + string(raw))
	return nil
}

func (f *fakeSimulator) SimulatorPreview(d simulator.Device, q app.SimulatorPreviewQuery) (app.SimulatorPreviewPage, error) {
	f.simMu.Lock()
	f.simPreview = append(f.simPreview, d)
	f.simMu.Unlock()
	rows := []app.SimulatorPreviewRow{
		{OID: "1.3.6.1.2.1.1.5.0", Name: "sysName.0", Type: "OctetString", Value: d.Name, Behaviour: "static"},
		{OID: "1.3.6.1.2.1.2.2.1.10.1", Name: "ifInOctets.1", Type: "Counter32", Value: "1200", Behaviour: "counter"},
	}
	if q.DynamicOnly {
		rows = rows[1:]
	}
	return app.SimulatorPreviewPage{Rows: rows, Total: 2}, nil
}

func (f *fakeSimulator) ImportSimulatorModelsDialog() ([]app.SimulatorModelImportResult, error) {
	return nil, nil
}
func (f *fakeSimulator) SimulatorDeleteModel(id string) error {
	f.noteSim("delete model " + id)
	return nil
}
func (f *fakeSimulator) SimulatorCancelRecording() { f.noteSim("cancel recording") }
func (f *fakeSimulator) SimulatorExportModelDialog(id string) (string, error) {
	return "/home/x/" + id + ".zip", nil
}

func (f *fakeSimulator) SimulatorExportDevicesDialog(ids []string, withSecrets bool) (string, error) {
	f.noteSim("export " + strings.Join(ids, ",") + map[bool]string{true: " with", false: " without"}[withSecrets])
	return "/home/x/bench.json", nil
}

func (f *fakeSimulator) ImportSimulatedDevicesDialog() ([]app.SimulatorDeviceImportResult, error) {
	return nil, nil
}

func (f *fakeSimulator) SimulatorPorts(id string) ([]simulator.Port, error) {
	return []simulator.Port{{Name: "Gi0/10"}, {Name: "Gi0/2", Descr: "uplink"}, {Name: "Gi0/1"}}, nil
}

func (f *fakeSimulator) SimulatorConnect(l simulator.Link) (simulator.Link, error) {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	l.ID = "l" + string(rune('0'+len(f.simLinks)+1))
	f.simLinks = append(f.simLinks, l)
	return l, nil
}

func (f *fakeSimulator) SimulatorDisconnect(id string) error {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	f.simLinks = slices.DeleteFunc(f.simLinks, func(l simulator.Link) bool { return l.ID == id })
	return nil
}

func (f *fakeSimulator) AddSimulatedTarget(id string) (app.SimulatedTarget, error) {
	f.noteSim("target " + id)
	return app.SimulatedTarget{Target: "127.0.0.2", Version: "v2c", Added: true}, nil
}

func (f *fakeSimulator) RecordSimulatedDevice(target, name, description, vendor, category string) (app.SimulatorModelImportResult, error) {
	f.noteSim("record " + target + " " + name + " " + category)
	f.simMu.Lock()
	defer f.simMu.Unlock()
	f.simModels = append(f.simModels, simulator.ModelInfo{ID: "custom:rec", Category: category, Custom: true, Name: name})
	return app.SimulatorModelImportResult{File: name, ModelID: "custom:rec", Name: name, Success: true}, nil
}

// simDraftFresh is a new device as blankDevice makes it, where Go suggests.
func simDraftFresh() simDraft {
	return blankSimDraft("linux-server", app.SimulatorAddress{Address: "127.0.0.4", Port: 161})
}

func simGood(name string) simDraftUser {
	return simDraftUser{User: name, SecLevel: "AuthPriv", AuthProto: "SHA256", AuthPass: "authpass-1", PrivProto: "AES", PrivPass: "privpass-1"}
}

func simV3With(users ...simDraftUser) simDraft {
	d := simDraftFresh()
	d.Name, d.Versions, d.Users = "x", []string{"v3"}, users
	return d
}

// The device's form says what is wrong with it as deviceProblems does,
// case for case with tests/simulator.test.mjs.
func TestTheSimulatorFormIsJudgedAsTheWebviewJudgesIt(t *testing.T) {
	fresh := simDraftFresh()
	if fresh.Address != "127.0.0.4" || fresh.Port != "161" || !slices.Equal(fresh.Versions, []string{"v2c"}) {
		t.Errorf("a new device: %+v", fresh)
	}
	if p := fresh.problems(nil); !maps.Equal(p, simProblems{"name": "nameRequired"}) {
		t.Errorf("a new device's problems: %v", p)
	}
	short := simV3With(simDraftUser{User: "simulator", SecLevel: "AuthPriv", AuthProto: "SHA256", AuthPass: "short", PrivProto: "AES", PrivPass: "short"}).problems(nil)
	if short["users.0.authPass"] != "passphraseShort" || short["users.0.privPass"] != "passphraseShort" || short["community"] != "" {
		t.Errorf("short passphrases: %v", short)
	}
	noPriv := simGood("ops")
	noPriv.SecLevel, noPriv.PrivPass = "AuthNoPriv", ""
	if p := simV3With(noPriv).problems(nil); len(p) != 0 {
		t.Errorf("a passphrase the level does not use was asked for: %v", p)
	}
	if p := simV3With(simGood("ops"), simGood("monitor")).problems(nil); len(p) != 0 {
		t.Errorf("two good users: %v", p)
	}
	dup := simV3With(simGood("ops"), simGood(" ops ")).problems(nil)
	if dup["users.0.user"] != "userDuplicate" || dup["users.1.user"] != "userDuplicate" {
		t.Errorf("one name twice: %v", dup)
	}
	if p := simV3With().problems(nil); p["noUser"] != "userRequired" {
		t.Errorf("v3 with no user: %v", p)
	}

	local := blankSimDest(1162)
	if local.Host != "127.0.0.1" || local.Port != "1162" || local.Version != "v2c" || local.Community != "public" {
		t.Errorf("a new destination: %+v", local)
	}
	withDests := func(versions []string, users []simDraftUser, dests ...simDraftDest) simProblems {
		d := simDraftFresh()
		d.Name, d.Versions, d.Users, d.Dests = "x", versions, users, dests
		return d.problems(nil)
	}
	if p := withDests([]string{"v2c"}, nil, local); len(p) != 0 {
		t.Errorf("SnmpLens on this machine: %v", p)
	}
	noHost, noCommunity, v3 := local, local, local
	noHost.Host = " "
	noCommunity.Community, noCommunity.Port = "", "0"
	v3.Version = "v3"
	refused := withDests([]string{"v2c"}, nil, noHost, noCommunity, v3)
	if refused["destinations.0.host"] != "hostRequired" || refused["destinations.1.community"] != "communityRequired" ||
		refused["destinations.1.port"] != "port" || refused["destinations.2.user"] != "trapNeedsV3" {
		t.Errorf("destinations refused: %v", refused)
	}
	v3dest := func(user string, inform bool, engine string) simProblems {
		d := local
		d.Version, d.User, d.Inform, d.EngineID = "v3", user, inform, engine
		return withDests([]string{"v3"}, []simDraftUser{simGood("ops")}, d)
	}
	if v3dest("nobody", false, "")["destinations.0.user"] != "trapUser" || len(v3dest("ops", false, "")) != 0 {
		t.Error("a v3 destination is sent as one of the device's users")
	}
	if v3dest("ops", true, "zz")["destinations.0.engineId"] != "engineId" || len(v3dest("ops", true, "0x80:00:00:00:05:01")) != 0 {
		t.Error("an engine ID is hex, 5 to 32 octets, a 0x or colons forgiven")
	}
	sched := simDraftFresh()
	sched.Name, sched.Schedules = "x", []simDraftSchedule{{Every: "0"}, {Every: "60"}}
	if p := sched.problems(nil); p["schedules.0.every"] != "every" || p["schedules.1.every"] != "" {
		t.Errorf("schedules: %v", p)
	}

	write := simDraftFresh()
	write.Name, write.WriteCommunity = "x", "public"
	if write.problems(nil)["writeCommunity"] != "writeSameAsRead" {
		t.Error("a write community that is the read one")
	}
	write.WriteCommunity = "private"
	if len(write.problems(nil)) != 0 {
		t.Error("a write community of its own")
	}

	catalyst := &simulator.ModelInfo{ID: "cisco-catalyst-24", Params: []simulator.ModelParam{{Name: "ports", Min: 2, Max: 24, Default: 24}}}
	for v, bad := range map[string]bool{"30": true, "": false, "12": false, "1.5": true} {
		d := simDraftFresh()
		d.Name, d.Params = "x", map[string]string{"ports": v}
		if got := d.problems(catalyst)["params.ports"] == "paramRange"; got != bad {
			t.Errorf("ports %q: refused %v", v, got)
		}
	}
	own := func(o ...simDraftOverride) simProblems {
		d := simDraftFresh()
		d.Name, d.Overrides = "x", o
		return d.problems(nil)
	}
	str := func(oid string) simDraftOverride { return simDraftOverride{OID: oid, Type: "OctetString"} }
	if own(str("sysContact.0"))["overrides.0.oid"] != "overrideOid" ||
		own(str("1.3.6.1.2.1.11.1.0"))["overrides.0.oid"] != "overrideAgent" ||
		own(str("1.3.6.1.4.1.1.0"), str(".1.3.6.1.4.1.1.0"))["overrides.1.oid"] != "overrideDuplicate" ||
		len(own(simDraftOverride{OID: "1.3.6.1.2.1.1.4.0", Type: "OctetString", Value: "ops"})) != 0 {
		t.Error("a value of its own needs an OID, outside the agent's subtrees, given once")
	}
	if own(simDraftOverride{OID: "1.3.6.1.4.1.1.0", Type: "Gauge32", Value: "-1"})["overrides.0.value"] != "overrideNumber" ||
		len(own(simDraftOverride{OID: "1.3.6.1.4.1.1.0", Type: "Integer", Value: "-1"})) != 0 {
		t.Error("a whole number where the type is a number")
	}

	// Every problem is on a tab, and every tab's field is a problem the
	// devices below have: tabsWithProblems' test.
	every := simDraftFresh()
	every.Port, every.Versions, every.Community = "0", []string{"v2c", "v3"}, ""
	every.Users = nil
	every.Dests = []simDraftDest{{Host: "", Port: "162", Version: "v2c", Community: "public"}}
	every.Schedules = []simDraftSchedule{{Every: "0"}}
	none := simDraftFresh()
	none.Versions = nil
	third := simDraftFresh()
	third.Versions, third.WriteCommunity = []string{"v2c", "v3"}, "public"
	third.Users = []simDraftUser{{User: "simulator", SecLevel: "AuthPriv", AuthPass: "short"}}
	fourth := simDraftFresh()
	fourth.Params, fourth.Overrides = map[string]string{"ports": "99"}, []simDraftOverride{str("sysContact.0")}
	seen := map[string]bool{}
	for _, d := range []simDraft{every, none, third, fourth} {
		for k := range d.problems(catalyst) {
			head, _, _ := strings.Cut(k, ".")
			seen[head] = true
		}
	}
	var onTabs []string
	for _, tab := range simTabs {
		onTabs = append(onTabs, tab.fields...)
	}
	for k := range seen {
		if !slices.Contains(onTabs, k) {
			t.Errorf("the problem %q is on no tab", k)
		}
	}
	for _, k := range onTabs {
		if !seen[k] {
			t.Errorf("no device above is wrong at %q", k)
		}
	}
	if got := (simProblems{"name": "nameRequired", "writeCommunity": "writeSameAsRead"}).tabs(); !maps.Equal(got, map[string]bool{"identity": true, "access": true}) {
		t.Errorf("tabs: %v", got)
	}
}

// What the form saves is devicePayload's device, and what it previews holds
// no secret.
func TestTheSimulatorFormSavesWhatTheWebviewSaves(t *testing.T) {
	fresh := simDraftFresh()
	fresh.Name = " srv "
	sent := fresh.payload()
	if len(sent.Users) != 0 || sent.Community != "public" || sent.Name != "srv" || sent.EngineID != "" || sent.EngineBoots != 0 {
		t.Errorf("v2c alone: %+v", sent)
	}
	sent3 := simV3With(simGood(" ops "), simGood("monitor")).payload()
	if sent3.Community != "" || len(sent3.Users) != 2 || sent3.Users[0].Name != "ops" || sent3.Users[1].PrivPass != "privpass-1" {
		t.Errorf("v3 alone: %+v", sent3)
	}

	traps := simDraftFresh()
	traps.Name, traps.Versions, traps.Users, traps.OnStart = "x", []string{"v2c", "v3"}, []simDraftUser{simGood("ops")}, true
	traps.Schedules = []simDraftSchedule{{Notification: "linkDown", Every: "30", Irregular: true}}
	local := blankSimDest(1162)
	d2, d1, d3 := local, local, local
	d2.Host, d2.Inform, d2.User, d2.EngineID = " [::1] ", true, "stale", "aa"
	d1.Version, d1.Inform = "v1", true
	d3.Version, d3.User, d3.Community, d3.Inform, d3.EngineID = "v3", " ops ", "stale", true, "0x80:00:00:00:05:01"
	traps.Dests = []simDraftDest{d2, d1, d3}
	got := traps.payload().Traps
	v2, v1, v3 := got.Destinations[0], got.Destinations[1], got.Destinations[2]
	if v2.Host != "::1" || !v2.Inform || v2.User != "" || v2.EngineID != "" || v1.Inform || v3.Community != "" ||
		v3.User != "ops" || v3.EngineID != "800000000501" {
		t.Errorf("each destination with what its version uses: %+v", got.Destinations)
	}
	if !got.OnStart || got.Schedules[0].Every != 30 || !got.Schedules[0].Irregular {
		t.Errorf("the schedules: %+v", got)
	}

	view := app.SimulatedDevice{ID: "a1", Name: "srv", Model: "linux-server", Address: "127.0.0.2", Port: 161,
		Versions: []string{"v2c", "v3"}, EngineID: "8000000903020000000001", EngineBoots: 3,
		Users: []app.SimulatedUser{{Name: "ops", SecLevel: "AuthPriv", AuthProto: "SHA256", PrivProto: "AES", Write: true},
			{Name: "monitor", SecLevel: "AuthNoPriv", AuthProto: "SHA", PrivProto: "AES"}},
		Traps: app.SimulatedTraps{OnStart: true, Destinations: []app.SimulatedDestination{
			{ID: "d1", Host: "192.0.2.10", Port: 162, Version: "v2c", Inform: true, Sent: 3}},
			Schedules: []simulator.Schedule{{Notification: "linkUp", Every: 60}}},
		Params:    map[string]int{"cpus": 4},
		Overrides: []simulator.Override{{OID: ".1.3.6.1.2.1.1.4.0", Type: "OctetString", Value: "ops"}},
	}
	creds := simulator.DeviceSecrets{Community: "c0mmunity", WriteCommunity: "wr1te",
		Users:        map[string]simulator.UserSecrets{"ops": {AuthPass: "authpass-1", PrivPass: "privpass-1"}, "monitor": {AuthPass: "monitor-pass"}},
		Destinations: map[string]string{"d1": "trap-community"}}
	form := editableSim(view, creds)
	back := form.payload()
	wantUsers := []simulator.User{
		{Name: "ops", SecLevel: "AuthPriv", AuthProto: "SHA256", AuthPass: "authpass-1", PrivProto: "AES", PrivPass: "privpass-1", Write: true},
		{Name: "monitor", SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: "monitor-pass", PrivProto: "AES"},
	}
	if !slices.Equal(back.Users, wantUsers) {
		t.Errorf("the users back: %+v", back.Users)
	}
	if back.WriteCommunity != "wr1te" || back.EngineID != "" || back.EngineBoots != 0 || back.Params["cpus"] != 4 {
		t.Errorf("edited nothing: %+v", back)
	}
	wantDest := simulator.Destination{ID: "d1", Host: "192.0.2.10", Port: 162, Version: "v2c", Inform: true, Community: "trap-community"}
	if len(back.Traps.Destinations) != 1 || back.Traps.Destinations[0] != wantDest {
		t.Errorf("the destination back: %+v", back.Traps.Destinations)
	}
	if len(back.Overrides) != 1 || back.Overrides[0].OID != ".1.3.6.1.2.1.1.4.0" {
		t.Errorf("the values back: %+v", back.Overrides)
	}
	v3only := form
	v3only.Versions = []string{"v3"}
	if v3only.payload().WriteCommunity != "" {
		t.Error("a device answering v3 alone sent a write community")
	}
	raw, _ := json.Marshal(form.preview())
	for _, secret := range []string{"c0mmunity", "wr1te", "authpass-1", "privpass-1", "trap-community"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the preview was sent %q", secret)
		}
	}
	if p := form.preview(); p.Model != "linux-server" || p.Name != "srv" {
		t.Errorf("the preview: %+v", p)
	}
}

// The faults sent are faultsPayload's, in bounds; the cables are listed and
// offered as CablingPanel lists and offers them.
func TestTheSimulatorsFaultsAndCablesAreTheWebviews(t *testing.T) {
	var f faultsForm
	f.load(simulator.Faults{})
	single(&f.latency, "250.4")
	single(&f.jitter, "99999")
	single(&f.loss, "-5")
	single(&f.errPct, "0")
	f.mute.Value = true
	f.errKind.Selected = slices.Index(simErrors, "genErr")
	f.speed.Selected = slices.Index(simCounterSpeeds, 100)
	want := simulator.Faults{LatencyMs: 250, JitterMs: 10000, Mute: true, Error: "genErr", ErrorPercent: 1, CounterSpeed: 100}
	if got := f.value(); got != want {
		t.Errorf("faults %+v, want %+v", got, want)
	}
	single(&f.outage, "2")
	single(&f.every, "1.5")
	if got := f.value(); got.OutageSec != simulator.MinOutageSec || got.OutageEverySec != 90 {
		t.Errorf("an outage too short, every minute and a half: %+v", got)
	}
	single(&f.outage, "120")
	if got := f.value(); got.OutageSec != 120 || got.OutageEverySec != 240 {
		t.Errorf("an outage longer than its period: %+v", got)
	}
	single(&f.outage, "")
	f.errKind.Selected = 0
	if got := f.value(); got.ErrorPercent != 0 {
		t.Errorf("a share of errors without an error: %+v", got)
	}
	f.load(simulator.Faults{})
	if f.errPct.Text() != "100" {
		t.Errorf("an error chosen answers every request until a share is given: %q", f.errPct.Text())
	}
	// As it was given, whole seconds of a minute included.
	for _, v := range []simulator.Faults{{OutageSec: 90, OutageEverySec: 1000, CounterSpeed: 1}, {OutageSec: 7, OutageEverySec: 61, CounterSpeed: 1}} {
		f.load(v)
		if got := f.value(); got != v {
			t.Errorf("an outage read back as %+v, want %+v", got, v)
		}
	}
	f.load(simulator.Faults{Error: "tooBig", ErrorPercent: 30})
	if f.errPct.Text() != "30" {
		t.Errorf("a share kept: %q", f.errPct.Text())
	}

	devices := []app.SimulatedDevice{{ID: "core", Name: "core-01"}, {ID: "sw", Name: "sw-floor-2"}, {ID: "ph", Name: "phone"}}
	links := []simulator.Link{
		{ID: "l2", A: simulator.LinkEnd{Device: "ph", Port: "eth0"}, B: simulator.LinkEnd{Device: "sw", Port: "Fa0/10"}},
		{ID: "l1", A: simulator.LinkEnd{Device: "sw", Port: "Gi0/1"}, B: simulator.LinkEnd{Device: "core", Port: "Te1/1/1"}},
		{ID: "l3", A: simulator.LinkEnd{Device: "gone", Port: "eth0"}, B: simulator.LinkEnd{Device: "core", Port: "Gi1/0/1"}},
	}
	rows := cableRows(links, devices)
	if len(rows) != 2 || rows[0].a.name != "core-01" || rows[0].a.port != "Te1/1/1" || rows[0].b.name != "sw-floor-2" ||
		rows[1].a.name != "sw-floor-2" || rows[1].a.port != "Fa0/10" || rows[1].b.name != "phone" {
		t.Errorf("cables: %+v", rows)
	}
	free := freePorts([]simulator.Port{{Name: "Fa0/2"}, {Name: "Fa0/10"}, {Name: "Gi0/1"}}, links, "sw")
	if len(free) != 1 || free[0].Name != "Fa0/2" {
		t.Errorf("free ports: %+v", free)
	}
	ports := []string{"Fa0/10", "Fa0/2", "Gi0/1", "Gi0/01"}
	slices.SortStableFunc(ports, portOrder)
	if !slices.Equal(ports, []string{"Fa0/2", "Fa0/10", "Gi0/1", "Gi0/01"}) {
		t.Errorf("ports in a person's order: %v", ports)
	}
}

// The models are searched as filterModels searches them: every word,
// anywhere that describes the model, accents or not.
func TestTheSimulatorsModelsAreFoundAsInTheWebview(t *testing.T) {
	s := newShell(t, 1400)
	s.u.sim.models = []simulator.ModelInfo{
		{ID: "apc-smart-ups", Category: "power", Notifications: []simulator.NotificationInfo{{Name: "upsTrapOnBattery"}}},
		{ID: "cisco-isr-4331", Category: "network", Notifications: []simulator.NotificationInfo{{Name: "bgpEstablishedNotification"}}},
		{ID: "custom:acme-crac", Category: "environment", Custom: true, Name: "Acme CRAC-40 cooling unit", Vendor: "Acme",
			Description: "A computer room air conditioner", Notifications: []simulator.NotificationInfo{{Name: "acmeHighTemperature"}}},
	}
	found := func(q, category string) string {
		var ids []string
		for _, m := range s.u.filterModels(q, category) {
			ids = append(ids, m.ID)
		}
		return strings.Join(ids, " ")
	}
	for _, c := range []struct{ q, category, want string }{
		{"smart-ups", "", "apc-smart-ups"},
		{"POWER", "", "apc-smart-ups"},
		{"cisco bgp", "", "cisco-isr-4331"},
		{"cisco ups", "", ""},
		{"acme", "", "custom:acme-crac"},
		{"air conditioner", "", "custom:acme-crac"},
		{"", "network", "cisco-isr-4331"},
		{"", "", "apc-smart-ups cisco-isr-4331 custom:acme-crac"},
		{"cisco", "power", ""},
	} {
		if got := found(c.q, c.category); got != c.want {
			t.Errorf("%q in %q: %q, want %q", c.q, c.category, got, c.want)
		}
	}
	if fold("Énergie TRIPHASÉ") != "energie triphase" {
		t.Errorf("fold: %q", fold("Énergie TRIPHASÉ"))
	}
}

// Every key built from what Go serves — a category, a model's name and
// description, a parameter — is one en.json has, which the key test cannot
// see; and the categories offered are those a custom model may take.
func TestEverySimulatorKeyBuiltIsTranslated(t *testing.T) {
	s := newShell(t, 1400)
	ask := func(key string) {
		if got := s.u.tr.T(key); got == key {
			t.Errorf("en.json does not have %q", key)
		}
	}
	for _, c := range simCategories {
		ask(simCategoryKey + c)
	}
	for _, m := range simulator.Models() {
		ask(simCategoryKey + m.Category)
		ask(simModelKey(m.ID, "name"))
		ask(simModelKey(m.ID, "description"))
		for _, p := range m.Params {
			ask(simParamKey + p.Name)
		}
	}
	src, err := os.ReadFile("../../pkg/simulator/custom.go")
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`customCategories = \[\]string\{([^}]*)\}`).FindSubmatch(src)
	if list == nil {
		t.Fatal("customCategories was not found in pkg/simulator")
	}
	var custom []string
	for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllSubmatch(list[1], -1) {
		custom = append(custom, string(m[1]))
	}
	if !slices.Equal(custom, simCategories) {
		t.Errorf("the categories offered are %v, pkg/simulator's %v", simCategories, custom)
	}
}

// The header's button opens the simulator: a device is started, added as a
// target and edited, a new one made, two cabled, and Escape steps back.
func TestTheSimulatorIsDrivenFromTheWindow(t *testing.T) {
	s := newShell(t, 1400)
	s.app.simModels = []simulator.ModelInfo{
		{ID: "linux-server", Category: "server"},
		{ID: "cisco-catalyst-24", Category: "network", Notifications: []simulator.NotificationInfo{{Name: "linkDown"}}},
	}
	s.app.simDevices = []app.SimulatedDevice{
		{ID: "a", Name: "srv-01", Model: "linux-server", Address: "127.0.0.2", Port: 161, Versions: []string{"v2c"}},
		{ID: "b", Name: "sw-01", Model: "cisco-catalyst-24", Address: "127.0.0.3", Port: 161, Versions: []string{"v2c"},
			Running: true, Packets: 12, Traps: app.SimulatedTraps{Destinations: []app.SimulatedDestination{{ID: "d1", Host: "127.0.0.1", Port: 162, Version: "v2c"}}}},
	}
	s.app.simSecrets = map[string]simulator.DeviceSecrets{"b": {Community: "c0mmunity", Destinations: map[string]string{"d1": "public"}}}
	s.push(&s.u.hdr.simulator)
	d := &s.u.sim
	s.settle("the devices", func() bool { return d.open && d.read && len(d.devices) == 2 && len(d.models) == 2 })

	s.push(&d.row("a").start)
	s.settle("started", func() bool { return slices.Contains(s.app.simCalls(), "start a") && d.devices[0].Running })
	s.push(&d.row("a").target)
	said := s.settle("added", func() bool { return slices.Contains(s.app.simCalls(), "target a") && len(s.said) > 0 })
	if !slices.ContainsFunc(said, func(x string) bool { return strings.Contains(x, "127.0.0.2") }) {
		t.Errorf("added as a target, said %q", said)
	}

	// The editor, on a listed device: its community read from the store.
	s.push(&d.row("b").edit)
	s.settle("the editor", func() bool { return d.editor != nil })
	e := d.editor
	if e.community.Text() != "c0mmunity" || e.name.Text() != "sw-01" {
		t.Errorf("the editor holds %q, %q", e.name.Text(), e.community.Text())
	}
	e.tab.Selected = slices.IndexFunc(simTabs, func(x struct {
		id, key string
		fields  []string
	}) bool {
		return x.id == "data"
	})
	s.settle("the preview", func() bool { return e.preview != nil && len(e.preview.Rows) == 2 })
	e.name.SetText("sw-02")
	s.settle("the preview again", func() bool { return e.preview != nil && e.preview.Rows[0].Value == "sw-02" })
	s.app.simMu.Lock()
	for _, p := range s.app.simPreview {
		if p.Community != "" {
			t.Errorf("a preview was sent the community")
		}
	}
	s.app.simMu.Unlock()
	s.push(&e.save)
	s.settle("saved", func() bool { return d.editor == nil })
	if got := s.app.simSaved[len(s.app.simSaved)-1]; got.ID != "b" || got.Name != "sw-02" || got.Community != "c0mmunity" {
		t.Errorf("saved %+v", got)
	}

	// A new device, named after its model, where Go suggests.
	s.push(&d.newDevice)
	s.settle("a new device", func() bool { return d.editor != nil && d.editor.id == "" })
	e = d.editor
	if e.address.Text() != "127.0.0.9" || !strings.HasSuffix(e.name.Text(), " 3") {
		t.Errorf("a new device at %q named %q", e.address.Text(), e.name.Text())
	}
	s.u.chooseModel("cisco-catalyst-24")
	if !strings.HasSuffix(e.name.Text(), " 3") || e.model != "cisco-catalyst-24" {
		t.Errorf("the model chosen: %q, %q", e.model, e.name.Text())
	}
	// Every tab drawn with something in it: a user, a destination in v3, a
	// schedule, a value of its own.
	e.versions[2].Value = true
	for i := range simTabs {
		e.tab.Selected = i
		s.frame()
	}
	e.tab.Selected = slices.IndexFunc(simTabs, func(x struct {
		id, key string
		fields  []string
	}) bool {
		return x.id == "traps"
	})
	s.frame()
	s.push(&e.addDest)
	s.frame()
	s.push(&e.addSchedule)
	if len(e.dests) != 1 || len(e.schedules) != 1 || e.dests[0].port.Text() != "162" {
		t.Fatalf("a destination and a schedule: %d, %d", len(e.dests), len(e.schedules))
	}
	e.dests[0].version.Choose(2)
	s.frame()
	e.dests[0].inform.Value = true
	s.frame()
	s.push(&e.dests[0].useListener)
	if e.dests[0].engineID.Text() != "8000000005736e6d706c656e73" {
		t.Errorf("the listener's engine ID: %q", e.dests[0].engineID.Text())
	}
	if e.dests[0].userName != "simulator" {
		t.Errorf("a v3 destination is sent as %q", e.dests[0].userName)
	}
	e.tab.Selected = slices.IndexFunc(simTabs, func(x struct {
		id, key string
		fields  []string
	}) bool {
		return x.id == "data"
	})
	s.frame()
	s.push(&e.addOverride)
	s.frame()
	if len(e.overrides) != 1 {
		t.Fatal("a value of its own was not added")
	}
	s.press(key.NameEscape, 0)
	if d.editor != nil || !d.open {
		t.Fatal("Escape did not close the editor alone")
	}

	// Two devices cabled, from the first free port of each.
	s.settle("the list", func() bool { return len(d.devices) == 2 })
	d.cable.devA.Selected = 1
	s.frame()
	d.cable.devB.Selected = 1
	s.settle("the ports", func() bool { return len(d.cable.ports) == 2 })
	d.cable.portA.Selected, d.cable.portB.Selected = 1, 3
	s.frame()
	s.push(&d.cable.connect)
	said = s.settle("cabled", func() bool { return len(d.links) == 1 })
	if l := d.links[0]; l.A != (simulator.LinkEnd{Device: "a", Port: "Gi0/1"}) || l.B != (simulator.LinkEnd{Device: "b", Port: "Gi0/10"}) {
		t.Errorf("cabled %+v", l)
	}
	if len(said) == 0 || !strings.Contains(said[len(said)-1], "Gi0/10") {
		t.Errorf("said %q", said)
	}

	// The bench exported, asked with or without its passwords.
	s.push(&d.exportAll)
	if !d.asking {
		t.Fatal("the export did not ask")
	}
	s.push(&d.exportWithout)
	s.settle("exported", func() bool { return slices.Contains(s.app.simCalls(), "export  without") })

	s.press(key.NameEscape, 0)
	if d.open {
		t.Error("Escape did not close the dialog")
	}
}
