package snmp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"

	"github.com/gosnmp/gosnmp"
)

const (
	oidSysDescr  = "1.3.6.1.2.1.1.1.0"
	oidSysUpTime = "1.3.6.1.2.1.1.3.0"
	oidSysName   = "1.3.6.1.2.1.1.5.0"
	// No device has it: the system group stops at 9.
	oidMissing = "1.3.6.1.2.1.1.99.0"
	// ifHCInOctets of the Linux model's eth0, a Counter64: SNMPv1 cannot see
	// one, and the simulator answers it noSuchName there (RFC 3584).
	oidCounter64 = "1.3.6.1.2.1.31.1.1.1.6.2"
)

var opsUser = simulator.User{Name: "ops", SecLevel: "AuthPriv",
	AuthProto: "SHA256", AuthPass: "authpass-1", PrivProto: "AES", PrivPass: "privpass-1"}

func opsAt(level string) V3Params {
	p := V3Params{User: "ops", SecLevel: level, AuthProto: "SHA256", AuthPass: "authpass-1"}
	if level == "AuthPriv" {
		p.PrivProto, p.PrivPass = "AES", "privpass-1"
	}
	return p
}

// A user held to authPriv and asked at authNoPriv is answered authorizationError
// with nothing read, as net-snmp answers for "rouser ops priv". gosnmp hands that
// Response over without an error, and every read used to take the NULL it
// carries for a value: a GET came back as Null 0, "Test connection" said it
// worked, a walk found an empty subtree and a polling session charted zeros.
// Every read now says what the device answered, and at the user's own level
// every one of them reads.
func TestARefusalIsAnErrorAndNeverANullValue(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{opsUser}})
	c := NewClient()
	targets := []string{d.Target()}

	refused := func(t *testing.T, what string, res []*BulkResult) {
		t.Helper()
		if len(res) != 1 {
			t.Fatalf("%s: %d results", what, len(res))
		}
		if !strings.Contains(res[0].Error, "authorizationError") {
			t.Errorf("%s below the user's level came back as %+v (result %+v)", what, res[0], res[0].Result)
		}
		if res[0].Result != nil {
			t.Errorf("%s: a refusal carried a result: %+v", what, res[0].Result)
		}
	}
	low := opsAt("AuthNoPriv")
	refused(t, "GET", c.Get(targets, oidSysDescr, "", "v3", 161, 2, 0, low))
	refused(t, "GETNEXT", c.GetNext(targets, oidSysDescr, "", "v3", 161, 2, 0, low))
	refused(t, "GETBULK", c.GetBulk(targets, "1.3.6.1.2.1.1", "", "v3", 161, 2, 0, 0, 5, low))
	refused(t, "WALK", c.Walk(targets, "1.3.6.1.2.1.1", "", "v3", 161, 2, 0, low))

	m := c.GetMany(context.Background(), targets, []string{oidSysDescr, oidSysUpTime}, "", "v3", 161, 2, 0, low)
	if len(m) != 1 || len(m[0].Results) != 0 {
		t.Fatalf("a refused poll read %+v", m[0].Results)
	}
	for _, oid := range []string{oidSysDescr, oidSysUpTime} {
		if !strings.Contains(m[0].Errors[oid], "authorizationError") {
			t.Errorf("a refused poll of %s: %q", oid, m[0].Errors[oid])
		}
	}

	found := c.DiscoverWith(context.Background(), d.Address, []DiscoveryCredential{{Version: "v3", V3: low}}, d.Port, 2, nil)
	if len(found) != 1 || found[0].Reachable || !strings.Contains(found[0].Error, "authorizationError") {
		t.Errorf("a scan below the user's level found %+v", found)
	}

	// The same user at its own level reads, every way.
	ok := opsAt("AuthPriv")
	if res := c.Get(targets, oidSysDescr, "", "v3", 161, 2, 0, ok); res[0].Error != "" || res[0].Result.Type != "OctetString" {
		t.Errorf("GET at the user's level: %+v", res[0])
	}
	if res := c.GetNext(targets, oidSysDescr, "", "v3", 161, 2, 0, ok); res[0].Error != "" || res[0].Result.Oid != ".1.3.6.1.2.1.1.2.0" {
		t.Errorf("GETNEXT at the user's level: %+v", res[0])
	}
	if res := c.Walk(targets, "1.3.6.1.2.1.1", "", "v3", 161, 2, 0, ok); res[0].Error != "" || len(res[0].Result.Value.([]*Result)) < 7 {
		t.Errorf("WALK at the user's level: %+v", res[0])
	}
	m = c.GetMany(context.Background(), targets, []string{oidSysDescr, oidSysUpTime}, "", "v3", 161, 2, 0, ok)
	if len(m[0].Errors) != 0 || len(m[0].Results) != 2 {
		t.Errorf("a poll at the user's level: %+v, %v", m[0].Results, m[0].Errors)
	}
	if found := c.DiscoverWith(context.Background(), d.Address, []DiscoveryCredential{{Version: "v3", V3: ok}}, d.Port, 2, nil); len(found) != 1 || !found[0].Reachable || found[0].SysName == "" {
		t.Errorf("a scan at the user's level found %+v", found)
	}
}

// SNMPv1 answers a GET naming one object it lacks with noSuchName at that
// object's index, and RFC 1157 has the whole Response then carry no values: one
// missing OID used to come back as thirty NULL readings. It costs that OID now,
// as net-snmp's snmpget does it — the rest asked for again — and the others read.
func TestAnSNMPv1GetLosesOnlyTheObjectItLacks(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v1", "v2c"}})
	c := NewClient()
	targets := []string{d.Target()}
	oids := []string{oidSysDescr, oidMissing, oidSysUpTime, oidCounter64, oidSysName}

	before := d.Stats().Packets
	m := c.GetMany(context.Background(), targets, oids, "public", "v1", 161, 2, 0, V3Params{})[0]
	for _, oid := range []string{oidMissing, oidCounter64} {
		if !strings.Contains(m.Errors[oid], "noSuchName") || m.Results[oid] != nil {
			t.Errorf("%s, which the device does not serve in v1: error %q, result %+v", oid, m.Errors[oid], m.Results[oid])
		}
	}
	for _, oid := range []string{oidSysDescr, oidSysUpTime, oidSysName} {
		r := m.Results[oid]
		if m.Errors[oid] != "" || r == nil || r.Type == "Null" {
			t.Errorf("%s was lost with the missing ones: error %q, result %+v", oid, m.Errors[oid], r)
		}
	}
	// One request, then one more for each object it lacks.
	if n := d.Stats().Packets - before; n != 3 {
		t.Errorf("%d requests for two missing objects, want 3", n)
	}

	// A GET of the missing object alone says so, and so does a GETNEXT past
	// the end of the MIB, which is the same answer in v1.
	if res := c.Get(targets, oidMissing, "public", "v1", 161, 2, 0, V3Params{}); !strings.Contains(res[0].Error, "noSuchName") {
		t.Errorf("GET of an object the device lacks: %+v", res[0])
	}
	if res := c.GetNext(targets, "1.3.6.1.99", "public", "v1", 161, 2, 0, V3Params{}); !strings.Contains(res[0].Error, "noSuchName") {
		t.Errorf("GETNEXT past the end of the MIB: %+v", res[0])
	}

	// In v2c the same object is an exception in its own varbind, with
	// noError: a value of the poll, left as it was.
	m = c.GetMany(context.Background(), targets, oids, "public", "v2c", 161, 2, 0, V3Params{})[0]
	if r := m.Results[oidMissing]; len(m.Errors) != 0 || r == nil || r.Value != "noSuchObject" {
		t.Errorf("v2c: errors %v, the missing object %+v", m.Errors, r)
	}

	// A walk ends at v1's noSuchName as it ends at v2c's endOfMibView: the
	// whole device, less the Counter64s v1 cannot see.
	walked := map[string][]string{}
	for _, v := range []string{"v1", "v2c"} {
		res := c.Walk(targets, ".1.3.6.1", "public", v, 161, 2, 0, V3Params{})
		if res[0].Error != "" {
			t.Fatalf("%s: walking to the end of the MIB: %s", v, res[0].Error)
		}
		for _, r := range res[0].Result.Value.([]*Result) {
			if v == "v1" || r.Type != "Counter64" {
				walked[v] = append(walked[v], r.Oid)
			}
		}
	}
	if len(walked["v1"]) < 100 || !slices.Equal(walked["v1"], walked["v2c"]) {
		t.Errorf("v1 walked %d objects, v2c %d besides its Counter64s", len(walked["v1"]), len(walked["v2c"]))
	}
	// And a scalar named as its root is found, by the GET a walk falls back to.
	for _, v := range []string{"v1", "v2c"} {
		res := c.Walk(targets, oidSysName, "public", v, 161, 2, 0, V3Params{})
		if rows, _ := res[0].Result.Value.([]*Result); res[0].Error != "" || len(rows) != 1 || rows[0].Oid != "."+oidSysName {
			t.Errorf("%s: walking a scalar: %+v", v, res[0])
		}
	}
}

// A device made to answer every request tooBig: a chunk is asked for in halves
// down to one OID, and each OID then says what the device answered. The bound is
// 2n-1 requests for n OIDs. A walk asks for fewer repetitions, down to one.
func TestTooBigIsAskedForInHalvesAndThenReported(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Faults: simulator.Faults{Error: simulator.FaultTooBig, ErrorPercent: 100}})
	c := NewClient()
	targets := []string{d.Target()}
	oids := []string{oidSysDescr, oidSysUpTime, oidSysName, "1.3.6.1.2.1.1.4.0", "1.3.6.1.2.1.1.6.0"}

	before := d.Stats().Packets
	m := c.GetMany(context.Background(), targets, oids, "public", "v2c", 161, 2, 0, V3Params{})[0]
	for _, oid := range oids {
		if !strings.Contains(m.Errors[oid], "tooBig") {
			t.Errorf("%s: %q", oid, m.Errors[oid])
		}
	}
	if n := d.Stats().Packets - before; n != uint32(2*len(oids)-1) {
		t.Errorf("%d requests for %d OIDs, want %d", n, len(oids), 2*len(oids)-1)
	}

	before = d.Stats().Packets
	res := c.Walk(targets, "1.3.6.1.2.1.1", "public", "v2c", 161, 2, 0, V3Params{})
	if !strings.Contains(res[0].Error, "tooBig") {
		t.Errorf("a walk of a device that is always tooBig: %+v", res[0])
	}
	// 50, 25, 12, 6, 3 and 1 repetitions.
	if n := d.Stats().Packets - before; n != 6 {
		t.Errorf("%d requests for a walk, want 6", n)
	}

	// And GETBULK, whose repetitions are the person's to lower, says so.
	if res := c.GetBulk(targets, "1.3.6.1.2.1.1", "public", "v2c", 161, 2, 0, 0, 10, V3Params{}); !strings.Contains(res[0].Error, "tooBig") {
		t.Errorf("GETBULK: %+v", res[0])
	}
}

// fakeAgent is a stand-in for an agent's answers to readOIDs, keeping what it was
// asked.
type fakeAgent struct {
	asked  [][]string
	answer func(oids []string) *gosnmp.SnmpPacket
}

func (f *fakeAgent) get(oids []string) (*gosnmp.SnmpPacket, error) {
	f.asked = append(f.asked, slices.Clone(oids))
	return f.answer(oids), nil
}

func values(oids []string) []gosnmp.SnmpPDU {
	out := make([]gosnmp.SnmpPDU, len(oids))
	for i, oid := range oids {
		out[i] = gosnmp.SnmpPDU{Name: "." + oid, Type: gosnmp.Integer, Value: i + 1}
	}
	return out
}

func manyOIDs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("1.3.6.1.4.1.99999.%d.0", i+1)
	}
	return out
}

func read(get getFunc, oids []string) (map[string]*Result, map[string]string) {
	results, errs := map[string]*Result{}, map[string]string{}
	readOIDs(context.Background(), get, oids, results, errs)
	return results, errs
}

// An agent whose answers fit seven varbinds: every one of the 45 OIDs is read,
// in halves of halves, and none is lost.
func TestReadOIDsHalvesAChunkUntilItsAnswerFits(t *testing.T) {
	agent := &fakeAgent{answer: func(oids []string) *gosnmp.SnmpPacket {
		if len(oids) > 7 {
			return &gosnmp.SnmpPacket{Error: gosnmp.TooBig}
		}
		return &gosnmp.SnmpPacket{Variables: values(oids)}
	}}
	oids := manyOIDs(45)
	results, errs := read(agent.get, oids)
	if len(errs) != 0 || len(results) != len(oids) {
		t.Fatalf("%d read, errors %v", len(results), errs)
	}
	if len(agent.asked) > 2*len(oids) {
		t.Errorf("%d requests for %d OIDs", len(agent.asked), len(oids))
	}
}

// A status naming a varbind costs that varbind, whatever the status; one that
// names the request — authorizationError, or an index naming nothing — costs
// the whole chunk at once.
func TestReadOIDsDropsTheVarbindAStatusNames(t *testing.T) {
	oids := manyOIDs(5)
	bad := oids[2]
	agent := &fakeAgent{answer: func(asked []string) *gosnmp.SnmpPacket {
		if i := slices.Index(asked, bad); i >= 0 {
			return &gosnmp.SnmpPacket{Error: gosnmp.GenErr, ErrorIndex: uint8(i + 1), Variables: values(asked)}
		}
		return &gosnmp.SnmpPacket{Variables: values(asked)}
	}}
	results, errs := read(agent.get, oids)
	if len(results) != 4 || !strings.Contains(errs[bad], "genErr") || len(errs) != 1 {
		t.Errorf("read %d, errors %v", len(results), errs)
	}
	// What came back is each OID's own answer, not its neighbour's.
	for _, oid := range oids {
		if r := results[oid]; r != nil && r.Oid != "."+oid {
			t.Errorf("%s was given %s's answer", oid, r.Oid)
		}
	}
	if len(agent.asked) != 2 || slices.Contains(agent.asked[1], bad) {
		t.Errorf("asked %v", agent.asked)
	}

	for _, refusal := range []*gosnmp.SnmpPacket{
		{Error: gosnmp.AuthorizationError, ErrorIndex: 1},
		{Error: gosnmp.GenErr, ErrorIndex: 0},
		{Error: gosnmp.GenErr, ErrorIndex: 9},
	} {
		agent := &fakeAgent{answer: func([]string) *gosnmp.SnmpPacket { return refusal }}
		results, errs := read(agent.get, oids)
		want := statusName(refusal.Error)
		if len(results) != 0 || len(errs) != len(oids) || !strings.Contains(errs[oids[4]], want) || len(agent.asked) != 1 {
			t.Errorf("%s at %d: read %d, errors %v, asked %d times", want, refusal.ErrorIndex, len(results), errs, len(agent.asked))
		}
	}
}

// What ends a request tells whether the chunks left are worth waiting for. Every
// OID has its entry, those that were not asked for saying so and why.
func TestReadOIDsLeavesADeviceThatFailedAsAWhole(t *testing.T) {
	silence := fmt.Errorf("request timeout (after 1 retries): %w", gosnmp.ErrMaxRetriesExceeded)
	oids := manyOIDs(100)
	for name, c := range map[string]struct {
		err  error
		asks []int // OIDs to each request
	}{
		"silent":                     {silence, []int{30, 1}},
		"switched off":               {&net.OpError{Op: "read", Net: "udp", Err: os.NewSyscallError("read", syscall.EHOSTUNREACH)}, []int{30, 1}},
		"its port closed":            {errNothingListens, []int{30}},
		"another passphrase":         {errors.New(gosnmpNotAuthentic + ", discarding"), []int{30}},
		"another user":               {gosnmp.ErrUnknownUsername, []int{30}},
		"an answer that is not read": {errors.New("unable to decode"), []int{30, 30, 30, 10}},
	} {
		var asks []int
		results, errs := read(func(asked []string) (*gosnmp.SnmpPacket, error) {
			asks = append(asks, len(asked))
			return nil, c.err
		}, oids)
		if !slices.Equal(asks, c.asks) || len(results) != 0 || len(errs) != len(oids) {
			t.Errorf("%s: asked %v, want %v, with %d errors", name, asks, c.asks, len(errs))
		}
		told := 0
		for _, n := range asks {
			if n > 1 {
				told += n
			}
		}
		for i, oid := range oids {
			if why := errs[oid]; strings.HasPrefix(why, notAsked) != (i >= told) || DeviceError(why) != errs[oids[0]] {
				t.Errorf("%s: of OID %d it says %q", name, i+1, why)
			}
		}
	}

	// Refused by the access control, which is an answer and no error of gosnmp's.
	agent := &fakeAgent{answer: func([]string) *gosnmp.SnmpPacket { return &gosnmp.SnmpPacket{Error: gosnmp.AuthorizationError} }}
	if _, errs := read(agent.get, oids); len(agent.asked) != 1 || !strings.HasPrefix(errs[oids[99]], notAsked) || len(errs) != len(oids) {
		t.Errorf("refused: asked %d times, %q of the last", len(agent.asked), errs[oids[99]])
	}
}

// A device that does answer is asked for everything, whichever chunk it left: one
// that cannot answer that much, one that hangs on what the first chunk holds, one
// that refuses a chunk having given another.
func TestReadOIDsGoesOnWithADeviceThatAnswers(t *testing.T) {
	oids := manyOIDs(100)
	hangs := func(asked []string) bool { return slices.Contains(asked, oids[0]) }
	for name, c := range map[string]struct {
		fails func(asked []string) bool
		read  int
		asks  []int
	}{
		"nothing large":     {func(asked []string) bool { return len(asked) > 20 }, 10, []int{30, 1, 30, 1, 30, 1, 10}},
		"not the first one": {hangs, 70, []int{30, 1, 30, 30, 10}},
	} {
		var asks []int
		results, errs := read(func(asked []string) (*gosnmp.SnmpPacket, error) {
			asks = append(asks, len(asked))
			if c.fails(asked) {
				return nil, gosnmp.ErrMaxRetriesExceeded
			}
			return &gosnmp.SnmpPacket{Variables: values(asked)}, nil
		}, oids)
		if !slices.Equal(asks, c.asks) || len(results) != c.read || len(errs) != len(oids)-c.read {
			t.Errorf("%s: asked %v, want %v; %d read, %d errors", name, asks, c.asks, len(results), len(errs))
		}
		for oid, why := range errs {
			if strings.HasPrefix(why, notAsked) {
				t.Errorf("%s: %s was not asked for", name, oid)
			}
		}
	}

	agent := &fakeAgent{answer: func(asked []string) *gosnmp.SnmpPacket {
		if slices.Contains(asked, oids[40]) {
			return &gosnmp.SnmpPacket{Error: gosnmp.AuthorizationError}
		}
		return &gosnmp.SnmpPacket{Variables: values(asked)}
	}}
	if results, errs := read(agent.get, oids); len(results) != 70 || len(errs) != 30 {
		t.Errorf("a chunk refused after another was read: %d read, %d errors", len(results), len(errs))
	}
}

// What was read before the device went is kept, and a round that is given up says
// that and nothing of the device.
func TestReadOIDsKeepsWhatItReadBeforeTheDeviceWent(t *testing.T) {
	oids := manyOIDs(100)
	n := 0
	results, errs := read(func(asked []string) (*gosnmp.SnmpPacket, error) {
		if n++; n > 1 {
			return nil, gosnmp.ErrMaxRetriesExceeded
		}
		return &gosnmp.SnmpPacket{Variables: values(asked)}, nil
	}, oids)
	if n != 3 || len(results) != 30 || len(errs) != 70 || strings.HasPrefix(errs[oids[59]], notAsked) || !strings.HasPrefix(errs[oids[60]], notAsked) {
		t.Errorf("%d requests, %d read, %d errors", n, len(results), len(errs))
	}

	for stopped := 1; stopped <= 2; stopped++ { // while the chunk is waited for, then while its uptime is
		ctx, stop := context.WithCancel(t.Context())
		n, errs := 0, map[string]string{}
		readOIDs(ctx, func([]string) (*gosnmp.SnmpPacket, error) {
			if n++; n == stopped {
				stop()
				return nil, &net.OpError{Op: "read", Net: "udp", Err: net.ErrClosed}
			}
			return nil, gosnmp.ErrMaxRetriesExceeded
		}, oids, map[string]*Result{}, errs)
		if n != stopped || len(errs) != len(oids) || errs[oids[99]] != context.Canceled.Error() {
			t.Errorf("stopped at request %d: %d sent, %q of the last", stopped, n, errs[oids[99]])
		}
	}
}

// The names are RFC 3416's, which is what net-snmp prints and the
// documentation says, rather than gosnmp's capitalised constants.
func TestStatusNamesAreTheRFCs(t *testing.T) {
	for s, want := range map[gosnmp.SNMPError]string{
		gosnmp.AuthorizationError: "authorizationError",
		gosnmp.NoSuchName:         "noSuchName",
		gosnmp.TooBig:             "tooBig",
		gosnmp.GenErr:             "genErr",
		gosnmp.InconsistentName:   "inconsistentName",
		gosnmp.SNMPError(42):      "error-status 42",
	} {
		if got := statusName(s); got != want {
			t.Errorf("%d: %q, want %q", s, got, want)
		}
	}
}

// A wrong passphrase, a level above the user's, a user the device lacks: each
// is refused in a Report gosnmp cannot authenticate, so it ends in "incoming
// packet is not authentic" — gosnmp's last step, not the device's refusal. What
// it means is said instead.
func TestAnSNMPv3RefusalSaysWhatItMeans(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{opsUser}})
	c := NewClient()
	wrongPass := opsAt("AuthPriv")
	wrongPass.AuthPass = "not-the-passphrase"
	unknown := opsAt("AuthPriv")
	unknown.User = "nobody"
	for name, v3 := range map[string]V3Params{"a wrong passphrase": wrongPass, "an unknown user": unknown} {
		res := c.Get([]string{d.Target()}, oidSysDescr, "", "v3", 161, 1, 0, v3)
		if res[0].Error != "get failed: "+errV3Refused.Error() {
			t.Errorf("%s: %q", name, res[0].Error)
		}
		m := c.GetMany(context.Background(), []string{d.Target()}, []string{oidSysDescr}, "", "v3", 161, 1, 0, v3)[0]
		if !strings.Contains(m.Errors[oidSysDescr], "refused these SNMPv3 identifiers") {
			t.Errorf("%s, polled: %q", name, m.Errors[oidSysDescr])
		}
	}
}
