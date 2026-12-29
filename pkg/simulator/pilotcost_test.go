package simulator

import (
	"testing"
	"time"
)

func BenchmarkATickOfASwitch(b *testing.B) {
	for _, model := range []string{"cisco-catalyst-48", "aruba-cx-6300", "cisco-nexus-9300", "cisco-catalyst-9200-stack", "linux-server", "hpe-ilo5"} {
		m, ok := findModel(model)
		if !ok {
			continue
		}
		b.Run(model, func(b *testing.B) {
			d := Device{ID: "x", Name: "x", Model: m.ID, Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public"}
			d.Pilot = Pilot{On: true, Shapes: map[string]Auto{}}
			_, _, l, err := d.made()
			if err != nil {
				b.Fatal(err)
			}
			for i := range l.shape.m.controls {
				if c := &l.shape.m.controls[i]; c.level != nil {
					d.Pilot.Shapes[c.id] = DefaultAuto(ShapeWander, *c.level, c.start(1))
				}
			}
			_, _, l, _ = d.made()
			now := time.Now()
			l.beginAt(now, 1)
			b.ReportMetric(float64(len(l.shape.rates)), "counters")
			b.ReportMetric(float64(len(l.led)), "rows")
			b.ReportAllocs()
			for b.Loop() {
				now = now.Add(5 * time.Second)
				l.advance(now)
			}
		})
	}
}
