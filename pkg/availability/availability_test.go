package availability

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"SnmpLens/pkg/maintenance"
)

const (
	second = int64(1000)
	minute = 60 * second
	hour   = 60 * minute
	day    = 24 * hour
)

var start = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC).UnixMilli()

func found(session string, up bool, from, to, every int64) Stretch {
	return Stretch{Target: "sw", Session: session, Up: up, From: start + from, To: start + to, Every: every}
}

// days asks for so many, a part each.
func days(n int) Query {
	q := Query{Listed: true}
	for i := range n + 1 {
		q.Edges = append(q.Edges, start+int64(i)*day)
	}
	return q
}

func share(t *testing.T, d Device) float64 {
	t.Helper()
	s, ok := d.Share()
	if !ok {
		t.Fatalf("nothing is known of %+v", d)
	}
	return s
}

func near(a, b float64) bool { return a-b < 0.005 && b-a < 0.005 }

func TestTheFiguresOfAMonth(t *testing.T) {
	outage := 4*hour + 6*minute
	gap := 18*hour + 40*minute
	now := start + 30*day
	whole := []Stretch{found("a", true, -day, 30*day, minute)}
	cut := []Stretch{found("a", true, -day, 10*day, minute), found("a", false, 10*day, 10*day+outage, minute), found("a", true, 10*day+outage, 30*day, minute)}
	closed := found("a", true, 10*day+outage, 20*day, minute)
	closed.Ended = Off
	gone := []Stretch{cut[0], cut[1], closed, found("a", true, 20*day+gap, 30*day, minute)}
	for _, c := range []struct {
		name            string
		seen            []Stretch
		share, measured float64
		outages         int
	}{
		{"up all along", whole, 100, 100, 0},
		{"one outage", cut, 99.43, 100, 1},
		{"one outage, and a time nobody was there", gone, 99.42, 97.41, 1},
	} {
		d := Work("sw", c.seen, nil, days(30), now, 0)
		if got := share(t, d); !near(got, c.share) || !near(d.Measured(), c.measured) || d.Outages != c.outages {
			t.Errorf("%s: %.4f %% of %.4f %%, %d outages", c.name, got, d.Measured(), d.Outages)
		}
		if sum := d.Up + d.Down + d.Unknown + d.Maintenance; sum != 30*day {
			t.Errorf("%s: the states come to %d ms of %d", c.name, sum, 30*day)
		}
	}
	d := Work("sw", gone, nil, days(30), now, 0)
	if d.Longest != outage || len(d.Listed) != 2 || d.Listed[0].Kind != Unknown || d.Listed[0].Why != Off || d.Listed[0].Counts != gap || d.Listed[1].Kind != Down {
		t.Errorf("what is listed is %+v", d.Listed)
	}
	// The parts that are all an answer are left out.
	if len(d.Parts) != 2 || d.Parts[0].I != 10 || d.Parts[0].Down != outage || d.Parts[1].I != 20 || d.Parts[1].Unknown != gap {
		t.Errorf("the parts are %+v", d.Parts)
	}
	if p := d.Part(3, days(30).Edges, now); p.Up != day {
		t.Errorf("a day that is all an answer has %+v", p)
	}
}

func TestNothingIsKnownIsNotAHundred(t *testing.T) {
	now := start + 30*day
	d := Work("sw", nil, nil, days(30), now, now)
	if _, known := d.Share(); known || d.Unknown != 30*day || d.Listed[0].Why != First {
		t.Errorf("of a device that was never asked: %+v", d)
	}
	if got := (Goal{99.9, 90}).Judge(d.Sums); got != Little {
		t.Errorf("it is judged %d", got)
	}
	// Seven days of thirty.
	d = Work("sw", []Stretch{found("a", true, 23*day, 30*day, minute)}, nil, days(30), now, start+23*day)
	if share(t, d) != 100 || d.Unknown != 23*day || len(d.Listed) != 1 || d.Listed[0].Why != First || (Goal{99.9, 90}).Judge(d.Sums) != Little {
		t.Errorf("of one asked for a week: %+v", d)
	}
}

func TestAGoalIsComparedUnrounded(t *testing.T) {
	g := Goal{Share: 99.9, Measured: 90}
	for _, c := range []struct {
		s    Sums
		want int
	}{
		{Sums{Up: 99_895, Down: 105}, Below},
		{Sums{Up: 99_900, Down: 100}, Met},
		{Sums{Up: 89_999, Unknown: 10_001}, Little},
		{Sums{Up: 90_000, Unknown: 10_000}, Met},
		{Sums{Up: 45_000, Unknown: 5_000, Maintenance: 50_000}, Met},
	} {
		if got := g.Judge(c.s); got != c.want {
			t.Errorf("%+v is judged %d, not %d", c.s, got, c.want)
		}
	}
}

func TestAShareIsNotWrittenAsIfItMetTheGoal(t *testing.T) {
	g := Goal{Share: 99.9, Measured: 90}
	for share, want := range map[float64]float64{100: 100, 99.9999: 99.99, 99.895: 99.89, 99.9: 99.9, 99.8999999: 99.89, 99.904: 99.9, 99.4154: 99.42, 0: 0, 0.004: 0} {
		if got := g.Shown(share); got != want {
			t.Errorf("%v is written %v and not %v", share, got, want)
		}
	}
	if got := (Goal{Share: 100}).Shown(99.999); got != 99.99 {
		t.Errorf("against 100, %v", got)
	}
	for _, bad := range []Goal{{}, {Share: 100.1}, {Share: 99, Measured: -1}, {Share: 99, Measured: 101}, {Share: math.NaN(), Measured: 1}} {
		if bad.Check() == nil {
			t.Errorf("%+v is taken", bad)
		}
	}
	if err := DefaultGoal.Check(); err != nil {
		t.Error(err)
	}
}

func TestADayIsAsLongAsItIs(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip(err)
	}
	var q Query
	for i := range 4 {
		q.Edges = append(q.Edges, time.Date(2026, 10, 24+i, 0, 0, 0, 0, paris).UnixMilli())
	}
	from, to := q.Edges[0], q.Edges[3]
	d := Work("sw", []Stretch{{Target: "sw", Session: "a", From: from, To: to, Every: minute}}, nil, q, to, 0)
	if len(d.Parts) != 3 || d.Parts[1].Down != 25*hour || d.Parts[0].Down != 24*hour || d.Outages != 1 || d.Down != 73*hour {
		t.Errorf("the days are %+v", d.Parts)
	}
}

func TestAMaintenanceCountsNeitherWay(t *testing.T) {
	now := start + 2*day
	at := func(ms int64) time.Time { return time.UnixMilli(start + ms) }
	run := func(from, to int64, device string) maintenance.Run {
		return maintenance.Run{Window: 3, Start: at(from), End: at(to), Reason: "Firmware", Devices: []maintenance.Device{{Address: device}}}
	}
	seen := []Stretch{found("a", true, 0, 10*hour, minute), found("a", false, 10*hour, 13*hour, minute), found("a", true, 13*hour, 2*day, minute)}

	d := Work("sw", seen, []maintenance.Run{run(9*hour, 14*hour, "sw"), run(0, 2*day, "other")}, days(2), now, 0)
	if share(t, d) != 100 || d.Outages != 0 || d.Maintenance != 5*hour || d.Up != 43*hour {
		t.Errorf("an outage that was planned: %+v", d)
	}
	if len(d.Listed) != 1 || d.Listed[0].Number != 3 || d.Listed[0].Counts != 5*hour {
		t.Errorf("what is listed is %+v", d.Listed)
	}
	// One that goes on after it counts from its end, and is one.
	d = Work("sw", seen, []maintenance.Run{run(9*hour, 12*hour, "sw"), run(11*hour, 12*hour, "sw")}, days(2), now, 0)
	if d.Down != hour || d.Outages != 1 || d.Maintenance != 3*hour || d.Longest != hour {
		t.Errorf("an outage that outlasts it: %+v", d)
	}
	// A maintenance in the middle of an outage does not make two of it, and one that is
	// not over counts as far as now.
	d = Work("sw", seen, []maintenance.Run{run(11*hour, 12*hour, "sw"), run(47*hour, 60*hour, "sw")}, days(3), now, 0)
	if d.Down != 2*hour || d.Outages != 1 || d.Maintenance != 2*hour || !d.Listed[0].Goes || d.Listed[0].Counts != hour {
		t.Errorf("in the middle of an outage: %+v", d)
	}
}

func TestSeveralSessionsAreOneDevice(t *testing.T) {
	now := start + day
	type want struct{ down, unknown int64 }
	for _, c := range []struct {
		name string
		seen []Stretch
		want want
	}{
		{"a wrong password is no outage", []Stretch{
			found("good", true, 0, day, minute), found("bad", false, 0, day, 10*second)}, want{}},
		{"nor seen by an hourly one", []Stretch{
			found("good", true, 0, day, hour), found("bad", false, 3*hour, day, minute)}, want{}},
		{"a short outage between two rounds of an hourly one is", []Stretch{
			found("slow", true, 0, day, hour),
			found("fast", true, 0, 10*hour+10*minute, minute), found("fast", false, 10*hour+10*minute, 10*hour+40*minute, minute), found("fast", true, 10*hour+40*minute, day, minute)},
			want{down: 30 * minute}},
		{"it begins with the first that says so and ends with the first that hears it", []Stretch{
			found("a", true, 0, 12*hour+10*second, 10*second), found("a", false, 12*hour+10*second, 13*hour+10*second, 10*second), found("a", true, 13*hour+10*second, day, 10*second),
			found("b", true, 0, 12*hour+minute, minute), found("b", false, 12*hour+minute, 13*hour+minute, minute), found("b", true, 13*hour+minute, day, minute)},
			want{down: hour}},
		{"both are down together", []Stretch{
			found("a", true, 0, 12*hour, minute), found("a", false, 12*hour, 13*hour, minute), found("a", true, 13*hour, day, minute),
			found("b", true, 0, 12*hour+second, minute), found("b", false, 12*hour+second, 13*hour+second, minute), found("b", true, 13*hour+second, day, minute)},
			want{down: hour + second}},
		{"one takes over from the other", []Stretch{
			found("a", true, 0, 12*hour, minute), found("b", true, 11*hour, day, minute)}, want{}},
		{"a start soon after an end is no gap", []Stretch{
			found("a", true, 0, 12*hour, minute), found("a", true, 12*hour+2*minute, day, minute)}, want{}},
		{"a later one is", []Stretch{
			found("a", true, 0, 12*hour, minute), found("a", true, 13*hour, day, minute)}, want{unknown: hour}},
		{"an outage is not carried over it", []Stretch{
			found("a", true, 0, 11*hour, minute), found("a", false, 11*hour, 12*hour, minute), found("a", false, 13*hour, 14*hour, minute), found("a", true, 14*hour, day, minute)},
			want{down: 2 * hour, unknown: hour}},
	} {
		for range 3 { // in whatever order
			rand.Shuffle(len(c.seen), func(i, j int) { c.seen[i], c.seen[j] = c.seen[j], c.seen[i] })
			d := Work("sw", slices.Clone(c.seen), nil, days(1), now, 0)
			if d.Down != c.want.down || d.Unknown != c.want.unknown || d.Up+d.Down+d.Unknown != day {
				t.Errorf("%s: down %v, unknown %v", c.name, time.Duration(d.Down)*time.Millisecond, time.Duration(d.Unknown)*time.Millisecond)
				break
			}
		}
	}
}

func TestWhatIsSeenNowStandsUntilTheNextRound(t *testing.T) {
	q := days(1)
	seen := []Stretch{found("a", true, 0, hour, minute)}
	for _, c := range []struct {
		now     int64
		ended   string
		unknown int64
	}{
		{hour + 50*second, "", 0},
		{hour + 10*minute, "", 10 * minute},
		{hour + 50*second, Stopped, 50 * second},
	} {
		seen[0].Ended = c.ended
		if d := Work("sw", seen, nil, q, start+c.now, 0); d.Unknown != c.unknown || d.Up+d.Unknown != c.now {
			t.Errorf("%v after, ended %q: %+v", c.now-hour, c.ended, d.Sums)
		}
	}
}

// Whatever the sessions found, the states make up the time, and no two are over each other.
func TestTheStatesMakeUpTheTime(t *testing.T) {
	for range 500 {
		var seen []Stretch
		for _, session := range []string{"a", "b", "c"} {
			tr, every := new(Tracker), []int64{10 * second, minute, hour}[rand.IntN(3)]
			for at := rand.Int64N(hour); at < 3*day; at += every {
				switch rand.IntN(40) {
				case 0:
					at += rand.Int64N(5 * hour)
				case 1:
					tr.Stop(session, start+at, Stopped)
				}
				tr.Round(session, start+at, every, map[string]bool{"sw": rand.IntN(30) > 0})
			}
			seen = append(seen, tr.Over(nil, func(string) bool { return true })...)
		}
		now := start + 3*day
		spans := Merge(seen, now)
		for i := range spans {
			if spans[i].To <= spans[i].From || i > 0 && spans[i].From < spans[i-1].To {
				t.Fatalf("span %d is %+v after %+v", i, spans[i], spans[max(i-1, 0)])
			}
		}
		runs := []maintenance.Run{{Window: 1, Start: time.UnixMilli(start + 5*hour), End: time.UnixMilli(start + 9*hour), Devices: []maintenance.Device{{Address: "sw"}}}}
		d := Work("sw", seen, runs, days(4), now, start)
		sum := func(s Sums) int64 { return s.Up + s.Down + s.Unknown + s.Maintenance }
		if sum(d.Sums) != 3*day || d.Maintenance != 4*hour {
			t.Fatalf("the states come to %v: %+v", sum(d.Sums), d.Sums)
		}
		var parts Sums
		for i := range 4 {
			p := d.Part(i, days(4).Edges, now)
			parts.Up, parts.Down, parts.Unknown = parts.Up+p.Up, parts.Down+p.Down, parts.Unknown+p.Unknown
			if want := min(int64(i+1), 3)*day - min(int64(i), 3)*day; sum(p) != want {
				t.Fatalf("part %d comes to %v: %+v", i, sum(p), p)
			}
		}
		if parts.Up != d.Up || parts.Down != d.Down || parts.Unknown != d.Unknown {
			t.Fatalf("the parts come to %+v, the whole to %+v", parts, d.Sums)
		}
	}
}

func TestAListHasAnEnd(t *testing.T) {
	var seen []Stretch
	for i := range int64(300) {
		seen = append(seen, found("a", i%2 == 0, i*hour/10, (i+1)*hour/10, minute))
	}
	d := Work("sw", seen, nil, days(2), start+30*hour, 0)
	if len(d.Listed) != MostListed || d.More != 50 || d.Outages != 150 || d.Listed[0].From < d.Listed[1].From {
		t.Errorf("%d listed, %d more, %d outages", len(d.Listed), d.More, d.Outages)
	}
}

func TestAQuestionIsChecked(t *testing.T) {
	long := Query{Edges: []int64{start, start + 500*day}}
	many := Query{}
	for i := range int64(MostEdges + 1) {
		many.Edges = append(many.Edges, i)
	}
	for _, q := range []Query{{}, {Edges: []int64{1}}, {Edges: []int64{2, 1}}, {Edges: []int64{1, 1}}, long, many} {
		if q.Check() == nil {
			t.Errorf("%d edges from %v are taken", len(q.Edges), q.Edges[:min(2, len(q.Edges))])
		}
	}
	if err := days(90).Check(); err != nil {
		t.Error(err)
	}
}
