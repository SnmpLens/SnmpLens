package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// startServer is a server on a directory of its own, with nobody in it.
func startServer(t *testing.T) (l *Lifecycle, addr, print string, book *accounts.Book) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a, l := New(Options{MIBs: os.DirFS("../.."), Presets: os.DirFS("../.."), Serves: true})
	l.Start(t.Context(), NoDesktop{})
	t.Cleanup(l.Stop)
	_ = a
	home := filepath.Join(dir, "SnmpLens")
	book = accounts.Open(home)
	cert, print, err := ServerCertificate(home)
	if err != nil {
		t.Fatal(err)
	}
	x, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close() })
	go func() {
		_ = l.ServeTeam(tls.NewListener(x, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}), book, "test")
	}()
	return l, x.Addr().String(), print, book
}

func openWindow(t *testing.T, s ServerAddress) (*App, *Lifecycle, error) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	a, l := New(Options{MIBs: os.DirFS("../.."), Presets: os.DirFS("../.."), Server: &s})
	if err := l.Connect(t.Context(), "test"); err != nil {
		return nil, nil, err
	}
	l.Start(t.Context(), NoDesktop{})
	t.Cleanup(l.Stop)
	return a, l, nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

// Two windows of one server: each sees what the other changes, a device is asked
// with identifiers neither of them is given, and a role goes no further than it
// goes.
func TestAWindowOfAServer(t *testing.T) {
	if testing.Short() {
		t.Skip("starts three applications")
	}
	const secret, write = "not-for-the-window", "nor-this-one"
	dev := simtest.Start(t, simulator.Device{Community: secret, WriteCommunity: write, Location: "Paris / rack 4"})
	target := net.JoinHostPort(dev.Address, strconv.Itoa(dev.Port))
	srv, addr, print, book := startServer(t)
	if err := srv.a.changeSettings(func(d settingsDoc) error {
		sealed, err := srv.a.SettingsSeal([]string{secret})
		if err != nil {
			return err
		}
		if err := d.set(sealed[0], "community"); err != nil {
			return err
		}
		return d.set(target, "targets")
	}); err != nil {
		t.Fatal(err)
	}
	const pass = "correct horse battery"
	for who, role := range map[string]accounts.Role{"alice": accounts.Operator, "bob": accounts.Reader} {
		if err := book.Set(who, role, pass); err != nil {
			t.Fatal(err)
		}
	}
	at := ServerAddress{Address: addr, User: "alice", Password: pass, Fingerprint: print}

	wrong := at
	wrong.Password = "correct horse batterie"
	if _, _, err := openWindow(t, wrong); err == nil || err.Error() != accounts.ErrRefused.Error() {
		t.Errorf("a wrong password: %v", err)
	}
	other := at
	other.Fingerprint = strings.Repeat("0", 64)
	var seen ErrOtherCertificate
	if _, _, err := openWindow(t, other); !errors.As(err, &seen) || seen.Seen != print {
		t.Errorf("another certificate: %v", err)
	}

	aa, alice, err := openWindow(t, at)
	if err != nil {
		t.Fatal(err)
	}
	at.User = "bob"
	ba, bob, err := openWindow(t, at)
	if err != nil {
		t.Fatal(err)
	}

	// The device answers a community only the server knows.
	for who, w := range map[string]*Lifecycle{"alice": alice, "bob": bob} {
		c := w.CheckTarget(context.Background(), target)
		if c.Error != "" || c.Location != "Paris / rack 4" {
			t.Errorf("%s asks %s: %+v", who, target, c)
		}
		ran, err := w.RunOperation(Operation{Kind: OpWalk, OID: "1.3.6.1.2.1.2.2"}, nil)
		if who == "alice" && err != nil || len(ran.Results) != 1 || ran.Results[0].Error != "" || ran.Total < 40 {
			t.Errorf("%s walks: %v %+v", who, err, ran)
		}
	}
	docs, err := aa.StateLoad()
	if err != nil {
		t.Fatal(err)
	}
	said, _ := json.Marshal(docs)
	kept, _ := srv.a.localDocuments()
	if strings.Contains(string(said), secret) || strings.Contains(string(said), settingsPrefix) || !strings.Contains(kept["settings"], settingsPrefix) {
		t.Errorf("a credential came to the window, or left the server: %s", said)
	}

	// What alice changes, bob sees; what bob changes is refused, and taken back.
	if err := alice.ChangeTargets(func(b *TargetBook) error { b.List[0].Label = "core"; return nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bob sees the name alice gave", func() bool { return bob.Targets().List[0].Label == "core" })
	if err := bob.ChangeTargets(func(b *TargetBook) error { b.List[0].Label = "mine"; return nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bob's name is taken back", func() bool { return bob.Targets().List[0].Label == "core" })
	if got := srv.Targets().List[0].Label; got != "core" {
		t.Errorf("the server has %q", got)
	}
	kept, _ = srv.a.localDocuments()
	if !strings.Contains(kept["settings"], settingsPrefix) {
		t.Error("a change made by a window lost the server's community")
	}

	// Nobody has the server ask an address of their own, which would be given
	// the community: not by naming it, nor by a session, nor by adding it.
	thief := simtest.Start(t, simulator.Device{Community: "anything"})
	mine := net.JoinHostPort(thief.Address, strconv.Itoa(thief.Port))
	for who, w := range map[string]*App{"alice": aa, "bob": ba} {
		var got DeviceValues
		err := w.team.client.Call(t.Context(), nil, "DeviceMany", []any{DeviceQuestion{Target: mine}, []string{"1.3.6.1.2.1.1.5.0"}}, &got)
		if err == nil || !strings.Contains(err.Error(), ErrNotListed.Error()) {
			t.Errorf("%s had the server ask %s: %v", who, mine, err)
		}
	}
	if _, err := aa.host.MonitorCreate(engine.SessionDraft{Name: "x", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{mine}, IntervalMs: 1000}); err == nil {
		t.Errorf("a session on %s", mine)
	}
	for what, c := range map[string]docChange{
		"added":     {Targets: []lineChange{{mine, mine}}},
		"disguised": {Targets: []lineChange{{target, mine}}},
		"removed":   {Targets: []lineChange{{Address: target}}},
		"its port":  {Patch: map[string]any{"targetOverrides": map[string]any{target: map[string]any{"port": 5}}}},
		"the port":  {Patch: map[string]any{"port": 5}},
	} {
		var v int
		if err := aa.team.client.Call(t.Context(), nil, "TeamChange", []any{"settings", c}, &v); err == nil {
			t.Errorf("%s: taken from an operator", what)
		}
	}
	if got := srv.Targets().List; len(got) != 1 || got[0].Address != target {
		t.Errorf("the targets are now %v", got)
	}

	// A session alice makes is polled by the server, and bob may read it and
	// not end it.
	id, err := aa.host.MonitorCreate(engine.SessionDraft{Name: "uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{target}, IntervalMs: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if err := aa.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the session has a reading", func() bool {
		pts, err := ba.MonitorLoadSessionData(id, 10)
		return err == nil && len(pts) > 0 && pts[0].Value != nil
	})
	if err := ba.MonitorStop(id); err == nil || !strings.Contains(err.Error(), ErrNotYours.Error()) {
		t.Errorf("a reader stopped a session: %v", err)
	}
	if err := aa.MonitorDeleteSession(id); err == nil {
		t.Error("an operator deleted a session")
	}
}

// Whatever is added to the supervision is refused until somebody says who may.
func TestEveryMethodOfAServerSaysWhoMay(t *testing.T) {
	team := map[string]bool{}
	for _, m := range hostMethods() {
		team[m] = true
		if _, ok := needs[m]; !ok {
			t.Logf("%s is refused to everybody", m)
		}
	}
	for m := range needs {
		if !team[m] && m != changesWhoIsAsked {
			t.Errorf("%s is allowed and does not exist", m)
		}
	}
}

func hostMethods() []string {
	var out []string
	for _, v := range []reflect.Type{reflect.TypeOf((*remote.Host)(nil)).Elem(), reflect.TypeOf(&Team{})} {
		for i := range v.NumMethod() {
			out = append(out, v.Method(i).Name)
		}
	}
	return out
}
