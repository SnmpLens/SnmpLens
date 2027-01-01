package mcpserver

import (
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/pkg/storage"
)

func testAvailability(t *testing.T, b *bench) {
	core, linux, hidden := b.catalyst.Target(), b.linux.Target(), b.other.Target()
	b.allow(true, core, linux)
	day := map[string]any{"from": "2026-12-21T10:00:00Z", "until": "2026-12-21T13:20:00Z"}
	var out availabilityOut
	b.must("availability", day, &out)
	if body := b.text("availability", day); strings.Contains(body, hidden) {
		t.Errorf("a device that was not granted is in %s", body)
	}
	if out.Goal != 99.9 || out.Measured != 90 || len(out.Devices) != 2 || out.More || out.Count[belowGoal] != 1 || out.Count[littleKnown] != 1 || out.Count[meetsGoal] != 0 {
		t.Fatalf("over the day: %+v", out)
	}
	// A minute of two hundred.
	if d := out.Devices[0]; d.Target != core || d.Percent == nil || *d.Percent != 99.5 || d.Goal != belowGoal || d.Measured != 100 || d.Outages != 1 || d.Down != "1m" || d.Longest != "1m" || d.Unmeasured != "" || d.Listed != nil {
		t.Errorf("the switch: %+v", d)
	}
	if d := out.Devices[1]; d.Target != linux || d.Percent != nil || d.Goal != littleKnown || d.Unmeasured != "3h20m" {
		t.Errorf("a device nobody watches: %+v", d)
	}
	b.must("availability", map[string]any{"from": day["from"], "until": day["until"], "onlyBelow": true, "limit": 1}, &out)
	if len(out.Devices) != 1 || out.Devices[0].Target != core || out.Count[littleKnown] != 1 {
		t.Errorf("only those below: %+v", out)
	}
	b.must("availability", map[string]any{"from": day["from"], "until": day["until"], "limit": 1}, &out)
	if !out.More || out.Next != core {
		t.Fatalf("a page of one: %+v", out)
	}
	b.must("availability", map[string]any{"from": day["from"], "until": day["until"], "after": out.Next}, &out)
	if out.More || len(out.Devices) != 1 || out.Devices[0].Target != linux {
		t.Errorf("the page after: %+v", out)
	}

	b.must("availability", map[string]any{"target": "Core switch", "from": "2026-12-21T09:00:00Z", "until": "2026-12-21T14:20:00Z"}, &out)
	var said []string
	for _, l := range out.Devices[0].Listed {
		said = append(said, strings.Join([]string{l.What, l.From, l.Until, l.For, l.Why}, " "))
	}
	if want := []string{
		"unknown 2026-12-21T13:20:00Z 2026-12-21T14:20:00Z 1h its session was stopped",
		"down 2026-12-21T11:40:00Z 2026-12-21T11:41:00Z 1m ",
		"unknown 2026-12-21T09:00:00Z 2026-12-21T10:00:00Z 1h it was not watched yet",
	}; !slices.Equal(said, want) {
		t.Errorf("of one device:\n%s", strings.Join(said, "\n"))
	}
	if d := out.Devices[0]; d.Goal != littleKnown || d.Measured != 62.5 || *d.Percent != 99.5 {
		t.Errorf("measured too little: %+v", d)
	}

	for why, in := range map[string]map[string]any{
		"not one the person granted": {"target": hidden},
		"is not a time":              {"from": "last month"},
		"ends before it begins":      {"from": "2026-12-22", "until": "2026-12-20"},
		"400 days":                   {"from": "2024-01-01"},
		"in a group named":           {"group": "nowhere"},
		"no site":                    {"site": "Atlantis"},
	} {
		b.refused("availability", why, in)
	}
}

func TestHowAvailableTheDevicesWere(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		if msg := b.call("availability", nil, nil); !strings.Contains(msg, "not running") {
			t.Errorf("with nothing running: %q", msg)
		}
		b.supervise()
		testAvailability(t, b)
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Reader)
		db, err := s.place.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		kept, err := storage.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		b.seed(kept)
		kept.Close()
		db.Close()
		testAvailability(t, b)
	})
}

func TestALengthIsWrittenShort(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "", 400 * time.Millisecond: "", 42 * time.Second: "42s", 90 * time.Second: "1m30s", time.Hour: "1h", 4*time.Hour + 6*time.Minute + 20*time.Second: "4h6m",
		49*time.Hour + 30*time.Minute: "2d1h30m", 24 * time.Hour: "1d"} {
		if got := lengthOf(d.Milliseconds()); got != want {
			t.Errorf("%v is written %q", d, got)
		}
	}
}
