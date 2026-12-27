package snmp

import (
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/events"

	"github.com/gosnmp/gosnmp"
)

// journal is a listener's, with the payloads.
type journal struct {
	mu       sync.Mutex
	events   []events.Event
	payloads []string
}

func (j *journal) Record(e events.Event, payload string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.events, j.payloads = append(j.events, e), append(j.payloads, payload)
	return nil
}

func (j *journal) wait(t *testing.T) (events.Event, string) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		j.mu.Lock()
		if len(j.events) > 0 {
			defer j.mu.Unlock()
			return j.events[0], j.payloads[0]
		}
		j.mu.Unlock()
	}
	t.Fatal("nothing was received")
	return events.Event{}, ""
}

// nextManager is the manager notifications are forwarded to: SnmpLens's own
// listener, with users, on a port of its own.
func nextManager(t *testing.T, users ...V3Params) (*journal, int) {
	t.Helper()
	c, j, port := NewClient(), &journal{}, freePort(t)
	c.SetRecorder(j)
	c.SetTrapEngineID([]byte(engineB))
	if _, err := c.StartTrapListener(port, users); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.StopTrapListener)
	waitBound(t, c)
	return j, port
}

// everyType is a notification with a varbind of every type a device sends, and
// the values that do not survive being shown.
func everyType() []gosnmp.SnmpPDU {
	return []gosnmp.SnmpPDU{
		{Name: oidSysUpTimeInstance, Type: gosnmp.TimeTicks, Value: uint32(4294967295)},
		{Name: oidSnmpTrapOID, Type: gosnmp.ObjectIdentifier, Value: configChanged},
		{Name: ".1.3.6.1.4.1.9.1.1", Type: gosnmp.Integer, Value: -2147483648},
		{Name: ".1.3.6.1.4.1.9.1.2", Type: gosnmp.OctetString, Value: []byte{0, 0x1a, 0xff, 0x3c}},
		{Name: ".1.3.6.1.4.1.9.1.3", Type: gosnmp.OctetString, Value: []byte("00:1A:FF:3C")},
		{Name: ".1.3.6.1.4.1.9.1.4", Type: gosnmp.OctetString, Value: []byte("coupé <été> & \u2028\r\n")},
		{Name: ".1.3.6.1.4.1.9.1.5", Type: gosnmp.OctetString, Value: []byte{}},
		{Name: ".1.3.6.1.4.1.9.1.6", Type: gosnmp.ObjectIdentifier, Value: ".0.0"},
		{Name: ".1.3.6.1.4.1.9.1.7", Type: gosnmp.IPAddress, Value: []byte{10, 1, 2, 3}},
		{Name: ".1.3.6.1.4.1.9.1.8", Type: gosnmp.IPAddress, Value: []byte{}},
		{Name: ".1.3.6.1.4.1.9.1.9", Type: gosnmp.Counter32, Value: uint32(4294967295)},
		{Name: ".1.3.6.1.4.1.9.1.10", Type: gosnmp.Gauge32, Value: uint32(0)},
		{Name: ".1.3.6.1.4.1.9.1.11", Type: gosnmp.Opaque, Value: []byte{0x44, 1, 0xff}},
		{Name: ".1.3.6.1.4.1.9.1.12", Type: gosnmp.OpaqueFloat, Value: float32(0.35)},
		{Name: ".1.3.6.1.4.1.9.1.13", Type: gosnmp.Null},
	}
}

func counter64() gosnmp.SnmpPDU {
	return gosnmp.SnmpPDU{Name: ".1.3.6.1.4.1.9.1.64", Type: gosnmp.Counter64, Value: uint64(18446744073709551615)}
}

// decoded is vars as gosnmp hands them over, which it gives an address in
// words, and one of no octets as nothing.
func decoded(vars []gosnmp.SnmpPDU) []gosnmp.SnmpPDU {
	out := slices.Clone(vars)
	for i, v := range out {
		if b, ok := v.Value.([]byte); ok && v.Type == gosnmp.IPAddress {
			if out[i].Value = nil; len(b) > 0 {
				out[i].Value = net.IP(b).String()
			}
		}
	}
	return out
}

func fromDevice(vars []gosnmp.SnmpPDU, address ...byte) []gosnmp.SnmpPDU {
	return append(vars, gosnmp.SnmpPDU{Name: oidSnmpTrapAddress, Type: gosnmp.IPAddress, Value: address})
}

func readBack(t *testing.T, payload string) []gosnmp.SnmpPDU {
	t.Helper()
	kept, err := readKept(payload)
	if err != nil {
		t.Fatal(err)
	}
	vars, err := varbinds(kept)
	if err != nil {
		t.Fatal(err)
	}
	return vars
}

// sendOn journals a packet, prepares it and forwards it.
func sendOn(t *testing.T, p *gosnmp.SnmpPacket, f Forward) error {
	t.Helper()
	rec, _ := heard(t, p)
	body, _, err := Relay(rec.payloads[0], rec.events[0].Source)
	if err != nil {
		t.Fatal(err)
	}
	return f.Send(body, rec.events[0].Source)
}

// What a device sends reaches the next manager whole — each varbind of its
// type, octet for octet, in its order — with the device's address added, in
// every version, and acknowledged when that is asked.
func TestANotificationIsForwardedAsItCame(t *testing.T) {
	engine := NewSenderEngine([]byte(engineA))
	for _, c := range []struct {
		name  string
		f     Forward
		kind  string
		users []V3Params
	}{
		{"v1", Forward{Version: "v1", Community: "next"}, events.KindTrapReceived, nil},
		{"v2c", Forward{Version: "v2c", Community: "next"}, events.KindTrapReceived, nil},
		{"v2c INFORM", Forward{Version: "v2c", Community: "next", Inform: true}, events.KindTrapInform, nil},
		{"v3 authPriv", Forward{Version: "v3", V3: carol}, events.KindTrapReceived, []V3Params{carol}},
		{"v3 authNoPriv", Forward{Version: "v3", V3: bob}, events.KindTrapReceived, []V3Params{alice, bob}},
		{"v3 INFORM", Forward{Version: "v3", V3: alice, Inform: true, ReceiverEngineID: []byte(engineB)},
			events.KindTrapInform, []V3Params{alice}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, port := nextManager(t, c.users...)
			c.f.Host, c.f.Port, c.f.Engine = "127.0.0.1", port, engine

			vars := everyType()
			if c.f.Version != "v1" {
				vars = append(vars, counter64())
			}
			err := sendOn(t, &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: decoded(vars)}, c.f)
			if err != nil {
				t.Fatal(err)
			}
			ev, payload := got.wait(t)
			if ev.Kind != c.kind || ev.OID != configChanged {
				t.Errorf("received as %s %s, want %s %s", ev.Kind, ev.OID, c.kind, configChanged)
			}
			// The device's address, which heard() says is 192.0.2.30.
			want := fromDevice(vars, 192, 0, 2, 30)
			have := readBack(t, payload)
			if c.f.Version == "v1" {
				// Translated back by the listener, which appends the enterprise.
				have = have[:len(have)-1]
			}
			if len(have) != len(want) {
				t.Fatalf("%d varbinds received, %d were sent", len(have), len(want))
			}
			for i := range want {
				if !reflect.DeepEqual(have[i], want[i]) {
					t.Errorf("%s arrived as %s %#v, sent as %s %#v",
						want[i].Name, have[i].Type, have[i].Value, want[i].Type, want[i].Value)
				}
			}
		})
	}
}

// An SNMPv1 trap forwarded in v1 leaves with the header it came with.
func TestAV1TrapLeavesWithItsHeader(t *testing.T) {
	for _, p := range []*gosnmp.SnmpPacket{
		v1Trap(2, 0, ciscoEnt), v1Trap(0, 0, ciscoEnt), v1Trap(6, 1, configManEnt),
		v1Trap(6, 0, ".1.3.6.1.4.1.9.0"), v1Trap(6, 2147483647, ciscoEnt),
	} {
		got, port := nextManager(t)
		if err := sendOn(t, p, Forward{Host: "127.0.0.1", Port: port, Version: "v1", Community: "next"}); err != nil {
			t.Fatal(err)
		}
		ev, payload := got.wait(t)
		for k, v := range v1Header(p) {
			if ev.Params[k] != v {
				t.Errorf("generic %d specific %d under %s: %s arrived as %v",
					p.GenericTrap, p.SpecificTrap, p.Enterprise, k, ev.Params[k])
			}
		}
		if n := len(readBack(t, payload)); n != len(p.Variables)+4 {
			t.Errorf("%d varbinds arrived: the header is on the list as well as where it belongs", n-4)
		}
	}
}

// What SNMPv1 cannot say is refused once and for all, rather than sent as
// something else or tried for half an hour.
func TestWhatSNMPv1CannotCarryIsRefused(t *testing.T) {
	oid := func(v string) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Name: oidSnmpTrapOID, Type: gosnmp.ObjectIdentifier, Value: v}
	}
	for want, vars := range map[string][]gosnmp.SnmpPDU{
		"Counter64":     {oid(configChanged), counter64()},
		"snmpTrapOID.0": {{Name: ".1.3.6.1.2.1.1.5.0", Type: gosnmp.OctetString, Value: []byte("x")}},
		"specific-trap": {oid(".1.3.6.1.4.1.9.0.4294967295")},
	} {
		err := sendOn(t, &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: vars},
			Forward{Host: "127.0.0.1", Port: freePort(t), Version: "v1", Community: "next"})
		var p interface{ Permanent() bool }
		if err == nil || !strings.Contains(err.Error(), want) || !errors.As(err, &p) || !p.Permanent() {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// Nothing goes back where it came from, to this machine's own listener, or
// from a program of this machine to another being taken for either.
func TestANotificationIsNotSentBack(t *testing.T) {
	udp := func(s string) net.Addr {
		a, err := net.ResolveUDPAddr("udp", s)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	carried := fromDevice(nil, 10, 0, 0, 9)
	for _, c := range []struct {
		local, remote, source string
		vars                  []gosnmp.SnmpPDU
		want                  string
	}{
		{"10.0.0.1:5000", "10.0.0.2:162", "10.0.0.3", carried, ""},
		{"10.0.0.1:5000", "10.0.0.2:162", "10.0.0.2", carried, "came from"},
		{"10.0.0.1:5000", "10.0.0.2:162", "::ffff:10.0.0.2", nil, "came from"},
		{"[2001:db8::1]:5000", "[2001:db8::2]:162", "2001:db8::2", nil, "came from"},
		{"10.0.0.1:5000", "10.0.0.9:162", "10.0.0.2", carried, "came from"},
		{"127.0.0.1:5000", "127.0.0.1:9162", "127.0.0.1", nil, ""},
		{"127.0.0.1:5000", "127.0.0.1:162", "10.0.0.3", nil, "own trap listener"},
		{"10.0.0.1:5000", "10.0.0.1:162", "10.0.0.3", nil, "own trap listener"},
		{"10.0.0.1:5000", "10.0.0.1:9162", "10.0.0.3", nil, ""},
	} {
		err := Forward{Listening: 162}.checkRoute(routed{local: udp(c.local), remote: udp(c.remote)}, c.vars, c.source)
		if (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("from %s to %s: %v, want %q", c.source, c.remote, err, c.want)
		}
	}
}

type routed struct {
	net.Conn
	local, remote net.Addr
}

func (r routed) LocalAddr() net.Addr  { return r.local }
func (r routed) RemoteAddr() net.Addr { return r.remote }

// One notification is one, whether it comes from the device or by way of
// another manager, in whatever version; the same thing said again later is not.
func TestARelayedNotificationIsRecognised(t *testing.T) {
	identity := func(p *gosnmp.SnmpPacket, source string) (string, string) {
		t.Helper()
		rec, _ := heard(t, p)
		body, id, err := Relay(rec.payloads[0], source)
		if err != nil {
			t.Fatal(err)
		}
		return body, id
	}
	linkDown := func(uptime uint32) *gosnmp.SnmpPacket {
		return &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: []gosnmp.SnmpPDU{
			{Name: oidSysUpTimeInstance, Type: gosnmp.TimeTicks, Value: uptime},
			{Name: oidSnmpTrapOID, Type: gosnmp.ObjectIdentifier, Value: v1LinkDown},
			{Name: ".1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: 3},
		}}
	}
	body, first := identity(linkDown(4242), "10.0.0.5")
	if _, again := identity(linkDown(4242), "10.0.0.5"); again != first {
		t.Error("the same notification twice is taken for two")
	}
	// v1Trap is the same linkDown in v1, its device named by its agent-addr.
	if _, v1 := identity(v1Trap(2, 0, ciscoEnt), "10.0.0.77"); v1 != first {
		t.Error("the same linkDown in v1, by way of another manager, is taken for another")
	}
	relayed := &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: decoded(readBack(t, body))}
	if again, lap := identity(relayed, "10.0.0.77"); lap != first || again != body {
		t.Errorf("a notification changes as it goes round:\n%s\n%s", body, again)
	}
	for what, other := range map[string]func() (string, string){
		"later":          func() (string, string) { return identity(linkDown(4243), "10.0.0.5") },
		"another device": func() (string, string) { return identity(linkDown(4242), "10.0.0.6") },
	} {
		if _, id := other(); id == first {
			t.Errorf("%s: taken for the same notification", what)
		}
	}
}

// The address a receiver is told is the device's: a proxy's word for it is
// kept, and "look at where this came from" is answered before it stops being
// true. The community a proxy appended is not passed on.
func TestTheDeviceIsNamedToTheNextManager(t *testing.T) {
	address := func(source string, vars ...gosnmp.SnmpPDU) (out []any) {
		t.Helper()
		b, err := keepVarbinds(func() (r []Result) {
			for _, v := range vars {
				r = append(r, *ResultOf(v))
			}
			return r
		}())
		if err != nil {
			t.Fatal(err)
		}
		body, _, err := Relay(string(b), source)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range readBack(t, body) {
			out = append(out, v.Value)
		}
		return out
	}
	carry := func(ip string) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Name: oidSnmpTrapAddress, Type: gosnmp.IPAddress, Value: ip}
	}
	secret := gosnmp.SnmpPDU{Name: oidSnmpTrapCommunity, Type: gosnmp.OctetString, Value: []byte("s3cret")}
	for _, c := range []struct {
		got  []any
		want []any
	}{
		{address("10.0.0.5"), []any{[]byte{10, 0, 0, 5}}},
		{address("10.0.0.5", carry("10.9.9.9"), secret), []any{[]byte{10, 9, 9, 9}}},
		{address("10.0.0.5", carry("0.0.0.0")), []any{[]byte{10, 0, 0, 5}}},
		{address("2001:db8::5"), nil},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("got %v, want %v", c.got, c.want)
		}
	}
}

// An INFORM nobody answers is a delivery to try again, said in a line.
func TestAnUnansweredInformIsTriedAgain(t *testing.T) {
	quiet, err := net.ListenPacket("udp", "127.0.0.1:0") // open, and says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer quiet.Close()
	for _, f := range []Forward{
		{Version: "v2c", Community: "next-community"},
		{Version: "v3", V3: alice},
		{Version: "v3", V3: alice, ReceiverEngineID: []byte(engineB)},
	} {
		f.Host, f.Port, f.Inform, f.Timeout = "127.0.0.1", quiet.LocalAddr().(*net.UDPAddr).Port, true, 50*time.Millisecond
		test, err := TestRelay("[TEST] nothing happened", "", "")
		if err != nil {
			t.Fatal(err)
		}
		err = f.Send(test, "")
		var p interface{ Permanent() bool }
		var unanswered net.Error
		if errors.As(err, &p) || !errors.As(err, &unanswered) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %v", f.Version, err)
		}
	}
}

// A destination that cannot work is refused when it is written.
func TestAForwardIsCheckedBeforeItIsSent(t *testing.T) {
	noPass := alice
	noPass.PrivPass = ""
	for want, f := range map[string]Forward{
		"address is empty":   {Version: "v2c", Community: "c"},
		"community is empty": {Host: "h", Version: "v2c"},
		"no INFORM":          {Host: "h", Version: "v1", Community: "c", Inform: true},
		"not a version":      {Host: "h", Community: "c"},
		"user is empty":      {Host: "h", Version: "v3"},
		"privacy passphrase": {Host: "h", Version: "v3", V3: noPass},
		"5 to 32 octets":     {Host: "h", Version: "v3", V3: alice, ReceiverEngineID: []byte("abc")},
	} {
		if err := f.Check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want one saying %q", err, want)
		}
	}
	if err := (Forward{Host: "h", Version: "v3", V3: alice}).Check(); err != nil {
		t.Error(err)
	}
}

// A receiver drops an engine whose boots or time went back, in silence, so
// neither ever does: not on a restart, nor when the clock is put back.
func TestTheSenderEngineNeverGoesBack(t *testing.T) {
	at := bootsEpoch + 90_000_000
	engine := func() *SenderEngine {
		e := NewSenderEngine([]byte(engineA))
		e.now = func() int64 { return at }
		return e
	}
	type moment struct{ boots, time uint32 }
	var before moment
	check := func(what string, e *SenderEngine) {
		t.Helper()
		b, s := e.clock()
		if b < before.boots || b == before.boots && s < before.time || b == 0 || b >= 1<<31-1 {
			t.Errorf("%s: from %+v to %d, %d", what, before, b, s)
		}
		before = moment{b, s}
	}
	e := engine()
	check("the first", e)
	at += 3600
	check("an hour later", e)
	if before.time != 3600 {
		t.Errorf("an hour is %d s", before.time)
	}
	at -= 7200
	check("the clock put back two hours", e)
	at += 10
	check("ten seconds later", e)
	at += 7200
	check("restarted", engine())
	at = 0
	if b, _ := engine().clock(); b != 1 {
		t.Errorf("with no date, boots is %d", b)
	}
}

// Whoever reads a notification outside SnmpLens finds its octets, and not the
// community a proxy appended to it.
func TestVarbindsAreReadOutsideSnmpLens(t *testing.T) {
	kept, err := keepVarbinds([]Result{
		{Oid: ".1.3.6.1.6.3.1.1.4.1.0", Type: "ObjectIdentifier", Value: ".1.3.6.1.6.3.1.1.5.3"},
		{Oid: ".1.3.6.1.2.1.2.2.1.6.3", Type: "OctetString", Value: "00:1a:ff", octets: []byte{0, 0x1a, 0xff}},
		{Oid: ".1.3.6.1.2.1.2.2.1.2.3", Type: "OctetString", Value: "Gi0/3", octets: []byte("Gi0/3")},
		{Oid: ".1.3.6.1.2.1.31.1.1.1.6.3", Type: "Counter64", Value: uint64(18446744073709551615)},
		{Oid: ".1.3.6.1.6.3.18.1.4.0", Type: "OctetString", Value: "a-community"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Varbinds(string(kept))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	want := `[{"oid":"1.3.6.1.6.3.1.1.4.1.0","type":"ObjectIdentifier","value":"1.3.6.1.6.3.1.1.5.3"},` +
		`{"oid":"1.3.6.1.2.1.2.2.1.6.3","type":"OctetString","value":"00:1a:ff","hex":"001aff"},` +
		`{"oid":"1.3.6.1.2.1.2.2.1.2.3","type":"OctetString","value":"Gi0/3"},` +
		`{"oid":"1.3.6.1.2.1.31.1.1.1.6.3","type":"Counter64","value":18446744073709551615}]`
	if string(b) != want {
		t.Errorf("%s", b)
	}
	if _, err := Varbinds("not JSON"); err == nil {
		t.Error("what cannot be read is not said")
	}
}
