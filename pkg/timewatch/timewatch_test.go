package timewatch

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var began = time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)

// played is a watch whose rounds are given one after another.
type played struct {
	t *testing.T
	State
	at    time.Time
	corrs int
}

func watching(t *testing.T, servers ...string) *played {
	p := &played{t: t, at: began}
	if out := p.Watch(Config{Servers: servers, Every: 5 * time.Minute, Most: 5 * time.Second}); len(out) > 0 {
		t.Fatalf("something was told before anything was asked: %v", out)
	}
	return p
}

// says are the answers of a round, a word each: how far ahead in seconds, or why it is no use.
func says(words string) (got []Answer) {
	for _, w := range strings.Fields(words) {
		if s, err := time.ParseDuration(w + "s"); err == nil {
			got = append(got, Answer{Offset: s, Within: 10 * time.Millisecond, Stratum: 2})
		} else {
			got = append(got, Answer{Why: w})
		}
	}
	return got
}

// round is one, and what it told in short.
func (p *played) round(words string) string {
	out := p.Round(p.at, says(words), func() string { p.corrs++; return fmt.Sprint("c", p.corrs) })
	p.at = p.Due
	return told(out)
}

func told(out []Change) string {
	names := []string{"lost", "back", "none", "again", "off", "set", "unwatched"}
	var said []string
	for _, c := range out {
		s := names[c.What]
		if c.Server != "" {
			s += " " + c.Server
		}
		if c.Why != "" {
			s += " " + c.Why
		}
		said = append(said, s+" "+c.Corr)
	}
	return strings.Join(said, ", ")
}

func (p *played) rounds(words string, want ...string) {
	p.t.Helper()
	for i, w := range want {
		if got := p.round(words); got != w {
			p.t.Fatalf("round %d of %q told %q, not %q", i+1, words, got, w)
		}
	}
}

func TestOneMissedAnswerIsNothing(t *testing.T) {
	p := watching(t, "a", "b")
	p.rounds("0.1 0.2", "", "")
	p.rounds("0.1 silent", "", "")
	p.rounds("0.1 0.2", "")
	p.rounds("0.1 silent", "", "", "lost b silent c1", "", "")
	if w := p.Watched[1]; w.At != began.Add(5*time.Minute+5*time.Minute+2*time.Minute) || !w.Told() {
		t.Errorf("b last answered at %v, told %v", w.At, w.Told())
	}
	p.rounds("0.1 0.2", "back b c1", "")
}

// What may be wrong is asked again in a minute, and what is known to be at the pace chosen.
func TestWhatIsNotSureIsAskedAgainSoon(t *testing.T) {
	p := watching(t, "a", "b")
	for _, r := range []struct {
		says string
		wait time.Duration
	}{{"0 0", 5}, {"0 silent", 1}, {"0 silent", 1}, {"0 silent", 5}, {"0 0", 5}, {"9 9", 1}, {"9 9", 1}, {"9 9", 5}} {
		at := p.at
		p.round(r.says)
		if got := p.Due.Sub(at); got != r.wait*time.Minute {
			t.Errorf("after %q the next is in %v, not %d min", r.says, got, r.wait)
		}
	}
	p.Every = 30 * time.Second
	at := p.at
	if p.round("0 silent"); p.Due.Sub(at) != 30*time.Second {
		t.Errorf("one asked more often is asked again in %v", p.Due.Sub(at))
	}
}

// Every server lost at once is one alert, and one that was already told has its own.
func TestNoServerLeftIsOneAlert(t *testing.T) {
	p := watching(t, "a", "b", "c")
	p.rounds("silent silent unset", "", "", "none silent c1", "")
	// One comes back: those that have not are now each a server that is lost.
	p.rounds("silent 0 0", "again b c1, lost a silent c2", "")
	p.rounds("silent silent refused", "", "", "none silent c3")
	if want := p.Watched[1].Since; p.None.Since != want {
		t.Errorf("none has answered since %v, not since %v, when the last one stopped", p.None.Since, want)
	}
	p.rounds("0 0 0", "back a c2, again a c3")
}

func TestTheOnlyServerIsNotToldTwice(t *testing.T) {
	p := watching(t, "a")
	p.rounds("silent", "", "", "none silent c1", "")
	p.rounds("0", "again a c1")
}

func TestAClockThatIsOff(t *testing.T) {
	p := watching(t, "a", "b")
	p.rounds("-7 -7.2", "", "", "off a c1", "")
	if p.By != "a" || p.Offset != -7*time.Second {
		t.Errorf("compared with %q, %v", p.By, p.Offset)
	}
	// Nothing is known of it while nobody gives the time, and it is not told right.
	p.rounds("silent silent", "", "", "none silent c2")
	if p.By != "" {
		t.Errorf("compared with %q, which does not answer", p.By)
	}
	p.rounds("-7 -7", "again a c2")
	// It ends once it is well within, and not at the limit.
	p.rounds("-4.9 -4.9", "", "")
	p.rounds("-1 -1", "set a c1", "")
}

// The doubt of a reading is not held against the clock.
func TestADoubtIsNoDifference(t *testing.T) {
	p := watching(t, "a")
	slow := []Answer{{Offset: 6 * time.Second, Within: 2 * time.Second}}
	for range 5 {
		if out := p.Round(p.at, slices.Clone(slow), nil); len(out) > 0 || p.Clock.Rounds > 0 {
			t.Fatalf("told %v of a clock that may be within", told(out))
		}
	}
}

// Those that agree are believed, this computer's clock being one of them.
func TestWhoIsWrong(t *testing.T) {
	for _, c := range []struct{ says, want, why string }{
		{"0 60", "lost b astray c1", "a server alone against another and this computer"},
		{"60 0", "lost a astray c1", "the same, the first of the list"},
		{"60 60 0", "lost c astray c1, off a c2", "two servers against one and this computer"},
		{"0 60 0 60", "lost b astray c1, lost d astray c2", "as many on each side: this computer tells them apart"},
		{"60 61 200", "lost c astray c1, off a c2", "two that agree, against one"},
		{"60", "off a c1", "one server: the clock is what is told"},
		{"60 200", "off a c1", "nobody agrees: against the first, and no server is accused"},
		{"0 60 silent", "lost b astray c1, lost c silent c2", "one that is silent has no say"},
		{"4 -4", "", "each within the limit"},
	} {
		var names []string
		for i := range strings.Fields(c.says) {
			names = append(names, string(rune('a'+i)))
		}
		p := watching(t, names...)
		p.rounds(c.says, "", "")
		if got := p.round(c.says); got != c.want {
			t.Errorf("%s (%s): %q, not %q", c.says, c.why, got, c.want)
		}
	}
}

func TestWhatIsNoLongerWatchedEnds(t *testing.T) {
	p := watching(t, "a", "b")
	p.rounds("9 silent", "", "", "lost b silent c1, off a c2")
	most := p.Config
	most.Most = time.Minute
	if got := told(p.Watch(most)); got != "" || !p.Clock.Told() || !p.Watched[1].Told() {
		t.Errorf("another limit told %q, before anything was asked", got)
	}
	p.rounds("9 silent", "set a c2")
	if got := told(p.Watch(Config{Servers: []string{"c", "a"}, Every: time.Hour, Most: time.Second})); got != "unwatched b c1" {
		t.Errorf("b taken out told %q", got)
	}
	if p.Watched[0].Name != "c" || !p.Watched[0].At.IsZero() || p.Watched[1].Name != "a" || p.Watched[1].At.IsZero() {
		t.Errorf("the servers are %+v", p.Watched)
	}
	p.rounds("9 9", "", "", "off c c3")
	p.rounds("silent silent", "", "", "none silent c4")
	if got := told(p.Watch(Config{})); got != "unwatched c3, unwatched c4" || !reflect.DeepEqual(p.State, State{}) {
		t.Errorf("switched off, it told %q and keeps %+v", got, p.State)
	}
}

// What is told goes on after a restart, and what was not begins again.
func TestAStateIsKept(t *testing.T) {
	p := watching(t, "a", "b", "c")
	p.rounds("0 silent 0", "", "", "lost b silent c1")
	p.rounds("9 silent 9", "", "")
	kept, err := json.Marshal(p.State)
	if err != nil {
		t.Fatal(err)
	}
	var again played
	if err := json.Unmarshal(kept, &again.State); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.State, p.State) {
		t.Fatalf("kept as %s, it comes back as %+v, not %+v", kept, again.State, p.State)
	}
	again.t, again.at, again.corrs = t, began.Add(24*time.Hour), 1
	again.Doubt()
	again.rounds("9 9 9", "back b c1", "", "off a c2")
}

func TestWhatIsOldIsStale(t *testing.T) {
	p := watching(t, "a")
	if !p.Stale(began) {
		t.Error("nothing was asked, and it is said to be known")
	}
	p.round("0")
	for after, want := range map[time.Duration]bool{0: false, 6 * time.Minute: false, 8 * time.Minute: true, time.Hour: true} {
		if got := p.Stale(began.Add(after)); got != want {
			t.Errorf("%v later: stale %v", after, got)
		}
	}
}

func TestTheSameThingIsNotWatchedAgain(t *testing.T) {
	c := Config{Servers: []string{"a"}, Every: time.Minute, Most: time.Second}
	for _, o := range []struct {
		as   Config
		same bool
	}{{c, true}, {Config{}, false}, {Config{Servers: []string{"a"}, Every: time.Hour, Most: time.Second}, false}, {Config{Servers: []string{"b"}, Every: time.Minute, Most: time.Second}, false}} {
		if c.Same(o.as) != o.same {
			t.Errorf("%+v: same %v", o.as, !o.same)
		}
	}
	if !(Config{Every: time.Minute}).Same(Config{}) {
		t.Error("two that watch nothing are not the same")
	}
}
