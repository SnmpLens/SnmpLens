package native

import (
	"encoding/json"
	"slices"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/notify"
)

// A manager to forward traps to is made in each version: what the version does
// not use is not kept, a credential missing is said on its field, and one on
// file is not asked for again.
func TestATrapDestinationIsMade(t *testing.T) {
	s := newShell(t, 1400)
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = slices.IndexFunc(settingsSections, func(x struct{ id, key, icon string }) bool { return x.id == "notify" })
	f := &st.notify
	s.settle("the section", func() bool { return f.read && f.backend == "file" })

	saved := func(n int) notify.SinkConfig {
		t.Helper()
		s.settle("saved", func() bool { return f.sink == nil && len(s.app.ntSaved) == n })
		return s.app.ntSaved[n-1]
	}

	s.push(&f.addTrap)
	e := f.sink
	if e == nil || e.base.Kind != "trap" || app.ProfileVersions[e.trap.version.Selected] != "v2c" || e.trap.port.Text() != "162" {
		t.Fatalf("a new one opens as %+v", e)
	}
	s.settle("SnmpLens's engine ID", func() bool { return e.trap.ownID != "" })
	e.name.SetText("NMS")
	s.push(&e.save)
	if f.sink == nil || !e.trap.hostWrong || !e.trap.whoWrong {
		t.Fatalf("an address and a community missing: %+v", e.trap)
	}
	e.trap.host.SetText(" 10.0.0.60 ")
	e.trap.community.SetText("next")
	e.trap.user.SetText("left over")
	e.trap.inform.Value = true
	s.frame()
	if e.trap.hostWrong || e.trap.whoWrong {
		t.Error("filled in, they are still said to be missing")
	}
	s.push(&e.test)
	s.push(&e.save)
	got := saved(1)
	if want := (notify.TrapConfig{Host: "10.0.0.60", Port: 162, Version: "v2c", Inform: true}); got.Trap != want {
		t.Errorf("saved %+v, want %+v", got.Trap, want)
	}
	if got.Secret != (notify.TrapSecret{Community: "next"}).String() || !got.Enabled || got.Redact {
		raw, _ := json.Marshal(got)
		t.Errorf("saved %s", raw)
	}
	s.settle("tested", func() bool { return slices.Contains(s.app.ntCalls(), "test NMS") })

	// In SNMPv3, its passphrases on file: the one typed is the one sent.
	s.u.openSinkEditor(notify.SinkConfig{ID: "v3", Name: "NMS 3", Kind: "trap", Enabled: true, HasSecret: true,
		Trap: notify.TrapConfig{Host: "nms", Port: 1162, Version: "v3", User: "fwd", SecLevel: "AuthPriv", AuthProto: "SHA256", PrivProto: "AES"}})
	e = f.sink
	s.frame()
	e.trap.privPass.SetText("new-passphrase")
	s.push(&e.save)
	got = saved(2)
	if want := (notify.TrapConfig{Host: "nms", Port: 1162, Version: "v3", User: "fwd", SecLevel: "AuthPriv", AuthProto: "SHA256", PrivProto: "AES"}); got.Trap != want {
		t.Errorf("saved %+v, want %+v", got.Trap, want)
	}
	if got.Secret != (notify.TrapSecret{PrivPass: "new-passphrase"}).String() {
		t.Errorf("its secret is %s", got.Secret)
	}

	// Without one on file they are asked for, by the level.
	s.u.openSinkEditor(notify.SinkConfig{Name: "NMS 4", Kind: "trap", Trap: notify.TrapConfig{Host: "nms", Version: "v3", User: "fwd", SecLevel: "AuthNoPriv"}})
	e = f.sink
	s.frame()
	s.push(&e.save)
	if f.sink == nil || !e.trap.authWrong || e.trap.privWrong || e.trap.whoWrong {
		t.Errorf("the authentication passphrase missing: %+v", e.trap)
	}
}

// A rule that sends more than traps to a manager says that only traps go.
func TestARuleSaysWhatATrapDestinationTakes(t *testing.T) {
	sinks := []notify.SinkConfig{{ID: "a", Name: "NMS", Kind: "trap"}, {ID: "b", Name: "Slack", Kind: "webhook"}}
	for _, c := range []struct {
		categories, ids []string
		want            string
	}{
		{nil, []string{"a", "b"}, "NMS"},
		{[]string{"trap", "threshold"}, []string{"a"}, "NMS"},
		{[]string{"trap"}, []string{"a", "b"}, ""},
		{nil, []string{"b"}, ""},
	} {
		if got := onlyTraps(c.categories, c.ids, sinks); got != c.want {
			t.Errorf("%v to %v: %q, want %q", c.categories, c.ids, got, c.want)
		}
	}
	if got := describeSink(notify.SinkConfig{Kind: "trap", Trap: notify.TrapConfig{Host: "2001:db8::1", Version: "v3"}}); got != "v3 → [2001:db8::1]:162" {
		t.Errorf("described as %q", got)
	}
}
