package snmpdiag

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// relay stands between a diagnosis and a simulated device, and does to what goes through it
// what a network does.
type relay struct {
	// ask and back say whether a question and an answer go on, by which it is.
	ask, back func(n int, msg []byte) bool
	// late is how long an answer waits, and elsewhere has it leave by another port.
	late      time.Duration
	elsewhere bool

	asked, answered atomic.Int32
}

// through starts it in front of a device, and gives the address to ask.
func through(t *testing.T, device string, r *relay) string {
	t.Helper()
	listen := func() *net.UDPConn {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	front, side := listen(), listen()
	to, err := net.ResolveUDPAddr("udp4", device)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	ways := map[netip.AddrPort]*net.UDPConn{}
	go func() {
		buf := make([]byte, 1<<16)
		for {
			n, from, err := front.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if r.ask != nil && !r.ask(int(r.asked.Add(1)), buf[:n]) {
				continue
			}
			mu.Lock()
			way := ways[from]
			if way == nil {
				if way, err = net.DialUDP("udp4", nil, to); err != nil {
					mu.Unlock()
					return
				}
				ways[from] = way
				t.Cleanup(func() { way.Close() })
				go func() {
					in := make([]byte, 1<<16)
					for {
						n, err := way.Read(in)
						if err != nil {
							return
						}
						if r.back != nil && !r.back(int(r.answered.Add(1)), in[:n]) {
							continue
						}
						msg := append([]byte(nil), in[:n]...)
						time.AfterFunc(r.late, func() {
							by := front
							if r.elsewhere {
								by = side
							}
							_, _ = by.WriteToUDPAddrPort(msg, from)
						})
					}
				}()
			}
			mu.Unlock()
			_, _ = way.Write(buf[:n])
		}
	}()
	return front.LocalAddr().String()
}

// small is an agent that has these values and nothing else.
func small(t *testing.T, objects ...simulator.Object) string {
	t.Helper()
	a, err := simulator.NewAgent(simulator.Config{Listen: "127.0.0.1:0", Versions: []string{"v1", "v2c", "v3"}, Community: "public", Users: has(ops),
		EngineID: []byte{0x80, 0, 0x1f, 0x88, 4, 'l', 'a', 'b'}, Objects: objects})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	return a.Addr().String()
}

var system = []simulator.Object{
	{OID: "1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: simulator.Const([]byte("a device\nof the lab"))},
	{OID: "1.3.6.1.2.1.1.2.0", Type: gosnmp.ObjectIdentifier, Value: simulator.Const(".1.3.6.1.4.1.9.1.1")},
	{OID: "1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: simulator.Uptime()},
	{OID: "1.3.6.1.2.1.1.5.0", Type: gosnmp.OctetString, Value: simulator.Const([]byte("sw-lab"))},
}

// ops is a user at the highest level, and who a device is asked as when it has it.
var ops = snmp.V3Params{User: "ops", SecLevel: "AuthPriv", AuthProto: "SHA", AuthPass: "the-auth-passphrase", PrivProto: "AES", PrivPass: "the-priv-passphrase"}

func has(u snmp.V3Params) []simulator.User {
	return []simulator.User{{Name: u.User, SecLevel: u.SecLevel, AuthProto: u.AuthProto, AuthPass: u.AuthPass, PrivProto: u.PrivProto, PrivPass: u.PrivPass}}
}

// secure is a device that speaks SNMPv3 alone, to u.
func secure(t *testing.T, u snmp.V3Params) *simtest.Device {
	t.Helper()
	return simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: has(u)})
}

// diagnosed asks a device all there is to ask, holding what is given out while it goes on
// to what a report promises: nothing in one is written again.
func diagnosed(t *testing.T, q Request) Report {
	t.Helper()
	if q.Wait == 0 {
		q.Wait = 400 * time.Millisecond
	}
	var mu sync.Mutex
	var given []Report
	var were []string
	r, err := Diagnose(context.Background(), q, func(r Report) {
		mu.Lock()
		defer mu.Unlock()
		given, were = append(given, r), append(were, inJSON(t, r))
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range given {
		if now := inJSON(t, given[i]); now != were[i] {
			t.Errorf("the report given out %d was written again:\n%s\n%s", i, were[i], now)
		}
	}
	if !r.Done || r.Asked > MaxAsked {
		t.Errorf("done %v, after %d questions", r.Done, r.Asked)
	}
	return r
}
