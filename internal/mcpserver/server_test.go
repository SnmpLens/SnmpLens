package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// The community and passphrases of the test's devices, looked for in
// everything an agent is answered and in what is recorded of it.
const (
	community = "s3cr3t-community"
	authPass  = "auth-secret-1"
	privPass  = "priv-secret-1"
)

// bench is SnmpLens's directory with three targets — a Catalyst in v2c, a
// Linux server in v3 through a profile, and one the agent is not granted — and
// a client connected to a server over it, as an agent's program is.
type bench struct {
	t               *testing.T
	dir             string
	catalyst, linux *simtest.Device
	other           *simtest.Device
	readers         *app.AgentReaders
	client          *mcp.ClientSession
	// allows is the person saying what may be asked.
	allows func(on bool, targets ...string)
	// lists is them switching the network tests on or off, and listing places for them.
	lists func(on bool, places string) error
}

// shortDir is a directory in which a supervision's socket has a path a
// socket's address can hold: macOS's temporary directories are most of its 104
// bytes already.
func shortDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp("/tmp", "snmplens-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// devices are the bench's, with nothing that reads them yet.
func devices(t *testing.T) *bench {
	t.Helper()
	b := &bench{t: t}
	b.catalyst = simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Community: community, Location: "Paris, rack 4"})
	b.linux = simtest.Start(t, simulator.Device{Location: "Madrid, rack 1", Versions: []string{"v3"}, Users: []simulator.User{{
		Name: "ops-user", SecLevel: "AuthPriv", AuthProto: "SHA", AuthPass: authPass, PrivProto: "AES", PrivPass: privPass,
	}}})
	b.other = simtest.Start(t, simulator.Device{Community: community})
	return b
}

// settings is the settings document that lists them.
func (b *bench) settings() []byte {
	doc, _ := json.Marshal(map[string]any{
		"community": community,
		"targets":   b.catalyst.Target() + " # Core switch\n" + b.linux.Target() + "\n" + b.other.Target() + " # Not yours\n",
		"credentialProfiles": []any{map[string]any{"id": "p-ops1", "name": "Operations", "version": "v3", "v3": map[string]any{
			"user": "ops-user", "secLevel": "AuthPriv", "authProto": "SHA", "authPass": authPass, "privProto": "AES", "privPass": privPass}}},
		"targetOverrides": map[string]any{b.linux.Target(): map[string]any{"profile": "p-ops1"}},
		"targetAssets":    map[string]any{b.linux.Target(): "INV-0042", b.other.Target(): "INV-0043"},
	})
	return doc
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := devices(t)
	b.dir = shortDir(t)
	b.allows = func(on bool, targets ...string) {
		if _, err := agent.Change(b.dir, func(a *agent.Access) { a.Enabled, a.Targets = on, targets }); err != nil {
			b.t.Fatal(err)
		}
	}
	b.lists = func(on bool, places string) error {
		list, err := agent.ReadPlaces(places)
		if err != nil && places != "" {
			return err
		}
		_, err = agent.Change(b.dir, func(a *agent.Access) {
			a.Tests, a.Places = on, nil
			for _, p := range list {
				a.Places = append(a.Places, p.String())
			}
		})
		return err
	}
	if err := os.CopyFS(filepath.Join(b.dir, "mibs"), os.DirFS("../../mibs")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(b.dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dir, "state", "settings.state"), b.settings(), 0o600); err != nil {
		t.Fatal(err)
	}
	b.allow(true, b.catalyst.Target(), b.linux.Target())
	b.connect()
	return b
}

// connect is the Assistant starting SnmpLens on the bench's directory, and connectAs any
// agent's program.
func (b *bench) connect() { b.connectAs(true) }

func (b *bench) connectAs(assistant bool) (follow func(context.Context)) {
	b.t.Helper()
	ctx := context.Background()
	here, there := mcp.NewInMemoryTransports()
	b.readers = app.NewAgentReaders(b.dir)
	s, follow := New(b.readers, Options{Version: "v0.0.0-test", Proposes: assistant, Locales: os.DirFS("../../frontend/src/i18n"), Docs: os.DirFS("../../docs")})
	server, err := s.Connect(ctx, there, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	b.client, err = mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "7"}, nil).Connect(ctx, here, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	client, readers := b.client, b.readers
	b.t.Cleanup(func() { client.Close(); server.Wait(); readers.Close() })
	return follow
}

func (b *bench) allow(on bool, targets ...string) {
	b.t.Helper()
	b.allows(on, targets...)
}

// call calls a tool and reads its answer into out; the error is the tool's.
func (b *bench) call(name string, args map[string]any, out any) string {
	b.t.Helper()
	res, err := b.client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		b.t.Fatalf("%s: the call itself failed: %v", name, err)
	}
	whole, _ := json.Marshal(res)
	for _, secret := range []string{community, authPass, privPass, "ops-user"} {
		if strings.Contains(string(whole), secret) {
			b.t.Errorf("%s answers with a credential (%s)", name, secret)
		}
	}
	if res.IsError {
		var text strings.Builder
		for _, c := range res.Content {
			if c, ok := c.(*mcp.TextContent); ok {
				text.WriteString(c.Text)
			}
		}
		return text.String()
	}
	if out != nil {
		// Decoded into what an earlier answer filled, maps would be merged.
		v := reflect.ValueOf(out).Elem()
		v.Set(reflect.Zero(v.Type()))
		body, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(body, out); err != nil {
			b.t.Fatalf("%s: %v in %s", name, err, body)
		}
	}
	return ""
}

// text is all a tool answers, as it is sent.
func (b *bench) text(name string, args map[string]any) string {
	b.t.Helper()
	res, err := b.client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		b.t.Fatalf("%s: %v", name, err)
	}
	whole, _ := json.Marshal(res)
	return string(whole)
}

func (b *bench) must(name string, args map[string]any, out any) {
	b.t.Helper()
	if msg := b.call(name, args, out); msg != "" {
		b.t.Fatalf("%s: %s", name, msg)
	}
}

func TestTheToolsSayTheyOnlyRead(t *testing.T) {
	b := newBench(t)
	res, err := b.client.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 49 {
		t.Errorf("%d tools", len(res.Tools))
	}
	// Those that propose are the Assistant's, and no other agent's before the
	// person lets it.
	here, there := mcp.NewInMemoryTransports()
	s, _ := New(app.NewAgentReaders(b.dir), Options{Version: "v0.0.0-test"})
	server, err := s.Connect(context.Background(), there, nil)
	if err != nil {
		t.Fatal(err)
	}
	outside, err := mcp.NewClient(&mcp.Implementation{Name: "other", Version: "1"}, nil).Connect(context.Background(), here, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { outside.Close(); server.Wait() }()
	plain, err := outside.ListTools(context.Background(), nil)
	if err != nil || len(plain.Tools) != 38 || slices.ContainsFunc(plain.Tools, func(t *mcp.Tool) bool { return strings.Contains(t.Name, "propose") }) {
		t.Errorf("an agent connected from outside has %d tools (%v)", len(plain.Tools), err)
	}
	for _, tool := range res.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.Annotations.OpenWorldHint == nil {
			t.Errorf("%s does not say what it does", tool.Name)
			continue
		}
		if snmp := strings.HasPrefix(tool.Name, "snmp_") || slices.Contains([]string{"port_map", "targets", "problems", "topology", "network_path", "preset_check", "clocks", "device_sheet", "models", "plans",
			"test_address", "ping", "trace_path", "dns_lookup", "tls_check", "time_check", "ip_scan"}, tool.Name); *tool.Annotations.OpenWorldHint != snmp {
			t.Errorf("%s: reaching a device is said %v", tool.Name, !snmp)
		}
	}
}

func TestAnAgentReadsTheDevicesItIsGranted(t *testing.T) {
	onBoth(t, testAnAgentReadsTheDevicesItIsGranted)
}

func testAnAgentReadsTheDevicesItIsGranted(t *testing.T, b *bench) {
	core, linux := b.catalyst.Target(), b.linux.Target()

	var targets targetsOut
	b.must("targets", nil, &targets)
	if len(targets.Targets) != 2 || targets.Targets[0].Label != "Core switch" || targets.Targets[1].Identifiers != "Operations" || targets.Targets[1].Version != "v3" {
		t.Errorf("the targets: %+v", targets)
	}

	// By what the person's own register calls it.
	b.must("targets", map[string]any{"search": "inv-00"}, &targets)
	if len(targets.Targets) != 1 || targets.Targets[0].Address != linux || targets.Targets[0].Asset != "INV-0042" {
		t.Errorf("by its asset ID: %+v", targets)
	}

	// By label and by name, and what the value means.
	var got getOut
	b.must("snmp_get", map[string]any{"target": "core SWITCH", "oids": []string{"sysUpTime", "IF-MIB::ifOperStatus.1", "sysObjectID.0", "1.3.6.1.2.1.1.99.0"}}, &got)
	if len(got.Values) != 4 {
		t.Fatalf("four objects asked for: %+v", got)
	}
	if v := got.Values[0]; v.Name != "SNMPv2-MIB::sysUpTime.0" || !strings.HasSuffix(v.Text, "s") {
		t.Errorf("sysUpTime: %+v", v)
	}
	if v := got.Values[1]; v.Name != "IF-MIB::ifOperStatus.1" || (v.Text != "up(1)" && v.Text != "down(2)") {
		t.Errorf("ifOperStatus: %+v", v)
	}
	if v := got.Values[2]; !strings.Contains(strings.ToLower(v.Text), "cisco") {
		t.Errorf("sysObjectID: %+v", v)
	}
	if v := got.Values[3]; v.Error == "" || v.Value != nil {
		t.Errorf("an object the device lacks: %+v", v)
	}

	// Through a v3 profile.
	b.must("snmp_get", map[string]any{"target": linux, "oids": []string{"sysDescr.0"}}, &got)
	if s, _ := got.Values[0].Value.(string); !strings.Contains(s, "Linux") {
		t.Errorf("sysDescr in v3: %+v", got)
	}

	// A walk in pages is the walk.
	seen := map[string]bool{}
	after := ""
	for range 100 {
		var w walkOut
		b.must("snmp_walk", map[string]any{"target": core, "oid": "ifTable", "limit": 200, "after": after}, &w)
		for _, v := range w.Values {
			if seen[v.OID] {
				t.Fatalf("%s twice", v.OID)
			}
			seen[v.OID] = true
			if !strings.HasPrefix(v.Name, "IF-MIB::if") {
				t.Errorf("%s has no name", v.OID)
			}
		}
		if !w.More {
			break
		}
		after = w.Next
	}
	if len(seen) < 400 {
		t.Errorf("the walk of ifTable gave %d objects", len(seen))
	}
}

func TestATableComesBackAsRows(t *testing.T) { onBoth(t, testATableComesBackAsRows) }

func testATableComesBackAsRows(t *testing.T, b *bench) {
	core := b.catalyst.Target()
	var out tableOut
	b.must("snmp_table", map[string]any{"target": core, "table": "ifTable", "columns": []string{"ifDescr", "IF-MIB::ifOperStatus"}, "limit": 3}, &out)
	if out.Table != "ifTable" || len(out.Rows) != 3 || !out.More || out.Next != out.Rows[2].Instance {
		t.Fatalf("three rows of ifTable: %+v", out)
	}
	if r := out.Rows[0]; r.Index["ifIndex"] != r.Instance || r.Cells["ifDescr"] == nil || !strings.HasSuffix(r.Cells["ifOperStatus"].(string), ")") {
		t.Errorf("a row: %+v", r)
	}
	first := out.Rows[2].Instance
	b.must("snmp_table", map[string]any{"target": core, "table": "ifTable", "columns": []string{"ifDescr"}, "limit": 3, "after": out.Next}, &out)
	if out.Rows[0].Instance == first {
		t.Error("the next page starts on the last row of the one before")
	}

	// Split by an INDEX of several objects, and every column by default.
	b.must("snmp_table", map[string]any{"target": b.linux.Target(), "table": "tcpConnTable"}, &out)
	if len(out.Rows) == 0 || len(out.Rows[0].Index) != 4 || out.Rows[0].Index["tcpConnLocalAddress"] == "" {
		t.Errorf("tcpConnTable: %+v", out)
	}
	if msg := b.call("snmp_table", map[string]any{"target": core, "table": "ifTable", "columns": []string{"ifNothing"}}, nil); !strings.Contains(msg, "ifDescr") {
		t.Errorf("a column that is not there: %q", msg)
	}
	if msg := b.call("snmp_table", map[string]any{"target": core, "table": "system"}, nil); !strings.Contains(msg, "snmp_walk") {
		t.Errorf("a table that is not one: %q", msg)
	}

	// One row by what the device calls it, whichever table has the name, with what the
	// other tables say of it; another by its instance; and one that is not there, named.
	out = tableOut{}
	b.must("snmp_table", map[string]any{"target": core, "table": "ifTable", "columns": []string{"ifDescr"}, "limit": 1}, &out)
	inst, name := out.Rows[0].Instance, out.Rows[0].Cells["ifDescr"].(string)
	out = tableOut{}
	b.must("snmp_table", map[string]any{"target": core, "table": "ifTable", "rows": []string{strings.ToUpper(name)}, "joined": true}, &out)
	if len(out.Rows) != 1 || out.More || out.Rows[0].Instance != inst || out.Rows[0].Cells["ifDescr"] != name || out.Rows[0].Cells["ifHighSpeed"] == nil {
		t.Fatalf("the row called %s: %+v", name, out)
	}
	short := out.Rows[0].Cells["ifName"].(string)
	out = tableOut{}
	b.must("snmp_table", map[string]any{"target": core, "table": "ifTable", "columns": []string{"ifDescr"}, "rows": []string{short, "2"}}, &out)
	if len(out.Rows) != 2 || !slices.ContainsFunc(out.Rows, func(r row) bool { return r.Instance == inst }) {
		t.Errorf("the rows %s and 2: %+v", short, out.Rows)
	}
	for _, c := range []struct {
		in   map[string]any
		want string
	}{
		{map[string]any{"rows": []string{"Gi9/9/9"}}, `"Gi9/9/9"`},
		{map[string]any{"rows": []string{"999999"}}, "no row 999999"},
		{map[string]any{"joined": true}, "joined goes with rows"},
		{map[string]any{"rows": strings.Split(strings.Repeat("1,", 21), ",")}, "at most 20"},
	} {
		c.in["target"], c.in["table"] = core, "ifTable"
		if msg := b.call("snmp_table", c.in, nil); !strings.Contains(msg, c.want) {
			t.Errorf("%v: %q", c.in, msg)
		}
	}
}

func TestTheMIBsAnswerWithoutADevice(t *testing.T) { onBoth(t, testTheMIBsAnswerWithoutADevice) }

func testTheMIBsAnswerWithoutADevice(t *testing.T, b *bench) {
	var o object
	b.must("mib_describe", map[string]any{"object": "ifOperStatus"}, &o)
	if o.OID != "1.3.6.1.2.1.2.2.1.8" || o.Values["up"] != 1 || len(o.Index) != 1 || o.Index[0] != "ifIndex" {
		t.Errorf("ifOperStatus: %+v", o)
	}
	for name, allowed := range map[string]string{"sysContact": "0..255 octets", "ifMtu": "", "ipForwarding": ""} {
		var o object
		if b.must("mib_describe", map[string]any{"object": name}, &o); o.Allowed != allowed {
			t.Errorf("%s may be %q", name, o.Allowed)
		}
	}
	var s searchOut
	b.must("mib_search", map[string]any{"text": "operational state interface"}, &s)
	if s.Total == 0 {
		t.Error("nothing found by its description")
	}
	var m modulesOut
	b.must("mib_find_module", map[string]any{"query": "IF-MIB"}, &m)
	if m.Total == 0 || m.Modules[0].Name != "IF-MIB" || m.Modules[0].State != "loaded" {
		t.Errorf("IF-MIB: %+v", m)
	}
}

// What the person did not allow is refused whatever the tool, and is asked of
// no device.
func TestWhatIsNotGrantedIsRefused(t *testing.T) { onBoth(t, testWhatIsNotGrantedIsRefused) }

func testWhatIsNotGrantedIsRefused(t *testing.T, b *bench) {
	other := b.other.Target()
	for name, args := range map[string]map[string]any{
		"snmp_get":   {"target": other, "oids": []string{"sysDescr.0"}},
		"snmp_walk":  {"target": "Not yours", "oid": "system"},
		"snmp_table": {"target": other, "table": "ifTable"},
	} {
		if msg := b.call(name, args, nil); !strings.Contains(msg, "granted") {
			t.Errorf("%s of a target not granted: %q", name, msg)
		}
	}
	if msg := b.call("snmp_get", map[string]any{"target": "192.0.2.1", "oids": []string{"sysDescr.0"}}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("an address of nowhere: %q", msg)
	}

	// Taken back while the server runs.
	b.allow(false, b.catalyst.Target())
	for name, args := range map[string]map[string]any{
		"targets":    nil,
		"mib_search": {"text": "x"},
		"snmp_get":   {"target": b.catalyst.Target(), "oids": []string{"sysDescr.0"}},
	} {
		if msg := b.call(name, args, nil); !strings.Contains(msg, "switched off") || !strings.Contains(msg, "Settings > Agent") {
			t.Errorf("%s while the access is off: %q", name, msg)
		}
	}
	if n := b.other.Stats().Packets; n != 0 {
		t.Errorf("the device not granted was asked %d times", n)
	}
}

func TestEveryCallIsRecorded(t *testing.T) {
	b := newBench(t)
	b.must("snmp_get", map[string]any{"target": "Core switch", "oids": []string{"sysDescr.0"}}, nil)
	b.call("snmp_walk", map[string]any{"target": b.other.Target(), "oid": "system"}, nil)
	b.call("mib_describe", map[string]any{"object": "no\nsuch"}, nil)
	calls, err := agent.Recent(b.dir, 10)
	if err != nil || len(calls) != 3 {
		t.Fatalf("%d calls recorded, %v", len(calls), err)
	}
	for i, want := range []agent.Call{
		{Tool: "mib_describe", Asked: "no such", Outcome: agent.Failed},
		{Tool: "snmp_walk", Target: b.other.Target(), Asked: "system", Outcome: agent.Refused},
		{Tool: "snmp_get", Target: b.catalyst.Target(), Asked: "sysDescr.0", Outcome: agent.Answered},
	} {
		c := calls[i]
		if c.Tool != want.Tool || c.Target != want.Target || c.Asked != want.Asked || c.Outcome != want.Outcome || c.Client != "test-agent 7" || c.Time.IsZero() {
			t.Errorf("call %d: %+v, want %+v", i, c, want)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(b.dir, agent.LogName))
	if strings.Contains(string(raw), community) || strings.Contains(string(raw), "Cisco IOS") {
		t.Error("the record holds a credential or a value")
	}

	// A call that cannot be recorded is not answered.
	if err := os.Remove(filepath.Join(b.dir, agent.LogName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(b.dir, agent.LogName), 0o700); err != nil {
		t.Fatal(err)
	}
	if msg := b.call("targets", nil, nil); !strings.Contains(msg, "record") {
		t.Errorf("a call that cannot be recorded: %q", msg)
	}
}
