package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/testport"
)

// What somebody who has an account can ask that no window asks, each found by a review
// that looked for a way to know, to break or to keep more than the account allows.

// nested is a value of n lists one in another.
func nested(n int) json.RawMessage {
	return json.RawMessage(strings.Repeat("[", n) + strings.Repeat("]", n))
}

// Nothing anybody writes keeps the others from reading what is shared.
func TestNothingWrittenSpoilsWhatIsShared(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"olga": {Role: operator}, "bob": {Role: reader}})
	r.targets("public", "10.0.0.1")
	olga, bob := r.come("olga"), r.come("bob")
	steps := func(n int) []team.Step { return slices.Repeat([]team.Step{{Field: "a"}}, n) }
	for what, e := range map[string]team.Edit{
		"a way that does not end":   {Path: steps(10_050), Value: json.RawMessage("1")},
		"a value that does not end": {Path: steps(1), Value: nested(9_994)},
	} {
		if err := olga.ask("TeamChange", []any{"snmplens_native_maps", []team.Edit{e}}, new(int)); err == nil {
			t.Errorf("%s is written", what)
		} else if len(err.Error()) > 300 {
			t.Errorf("%s: refused in %d characters", what, len(err.Error()))
		}
	}
	if err := olga.ask("SaveHistoryEntry", []any{map[string]any{"id": "x", "operation": "GET", "of": nested(9_997)}}); err == nil {
		t.Error("an entry that does not end is kept")
	}
	if err := olga.ask("TeamChange", []any{"snmplens_native_maps", []team.Edit{{Path: steps(3), Value: json.RawMessage(`{"b":[1]}`)}}}, new(int)); err != nil {
		t.Errorf("an ordinary one: %v", err)
	}
	var docs team.Documents
	if err := bob.ask("TeamDocuments", nil, &docs); err != nil || !strings.Contains(docs.Docs["snmplens_native_maps"], `{"a":{"a":{"a":{"b":[1]}}}}`) {
		t.Errorf("the others read %v, %v", docs.Docs, err)
	}
	if err := bob.ask("RecentHistory", []any{5}, new([]json.RawMessage)); err != nil {
		t.Errorf("the others read the history: %v", err)
	}
}

// A device of a map that is taken off the list holds nothing up.
func TestAServerStopsOnceADeviceOfAMapIsGone(t *testing.T) {
	a, b := simtest.Start(t, simulator.Device{}), simtest.Start(t, simulator.Device{})
	r := serve(t, map[string]accounts.Rights{"bob": {Role: reader}})
	r.targets("public", a.Target()+"\n"+b.Target())
	bob := r.come("bob")
	if err := bob.ask("TeamMap", []any{app.MapRound{Devices: []string{a.Target(), b.Target()}, Links: true}}, new(app.MapReading)); err != nil {
		t.Fatal(err)
	}
	if err := r.life.ChangeTargets(func(k *app.TargetBook) error { k.Remove(b.Target()); return nil }); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { r.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(30 * time.Second):
		t.Fatal("it does not stop")
	}
}

// telling serves what an agent says of whom it answers to.
func telling(t *testing.T, secret string) string {
	t.Helper()
	at := testport.Closed(t, "udp")
	text := func(oid, v string) simulator.Object {
		return simulator.Object{OID: oid, Type: gosnmp.OctetString, Value: simulator.Const([]byte(v))}
	}
	a, err := simulator.NewAgent(simulator.Config{Listen: at, Versions: []string{"v2c"}, Community: secret, Objects: []simulator.Object{
		text("1.3.6.1.2.1.1.1.0", "a device"), text("1.3.6.1.2.1.1.5.0", "its name"),
		text("1.3.6.1.6.3.12.1.2.1.9.97", secret), text("1.3.6.1.6.3.16.1.2.1.3.2.97", secret), text("1.3.6.1.6.3.18.1.1.1.2.1.97", secret),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	return at
}

// A device may say which communities it answers to. The server keeps them from whoever may
// not choose them, however they are asked for.
func TestADeviceDoesNotTellItsCommunities(t *testing.T) {
	const secret = "s3cr3t-community"
	at := telling(t, secret)
	r := serve(t, map[string]accounts.Rights{"bob": {Role: reader}, "carol": {Role: admin}})
	r.targets(secret, at)
	of := func(oid string) team.DeviceQuestion { return team.DeviceQuestion{Target: at, OID: oid} }
	const community = "18.1.1.1.2"
	type question struct {
		what, method string
		params       []any
	}
	var all []question
	for _, c := range []string{"1.3.6.1.6.3." + community, "1.3.6.1.6.3", "1.3.6.1.6", "1.3.6.1.6.3.12.1.2.1.9", "1.3.6.1.6.3.16.1.2.1.3",
		"1.3.6.1.6.3.0" + community, "..1.3.6.1.6.3." + community, "1.3.6.1.6.3.." + community, ".1.3.6.1.6.3.+" + community, " 1.3.6.1.6.3." + community} {
		all = append(all,
			question{"the rows of " + c, "DeviceRows", []any{of(""), []string{c}, "", 100}},
			question{"a page of " + c, "DevicePage", []any{of(c), "", 100}},
			question{"what follows " + c, "DeviceNext", []any{of(""), []string{c, c + ".1"}}},
			question{"all of " + c, "DeviceRecord", []any{of(""), []string{c}}},
			question{"a GET of " + c, "DeviceMany", []any{of(""), []string{c + ".1.97", "1.3.6.1.2.1.1.5.0"}}})
		for _, kind := range []string{team.Get, team.GetNext, team.GetBulk, team.Walk} {
			all = append(all, question{kind + " of " + c + ".1.97", "DeviceAsk", []any{of(c + ".1.97"), team.DeviceOp{Kind: kind, MaxRepetitions: 20}}},
				question{kind + " of " + c, "DeviceAsk", []any{of(c), team.DeviceOp{Kind: kind, MaxRepetitions: 20}}})
		}
	}
	all = append(all, question{"a GETBULK from what comes before", "DeviceAsk", []any{of("1.3.6.1.2.1.1.5.0"), team.DeviceOp{Kind: team.GetBulk, MaxRepetitions: 20}}},
		question{"what follows what comes before", "DeviceNext", []any{of(""), []string{"1.3.6.1.2.1.1.5.0"}}})
	bob, carol := r.come("bob"), r.come("carol")
	told := func(c *caller, q question) string {
		var out json.RawMessage
		var parts strings.Builder
		if err := c.Call(t.Context(), func(raw json.RawMessage) { parts.Write(raw) }, q.method, q.params, &out); err != nil {
			return err.Error()
		}
		return parts.String() + string(out)
	}
	for _, q := range all {
		if said := told(bob, q); strings.Contains(said, secret) {
			t.Errorf("%s: %s", q.what, said)
		}
	}
	if said := told(carol, all[0]); !strings.Contains(said, secret) {
		t.Errorf("whoever chooses them is not told either: %s", said)
	}
	// What is beside it is still given, each in its place.
	var values team.DeviceValues
	if err := bob.ask("DeviceMany", []any{of(""), []string{"1.3.6.1.6.3." + community + ".1.97", "1.3.6.1.2.1.1.5.0"}}, &values); err != nil ||
		values.Results["1.3.6.1.2.1.1.5.0"].Result().Value != "its name" || len(values.Errors) != 1 {
		t.Errorf("a GET of two: %+v, %v", values, err)
	}
	var next []*snmp.Wire
	if err := bob.ask("DeviceNext", []any{of(""), []string{"1.3.6.1.6.3.11", "1.3.6.1.2.1.1.1"}}, &next); err != nil ||
		len(next) != 2 || next[0] != nil || next[1].Result().Value != "a device" {
		t.Errorf("what follows two: %+v, %v", next, err)
	}
}

// A GETBULK goes through a server, and a page is never as long as somebody likes.
func TestEveryKindOfQuestionGoesThrough(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Name: "sim"})
	r := serve(t, map[string]accounts.Rights{"bob": {Role: reader}})
	r.targets("public", d.Target())
	bob := r.come("bob")
	q := team.DeviceQuestion{Target: d.Target(), OID: "1.3.6.1.2.1.1"}
	for kind, want := range map[string]int{team.GetBulk: 5, team.GetNext: 0} {
		var a team.DeviceAnswer
		if err := bob.ask("DeviceAsk", []any{q, team.DeviceOp{Kind: kind, MaxRepetitions: 5}}, &a); err != nil || a.Error != "" || a.Result == nil {
			t.Errorf("%s: %+v, %v", kind, a, err)
		} else if list, _ := a.Result.Result().Value.([]*snmp.Result); len(list) != want {
			t.Errorf("%s gives %d objects", kind, len(list))
		}
	}
	for _, limit := range []int{-1, 0, 1} {
		var page, rows team.DevicePart
		err := bob.ask("DevicePage", []any{q, "", limit}, &page)
		also := bob.ask("DeviceRows", []any{q, []string{"1.3.6.1.2.1.1"}, "", limit}, &rows)
		if err != nil || also != nil || len(page.List) != 1 || len(rows.Rows) != 1 || !page.More {
			t.Errorf("a page of %d: %d objects and %d rows, %v, %v", limit, len(page.List), len(rows.Rows), err, also)
		}
	}
	for what, params := range map[string][]any{
		"DeviceMany": {q, slices.Repeat([]string{"1.3.6.1.2.1.1.1.0"}, 10_001)},
		"DeviceNext": {q, slices.Repeat([]string{"1.3.6.1.2.1.1.1.0"}, 10_001)},
		"DeviceRows": {q, slices.Repeat([]string{"1.3.6.1.2.1.1.1"}, 201), "", 10},
	} {
		if err := bob.ask(what, params); err == nil {
			t.Errorf("%s of as many as somebody likes", what)
		}
	}
}

// A device that is no longer one of the server's is not asked any more, whatever was
// asking it: it may be somebody else's by then, who would be sent the community.
func TestADeviceOffTheListIsAskedNothing(t *testing.T) {
	a, b := simtest.Start(t, simulator.Device{Name: "a"}), simtest.Start(t, simulator.Device{Name: "b"})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}})
	r.targets("public", a.Target()+"\n"+b.Target())
	alice := r.come("alice")
	session := func(of ...string) (id string) {
		t.Helper()
		if err := alice.ask("MonitorCreate", []any{engine.SessionDraft{Name: strings.Join(of, "+"), OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: of, IntervalMs: 1000}}, &id); err != nil {
			t.Fatal(err)
		}
		if err := alice.ask("MonitorStart", []any{id}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	both, one := session(a.Target(), b.Target()), session(b.Target())
	read := func(id, target string) (n int) {
		alice.mu.Lock()
		defer alice.mu.Unlock()
		for _, s := range alice.heard {
			if strings.HasPrefix(s, "monitor:samples") && strings.Contains(s, id) && strings.Contains(s, `"`+target+`"`) {
				n++
			}
		}
		return n
	}
	eventually(t, "both are read", func() bool {
		return read(both, a.Target()) > 0 && read(both, b.Target()) > 0 && read(one, b.Target()) > 0
	})
	if err := r.life.ChangeTargets(func(k *app.TargetBook) error { k.Remove(b.Target()); return nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the one that has nothing left is stopped, and says so", func() bool {
		var running []string
		return alice.ask("MonitorRunning", nil, &running) == nil && slices.Equal(running, []string{both}) && alice.hears("none of its devices is a target any more")
	})
	time.Sleep(200 * time.Millisecond) // a round that was under way
	was, still := read(both, b.Target())+read(one, b.Target()), read(both, a.Target())
	eventually(t, "the other goes on", func() bool { return read(both, a.Target()) > still+1 })
	if is := read(both, b.Target()) + read(one, b.Target()); is != was {
		t.Errorf("it was read %d times more", is-was)
	}
	if err := alice.ask("MonitorStart", []any{one}); !team.NotListed.Is(err) {
		t.Errorf("started again: %v", err)
	}
	if err := alice.ask("MonitorStart", []any{both}); err != nil {
		t.Errorf("the one that has one left is started again: %v", err)
	}
	r.targets("public", a.Target()+"\n"+b.Target())
	if err := alice.ask("MonitorStart", []any{one}); err != nil {
		t.Errorf("on the list again: %v", err)
	}
}

// Whom the devices are asked as is not said to whoever may not choose it, by anything
// that gives a session.
func TestNobodyIsToldWhomADeviceIsAskedAs(t *testing.T) {
	const user, context = "ops-secret-user", "a-secret-context"
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "carol": {Role: admin}})
	r.targets("public", "127.0.0.1:9")
	was, err := r.life.SnmpIdentifiers()
	if err != nil {
		t.Fatal(err)
	}
	ids := was
	ids.V3.User, ids.V3.SecLevel, ids.V3.AuthProto, ids.V3.AuthPass, ids.V3.ContextName = user, "AuthNoPriv", "SHA", "a passphrase", context
	if _, err := r.life.SaveSnmpIdentifiers(was, ids); err != nil {
		t.Fatal(err)
	}
	if err := r.life.SetSnmpVersion("v3"); err != nil {
		t.Fatal(err)
	}
	board := engine.Board{Name: "x", IntervalMs: 60_000, Widgets: []preset.Widget{{Kind: "value", Title: "Up", OIDs: []string{"1.3.6.1.2.1.1.3.0"}}}}
	draft, err := board.Draft()
	if err != nil {
		t.Fatal(err)
	}
	draft.Targets, draft.SnmpVersion = []string{"127.0.0.1:9"}, "v3"
	for name, told := range map[string]bool{"alice": false, "carol": true} {
		c := r.come(name)
		var made, saved storage.Session
		var list []storage.Session
		if err := c.ask("MonitorCreatePresetSession", []any{draft}, &made); err != nil {
			t.Fatal(err)
		}
		if err := c.ask("MonitorSetBoard", []any{made.ID, board}, &saved); err != nil {
			t.Fatal(err)
		}
		if err := c.ask("MonitorLoadSessions", nil, &list); err != nil {
			t.Fatal(err)
		}
		for what, v := range map[string]any{"making one": made, "saving its dashboard": saved, "the list": list} {
			raw, _ := json.Marshal(v)
			if got := strings.Contains(string(raw), user) && strings.Contains(string(raw), context); got != told || !told && strings.Contains(string(raw), "secret") {
				t.Errorf("%s, by %s: %s", what, name, raw)
			}
		}
	}
}

// A window from before the states a limit may name leaves them out of what it sends back:
// saved, they would be watched no more, and nothing would say so.
func TestAWindowFromBeforeUndoesNoLimit(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}})
	r.targets("public", "127.0.0.1:9")
	port := preset.Widget{Kind: "status", Title: "Port", OIDs: []string{"1.3.6.1.2.1.2.2.1.8.1"}, Labels: map[string]string{"1": "up", "2": "down"}}
	board := engine.Board{Name: "x", IntervalMs: 60_000, Widgets: []preset.Widget{port}}
	c := r.come("alice")
	saved := func(b engine.Board) (s storage.Session, err error) {
		draft, err := b.Draft()
		if err != nil {
			t.Fatal(err)
		}
		draft.Targets, draft.SnmpVersion = []string{"127.0.0.1:9"}, "v2c"
		if err := c.ask("MonitorCreatePresetSession", []any{draft}, &s); err != nil {
			t.Fatal(err)
		}
		b.Name = "renamed"
		var is storage.Session
		if err := c.ask("MonitorSetBoard", []any{s.ID, board}, &is); err != nil {
			return s, err
		}
		return is, nil
	}
	if _, err := saved(board); err != nil {
		t.Errorf("one it knows all of: %v", err)
	}
	port.Threshold = &preset.Threshold{Is: []string{"2"}}
	watched := engine.Board{Name: "x", IntervalMs: 60_000, Widgets: []preset.Widget{port}}
	s, err := saved(watched)
	if !team.Later.Is(err) {
		t.Fatalf("one it does not: %v", err)
	}
	watched.Format = preset.FormatVersion
	if err := c.ask("MonitorSetBoard", []any{s.ID, watched}, &s); err != nil || len(s.Thresholds["1.3.6.1.2.1.2.2.1.8.1"].Is) != 1 {
		t.Errorf("a window of today: %v, %+v", err, s.Thresholds)
	}
}

// Where the notifications go is said to nobody who may not choose it, when one cannot be
// delivered either: for Slack, Teams and Discord the address is the password.
func TestADeliveryThatFailsDoesNotSayWhereItWent(t *testing.T) {
	const secret = "T0AAAA/B0BBBB/hookSecretHookSecret"
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		http.Error(w, "Cannot POST "+q.URL.Path, http.StatusNotFound)
	}))
	defer hook.Close()
	r := serve(t, map[string]accounts.Rights{"bob": {Role: reader}, "carol": {Role: admin}})
	r.targets("public", "127.0.0.1:9")
	carol, bob := r.come("carol"), r.come("bob")
	sink := notify.SinkConfig{Name: "chat", Kind: notify.SinkWebhook, Enabled: true, Webhook: notify.WebhookConfig{URL: hook.URL + "/services/" + secret}}
	if err := carol.ask("TeamChangeSink", []any{"", changed(t, notify.SinkConfig{}, sink), ""}, &sink); err != nil {
		t.Fatal(err)
	}
	if err := carol.ask("TeamChangeRoute", []any{"", changed(t, notify.Route{}, notify.Route{Name: "all", Enabled: true, SinkIDs: []string{sink.ID}})}, new(notify.Route)); err != nil {
		t.Fatal(err)
	}
	// Something to tell: a session that is stopped.
	var id string
	if err := carol.ask("MonitorCreate", []any{engine.SessionDraft{Name: "s", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{"127.0.0.1:9"}, IntervalMs: 60_000}}, &id); err != nil {
		t.Fatal(err)
	}
	if err := carol.ask("MonitorStart", []any{id}); err != nil {
		t.Fatal(err)
	}
	if err := r.life.ChangeTargets(func(b *app.TargetBook) error { b.List = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is given up", func() bool { return bob.hears("given up") })
	var page events.Page
	if err := bob.ask("EventsQuery", []any{events.Filter{Limit: 50}}, &page); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(page)
	if !strings.Contains(string(raw), "404") {
		t.Errorf("why is not said: %s", raw)
	}
	if strings.Contains(string(raw), "hookSecret") || bob.hears("hookSecret") {
		t.Errorf("a reader is told where it goes: %s", raw)
	}
}

// What a group holds says what those who are held to it see: an administrator's to
// change, whatever it is called.
func TestWhatSomebodySeesIsAnAdministratorsToChange(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"carol": {Role: admin}, "olga": {Role: operator},
		"eve": {Role: reader, Groups: []string{"users"}}, "otto": {Role: operator, Groups: []string{"users", "lyon"}}})
	r.targets("public", "10.0.0.1 # hers\n10.0.0.2 # somebody else's\n10.0.0.3 # of lyon\n10.0.0.4")
	if err := r.life.ChangeTargets(func(b *app.TargetBook) error {
		b.Groups = append(b.Groups, app.TargetGroup{ID: "users", Name: "Users' switches"}, app.TargetGroup{ID: "lyon", Name: "Lyon"}, app.TargetGroup{ID: "paris", Name: "Paris"})
		b.Assignments = map[string]string{"10.0.0.1": "users", "10.0.0.3": "lyon"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	carol, olga, otto, eve := r.come("carol"), r.come("olga"), r.come("otto"), r.come("eve")
	move := func(c *caller, address, group string) error {
		e := team.Edit{Path: []team.Step{{Field: "targetGroupAssignments"}, {Field: address}}}
		if group != "" {
			e.Value, _ = json.Marshal(group)
		}
		return c.ask("TeamChange", []any{"settings", []team.Edit{e}}, new(int))
	}
	for _, c := range []struct {
		who            *caller
		address, group string
		refused        bool
	}{
		{olga, "10.0.0.2", "users", true},
		{olga, "10.0.0.1", "", true},
		{olga, "10.0.0.2", "paris", false},
		{otto, "10.0.0.3", "users", true},
		{carol, "10.0.0.3", "users", false},
		{carol, "10.0.0.3", "lyon", false},
	} {
		if err := move(c.who, c.address, c.group); (err != nil) != c.refused || c.refused && !team.HeldGroup.Is(err) {
			t.Errorf("%s in %q, by %s: %v", c.address, c.group, c.who.Person.Name, err)
		}
	}
	// Taking the group itself away gives what is in it to the one there always is.
	if err := olga.ask("TeamChange", []any{"settings", []team.Edit{
		{Path: []team.Step{{Field: "targetGroups"}, {Element: "users"}}},
		{Path: []team.Step{{Field: "targetGroupAssignments"}, {Field: "10.0.0.1"}}},
	}}, new(int)); !team.HeldGroup.Is(err) {
		t.Errorf("the group taken away: %v", err)
	}
	// Whoever is held to a group called "users" is told what they see, and not what an
	// administrator does.
	for i := range 10 {
		if err := r.life.ChangeTargets(func(b *app.TargetBook) error {
			b.List[1].Label, b.List[0].Label = fmt.Sprint("not hers ", i), fmt.Sprint("hers now ", i)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "she is told of hers", func() bool { return eve.hears("hers now 9") })
	if eve.hears("not hers") {
		t.Error("she is told of somebody else's")
	}
}

// What is wrong with the accounts is not said to somebody who has not come in, and another
// program at the server's port is not the server.
func TestWhatTheDoorSays(t *testing.T) {
	if err := refusalOf(errors.New("/var/lib/snmplens-server/accounts.json: no such file")); !team.Broken.Is(err) || strings.Contains(err.Error(), "/var") {
		t.Errorf("said to whoever asks: %v", err)
	}
	one, other := serve(t, map[string]accounts.Rights{"carol": {Role: admin}}), serve(t, map[string]accounts.Rights{"carol": {Role: admin}})
	if at, _, err := one.place.Answers(t.Context()); at != one.Addr().String() || err != nil {
		t.Errorf("the server itself: %s, %v", at, err)
	}
	if err := os.WriteFile(filepath.Join(one.place.Dir, ListenFile), []byte(other.Addr().String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := one.place.Answers(t.Context()); err == nil {
		t.Error("another one passes for it")
	}
	if _, _, err := (Place{Dir: t.TempDir()}).Answers(t.Context()); err == nil {
		t.Error("a directory no server has started in has one")
	}
}

// Nobody holds the door open by changing their own password for ever.
func TestChangingAPasswordHoldsNothingOpen(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"mallory": {Role: admin}, "carol": {Role: admin}})
	change := func(what string, do func() error) {
		mallory := r.come("mallory")
		for _, v := range r.here() {
			v.mu.Lock()
			v.changing = true
			v.mu.Unlock()
		}
		if err := mallory.ask("Accounts", nil, new([]accounts.Account)); err != nil {
			t.Fatalf("while they change it: %v", err)
		}
		if err := do(); err != nil {
			t.Fatal(err)
		}
		if err := mallory.ask("Accounts", nil, new([]accounts.Account)); err == nil {
			t.Errorf("%s, and still answered", what)
		}
		eventually(t, "they are out", func() bool { return len(r.here()) == 0 })
	}
	rights := func(may accounts.Rights) func() error {
		return func() error { return r.Server.book.SetRights("mallory", may) }
	}
	change("no administrator any more", rights(accounts.Rights{Role: reader}))
	if err := r.Server.book.SetRights("mallory", accounts.Rights{Role: admin}); err != nil {
		t.Fatal(err)
	}
	change("switched off", rights(accounts.Rights{Role: admin, Disabled: true}))
	if err := r.Server.book.SetRights("mallory", accounts.Rights{Role: admin}); err != nil {
		t.Fatal(err)
	}
	change("deleted", func() error { return r.Server.book.Remove("mallory") })

	carol := r.come("carol")
	if err := carol.ask("OwnPassword", []any{"not the one", "short"}, new(team.Welcome)); err == nil || team.Refused.Is(err) {
		t.Errorf("a password too short is looked up all the same: %v", err)
	}
}

// Those who guess passwords, from as many places as they like, keep out nobody who comes
// from where they came from before, by their token or their password.
func TestStrangersKeepNobodyOut(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}})
	alice := r.come("alice")
	by := r.at("alice")
	by.User, by.Password, by.Token = "", "", alice.Token
	var crowded atomic.Bool
	var all sync.WaitGroup
	ctx, cancel := context.WithCancel(t.Context())
	for i := range 40 {
		all.Go(func() {
			for ctx.Err() == nil {
				_, err := r.enter(json.RawMessage(fmt.Sprintf(`{"team":%d,"version":"v2.0.0","user":"n%d","password":"not the one"}`, team.Number, i)), fmt.Sprint("place ", i, time.Now()), nil)
				if errors.Is(err, team.Crowded) {
					crowded.Store(true)
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
	eventually(t, "too many of them", crowded.Load)
	for what, s := range map[string]team.Server{"token": by, "password": r.at("alice")} {
		for range 3 {
			c, _, err := s.Come(t.Context(), "v2.0.0", nil, nil)
			if err != nil {
				t.Errorf("by her %s: %v", what, err)
				continue
			}
			c.Close()
		}
	}
	cancel()
	all.Wait()
}

// An account is not all it takes to have the server hold as many windows as one likes.
func TestAPersonHasSoManyWindows(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader}})
	bob, first := r.come("bob"), r.come("alice")
	by := r.at("alice")
	by.User, by.Password, by.Token = "", "", first.Token
	var last *remote.Client
	for range maxWindows {
		c, _, err := by.Come(t.Context(), "v2.0.0", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		last = c
	}
	select {
	case <-first.Done():
	case <-time.After(30 * time.Second):
		t.Error("the oldest stays")
	}
	for _, c := range []*remote.Client{bob.Client, last} {
		if err := c.Call(t.Context(), nil, "TeamFiles", []any{0}, new(any)); err != nil {
			t.Errorf("another: %v", err)
		}
	}
}

// Being refused costs nothing, neither what was sent being read nor the record.
func TestWhatIsRefusedCostsNothing(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"bob": {Role: reader}})
	bob := r.come("bob")
	for _, name := range []string{"small", strings.Repeat("large", aboutRefused)} {
		if err := bob.ask("TeamChangeMibs", []any{[]map[string]any{{"name": name, "body": "eA=="}}}, new(any)); !errors.Is(err, team.NotYours) {
			t.Errorf("%.10s: %v", name, err)
		}
	}
	for range refusedTold {
		_ = bob.ask("TeamChangeMibs", []any{[]map[string]any{{"name": "small"}}}, new(any))
	}
	list := written(t, r.record, func(d Done) bool { return d.What == "mib.change" })
	if len(list) != refusedTold {
		t.Errorf("%d are written down", len(list))
	}
	if n := len(list); n < 2 || list[n-1].About != "small" || list[n-2].About != "" || list[0].Code != "notYours" {
		t.Errorf("it is said that %+v", list)
	}
}

// The name of a credential stands for it where it is, and in places of its kind: a passphrase
// given as a community would leave the server in clear, to whoever has their own computer asked.
func TestANameOfACredentialIsOfOneKind(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"carol": {Role: admin}})
	r.targets("public", "127.0.0.1:9")
	was, err := r.life.SnmpIdentifiers()
	if err != nil {
		t.Fatal(err)
	}
	is := was
	v3 := app.V3Block{User: "ops", SecLevel: "AuthPriv", AuthProto: "SHA", AuthPass: "the-auth-passphrase", PrivProto: "AES", PrivPass: "the-priv-passphrase"}
	is.Community = "a-community"
	is.Profiles = []app.CredentialProfile{{Name: "core", Version: "v3", V3: v3}}
	if _, err := r.life.SaveSnmpIdentifiers(was, is); err != nil {
		t.Fatal(err)
	}
	if is, err = r.life.SnmpIdentifiers(); err != nil {
		t.Fatal(err)
	}
	carol := r.come("carol")
	var shown app.SnmpIdentifiers
	var docs team.Documents
	if err := carol.ask("TeamDocuments", nil, &docs); err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Community          string
		CredentialProfiles []struct {
			ID string
			V3 app.V3Block
		}
	}
	if err := json.Unmarshal([]byte(docs.Docs["settings"]), &settings); err != nil || len(settings.CredentialProfiles) != 1 {
		t.Fatal(err, docs.Docs["settings"])
	}
	named := settings.CredentialProfiles[0]
	for _, name := range []string{settings.Community, named.V3.AuthPass, named.V3.PrivPass} {
		if !app.KeptByServer(name) {
			t.Fatalf("what is shown is %q", name)
		}
	}
	shown = is
	shown.Community, shown.Profiles = settings.Community, []app.CredentialProfile{is.Profiles[0]}
	shown.Profiles[0].V3.AuthPass, shown.Profiles[0].V3.PrivPass = named.V3.AuthPass, named.V3.PrivPass

	as := func(community, auth, priv string) (id app.TestedIdentifiers) {
		id = app.TestedIdentifiers{Target: "127.0.0.1:9", Version: "v2c", Community: community, V3: v3}
		id.V3.AuthPass, id.V3.PrivPass = auth, priv
		return id
	}
	var answer team.DeviceAnswer
	if err := carol.ask("TeamTest", []any{as(settings.Community, named.V3.AuthPass, named.V3.PrivPass)}, &answer); err != nil {
		t.Errorf("each in its place: %v", err)
	}
	value := func(v string) json.RawMessage { raw, _ := json.Marshal(v); return raw }
	field := func(names ...string) (path []team.Step) {
		for _, n := range names {
			path = append(path, team.Step{Field: n})
		}
		return path
	}
	for what, id := range map[string]app.TestedIdentifiers{
		"a passphrase as a community": as(named.V3.AuthPass, "", ""), "the other one": as(named.V3.PrivPass, "", ""),
		"a passphrase as the other": as("", named.V3.PrivPass, ""), "a community as a passphrase": as("", "", settings.Community),
	} {
		if err := carol.ask("TeamTest", []any{id}, &answer); err == nil {
			t.Errorf("%s: a test is sent", what)
		}
		given := app.CredentialProfile{Name: "x", Version: "v2c", Community: id.Community, V3: id.V3}
		if err := carol.ask("TeamSaveAsProfile", []any{"127.0.0.1:9", given, app.TargetOverride{}}, new(app.SnmpSaved)); err == nil {
			t.Errorf("%s: saved as a profile", what)
		}
	}
	other := shown
	other.Community = named.V3.AuthPass
	if err := carol.ask("TeamChangeIdentifiers", []any{changed(t, shown, other)}, new(app.SnmpSaved)); err == nil {
		t.Error("a passphrase is the default community")
	}
	own := app.TargetOverride{Community: &named.V3.PrivPass}
	if err := carol.ask("TeamChangeOverride", []any{"127.0.0.1:9", changed(t, app.TargetOverride{}, own)}, nil); err == nil {
		t.Error("a passphrase is the community of a target")
	}
	var at int
	profile := func(id any, community string) json.RawMessage {
		raw, _ := json.Marshal([]any{map[string]any{"id": id, "name": "x", "version": "v2c", "community": community}})
		return raw
	}
	for what, e := range map[string]team.Edit{
		"a passphrase as the default community": {Path: field("community"), Value: value(named.V3.AuthPass)},
		"a passphrase as the other":             {Path: field("v3", "privPass"), Value: value(named.V3.AuthPass)},
		"one in clear":                          {Path: field("community"), Value: value("clear")},
		"one in clear in a profile with no ID":  {Path: field("credentialProfiles"), Value: profile(7, "clear")},
		"a passphrase in such a profile":        {Path: field("credentialProfiles"), Value: profile(nil, named.V3.AuthPass)},
	} {
		if err := carol.ask("TeamChange", []any{"settings", []team.Edit{e}}, &at); err == nil {
			t.Errorf("%s is written", what)
		}
	}
	if now, err := r.life.SnmpIdentifiers(); err != nil || now.Community != is.Community || len(now.Profiles) != 1 || now.Profiles[0] != is.Profiles[0] {
		t.Errorf("after all that: %+v %v", now, err)
	}
	// One of its kind goes from one place to another.
	if err := carol.ask("TeamChange", []any{"settings", []team.Edit{{Path: field("v3", "authPass"), Value: value(named.V3.AuthPass)}}}, &at); err != nil {
		t.Errorf("the same passphrase by default: %v", err)
	}
	if now, err := r.life.SnmpIdentifiers(); err != nil || now.V3.AuthPass != v3.AuthPass {
		t.Errorf("by default: %+v %v", now.V3, err)
	}
}
