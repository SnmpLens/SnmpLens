package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

func openNotify(t *testing.T, routes ...notify.Route) *shell {
	t.Helper()
	s := newShell(t, 1400)
	s.app.ntSinks = []notify.SinkConfig{{ID: "mail", Name: "Mail", Kind: notify.SinkEmail, Enabled: true},
		{ID: "nms", Name: "Other manager", Kind: notify.SinkTrap, Enabled: true}}
	s.app.ntRoutes = routes
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = slices.IndexFunc(settingsSections, func(x struct{ id, key, icon string }) bool { return x.id == "notify" })
	s.frame()
	s.settle("the section", func() bool { return len(st.notify.sinks) == 2 && len(st.notify.routes) == len(routes) })
	return s
}

// One mail every ten minutes at most, for each device, sooner at twenty.
func TestARuleIsGivenItsRhythm(t *testing.T) {
	s := openNotify(t)
	f := &s.u.settings.notify
	s.push(&f.addRoute)
	r := f.route
	if !r.pace.ends.Value {
		t.Error("a new rule does not send the end of what it sends")
	}
	r.name.SetText("Mails")
	r.pace.mode.Selected = 1
	r.pace.max.SetText("20")
	r.pace.wait.Value = true
	r.pace.waitMin.SetText("2,5")
	s.frame()
	s.push(&r.save)
	s.settle("the rule saved", func() bool { return f.route == nil })
	want := notify.Pace{EverySec: 600, Max: 20, First: true, WaitSec: 150, Ends: true}
	got := s.app.ntRoute[0].Pace
	if got.EverySec != want.EverySec || got.Max != want.Max || got.First != want.First || got.WaitSec != want.WaitSec || got.By != notify.ByDevice || !got.Ends {
		t.Errorf("saved %+v, want %+v", got, want)
	}
}

// A rule opened and saved untouched is the rule it was, whatever it holds.
func TestARulesRhythmOpenedIsSavedAsItWas(t *testing.T) {
	for _, p := range []notify.Pace{
		{}, {Ends: true}, {WaitSec: 90}, {EverySec: 7200, By: notify.ByAll}, {EverySec: 45, By: notify.ByRepeat, First: true, Max: 3},
		{WaitSec: 3600, Pairs: []notify.TrapPair{{Start: "1.3.6.1.2.1.15.0.2", End: "1.3.6.1.2.1.15.0.1", Object: "1.3.6.1.2.1.15.3.1.7"}}},
	} {
		var f paceForm
		f.open(p, func(s string) string { return s })
		got, wrong := f.pace(func(s string) (string, bool) { return s, true })
		if wrong != nil {
			t.Errorf("%+v is refused: %+v", p, wrong)
			continue
		}
		if len(got.Pairs) != len(p.Pairs) || len(p.Pairs) > 0 && got.Pairs[0] != p.Pairs[0] {
			t.Errorf("the pairs are %+v, were %+v", got.Pairs, p.Pairs)
		}
		got.Pairs, p.Pairs = nil, nil
		if got.WaitSec != p.WaitSec || got.EverySec != p.EverySec || got.By != p.By || got.Max != p.Max || got.First != p.First || got.Ends != p.Ends {
			t.Errorf("saved %+v, was %+v", got, p)
		}
	}
}

func TestARhythmThatIsNoNumberIsRefused(t *testing.T) {
	names := func(s string) (string, bool) { return "1.2.3", s == "known" }
	for what, c := range map[string]struct {
		set  func(*paceForm)
		want string
	}{
		"no time":     {func(f *paceForm) { f.mode.Selected = 1; f.every.SetText("") }, "notify.pace.badEvery"},
		"two days":    {func(f *paceForm) { f.mode.Selected, f.unit.Selected = 1, 1; f.every.SetText("48") }, "notify.pace.badEvery"},
		"one alert":   {func(f *paceForm) { f.mode.Selected = 1; f.max.SetText("1") }, "notify.pace.badMax"},
		"two hours":   {func(f *paceForm) { f.wait.Value = true; f.waitMin.SetText("120") }, "notify.pace.badWait"},
		"an unknown":  {func(f *paceForm) { f.wait.Value = true; f.add(notify.TrapPair{Start: "known", End: "nobody"}) }, "notify.pace.unknownName"},
		"half a pair": {func(f *paceForm) { f.wait.Value = true; f.add(notify.TrapPair{Start: "known"}) }, "notify.pace.unknownName"},
	} {
		var f paceForm
		f.open(notify.Pace{}, nil)
		c.set(&f)
		if _, wrong := f.pace(names); wrong == nil || wrong.key != c.want {
			t.Errorf("%s: %+v, want %s", what, wrong, c.want)
		}
	}
}

// The log says what is held back and until when, and why something was not sent.
func TestTheDeliveryLogSaysWhatIsHeldBack(t *testing.T) {
	s := openNotify(t, notify.Route{ID: "r", Name: "Mails", Enabled: true, SinkIDs: []string{"mail"}, Pace: notify.Pace{EverySec: 600, WaitSec: 300}})
	f := &s.u.settings.notify
	next := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC).Format(time.RFC3339)
	f.deliveries = []storage.Delivery{
		{ID: 91, SinkID: "mail", State: "waiting", Subject: "a", NextTryAt: next},
		{ID: 92, SinkID: "mail", State: "held", Subject: "b", NextTryAt: next},
		{ID: 93, SinkID: "mail", State: "dropped", Subject: "c", LastError: storage.DroppedEnded},
	}
	tr := s.u.tr
	for _, d := range f.deliveries {
		for _, st := range deliveryStates {
			if st.state == d.State && tr.T(st.key) == st.key {
				t.Errorf("%s has no word", d.State)
			}
		}
	}
	s.frame()
	if got := s.u.paceSummary(f.routes[0].Pace); !strings.Contains(got, "5") || !strings.Contains(got, "10") {
		t.Errorf("the rule's row says %q", got)
	}
	for _, why := range []string{storage.DroppedEnded, storage.DroppedAcked, storage.DroppedUntold, storage.DroppedNoSink, storage.DroppedMoved} {
		if s.u.droppedText(why) == why {
			t.Errorf("%q is shown as the queue writes it", why)
		}
	}
}
