package snmp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

func TestASetOfVersions(t *testing.T) {
	for _, c := range []struct {
		in, out []string
	}{
		{nil, []string{}},
		{[]string{"v3", "v1", "v1"}, []string{"v1", "v3"}},
		{[]string{"V1", "v4", "", "snmpv1"}, []string{}},
		{[]string{"v2c"}, []string{"v2c"}},
	} {
		v := VersionsOf(c.in)
		if got := v.Names(); got == nil || !slices.Equal(got, c.out) {
			t.Errorf("%q is %q, want %q", c.in, got, c.out)
		}
		for _, name := range append([]string{"", "v4"}, VersionNames...) {
			if v.Has(name) != slices.Contains(c.out, name) {
				t.Errorf("%q has %q: %v", c.in, name, v.Has(name))
			}
		}
	}
	if !VersionsOf(VersionNames).All() || VersionsOf(VersionNames[1:]).All() || Versions(0).All() {
		t.Error("All is every version, and nothing else")
	}
}

// What refuses crosses to a window as a text, and is known again there.
func TestARefusalIsKnownAgain(t *testing.T) {
	for _, v := range VersionNames {
		if got := DisabledVersion(fmt.Errorf("get failed: %w", VersionDisabled{v}).Error()); got != v {
			t.Errorf("%s comes back as %q", v, got)
		}
	}
	for _, other := range []string{"", "timeout", "SNMP version disabled by policy", "SNMP version disabled by policy: SNMPv9 is"} {
		if got := DisabledVersion(other); got != "" {
			t.Errorf("%q is taken for %q", other, got)
		}
	}
}

// off is a client some versions are off for.
func offFor(names ...string) *Client {
	c := NewClient()
	c.SetDisabled(func() Versions { return VersionsOf(names) })
	return c
}

// everythingSent is each way there is to send something, by its name: what it was
// answered.
func everythingSent(c *Client, port int, version string) map[string]string {
	ctx := context.Background()
	const at, oid = "127.0.0.1", "1.3.6.1.2.1.1.3.0"
	v3 := V3Params{User: "alice", SecLevel: "NoAuthNoPriv"}
	req := SnmpRequest{Targets: []string{at}, OID: oid, Community: "secret", Version: version, Port: port, Timeout: 1, V3: v3}
	of := func(r []*BulkResult) string { return r[0].Error }
	text := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	out := map[string]string{
		"get":      of(c.Get(req.Targets, oid, "secret", version, port, 1, 0, v3)),
		"getnext":  of(c.GetNext(req.Targets, oid, "secret", version, port, 1, 0, v3)),
		"walk":     of(c.Walk(req.Targets, oid, "secret", version, port, 1, 0, v3)),
		"set":      of(c.Set(req.Targets, oid, "secret", "1", "Integer", version, port, 1, 0, v3)),
		"set many": of(c.SetMultiple(req.Targets, []SetVar{{Oid: oid, Value: "1", Type: "Integer"}}, "secret", version, port, 1, 0, v3)),
		"poll":     c.GetMany(ctx, req.Targets, []string{oid}, "secret", version, port, 1, 0, v3)[0].Errors[oid],
		"scan":     c.DiscoverWith(ctx, at+"/32", []DiscoveryCredential{{Community: "secret", Version: version, V3: v3}}, port, 1, nil)[0].Error,
	}
	if version != "v1" {
		out["getbulk"] = of(c.GetBulk(req.Targets, oid, "secret", version, port, 1, 0, 0, 5, v3))
	}
	_, _, err := c.WalkPage(ctx, req, "", 5)
	out["page"] = text(err)
	_, _, err = c.TableRows(ctx, req, []string{"1.3.6.1.2.1.2.2.1.1"}, "", 5)
	out["table"] = text(err)
	_, err = c.NextOf(ctx, req, []string{oid})
	out["next of"] = text(err)
	out["record"] = text(c.Record(ctx, req, []string{oid}, func(gosnmp.SnmpPDU) error { return nil }))
	if version != "v3" {
		out["trap"] = text(c.SendTrap(at, port, "secret", version, "1.3.6.1.6.3.1.1.5.3", nil))
	}
	return out
}

// With a version off, nothing leaves in it, whatever asks: its community goes in clear
// with the first datagram. Whoever listens there hears nothing until the last word, which
// is the test's.
func TestNothingIsSentInAVersionThatIsOff(t *testing.T) {
	heard, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer heard.Close()
	port := heard.LocalAddr().(*net.UDPAddr).Port
	for _, version := range VersionNames {
		for what, said := range everythingSent(offFor(version), port, version) {
			if DisabledVersion(said) != version {
				t.Errorf("%s in %s is answered %q", what, version, said)
			}
		}
		err := Forward{Host: "127.0.0.1", Port: port, Version: version, Community: "secret",
			V3: V3Params{User: "alice", SecLevel: "NoAuthNoPriv"}, Disabled: VersionsOf([]string{version})}.Send("", "")
		var why VersionDisabled
		if !errors.As(err, &why) || why.Version != version || !why.Permanent() {
			t.Errorf("a trap forwarded in %s: %v", version, err)
		}
	}
	last, err := net.Dial("udp4", heard.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer last.Close()
	if _, err := last.Write([]byte("the end")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1500)
	if n, _, err := heard.ReadFrom(b); err != nil || string(b[:n]) != "the end" {
		t.Errorf("something was sent: %q, %v", b[:n], err)
	}
}

// The control: allowed, each of those is sent, and the others being off changes nothing.
func TestAnAllowedVersionIsSpoken(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Name: "sw", Model: "linux-server", Versions: []string{"v1", "v2c"}, Community: "secret"})
	for version, off := range map[string][]string{"v1": {"v2c", "v3"}, "v2c": {"v1", "v3"}} {
		for what, said := range everythingSent(offFor(off...), d.Port, version) {
			if DisabledVersion(said) != "" || strings.Contains(said, "timeout") {
				t.Errorf("%s in %s is answered %q", what, version, said)
			}
		}
	}
}

// A walk goes on for minutes: switched off meanwhile, its version is no longer spoken, and
// what is said is why.
func TestAWalkEndsWhenItsVersionIsSwitchedOff(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Name: "sw", Model: "linux-server", Versions: []string{"v2c"}, Community: "secret"})
	var off atomic.Uint32
	c := NewClient()
	c.SetDisabled(func() Versions { return Versions(off.Load()) })
	req := SnmpRequest{Targets: []string{d.Address}, OID: "1.3.6.1", Community: "secret", Version: "v2c", Port: d.Port, Timeout: 5}
	read := 0
	err := c.Record(context.Background(), req, []string{"1.3.6.1"}, func(gosnmp.SnmpPDU) error {
		if read++; read == 20 {
			off.Store(uint32(VersionsOf([]string{"v2c"})))
			c.Enforce()
		}
		return nil
	})
	if err == nil {
		t.Fatalf("it went on to its end, over %d objects", read)
	}

	off.Store(0)
	req.Repetitions = 1
	w := &Watch{Read: func(string, *Result) {
		off.Store(uint32(VersionsOf([]string{"v2c"})))
		c.Enforce()
	}}
	if r := c.WalkWatched(req, nil, w)[0]; DisabledVersion(r.Error+r.Partial) != "v2c" {
		t.Errorf("a walk under way says %q, %q", r.Error, r.Partial)
	}
	if len(c.live.open) != 0 {
		t.Errorf("%d exchanges are still said to be open", len(c.live.open))
	}
}

// A notification in a version that is off is neither journalled as one nor acknowledged:
// that it was refused is, once for a device.
func TestANotificationInAVersionThatIsOffIsNotHeard(t *testing.T) {
	c := NewClient()
	var mu sync.Mutex
	var all []events.Event
	c.SetRecorder(events.RecorderFunc(func(e events.Event, _ string) error {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, e)
		return nil
	}))
	saw := func(oid string) bool {
		mu.Lock()
		defer mu.Unlock()
		// SendTrap names a v1 one by its enterprise: the rest of it is .0.0.
		return slices.ContainsFunc(all, func(e events.Event) bool { return strings.TrimSuffix(strings.TrimPrefix(e.OID, "."), ".0.0") == oid })
	}
	c.SetTrapEngineID([]byte(engineB))
	var off atomic.Uint32
	c.SetDisabled(func() Versions { return Versions(off.Load()) })
	port := freePort(t)
	if _, err := c.StartTrapListener(port, []V3Params{alice}); err != nil {
		t.Skipf("cannot bind a trap listener: %v", err)
	}
	defer c.StopTrapListener()
	waitBound(t, c)

	send := NewClient()
	const refused, heard = "1.3.6.1.4.1.8072.9.1", "1.3.6.1.4.1.8072.9.2"
	trap := func(version, oid string) {
		if version == "v3" {
			sendV3Trap(t, port, alice, engineA, oid)
		} else if err := send.SendTrap("127.0.0.1", port, "public", version, oid, nil); err != nil {
			t.Fatal(err)
		}
	}
	for i, version := range VersionNames {
		off.Store(uint32(VersionsOf([]string{version})))
		for range 3 {
			trap(version, refused+fmt.Sprintf(".%d", i+1))
		}
		switch version {
		case "v2c":
			g := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: uint16(port), Version: gosnmp.Version2c, Community: "public", Timeout: time.Second}
			if err := g.Connect(); err != nil {
				t.Fatal(err)
			}
			_, err := g.SendTrap(gosnmp.SnmpTrap{IsInform: true, Variables: []gosnmp.SnmpPDU{
				{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: refused + ".9"},
			}})
			g.Conn.Close()
			if err == nil {
				t.Error("an INFORM in v2c is acknowledged")
			}
		case "v3":
			if sendV3Inform(t, port, alice, engineB, refused+".9", time.Second) {
				t.Error("an INFORM in v3 is acknowledged")
			}
		}
		// The one after, in another version, is heard, which says that those before were read.
		other := VersionNames[(i+1)%3]
		trap(other, heard+fmt.Sprintf(".%d", i+1))
		for tries := 0; !saw(heard + fmt.Sprintf(".%d", i+1)); tries++ {
			if tries > 3000 {
				t.Fatalf("with %s off, one in %s is not heard", version, other)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	said := map[string]int{}
	mu.Lock()
	defer mu.Unlock()
	for _, e := range all {
		if strings.Contains(e.OID, refused) || strings.Contains(e.Summary, refused) {
			t.Errorf("journalled: %+v", e)
		}
		if e.Kind == events.KindSystemTrapRefused {
			said[e.Params["version"].(string)]++
			if e.Source != "127.0.0.1" || e.Category != events.CategorySystem || e.TitleKey == "" {
				t.Errorf("refused as %+v", e)
			}
		}
	}
	if len(said) != 3 || said["v1"] != 1 || said["v2c"] != 1 || said["v3"] != 1 {
		t.Errorf("refusals journalled: %v", said)
	}
}

// Anybody can send under any address: the journal takes so many refusals and no more.
func TestRefusalsAreBounded(t *testing.T) {
	var r refusedVersions
	now := time.Now()
	told, last := 0, 0
	for range 3 * refusedMost {
		ok, end := r.room(now)
		if ok {
			told++
		}
		if end {
			last++
		}
	}
	if told != refusedMost || last != 1 {
		t.Errorf("%d told, %d of them the last", told, last)
	}
	if ok, _ := r.room(now.Add(refusalQuiet)); !ok {
		t.Error("and it is over for good")
	}
}
