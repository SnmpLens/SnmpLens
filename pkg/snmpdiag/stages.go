package snmpdiag

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/enterprise"
)

// levels are those of SNMPv3, by the names SnmpLens's settings have for them.
var levels = []struct {
	name string
	is   gosnmp.SnmpV3MsgFlags
}{{"AuthNoPriv", gosnmp.AuthNoPriv}, {"NoAuthNoPriv", gosnmp.NoAuthNoPriv}}

// asUser asks as an SNMPv3 user, at its level and then under it: a device that answers a user
// without the password it was given protects nothing with it. nil when it does not take it.
func (d *diagnosis) asUser(ctx context.Context) *voice {
	if d.report.Unusable != "" || d.engine.id == "" {
		return nil
	}
	// The passphrases are made into keys of this engine, which takes a megabyte of digest
	// each: once.
	d.user.AuthoritativeEngineID = d.engine.id
	if err := d.user.InitSecurityKeys(); err != nil {
		d.add(func(r *Report) { r.Unusable = "protocol" })
		return nil
	}
	h := how{tries: 3, wait: d.wait}
	v := &voice{version: gosnmp.Version3, user: d.user, level: d.level, context: d.V3.ContextName, engine: d.engine}
	at := d.inTime(ctx, v, h)
	at.Level = d.V3.SecLevel
	d.tried(ctx, func(r *Report) *[]Try { return &r.Versions }, at)
	if at.State == Denied && (at.Why == WhyUser || at.Why == WhyEngine || at.Why == WhyDigest) || at.State == Unreachable {
		return nil
	}
	h.tries = 2
	if at.State == Silent && v.context != "" {
		bare := *v
		bare.context = ""
		t := d.inTime(ctx, &bare, h)
		t.Level = at.Level
		if ctx.Err() != nil {
			return nil
		}
		if d.add(func(r *Report) { r.Bare = &t }); t.State != Silent {
			return nil
		}
	}
	for _, l := range levels {
		if l.is >= d.level || ctx.Err() != nil {
			continue
		}
		under := *v
		under.level = l.is
		t := d.inTime(ctx, &under, h)
		t.Level = l.name
		d.tried(ctx, func(r *Report) *[]Try { return &r.Lower }, t)
	}
	if !at.ok() {
		return nil
	}
	return v
}

// inTime asks as an SNMPv3 user, again with the engine's own time when it says that the one
// it was given is not: what an engine says of its clock to whoever asks is 0 on some.
func (d *diagnosis) inTime(ctx context.Context, v *voice, h how) Try {
	t, got := d.try(ctx, v, h)
	if t.Why == WhyWindow {
		v.engine.boots, v.engine.secs, v.engine.at = uint32(got.head.boots), uint32(got.head.secs), time.Now()
		t, _ = d.try(ctx, v, h)
	}
	t.Version = "v3"
	return t
}

// with goes on with who the device answers.
func (d *diagnosis) with(ctx context.Context, v *voice) {
	spoken := d.report.Spoken()
	if spoken == nil {
		return
	}
	h := how{tries: 3, wait: d.wait, wide: spoken.From != ""}
	if spoken.TookMs > d.report.WaitMs {
		// Each question from here on takes longer than SnmpLens waits, and that is the
		// answer: how long it takes is what is left to know.
		h.wait = 3 * d.wait
		d.speed(ctx, v, h, 3)
		return
	}
	// One that is slow and that SnmpLens waits for is not to be taken for one that loses them.
	h.wait = max(h.wait, 2*time.Duration(spoken.TookMs*float64(time.Millisecond)))
	d.describe(ctx, v, h)
	d.opens(ctx, v, h)
	d.speed(ctx, v, h, timings)
	d.sizes(ctx, v, h)
}

func (d *diagnosis) describe(ctx context.Context, v *voice, h how) {
	_, p := d.put(ctx, v, get(".1.3.6.1.2.1.1.1.0", ".1.3.6.1.2.1.1.2.0", upTime, ".1.3.6.1.2.1.1.5.0"), h)
	if p == nil || p.Error != gosnmp.NoError {
		return
	}
	var is Device
	for _, o := range p.Variables {
		switch b, _ := o.Value.([]byte); strings.TrimPrefix(o.Name, ".") {
		case "1.3.6.1.2.1.1.1.0":
			is.Text = plain(string(b), 255)
		case "1.3.6.1.2.1.1.5.0":
			is.Name = plain(string(b), 64)
		case "1.3.6.1.2.1.1.2.0":
			if oid, ok := o.Value.(string); ok {
				is.OID, is.Vendor = strings.TrimPrefix(oid, "."), enterprise.Vendor(oid)
			}
		case "1.3.6.1.2.1.1.3.0":
			if o.Type == gosnmp.TimeTicks {
				is.UpSec = gosnmp.ToBigInt(o.Value).Int64() / 100
			}
		}
	}
	if is != (Device{}) {
		d.add(func(r *Report) { r.Device = &is })
	}
}

const mib2 = "1.3.6.1.2.1"

// subtrees are the usual parts of a device. The table of its communities and the one of its
// users are not among them: they would be read by whoever may ask for a diagnosis.
var subtrees = []Subtree{
	{Name: SeesSystem, OID: mib2 + ".1"},
	{Name: SeesInterfaces, OID: mib2 + ".2"},
	{Name: SeesCounters64, OID: mib2 + ".31.1.1.1.6"}, // ifHCInOctets
	{Name: SeesIP, OID: mib2 + ".4"},
	{Name: SeesHost, OID: mib2 + ".25"},
	{Name: SeesBridge, OID: mib2 + ".17"},
	{Name: SeesEntity, OID: mib2 + ".47"},
	{Name: SeesLLDP, OID: "1.0.8802.1.1.2"},
	{Name: SeesVendor, OID: "1.3.6.1.4.1"},
}

// opens asks what comes after the top of each usual subtree: something of it when the
// identifiers show any of it, and what follows it when they do not or the device has none.
func (d *diagnosis) opens(ctx context.Context, v *voice, h how) {
	silent := 0
	for _, s := range subtrees {
		if s.Name == SeesCounters64 && v.version == gosnmp.Version1 {
			continue // v1 has no 64-bit number
		}
		got, p := d.put(ctx, v, next("."+s.OID), h)
		if ctx.Err() != nil || silent == 2 {
			return
		}
		switch s.State = got.state; {
		case got.state == Silent:
			silent++
		case got.state != Answered:
			s.Err = got.err
		case refusal(got.head, p) != "" || p == nil:
			s.State, s.Err = Denied, got.err
		case p.Error == gosnmp.NoError && len(p.Variables) > 0 && under(p.Variables[0], s.OID):
		case p.Error != gosnmp.NoError && p.Error != gosnmp.NoSuchName:
			s.State, s.Err = Denied, p.Error.String()
		default:
			s.State = Nothing
		}
		d.add(func(r *Report) { r.Opens = append(r.Opens[:len(r.Opens):len(r.Opens)], s) })
	}
}

// under says that a value is one of a subtree.
func under(o gosnmp.SnmpPDU, oid string) bool {
	return !none(o) && strings.HasPrefix(strings.TrimPrefix(o.Name, ".")+".", oid+".")
}

// none says that a value is the word for there being none.
func none(o gosnmp.SnmpPDU) bool {
	return o.Type == gosnmp.EndOfMibView || o.Type == gosnmp.NoSuchObject || o.Type == gosnmp.NoSuchInstance
}

// between is left between two of the questions that are timed, so that a device answers each
// and not a burst.
const between = 50 * time.Millisecond

// speed asks the same small question over and over, one at a time and each once: how many
// are lost is what is asked, so none is asked again. One that comes after the next has left
// is late and not lost.
func (d *diagnosis) speed(ctx context.Context, v *voice, h how, times int) {
	l, err := newLine(d.to, &d.left)
	if err != nil {
		return
	}
	defer l.close()
	took := map[uint32]time.Duration{}
	var order []uint32
	give := func() {
		s := Speed{Sent: len(order)}
		for _, id := range order {
			if t, came := took[id]; came {
				s.TimesMs = append(s.TimesMs, ms(t))
			}
		}
		s.Lost = s.Sent - len(s.TimesMs)
		if n := len(s.TimesMs); n > 0 {
			sorted := slices.Sorted(slices.Values(s.TimesMs))
			s.LeastMs, s.HalfMs, s.MostMs = sorted[0], sorted[n/2], sorted[n-1]
		}
		d.add(func(r *Report) { r.Speed = &s })
	}
	for i, silent := 0, 0; i < times && silent < 4; i++ {
		id, msg, err := v.message(get(upTime))
		if err != nil || l.left.Add(-1) < 0 || l.send(id, msg, h.wide) != nil {
			break
		}
		order = append(order, id)
		over := time.NewTimer(h.wait)
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				over.Stop()
				return
			case <-over.C:
				waiting = false
			case a := <-l.in:
				sent, ours := l.asked[a.head.id]
				if _, twice := took[a.head.id]; a.err != nil || !ours || twice {
					continue
				}
				took[a.head.id] = a.at.Sub(sent)
				waiting = a.head.id != id
			}
		}
		over.Stop()
		if silent++; took[id] != 0 {
			silent = 0
		}
		if i < times-1 {
			give()
			select {
			case <-ctx.Done():
				return
			case <-time.After(between):
			}
		}
	}
	if len(order) > 0 {
		give()
	}
}

// What sizes are tried, in octets: under what one packet holds, just over it, and on to more
// than the hundred values a walk asks for at most take. A device is not asked for the
// largest message there is, which a slow one is busy with for seconds.
var aims = []int{900, 1350, 1700, 2800, 5000, 8000}

const (
	mostValues = 400
	// mostWalked is the most a walk may ask for at once (app.RepetitionsLimit).
	mostWalked = 100
)

// sizes asks for more and more values until an answer does not come back, then looks for
// where between the two it stops.
func (d *diagnosis) sizes(ctx context.Context, v *voice, h how) {
	if v.version == gosnmp.Version1 {
		d.add(func(r *Report) { r.Size = &Size{Untried: "v1"} })
		return
	}
	start := ""
	for _, s := range d.report.Opens {
		if s.State == Answered {
			if start = s.OID; strings.HasPrefix(s.OID, mib2+".") {
				start = mib2
			}
			break
		}
	}
	if start == "" || ctx.Err() != nil {
		return
	}
	var s Size
	give := func() {
		out := s
		out.Tries = slices.Clone(s.Tries)
		d.add(func(r *Report) { r.Size = &out })
	}
	// all is how many values there are from there, once the end of them was seen: asked for
	// more, the same are asked for several times over in one question.
	all, copies := 0, 1
	each := 40.0 // octets a value
	var held, broke SizeTry
	var slowest time.Duration
	// one asks for n values, and is false when there is no going on.
	one := func(n int, h how) (SizeTry, bool) {
		if all > 0 {
			copies = min((n+all-1)/all, 60)
			n = copies * min((n+copies-1)/copies, all)
		}
		names := slices.Repeat([]string{"." + start}, copies)
		got, p := d.put(ctx, v, question{kind: gosnmp.GetBulkRequest, names: names, values: n / copies}, h)
		t := SizeTry{Asked: n, State: got.state, TookMs: ms(got.took)}
		if got.state != Answered {
			t.About = held.Octets + int(each*float64(n-held.Values))
			s.Tries = append(s.Tries, t)
			return t, got.state == Silent
		}
		if p == nil || refusal(got.head, p) != "" || p.Error != gosnmp.NoError {
			t.State = Denied
			if p != nil && p.Error == gosnmp.TooBig {
				s.Cut = held.Values // it says so instead of cutting it
			}
			s.Tries = append(s.Tries, t)
			return t, false
		}
		slowest = max(slowest, got.took)
		t.Octets = len(got.msg)
		for _, o := range p.Variables {
			if !none(o) {
				t.Values++
			}
		}
		s.Tries = append(s.Tries, t)
		if t.Values == 0 {
			return t, false
		}
		if t.Octets > held.Octets {
			held = t
			s.Held = t.Octets
		}
		each = float64(t.Octets) / float64(t.Values)
		switch ended := t.Values < len(p.Variables); {
		case t.Values >= n:
		case ended && all == 0:
			all = t.Values
		case ended:
		default:
			s.Cut = t.Values
			return t, false
		}
		return t, true
	}
	_, on := one(10, h)
	give()
	for i := 0; on && i < len(aims) && ctx.Err() == nil; i++ {
		if aims[i] <= held.Octets {
			continue
		}
		n := held.Values + int(float64(aims[i]-held.Octets)/each) + 1
		if n > mostValues {
			break
		}
		had := all
		var t SizeTry
		if t, on = one(n, h); t.State == Silent {
			broke = t
			give()
			break
		}
		if on && all > 0 && had == 0 {
			// It ended before the size that was wanted: the same again, several times over.
			i--
		} else if on && t.Octets < aims[i]*7/10 && all > 0 && copies == 60 {
			s.Short = true
			break
		}
		give()
	}
	if broke.State == Silent {
		// Where it stops, between the two. An answer that is lost is told from one that is
		// thrown away by asking again, and no longer waited for than the largest took.
		near := how{tries: 2, wait: min(h.wait, max(4*slowest+300*time.Millisecond, leastWait)), wide: h.wide}
		for range 6 {
			if broke.About-held.Octets < 60 || broke.Asked-held.Values <= copies || ctx.Err() != nil {
				break
			}
			t, going := one((held.Values+broke.Asked)/2, near)
			if t.State == Silent {
				broke = t
			} else if !going {
				break
			}
		}
		if ctx.Err() != nil {
			return
		}
		s.Broke, s.Values = max(broke.About, held.Octets+1), s.fits(d.longest(ctx, v, h))
	}
	if ctx.Err() == nil {
		give()
	}
}

// longs are where the values of a device are the longest, by their names or by their texts:
// the routes and the addresses of IPv6, what runs and what is installed, what ports, parts
// and neighbours are called. A walk goes through them as through the rest, and it is there
// that one asking for too many stops.
var longs = []string{mib2 + ".4.24.7", mib2 + ".4.24.4", mib2 + ".4.34.1", mib2 + ".25.4.2.1.5", mib2 + ".25.6.3.1.2",
	mib2 + ".2.2.1.2", mib2 + ".47.1.1.1.1.2", "1.0.8802.1.1.2.1.4.1.1.10"}

// longest is how many octets a value takes in the worst of those the device has, a few of
// each being asked for.
func (d *diagnosis) longest(ctx context.Context, v *voice, h how) float64 {
	each := 0.0
	h.tries = 2
	for _, oid := range longs {
		_, p := d.put(ctx, v, question{kind: gosnmp.GetBulkRequest, names: []string{"." + oid}, values: 5}, h)
		if ctx.Err() != nil {
			break
		}
		if p == nil || p.Error != gosnmp.NoError {
			continue
		}
		for _, o := range p.Variables {
			if !none(o) {
				each = max(each, float64(octetsOf(o)))
			}
		}
	}
	return each
}

// octetsOf is about how many octets a value takes in a message, its name with it: an arc
// takes one or two, and a number seldom more than five.
func octetsOf(o gosnmp.SnmpPDU) int {
	n := 8
	for arc := range strings.SplitSeq(strings.TrimPrefix(o.Name, "."), ".") {
		if n++; len(arc) > 2 && arc > "127" || len(arc) > 3 {
			n++
		}
	}
	switch v := o.Value.(type) {
	case []byte:
		n += len(v)
	case string:
		n += len(v)/2 + 1
	default:
		n += 5
	}
	return n
}

// fits is how many values fit an answer that comes back, when each is as long as the longest
// of the device: a walk that asks for fewer takes longer, one that asks for more stops.
func (s *Size) fits(each float64) int {
	for _, t := range s.Tries {
		if t.Values > 0 {
			each = max(each, float64(t.Octets)/float64(t.Values))
		}
	}
	if each == 0 {
		return 0
	}
	n := int(float64(s.Held-60) / each) // what goes around the values takes the sixty
	if n > 10 {
		n -= n % 5
	}
	return min(max(n, 1), mostWalked)
}
