package app

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/network"
)

// testsReader is an agent's process beside settings with two targets on one machine and one
// apart, the tests allowed on what is listed.
func testsReader(t *testing.T, places ...string) *AgentReader {
	t.Helper()
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{
		"targets":    "10.0.0.1 # core\n10.0.0.1:1161 # core agent\n10.0.0.2 # edge\nswitch-07.corp.example # floor 2\n[2001:db8::7]:1161 # six\n10.0.0.9 # not granted",
		"references": map[string]any{"time": "ntp1.example, 192.0.2.123", "dns": "192.0.2.53"},
	})
	if err := a.grantAgent([]string{"10.0.0.1", "10.0.0.1:1161", "10.0.0.2", "switch-07.corp.example", "[2001:db8::7]:1161"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Change(a.dataDir, func(acc *agent.Access) { acc.Enabled, acc.Tests, acc.Places = true, true, places }); err != nil {
		t.Fatal(err)
	}
	return NewAgentReaders(a.dataDir).Now()
}

func TestWhereATestOfAnAgentGoes(t *testing.T) {
	r := testsReader(t, "192.0.2.64/28", "zürich.example")
	for text, want := range map[string]tested{
		"10.0.0.2":                          {Host: "10.0.0.2", Device: "10.0.0.2"},
		"EDGE":                              {Host: "10.0.0.2", Device: "10.0.0.2"},
		"core":                              {Host: "10.0.0.1", Device: "10.0.0.1"},
		"10.0.0.1:1161":                     {Host: "10.0.0.1", Device: "10.0.0.1:1161"},
		"10.0.0.1:443":                      {Host: "10.0.0.1", Port: 443}, // two agents are there: neither is meant
		"10.0.0.2:22":                       {Host: "10.0.0.2", Port: 22, Device: "10.0.0.2"},
		"floor 2":                           {Host: "switch-07.corp.example", Device: "switch-07.corp.example"},
		"Switch-07.Corp.Example.":           {Host: "switch-07.corp.example", Device: "switch-07.corp.example"},
		"six":                               {Host: "2001:db8::7", Device: "[2001:db8::7]:1161"},
		"[2001:db8:0::0007]:443":            {Host: "2001:db8::7", Port: 443, Device: "[2001:db8::7]:1161"},
		"ntp1.example":                      {Host: "ntp1.example"},
		"192.0.2.123":                       {Host: "192.0.2.123"},
		"192.0.2.53":                        {Host: "192.0.2.53"},
		"192.0.2.79":                        {Host: "192.0.2.79"},
		"::ffff:192.0.2.79":                 {Host: "192.0.2.79"},
		"https://www.Z\u00dcRICH.example/x": {Host: "www.xn--zrich-kva.example"},
	} {
		if got, err := r.testOf(text); err != nil || got != want {
			t.Errorf("%q goes to %+v, %v, want %+v", text, got, err, want)
		}
	}
	for _, text := range []string{"10.0.0.9", "not granted", "192.0.2.80", "zurich.example", "corp.example", "below.switch-07.corp.example", "ntp2.example", "2001:db8::8", "3221226063", "", "10.0.0.1 -x"} {
		if got, err := r.testOf(text); !errors.Is(err, ErrOutside) || !strings.Contains(err.Error(), "192.0.2.64/28") {
			t.Errorf("%q goes to %+v, %v", text, got, err)
		}
	}
}

// The person named a machine: where it is, the DNS says.
func TestAListedNameLeadsAnywhere(t *testing.T) {
	r := testsReader(t, "localhost")
	server := httptest.NewServer(nil)
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	o := network.PingOptions{Count: 1, Port: port}
	host, replies, all, err := r.Ping(t.Context(), "LOCALHOST", o)
	if err != nil || host != "localhost" || len(replies) != 1 || all.Received != 1 {
		t.Errorf("%q, %+v, %+v, %v", host, replies, all, err)
	}
	if _, _, _, err := r.Ping(t.Context(), "127.0.0.1", o); !errors.Is(err, ErrOutside) {
		t.Errorf("its address, which is not listed: %v", err)
	}
}

// A test goes on without the question that began it, and ends as soon as it is not allowed.
func TestATestEndsWhenItIsSwitchedOff(t *testing.T) {
	r := testsReader(t)
	began, ended := make(chan struct{}), make(chan struct{})
	test := func(ctx context.Context) (int, error) {
		close(began)
		<-ctx.Done()
		close(ended)
		return 7, nil
	}
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := tried(short, r, "k", true, test); !errors.Is(err, ErrStillScanning) {
		t.Fatalf("%v", err)
	}
	<-began
	if _, err := agent.Change(r.Dir(), func(a *agent.Access) { a.Tests = false }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(30 * time.Second):
		t.Fatal("it goes on while it is not allowed")
	}
	// Whoever asks again is refused before anything, and what was under way gives nothing.
	if _, err := r.testOf("core"); !errors.Is(err, ErrTestsOff) {
		t.Errorf("%v", err)
	}
	under := r.each.byKey["k"]
	if <-under.done; !errors.Is(under.err, ErrTestsOff) {
		t.Errorf("%v", under.err)
	}
}

// A reading that ended after its question is given to the next, however late it comes.
func TestAReadingNobodyWasGivenIsGivenNext(t *testing.T) {
	var all agentScans
	made := 0
	read := func(context.Context) (int, error) { made++; time.Sleep(100 * time.Millisecond); return made, nil }
	short, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, _, err := scanned(short, &all, "k", true, read); !errors.Is(err, ErrStillScanning) {
		t.Fatal(err)
	}
	<-all.byKey["k"].done
	late := func() { all.byKey["k"].at = time.Now().Add(-scanFresh - time.Second) }
	late()
	if n, _, err := scanned(t.Context(), &all, "k", true, read); n != 1 || err != nil {
		t.Errorf("read again: %d, %v", n, err)
	}
	late()
	if n, _, err := scanned(t.Context(), &all, "k", true, read); n != 2 || err != nil {
		t.Errorf("an old one given twice: %d, %v", n, err)
	}
}
