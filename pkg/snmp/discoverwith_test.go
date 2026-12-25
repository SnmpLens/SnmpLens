package snmp

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

func userOf(name, pass string) (simulator.User, V3Params) {
	return simulator.User{Name: name, SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: pass},
		V3Params{User: name, SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: pass}
}

// Each device is found with the identifiers it answers to, the first of the
// list when it answers to two; one that speaks SNMPv3 and knows none of the
// users is said to, and one that knows a user is never sent a community.
func TestAScanTriesSeveralIdentifiers(t *testing.T) {
	addr := func(n int) string { return simtest.OwnAddress(t, n) }
	port := simtest.FreePort(t, addr(2))
	ops, opsV3 := userOf("ops", "ops-passphrase")
	other, _ := userOf("somebody", "else-passphrase")
	v3 := simtest.Start(t, simulator.Device{Address: addr(2), Port: port, Name: "by-user", Versions: []string{"v2c", "v3"}, Community: "lab", Users: []simulator.User{ops}})
	simtest.Start(t, simulator.Device{Address: addr(3), Port: port, Name: "by-community", Community: "lab"})
	simtest.Start(t, simulator.Device{Address: addr(4), Port: port, Name: "stranger", Versions: []string{"v3"}, Users: []simulator.User{other}})
	simtest.Start(t, simulator.Device{Address: addr(5), Port: port, Name: "both", Versions: []string{"v1", "v2c"}, Community: "lab"})

	creds := []DiscoveryCredential{
		{ID: "", Community: "public", Version: "v2c"},
		{ID: "p-lab", Community: "lab", Version: "v2c"},
		{ID: "p-same", Community: "lab", Version: "v2c"},
		{ID: "p-old", Community: "lab", Version: "v1"},
		{ID: "p-ops", Version: "v3", V3: opsV3},
	}
	start := time.Now()
	found := map[string]DiscoveryResult{}
	for _, r := range NewClient().DiscoverWith(context.Background(), "127.0.0.0/29", creds, port, 1, nil) {
		found[r.IP] = r
	}
	// Two phases of a second each, whatever the number of identifiers.
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("the scan took %v", took)
	}
	for ip, want := range map[string]string{addr(2): "p-ops", addr(3): "p-lab", addr(5): "p-lab"} {
		if r := found[ip]; !r.Reachable || r.Credential != want || r.AnswersV3 {
			t.Errorf("%s: %+v, want it found as %s", ip, r, want)
		}
	}
	if r := found[addr(4)]; r.Reachable || !r.AnswersV3 || r.Error == "" || r.Credential != "p-ops" {
		t.Errorf("the stranger: %+v", r)
	}
	if n := v3.Stats().BadCommunities; n != 0 {
		t.Errorf("a device that knows a user was sent %d communities", n)
	}
}

// Two communities are sent together: a device silent to both costs one timeout.
func TestCommunitiesAreTriedTogether(t *testing.T) {
	// Silent: it reads and never answers.
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	port := silent.LocalAddr().(*net.UDPAddr).Port
	var mu sync.Mutex
	heard := map[string]bool{}
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := silent.ReadFrom(buf)
			if err != nil {
				return
			}
			mu.Lock()
			for _, c := range []string{"alpha", "bravo"} {
				if strings.Contains(string(buf[:n]), c) {
					heard[c] = true
				}
			}
			mu.Unlock()
		}
	}()
	creds := []DiscoveryCredential{{ID: "a", Community: "alpha", Version: "v2c"}, {ID: "b", Community: "bravo", Version: "v2c"}}
	start := time.Now()
	r := NewClient().DiscoverWith(context.Background(), "127.0.0.1", creds, port, 1, nil)
	if took := time.Since(start); took > 1900*time.Millisecond {
		t.Errorf("two communities took %v: they were tried in turn", took)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(r) != 1 || r[0].Reachable || r[0].AnswersV3 || r[0].Error == "" || !heard["alpha"] || !heard["bravo"] {
		t.Errorf("%+v, heard %v", r, heard)
	}
}

// A scan ends with whoever asked for it, and says what it found by then.
func TestAScanEndsWithItsContext(t *testing.T) {
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	got := NewClient().DiscoverWith(ctx, "127.0.0.0/24", []DiscoveryCredential{{Community: "public", Version: "v2c"}},
		silent.LocalAddr().(*net.UDPAddr).Port, 5, nil)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("it took %v to end", took)
	}
	for _, r := range got {
		if r.IP == "" {
			t.Fatalf("an address nobody asked is among the %d results", len(got))
		}
	}
}
