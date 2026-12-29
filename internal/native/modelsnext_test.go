package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// What was ticked for some devices is done for those that come after them, with nobody
// there: a switch added to the targets is watched by the model of the switches.
func TestTheNextDevicesAreWatchedByThemselves(t *testing.T) {
	s, targets := newLive(t, 1500, simulator.Device{Name: "sw-1", Model: "cisco-catalyst-24"})
	s.u.tab.Selected = indexOf(tabMonitor)
	a := s.u.openWatch(targets...)
	s.settle("what is proposed", func() bool {
		return a.drafts[modelOn{"switch.json", targets[0]}] != nil && a.drafts[modelOn{"switch.json", targets[0]}].done
	})
	s.frame()
	s.wants("Do the same for the devices added next")
	s.tick(&a.also)
	s.push(&a.ok)
	s.settle("the first is watched", func() bool { return s.u.watching.adding == nil && len(s.u.watching.book.devices) == 1 })
	s.settle("the next are to be", func() bool {
		return s.u.app.NextModels()["switch.json"] == app.NextModel{} && len(s.u.app.NextModels()) == 1
	})

	late := simtest.Start(t, simulator.Device{Name: "sw-2", Model: "aruba-2930f-24"}).Target()
	add := func(address, group string) {
		t.Helper()
		if err := s.u.app.ChangeTargets(func(b *app.TargetBook) error { return b.Add(address, "", group, "") }); err != nil {
			t.Fatal(err)
		}
	}
	add(late, "")
	s.settleIn(time.Minute, "the second is watched", func() bool {
		return slices.ContainsFunc(s.u.watching.book.devices, func(d *watchedDevice) bool {
			return d.address == late && d.sessions[0].Preset.File == "switch.json"
		})
	})

	// The page says so, and it is changed there.
	s.u.openModels("switch.json")
	p := s.u.watching.library
	s.settle("the model", func() bool { return p.read && p.pane.ready })
	s.frame()
	s.wants("Next devices", "those it recognises", "Give it to those it recognises")
	var group string
	if err := s.u.app.ChangeTargets(func(b *app.TargetBook) (err error) {
		group, err = b.AddGroup("Site B", time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s.settle("the group", func() bool { return len(s.u.targetGroups()) == 1 })
	p.pane.gives.Choose(2)
	s.settle("given to a group", func() bool {
		return s.u.app.NextModels()["switch.json"].Group == group && strings.Contains(s.drawn(), "Those it recognises in Site B")
	})
	p.pane.gives.Choose(0)
	s.settle("given to nobody", func() bool {
		return len(s.u.app.NextModels()) == 0 && strings.Contains(s.drawn(), "Give it to none of them")
	})
}

// What a tick would do depends on who is there, on what is chosen and on what is given
// already.
func TestWhatTheTickOfTheNextOnesDoes(t *testing.T) {
	s, a := toWatch(t)
	groups := func(b *app.TargetBook) error {
		id, err := b.AddGroup("Lyon", time.Now())
		b.Move("10.0.0.1", id)
		return err
	}
	if err := s.u.app.ChangeTargets(groups); err != nil {
		t.Fatal(err)
	}
	s.settle("the group", func() bool { return len(s.u.targetGroups()) == 1 })
	id := s.u.targetGroups()[0].ID
	rows := func() []*modelRow { r, _, _, _ := a.modelRows(nil); return r }
	a.of.chosen = []deviceSet{{key: allDevices, devices: []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.9"}}}
	s.settle("recognised", func() bool { return a.listed && len(a.known) == 4 })
	files, to, group := s.u.nextOf(a, rows())
	if len(files) == 0 || to != (app.NextModel{}) || group != "" {
		t.Fatalf("%q, %v, %q", files, to, group)
	}
	all := files
	a.next = map[string]app.NextModel{all[0]: {}}
	if files, _, _ := s.u.nextOf(a, rows()); !slices.Equal(files, all[1:]) {
		t.Errorf("one that is given already: %q", files)
	}
	a.next = nil
	a.of.chosen = []deviceSet{{key: groupSet + "Lyon", devices: []string{"10.0.0.1"}}}
	if files, to, group := s.u.nextOf(a, rows()); len(files) != 1 || to.Group != id || group != "Lyon" {
		t.Errorf("those of a group: %q, %v, %q", files, to, group)
	}
	s.as(accounts.Operator)
	if files, _, _ := s.u.nextOf(a, rows()); files != nil {
		t.Errorf("an operator is offered %q", files)
	}
}
