package server

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmpdiag"
)

// agentOf is how an AI agent of name comes, with what its owner's window was given for it.
func (r *served) agentOf(name, token string) team.Server {
	at := r.at(name)
	at.Password, at.Token = "", token
	return at
}

// An AI agent has what its owner may give it, and never what its owner may do.
func TestAnAgentReadsAndDoesNothingElse(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{
		"root":  {Role: admin, Agent: true, Writes: true},
		"alice": {Role: admin},
	})
	r.targets("public", "127.0.0.9 # a device")

	var token string
	if err := r.come("alice").ask("AgentCome", nil, &token); !errors.Is(err, team.NotYours) {
		t.Errorf("an administrator who was not given it: %q, %v", token, err)
	}
	root := r.come("root")
	if err := root.ask("AgentCome", nil, &token); err != nil || token == "" {
		t.Fatalf("%q, %v", token, err)
	}
	if err := root.ask("AgentAsks", []any{team.AgentQuestion{Tool: "x"}}); !errors.Is(err, team.NotHere) {
		t.Errorf("a window asks as an agent does: %v", err)
	}
	for try, want := range map[string]bool{token: true, token + "x": false, "": false} {
		var good bool
		if err := root.ask("AgentStays", []any{try}, &good); err != nil || good != want {
			t.Errorf("%q: %v, %v", try, good, err)
		}
	}

	agent := r.comeAs(r.agentOf("root", token))
	if p := agent.Person; p.Writes || p.Mibs || !p.Agent {
		t.Errorf("it is told %+v", p)
	}
	// What it may not do, whatever root may: every method that is not marked.
	for name, may := range rights {
		if may.agent {
			continue
		}
		if err := agent.ask(name, nil); !errors.Is(err, team.OnlyReads) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name := range refused {
		if err := agent.ask(name, nil); !errors.Is(err, team.NotHere) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Nothing before it says what it asks, but what there is to ask of.
	var docs team.Documents
	if err := agent.ask("TeamDocuments", nil, &docs); err != nil || len(docs.Docs) == 0 {
		t.Errorf("%+v, %v", docs, err)
	}
	var running []string
	if err := agent.ask("MonitorRunning", nil, &running); err == nil {
		t.Error("answered before it said what it asks")
	}
	q := team.AgentQuestion{Client: "a-program", Tool: "snmp_get", Target: "127.0.0.9", Asked: "1.3.6.1.2.1.1.5.0"}
	if err := agent.ask("AgentAsks", []any{q}); err != nil {
		t.Fatal(err)
	}
	if err := agent.ask("MonitorRunning", nil, &running); err != nil {
		t.Error(err)
	}
	list, err := r.record.Newest(team.RecordQuestion{Agents: true})
	if err != nil || len(list) != 1 || list[0].Who != "root" || list[0].What != didAgentAsk ||
		list[0].About != "a-program: snmp_get 127.0.0.9 1.3.6.1.2.1.1.5.0" {
		t.Errorf("%+v, %v", list, err)
	}
	if of := written(t, r.record, func(d Done) bool { return d.What == didAgentAsk }); len(of) > 0 {
		t.Errorf("among what people did: %+v", of)
	}
	if of := written(t, r.record, func(d Done) bool { return d.What == didAgentOn && d.Error == "" }); len(of) != 1 {
		t.Errorf("it was let in %d times", len(of))
	}
	var here []team.Here
	if err := root.ask("AccountsHere", nil, &here); err != nil || len(slices.DeleteFunc(here, func(h team.Here) bool { return !h.Agent })) != 1 {
		t.Errorf("%+v, %v", here, err)
	}
}

// What it holds is worth nothing the moment it is taken back, by whichever way it is.
func TestAnAgentIsSentAway(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{
		"root": {Role: admin},
		"bob":  {Role: reader, Agent: true},
	})
	gone := func(c *caller) {
		t.Helper()
		select {
		case <-c.Done():
		case <-time.After(30 * time.Second):
			t.Error("it is still there")
		}
	}
	for how, take := range map[string]func(token string) error{
		"by its owner": func(token string) error { return r.come("bob").ask("AgentGo", []any{token}) },
		"by an administrator": func(string) error {
			return r.come("root").ask("AccountSetRights", []any{"bob", changed(t, accounts.Rights{Role: reader, Agent: true}, accounts.Rights{Role: reader})})
		},
		"by another password": func(string) error {
			return errors.Join(r.come("bob").ask("OwnPassword", []any{password, chosen}, &team.Welcome{}), r.book.SetPassword("bob", password))
		},
	} {
		t.Run(how, func(t *testing.T) {
			if err := r.book.SetRights("bob", accounts.Rights{Role: reader, Agent: true}); err != nil {
				t.Fatal(err)
			}
			var token string
			if err := r.come("bob").ask("AgentCome", nil, &token); err != nil {
				t.Fatal(err)
			}
			agent := r.comeAs(r.agentOf("bob", token))
			if err := take(token); err != nil {
				t.Fatal(err)
			}
			gone(agent)
			if _, _, err := r.agentOf("bob", token).Come(t.Context(), "v2.0.0", nil, nil); !errors.Is(err, team.SignedOut) {
				t.Errorf("it comes back: %v", err)
			}
		})
	}
}

// It sees the targets its owner sees, asks no address that is none, and does not put its
// owner's windows out.
func TestAnAgentSeesWhatItsOwnerSees(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"root": {Role: admin}, "bob": {Role: operator, Agent: true, Groups: []string{"his"}}})
	const secret = "not-for-anybody"
	d := simtest.Start(t, simulator.Device{Community: secret})
	r.targets(secret, d.Target()+" # one of his\n10.0.0.9 # another")
	if err := r.life.ChangeTargets(func(b *app.TargetBook) error {
		b.Groups = append(b.Groups, app.TargetGroup{ID: "his", Name: "His"})
		b.Assignments = map[string]string{d.Target(): "his"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	window := r.come("bob")
	var token string
	if err := window.ask("AgentCome", nil, &token); err != nil {
		t.Fatal(err)
	}
	agents := []*caller{}
	for range maxWindows + 1 {
		c := r.comeAs(r.agentOf("bob", token))
		agents = append(agents, c)
	}
	agent := agents[maxWindows]
	if err := agent.ask("AgentAsks", []any{team.AgentQuestion{Tool: "snmp_get"}}); err != nil {
		t.Fatal(err)
	}
	var docs team.Documents
	if err := agent.ask("TeamDocuments", nil, &docs); err != nil {
		t.Fatal(err)
	}
	for key, text := range docs.Docs {
		if strings.Contains(text, "10.0.0.9") || strings.Contains(text, secret) {
			t.Errorf("%s says what is not his: %s", key, text)
		}
	}
	const name = "1.3.6.1.2.1.1.5.0"
	var got team.DeviceValues
	if err := agent.ask("DeviceMany", []any{team.DeviceQuestion{Target: d.Target()}, []string{name}}, &got); err != nil || got.Results[name] == nil {
		t.Errorf("%+v, %v", got, err)
	}
	if err := agent.ask("DeviceMany", []any{team.DeviceQuestion{Target: "10.0.0.9"}, []string{name}}, &got); !errors.Is(err, team.NotListed) {
		t.Errorf("one that is not his: %v", err)
	}
	// Its question was written down before it was answered: it is no line of what bob did.
	var found snmpdiag.Report
	if err := agent.ask("DeviceDiagnose", []any{d.Target()}, &found); err != nil || found.Spoken() == nil {
		t.Errorf("%+v, %v", found, err)
	}
	if err := agent.ask("DeviceDiagnose", []any{"10.0.0.9"}, &found); !errors.Is(err, team.NotListed) {
		t.Errorf("one that is not his: %v", err)
	}
	if of := written(t, r.record, func(d Done) bool { return d.What == "tool.snmp" }); len(of) > 0 {
		t.Errorf("among what people did: %+v", of)
	}
	select {
	case <-agents[0].Done():
	case <-time.After(30 * time.Second):
		t.Error("as many agents as one likes")
	}
	select {
	case <-window.Done():
		t.Error("his window was closed by his agents")
	default:
	}
}
