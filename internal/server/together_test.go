package server

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// Two administrators have the same form open, each changes something of it and both
// save: what each changed is kept, whatever the form is, and the credentials neither
// was given with it.
func TestTwoAdministratorsSaveAtOnce(t *testing.T) {
	t.Parallel()
	const old, typed = "the-first-passphrase", "a-passphrase-just-typed"
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}, "bob": {Role: admin}, "carol": {Role: reader}})
	r.targets("public", "10.0.0.1\n10.0.0.2")
	v3 := func(user, pass string) app.V3Block {
		return app.V3Block{User: user, SecLevel: "AuthNoPriv", AuthProto: "SHA256", AuthPass: pass}
	}
	alice, bob := r.window("alice", nil), r.window("bob", nil)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identifiers := func(w *window) app.SnmpIdentifiers {
		t.Helper()
		ids, err := w.SnmpIdentifiers()
		must(err)
		ids.Profiles = slices.Clone(ids.Profiles)
		return ids
	}

	// The identifiers: each adds a profile and gives it a target, then one changes the
	// passphrase of the first while the other renames it.
	first := identifiers(alice)
	second := identifiers(bob)
	mine, theirs := identifiers(alice), identifiers(bob)
	mine.Profiles = append(mine.Profiles, app.CredentialProfile{Name: "core", Version: "v3", V3: v3("ops", old)})
	mine.Assigned = map[string]string{"10.0.0.1": "#0"}
	theirs.Profiles = append(theirs.Profiles, app.CredentialProfile{Name: "branch", Version: "v2c", Community: "branch-secret"})
	theirs.Assigned = map[string]string{"10.0.0.2": "#0"}
	_, err := alice.SaveSnmpIdentifiers(first, mine)
	must(err)
	_, err = bob.SaveSnmpIdentifiers(second, theirs)
	must(err)
	of := func(name string) app.CredentialProfile {
		ids, err := r.life.SnmpIdentifiers()
		must(err)
		i := slices.IndexFunc(ids.Profiles, func(p app.CredentialProfile) bool { return p.Name == name })
		if i < 0 {
			t.Fatalf("there is no profile %q: %+v", name, ids.Profiles)
		}
		return ids.Profiles[i]
	}
	core, branch := of("core"), of("branch")
	if core.V3.AuthPass != old || branch.Community != "branch-secret" {
		t.Errorf("their credentials: %q and %q", core.V3.AuthPass, branch.Community)
	}
	ids, _ := r.life.SnmpIdentifiers()
	if ids.Assigned["10.0.0.1"] != core.ID || ids.Assigned["10.0.0.2"] != branch.ID {
		t.Errorf("the targets given one: %v, of %s and %s", ids.Assigned, core.ID, branch.ID)
	}
	at := func(ids app.SnmpIdentifiers) *app.CredentialProfile {
		return &ids.Profiles[slices.IndexFunc(ids.Profiles, func(p app.CredentialProfile) bool { return p.ID == core.ID })]
	}
	eventually(t, "both show the two", func() bool { return len(identifiers(alice).Profiles) == 2 && len(identifiers(bob).Profiles) == 2 })
	first, second, mine, theirs = identifiers(alice), identifiers(bob), identifiers(alice), identifiers(bob)
	at(mine).V3.AuthPass = typed
	at(theirs).Name = "the core"
	_, err = alice.SaveSnmpIdentifiers(first, mine)
	must(err)
	_, err = bob.SaveSnmpIdentifiers(second, theirs)
	must(err)
	if p := of("the core"); p.V3.AuthPass != typed || p.V3.User != "ops" {
		t.Errorf("the profile both changed: %+v", p)
	}

	// What a target has of its own.
	own := func(w *window) app.TargetOverride {
		t.Helper()
		o, err := w.TargetOverrides("10.0.0.1")
		must(err)
		return o.Own
	}
	a, b := own(alice), own(bob)
	port, timeout := a, b
	port.Port, timeout.Timeout = new(1161), new(9)
	must(alice.SetTargetOverride("10.0.0.1", a, port))
	must(bob.SetTargetOverride("10.0.0.1", b, timeout))
	if o, err := r.life.TargetOverrides("10.0.0.1"); err != nil || o.Own.Port == nil || *o.Own.Port != 1161 || o.Own.Timeout == nil || *o.Own.Timeout != 9 || o.Own.Profile != core.ID {
		t.Errorf("the target both changed: %+v, %v", o.Own, err)
	}

	// A destination, a rule, and what somebody may do.
	hook, err := alice.SaveSink(notify.SinkConfig{}, notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true, Secret: "the-bearer",
		Webhook: notify.WebhookConfig{URL: "https://hooks.example/a", Headers: map[string]string{"X-Team": "noc"}}})
	must(err)
	aSink, bSink := hook, hook
	aSink.Webhook.Headers = map[string]string{"X-Team": "noc", "X-By": "alice"}
	bSink.Name, bSink.Redact = "The NOC", true
	_, err = alice.SaveSink(hook, aSink)
	must(err)
	_, err = bob.SaveSink(hook, bSink)
	must(err)
	sinks, err := r.team.Destinations()
	must(err)
	if len(sinks) != 1 || sinks[0].Name != "The NOC" || !sinks[0].Redact || len(sinks[0].Webhook.Headers) != 2 || !sinks[0].HasSecret {
		t.Errorf("the destination both changed: %+v", sinks)
	}
	rule, err := bob.SaveRoute(notify.Route{}, notify.Route{Name: "major", Enabled: true, Match: notify.RouteMatch{MinSeverity: "major"}, SinkIDs: []string{hook.ID}})
	must(err)
	aRule, bRule := rule, rule
	aRule.Match.MinSeverity, aRule.Pace = "minor", notify.Pace{EverySec: 600}
	bRule.Match.Sources = []string{"10.0.0.0/8"}
	_, err = alice.SaveRoute(rule, aRule)
	must(err)
	_, err = bob.SaveRoute(rule, bRule)
	must(err)
	rules, err := r.team.Rules()
	must(err)
	if len(rules) != 1 || rules[0].Match.MinSeverity != "minor" || rules[0].Pace.EverySec != 600 || !slices.Equal(rules[0].Match.Sources, []string{"10.0.0.0/8"}) {
		t.Errorf("the rule both changed: %+v", rules)
	}
	was := accounts.Rights{Role: reader}
	must(alice.AccountSetRights("carol", was, accounts.Rights{Role: reader, Disabled: true}))
	must(bob.AccountSetRights("carol", was, accounts.Rights{Role: operator}))
	if c, err := r.book.Get("carol"); err != nil || !c.Disabled || c.Role != operator {
		t.Errorf("the account both changed: %+v, %v", c, err)
	}

	// What one deletes is not made again by the other's save.
	must(alice.NotifyDeleteRoute(rule.ID))
	if _, err := bob.SaveRoute(bRule, rule); !errors.Is(err, engine.ErrGone) {
		t.Errorf("a rule that is gone is saved: %v", err)
	}
	must(alice.NotifyDeleteSink(hook.ID))
	if _, err := bob.SaveSink(bSink, hook); !errors.Is(err, engine.ErrGone) {
		t.Errorf("a destination that is gone is saved: %v", err)
	}

	// Who did what is written, and no credential with it.
	list, err := r.record.Newest(100, func(Done) bool { return true })
	must(err)
	said := map[string]bool{}
	for _, d := range list {
		said[d.Who+" "+d.What+" "+d.About] = true
		for _, never := range []string{old, typed, "branch-secret", "the-bearer"} {
			if strings.Contains(d.About+d.Error, never) {
				t.Errorf("a credential is written in the record: %+v", d)
			}
		}
	}
	for _, want := range []string{
		"alice identifiers.save 10.0.0.1, core", "bob identifiers.save 10.0.0.2, branch", "alice identifiers.save core", "bob identifiers.save core",
		"alice target.identifiers 10.0.0.1", "alice destination.save NOC", "bob destination.save NOC",
		"bob rule.save major", "alice account.rights carol: reader, off", "bob account.rights carol: operator, off",
	} {
		if !said[want] {
			t.Errorf("not written: %q in %v", want, said)
		}
	}
}

// A dashboard is one thing: of two people who have arranged it at once, the second is
// told, and by whom.
func TestADashboardIsSavedOverNobodyUnawares(t *testing.T) {
	t.Parallel()
	dev := simtest.Start(t, simulator.Device{})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: operator}})
	r.targets("public", dev.Target())
	alice, bob := r.window("alice", nil), r.window("bob", nil)
	uptime := preset.Widget{Kind: preset.KindValue, Title: "Uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}}
	made, err := alice.CreateBoard(dev.Target(), engine.Board{Name: "The server", IntervalMs: 60_000, Widgets: []preset.Widget{uptime}})
	if err != nil {
		t.Fatal(err)
	}
	of := func(w *window) (engine.Board, storage.Session) {
		t.Helper()
		list, err := w.MonitorLoadSessions()
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		p := list[0].Preset
		return engine.Board{Name: p.Name, IntervalMs: list[0].IntervalMs, Widgets: p.Widgets, Rev: p.Rev}, list[0]
	}
	mine, _ := of(alice)
	theirs, _ := of(bob)
	mine.Name, theirs.Name = "Alice's", "Bob's"
	if _, err := alice.SetBoard(made.ID, mine); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.SetBoard(made.ID, theirs); !errors.Is(err, engine.ErrOvertaken) {
		t.Errorf("bob saves over it: %v", err)
	}
	now, s := of(bob)
	if now.Name != "Alice's" || s.Preset.By != "alice" {
		t.Errorf("it is %q, by %q", now.Name, s.Preset.By)
	}
	// Told, he may.
	theirs.Rev = now.Rev
	if s, err := bob.SetBoard(made.ID, theirs); err != nil || s.Preset.Name != "Bob's" || s.Preset.By != "bob" {
		t.Errorf("told of it, he saves his: %+v, %v", s.Preset, err)
	}
}

// Of two people who take one event at once, one has it, and the other hears so.
func TestAnEventIsTakenByOneOfThem(t *testing.T) {
	t.Parallel()
	dev := simtest.Start(t, simulator.Device{})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Writes: true}, "bob": {Role: operator}})
	r.targets("public", dev.Target())
	alice, bob := r.window("alice", nil), r.window("bob", nil)
	refusedWrite(t, r, dev.Target())
	page, err := alice.EventsQuery(events.Filter{Categories: []string{events.CategoryOperation}, Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("%+v, %v", page, err)
	}
	one := []string{page.Items[0].ID}
	first, err1 := alice.TakeEvents(one, "", true)
	second, err2 := bob.TakeEvents(one, "", true)
	if err1 != nil || err2 != nil || first != 1 || second != 0 {
		t.Errorf("alice takes %d (%v), bob %d (%v)", first, err1, second, err2)
	}
	// From her, knowing it is hers.
	if n, err := bob.TakeEvents(one, "alice", true); n != 1 || err != nil {
		t.Errorf("bob takes it over: %d, %v", n, err)
	}
	if n, err := alice.TakeEvents(one, "alice", false); n != 0 || err != nil {
		t.Errorf("alice gives back what bob has: %d, %v", n, err)
	}
	if page, _ = alice.EventsQuery(events.Filter{IDs: one}); page.Items[0].TakenBy != "bob" {
		t.Errorf("it is %q's", page.Items[0].TakenBy)
	}
}

// refusedWrite has the server journal something of a device: a SET it refuses.
func refusedWrite(t *testing.T, r *served, target string) {
	t.Helper()
	var said team.DeviceAnswer
	who := r.come("alice")
	defer who.Close()
	if err := who.ask("DeviceSet", []any{team.DeviceQuestion{Target: target}, team.DeviceWrite{Vars: []snmp.SetVar{{Oid: "1.3.6.1.2.1.1.5.0", Type: "string", Value: "x"}}}}, &said); err != nil || said.Error == "" {
		t.Fatalf("a device nobody may write to: %+v, %v", said, err)
	}
}
