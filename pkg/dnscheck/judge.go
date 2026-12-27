//go:build !js

package dnscheck

import (
	"slices"
	"strings"
	"time"
)

// What is concluded of a check: a page of a browser makes none, and shows none but those of others.

type findings []Finding

func (f *findings) say(g Grade, code string, args ...any) {
	*f = append(*f, Finding{Grade: g, Code: code, Args: args})
}

// judge says what there is to know, the worst first.
func (r *Report) judge(q *Request) []Finding {
	var f findings
	r.judgeAnswers(&f, q)
	r.judgeServers(&f, q)
	r.judgeWay(&f)
	r.judgeTrust(&f)
	r.judgeExams(&f)
	slices.SortStableFunc(f, func(a, b Finding) int { return int(b.Grade - a.Grade) })
	return f
}

func (r *Report) judgeAnswers(f *findings, q *Request) {
	found, records, empty, name := []string{}, 0, []string{}, bare(r.Asked)
	for _, typ := range r.Types {
		a := r.Main(typ)
		if a == nil || !a.Good() {
			continue
		}
		switch has := a.count(); {
		case a.Code == "NXDOMAIN":
			if last := a.leads(); last != "" {
				f.say(Warn, "aliasNoName", "name", name, "alias", last)
			} else {
				f.say(Warn, "noName", "name", name, "server", a.Server)
			}
			return // of whatever type
		case has > 0:
			if found, records = append(found, typ), records+has; a.Cut {
				f.say(Warn, "cut", "server", a.Server)
			}
		case a.Recursive || a.Authoritative:
			empty = append(empty, typ)
		default:
			f.say(Warn, "elsewhere", "server", a.Server)
			return
		}
	}
	switch {
	case len(found) > 0:
		f.say(Good, "found", "count", records, "name", name, "types", strings.Join(found, ", "))
	case len(empty) > 0:
		f.say(Note, "noData", "name", name, "types", strings.Join(empty, ", "))
	}
}

// count is how many records are of the type asked for: an alias on the way is none.
func (a *Answer) count() int {
	n := 0
	for _, r := range a.Records {
		if r.Type == a.Type {
			n++
		}
	}
	return n
}

// leads is what the name is another name of, at the end of them; empty for none.
func (a *Answer) leads() string {
	last := ""
	for _, r := range a.Records {
		if r.Type == "CNAME" {
			last = bare(r.Value)
		}
	}
	return last
}

// bare is a name without its last dot, as people write it.
func bare(name string) string {
	if name == "." {
		return name
	}
	return strings.TrimSuffix(name, ".")
}

func (r *Report) judgeServers(f *findings, q *Request) {
	// Of each server, the best it did: one that answers one type of eight is there.
	best, order := map[string]*Answer{}, []string{}
	grade, good := Bad, 0
	for i := range r.Answers {
		a := &r.Answers[i]
		if b := best[a.Server]; b == nil {
			best[a.Server], order = a, append(order, a.Server)
		} else if a.Good() && !b.Good() || a.Code != "" && b.Code == "" {
			best[a.Server] = a
		}
	}
	for _, a := range best {
		if a.Good() {
			grade = Warn // the others are enough to know
			good++
		}
	}
	for _, server := range order {
		switch a := best[server]; {
		case a.Good():
		case a.Code == "SERVFAIL" && !q.Secure:
			f.say(grade, "servfail", "server", server)
		case a.Code == "SERVFAIL":
			f.say(grade, "servfailSeen", "server", server)
		case a.Code == "REFUSED", a.Code == "NOTAUTH":
			f.say(grade, "refused", "server", server)
		case a.Code != "":
			f.say(grade, "code", "server", server, "code", a.Code)
		case a.Why == Closed:
			f.say(grade, "closed", "server", server)
		case a.Why == Dropped:
			f.say(grade, "dropped", "server", server)
		case a.Why == Unreachable:
			f.say(grade, "unreachable", "server", server)
		case a.Why == NoAddress:
			f.say(grade, "noAddress", "server", server)
		case a.Why == Unreadable:
			f.say(grade, "unreadable", "server", server)
		case a.Why == NoTLS:
			f.say(grade, "noTLS", "server", server)
		case a.Why == NoPage:
			f.say(grade, "noPage", "server", server, "detail", a.Detail)
		default:
			f.say(grade, "silent", "server", server)
		}
		if a := best[server]; !a.Good() && len(a.Reasons) > 0 {
			f.say(grade, "reason", "server", server, "reason", strings.Join(a.Reasons, "; "))
		}
	}
	for _, s := range r.Secured {
		switch s.Refused {
		case "":
		case CertExpired:
			f.say(Bad, "certExpired", "server", s.Server)
		case CertName:
			f.say(Bad, "certName", "server", s.Server)
		case CertAuthority:
			f.say(Bad, "certAuthority", "server", s.Server)
		default:
			f.say(Bad, "certOther", "server", s.Server)
		}
	}
	differ := false
	for i, g := range r.Groups {
		if i == 0 || r.Groups[i-1].Type != g.Type {
			continue // what most say
		}
		differ = true
		main := r.Groups[slices.IndexFunc(r.Groups, func(o Group) bool { return o.Type == g.Type })]
		servers := strings.Join(g.Servers, ", ")
		switch served := g.Type == "A" || g.Type == "AAAA" || g.Type == "HTTPS"; {
		case g.Own && main.Own:
			f.say(Warn, "ownDiffer", "type", g.Type, "servers", servers)
		case served && g.Code == main.Code && len(g.Values) > 0 && len(main.Values) > 0:
			// A name that is served from several places has not the same address everywhere.
			f.say(Note, "differPlace", "type", g.Type, "servers", servers)
		default:
			f.say(Warn, "differ", "type", g.Type, "servers", servers)
		}
	}
	if good > 1 && !differ && len(r.Groups) > 0 {
		f.say(Good, "same", "count", good)
	}
	late, given := false, 0
	newest := newest(r.Serials)
	for _, s := range r.Serials {
		if s.Why == "" {
			given++
		}
		if s.Late {
			late = true
			f.say(Warn, "late", "server", s.Server, "serial", s.Serial, "newest", newest)
		}
	}
	if given > 1 && !late {
		f.say(Good, "serials", "count", given, "serial", newest)
	}
}

func (r *Report) judgeWay(f *findings) {
	if len(r.Steps) == 0 {
		return
	}
	for _, s := range r.Steps {
		zone := bare(s.Zone)
		for _, h := range s.Asked {
			switch {
			case h.Lame:
				f.say(Warn, "lame", "server", bare(h.Server), "zone", zone)
			case h.Code != "" && h.Code != "NOERROR" && h.Code != "NXDOMAIN":
				f.say(Warn, "wayCode", "server", bare(h.Server), "zone", zone, "code", h.Code)
			case h.Why == Unreachable, h.Why == "" || s.Result == Stuck:
				// Said below of the zone, or of this computer and not of the server.
			default:
				f.say(Warn, "waySilent", "server", bare(h.Server), "zone", zone)
			}
		}
		if len(s.Own) > 0 {
			above, own := without(s.Above, s.Own), without(s.Own, s.Above)
			if len(above) > 0 {
				f.say(Warn, "onlyAbove", "zone", zone, "servers", strings.Join(above, ", "))
			}
			if len(own) > 0 {
				f.say(Warn, "onlyOwn", "zone", zone, "servers", strings.Join(own, ", "))
			}
		}
		if len(s.NoGlue) > 0 {
			f.say(Warn, "noGlue", "zone", zone, "servers", strings.Join(bares(s.NoGlue), ", "))
		}
		if len(s.Nowhere) > 0 {
			f.say(Warn, "nowhere", "zone", zone, "servers", strings.Join(bares(s.Nowhere), ", "))
		}
		if s.Circle {
			f.say(Bad, "circle", "zone", zone)
		}
	}
	last := r.Steps[len(r.Steps)-1]
	switch {
	case r.Bounded:
		f.say(Note, "bounded")
	case last.Result == Stuck && last.Zone == ".":
		f.say(Note, "noRoot")
	case last.Result == Stuck && !last.Circle:
		f.say(Bad, "stuck", "zone", bare(last.Zone))
	case r.Reached != nil:
		f.say(Good, "way", "count", len(r.Steps), "zone", bare(last.Zone))
	case last.Result == Alias && r.Done:
		f.say(Bad, "aliasCircle", "name", bare(last.Next))
	}
	if r.Reached == nil || last.Result == Stuck {
		return
	}
	// The servers at the end were asked beside each other, and may not say the same.
	own, other := []saying{r.Reached.said}, []string{}
	for _, h := range last.Asked {
		if h.said.code == "" {
			continue
		}
		s := h.said
		if last.Name != r.Asked {
			s.alias = r.Reached.said.alias // the one that led here
		}
		if own = append(own, s); !s.same(r.Reached.said) {
			other = append(other, h.Server)
		}
	}
	if len(other) > 0 && !slices.ContainsFunc(*f, func(x Finding) bool { return x.Code == "ownDiffer" }) {
		f.say(Warn, "ownDiffer", "type", r.Reached.Type, "servers", strings.Join(other, ", "))
	}
	// What those who are asked every day say is held to what the zone itself does.
	for i := range r.Answers {
		a := &r.Answers[i]
		if a.Type != r.Reached.Type || !a.Good() || a.Origin == Zone || a.count() == 0 && !a.Recursive && !a.Authoritative {
			continue
		}
		if !slices.ContainsFunc(own, a.said.same) {
			f.say(Note, "wayDiffers", "server", a.Server)
			break
		}
	}
}

// without is the names of one list that are not in another.
func without(list, other []string) []string {
	var out []string
	for _, n := range list {
		if !slices.ContainsFunc(other, func(o string) bool { return strings.EqualFold(n, o) }) {
			out = append(out, bare(n))
		}
	}
	return out
}

func bares(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = bare(n)
	}
	return out
}

func (r *Report) judgeTrust(f *findings) {
	t := r.Trust
	if t == nil {
		return
	}
	if t.Bare != "" {
		f.say(Note, "bare", "server", t.Bare)
	}
	broke := func(why, what string, link bool) {
		switch why {
		case Expired:
			f.say(Bad, "expired", "zone", what)
		case Early:
			f.say(Bad, "early", "zone", what)
		case NoKey:
			if link {
				f.say(Bad, "noKey", "zone", what)
			} else {
				f.say(Bad, "noSigner", "zone", what)
			}
		case Unsigned:
			f.say(Bad, "unsigned", "zone", what)
		case NoProof:
			f.say(Bad, "noProof", "zone", what)
		case Alternative:
			f.say(Bad, "otherRoot")
		default:
			f.say(Bad, "forged", "zone", what)
		}
	}
	lost := func(why, what string) {
		switch why {
		case Untold:
			f.say(Note, "untold", "zone", what)
		case TooMuch:
			f.say(Note, "tooMuch", "zone", what)
		default:
			f.say(Note, "trustSilent", "zone", what)
		}
	}
	now, soon := r.At, map[string]bool{}
	aging := func(s *Signature, zone string) {
		// Some sign on the spot for a day or two, others for a month: what matters is that
		// the time to sign again has gone by.
		if s == nil || soon[zone] {
			return
		}
		if left, whole := s.Until.Sub(now), s.Until.Sub(s.From); left > 0 && left < whole/10 && left < 72*time.Hour {
			soon[zone] = true
			f.say(Warn, "soon", "zone", zone, "seconds", left.Seconds())
		}
	}
	for n, l := range t.Links {
		zone := bare(l.Zone)
		switch l.State {
		case Broken:
			broke(l.Why, zone, true)
		case Unknown:
			lost(l.Why, zone)
		case Insecure:
			f.say(Note, "insecure", "zone", zone)
		}
		if l.Rounds > maxRounds {
			f.say(Warn, "rounds", "zone", zone, "count", l.Rounds)
		}
		if l.State != Secure {
			continue
		}
		aging(l.Signature, zone)
		if i := slices.IndexFunc(l.Keys, func(k Key) bool { return k.Weak }); i >= 0 {
			f.say(Warn, "weakAlgorithm", "zone", zone, "algorithm", l.Keys[i].Algorithm)
		} else if n != len(t.Links)-1 {
			// The keys of the zones above are their owners' to choose.
		} else if i := slices.IndexFunc(l.Keys, func(k Key) bool { return k.Bits > 0 && k.Bits < 2048 && strings.HasPrefix(k.Algorithm, "RSA") }); i >= 0 {
			f.say(Note, "shortKey", "zone", zone, "bits", l.Keys[i].Bits)
		}
		if !slices.ContainsFunc(l.Digests, func(d Digest) bool { return d.Match && d.Kind != "SHA1" }) {
			f.say(Warn, "weakDigest", "zone", zone)
		}
	}
	for _, s := range t.Seals {
		switch what := bare(s.Name) + " " + s.Type; s.State {
		case Broken:
			broke(s.Why, what, false)
		case Unknown:
			lost(s.Why, what)
		case Insecure:
			f.say(Note, "optOut", "zone", bare(s.Zone), "name", bare(s.Name))
		default:
			aging(s.Signature, bare(s.Zone))
		}
	}
	if t.State == Secure {
		f.say(Good, "secure", "name", bare(r.Asked))
	}
	switch {
	case t.Checks == No && t.State == Broken:
		f.say(Warn, "believes", "server", t.Through)
	case t.Checks == No:
		f.say(Note, "unchecked", "server", t.Through)
	case t.Checks == Yes:
		f.say(Good, "checks", "server", t.Through)
	}
}

// maxRounds is how many times a zone may hash its names before those who check signatures
// take it for one that has none: BIND and Unbound stopped at 50 and 150.
const maxRounds = 50

func (r *Report) judgeExams(f *findings) {
	for _, e := range r.Exams {
		if e.Why != "" {
			if r.Main(r.Types[0]) == nil || !slices.ContainsFunc(r.Answers, func(a Answer) bool { return a.Server == e.Server }) {
				f.say(Bad, "silent", "server", e.Server)
			}
			continue
		}
		switch e.TCP {
		case Yes:
			f.say(Good, "tcp", "server", e.Server)
		case No:
			f.say(Warn, "noTCP", "server", e.Server)
		}
		if !e.EDNS {
			f.say(Note, "noEDNS", "server", e.Server)
		} else if e.Size > 4096 {
			f.say(Note, "large", "server", e.Server, "octets", e.Size)
		}
		switch {
		case e.Resolves == Yes && e.Public:
			f.say(Warn, "open", "server", e.Server)
		case e.Resolves == Yes:
			f.say(Good, "resolves", "server", e.Server)
		case e.Resolves == No:
			f.say(Good, "ownOnly", "server", e.Server)
		}
		switch {
		case e.Transfer == Yes && e.More:
			f.say(Warn, "transferMore", "server", e.Server, "zone", bare(e.Zone), "count", e.Records)
		case e.Transfer == Yes:
			f.say(Warn, "transfer", "server", e.Server, "zone", bare(e.Zone), "count", e.Records)
		case e.Transfer == No:
			f.say(Good, "noTransfer", "server", e.Server, "zone", bare(e.Zone))
		}
	}
}
