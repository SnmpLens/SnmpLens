package native

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// The small curves of the Monitoring page: the last hour of what a line is about, read
// from the database for the lines on screen and nobody else's. A question is one for all
// the curves of a session over a period, since what it costs is going through what the
// session read.

// curveSource is what they are read from.
type curveSource interface {
	LoadSeries(sessionID string, oids []string, from, to string, stepSec int) ([]storage.Bucket, error)
}

// latencyOf is the reading a curve of the response times is kept under.
const latencyOf = "latency"

type curveKey struct {
	curveIn
	lookback
}

// lookback is the time a curve is of, in so many steps: the last span, or up to an end
// somebody zoomed to.
type lookback struct {
	span  time.Duration
	steps int
	end   time.Time
}

func lastFor(span time.Duration) lookback { return lookback{span: span, steps: curveSteps} }

func (s lookback) step() time.Duration {
	return max(s.span/time.Duration(s.steps), time.Second).Truncate(time.Second)
}

// smallCurve is one of them.
type smallCurve struct {
	values []sample
	// at is when it was read, wanted when it was last on screen, and asked that it is
	// being read.
	at, wanted time.Time
	asked      bool
}

type smallCurves struct {
	of map[curveKey]*smallCurve
	// need are those of this frame that are to be read, by the question they go in.
	need   map[curveAsk][]curveKey
	flying int
	gen    int
}

type curveAsk struct {
	session string
	lookback
}

const (
	curveSteps = 60
	// curvesAtOnce is how many questions are under way at most, and curvesKept how many
	// curves are held before those no longer looked at go.
	curvesAtOnce = 3
	curvesKept   = 3000
)

// age is how long one is drawn before it is read again.
func (s lookback) age() time.Duration {
	if !s.end.IsZero() {
		return time.Hour // what is past stays as it was
	}
	return min(max(s.span/curveSteps, time.Minute), 10*time.Minute)
}

// curveOver is a value's curve over the period that ends now, its last reading at the
// end, or that of the response times; ok is false until it has been read.
func (u *ui) curveOver(gtx C, v *watchedValue, over lookback, latency bool) (values []sample, ok bool) {
	p := &u.watching.curves
	if p.of == nil {
		p.of, p.need = map[curveKey]*smallCurve{}, map[curveAsk][]curveKey{}
	}
	k := curveKey{curveIn{v.session.ID, v.curveOf}, over}
	if latency {
		k.reading = latencyOf + " " + v.reading
	}
	c := p.of[k]
	if c == nil {
		c = &smallCurve{}
		p.of[k] = c
	}
	c.wanted = gtx.Now
	if !c.asked && gtx.Now.Sub(c.at) >= over.age() {
		ask := curveAsk{v.session.ID, over}
		if !slices.Contains(p.need[ask], k) {
			p.need[ask] = append(p.need[ask], k)
		}
	}
	if c.at.IsZero() {
		return nil, false
	}
	// What was read since is at its end, a reading at a time.
	if n := len(c.values); over.end.IsZero() && v.last != nil && (n == 0 || v.last.at.After(c.values[n-1].at.Add(over.step()))) {
		last := figureOf(*v.last, v.rate())
		if took := float64(v.last.latency); latency && v.last.err == "" {
			last = &took
		}
		c.values = append(slices.Clip(c.values), sample{at: v.last.at, v: last})
	}
	return c.values, true
}

// readCurves asks for what this frame drew and has not, once it is over.
func (u *ui) readCurves(gtx C) {
	p := &u.watching.curves
	for ask, keys := range p.need {
		if p.flying >= curvesAtOnce {
			break // the answer to one of those under way draws the window again
		}
		var readings []string
		for _, k := range keys {
			p.of[k].asked = true
			if r := strings.TrimPrefix(k.reading, latencyOf+" "); !slices.Contains(readings, r) {
				readings = append(readings, r)
			}
		}
		p.flying++
		src, gen, to := curveSource(u.app), p.gen, gtx.Now
		if !ask.end.IsZero() {
			to = ask.end
		}
		go func() {
			got, err := src.LoadSeries(ask.session, readings, to.Add(-ask.span).UTC().Format(time.RFC3339Nano), to.UTC().Format(time.RFC3339Nano),
				int(ask.step()/time.Second))
			u.m.post(func() {
				if p.gen != gen {
					return
				}
				p.flying--
				p.take(got, err, keys, gtx.Now)
			})
		}()
	}
	clear(p.need)
	if len(p.of) > curvesKept {
		for k, c := range p.of {
			if !c.asked && gtx.Now.Sub(c.wanted) > 5*time.Minute {
				delete(p.of, k)
			}
		}
	}
}

// take is what a question answered. One that failed is asked again a while later, with
// what was drawn left as it is.
func (p *smallCurves) take(got []storage.Bucket, err error, keys []curveKey, at time.Time) {
	values, took := map[curveOf][]sample{}, map[curveOf][]sample{}
	for _, b := range got {
		t, bad := time.Parse(time.RFC3339Nano, b.Timestamp)
		if bad != nil {
			continue
		}
		of := curveOf{b.OID, b.Target}
		s := sample{at: t, v: b.AvgValue, lo: b.MinValue, hi: b.MaxValue, n: b.Count}
		if b.AvgRate != nil {
			s.v, s.lo, s.hi = b.AvgRate, b.MinRate, b.MaxRate
		}
		values[of] = append(values[of], s)
		if b.Count > b.ErrorCount {
			took[of] = append(took[of], sample{at: t, v: b.AvgLatency, n: b.Count})
		}
	}
	for _, k := range keys {
		c := p.of[k]
		if c == nil {
			continue
		}
		c.asked, c.at = false, at
		if err != nil {
			continue
		}
		if reading, ok := strings.CutPrefix(k.reading, latencyOf+" "); ok {
			c.values = took[curveOf{reading, k.target}]
			continue
		}
		c.values = values[k.curveOf]
	}
}

// forget is once the sessions are another supervision's.
func (p *smallCurves) forget() { *p = smallCurves{gen: p.gen + 1} }

// drawCurve draws one over the period, with the limit it is held to when it is near it.
func (u *ui) drawCurve(gtx C, size image.Point, values []sample, l watch.Limits, span time.Duration, col color.NRGBA, limited bool) D {
	from := gtx.Now.Add(-span)
	var lo, hi float64
	n := 0
	for _, s := range values {
		if s.v == nil || s.at.Before(from) {
			continue
		}
		if n == 0 {
			lo, hi = *s.v, *s.v
		}
		lo, hi, n = min(lo, *s.v), max(hi, *s.v), n+1
	}
	if n == 0 {
		return D{Size: size}
	}
	limit := l.Max
	if limit == nil {
		limit = l.Min
	}
	if limited = limited && limit != nil; limited {
		lo, hi = min(lo, *limit), max(hi, *limit)
	}
	if hi-lo < 1e-9 {
		lo, hi = lo-1, hi+1
	}
	at := func(t time.Time, v float64) f32.Point {
		return f32.Pt(float32(t.Sub(from))/float32(span)*float32(size.X), float32(size.Y)*(0.9-0.8*float32((v-lo)/(hi-lo))))
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	if limited {
		y := int(at(from, *limit).Y)
		for x := 0; x < size.X; x += gtx.Dp(5) {
			paint.FillShape(gtx.Ops, alpha(col, 0xa0), clip.Rect{Min: image.Pt(x, y), Max: image.Pt(x+gtx.Dp(3), y+gtx.Dp(1))}.Op())
		}
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	drawn := false
	for _, s := range withGaps(values, 0) {
		if s.v == nil {
			drawn = false
			continue
		}
		if s.at.Before(from) {
			continue
		}
		if pt := at(s.at, *s.v); drawn {
			path.LineTo(pt)
		} else {
			path.MoveTo(pt)
			path.LineTo(pt.Add(f32.Pt(0.5, 0))) // one alone is a dot
		}
		drawn = true
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: float32(gtx.Dp(1)) * 1.5}.Op())
	return D{Size: size}
}

// condColour is the colour of a condition.
func condColour(c kit.Colours, cond watch.Condition) color.NRGBA {
	switch cond {
	case watch.Silent, watch.Alert:
		return c.Bad
	case watch.Attention:
		return c.Warn
	case watch.Normal:
		return c.Good
	}
	return c.Muted
}

// curveColour is a curve's: that of what is wrong with it, or the accent.
func curveColour(c kit.Colours, cond watch.Condition) color.NRGBA {
	if cond >= watch.Attention {
		return condColour(c, cond)
	}
	return c.Accent
}
