package snmpdiag

import (
	"math"
	"net/netip"
	"slices"
	"strings"

	"SnmpLens/pkg/finding"
)

// The findings are the grade and the words of all tools.
type (
	Finding = finding.Finding
	Grade   = finding.Grade
)

const (
	Good = finding.Good
	Note = finding.Note
	Warn = finding.Warn
	Bad  = finding.Bad
)

// worst is where the counters of SNMPv3 stop: an engine that has started so often refuses
// every signed message until it is set up again (RFC 3414, 2.2.2).
const worst = math.MaxInt32

// onePacket is the most octets an answer has that is not cut in pieces on an Ethernet.
func onePacket(address string) int {
	if a, err := netip.ParseAddr(address); err == nil && a.Is6() {
		return 1452
	}
	return 1472
}

// judge says what is wrong, the worst first, and what there is to do about it. Each code is
// a sentence the window has, and what is not known is said as such: silence is no refusal.
func (r *Report) judge() []Finding {
	var out []Finding
	say := func(g Grade, code string, args ...any) { out = append(out, Finding{Grade: g, Code: code, Args: args}) }
	switch r.Unusable {
	case "community":
		say(Bad, "noCommunity")
	case "user":
		say(Bad, "noUser")
	case "protocol":
		say(Bad, "noProtocol")
	case "authPass":
		say(Bad, "noAuthPass")
	case "privPass":
		say(Bad, "noPrivPass")
	}
	spoken := r.Spoken()
	if spoken == nil && r.Unusable == "" {
		r.unanswered(say)
	}
	if spoken != nil {
		r.answered(say, spoken)
	}
	r.exposed(say, spoken)
	if off := r.notAsked(); off != "" {
		say(Note, "notAsked", "versions", off)
	}
	slices.SortStableFunc(out, func(a, b Finding) int { return int(b.Grade) - int(a.Grade) })
	return out
}

type sayer = func(Grade, string, ...any)

// notAsked are the versions left out because they are switched off, "" when none was.
func (r *Report) notAsked() string {
	if len(r.Off) == 0 {
		return ""
	}
	return "SNMP" + strings.Join(r.Off, ", SNMP")
}

// unanswered is a device that takes the identifiers in no version.
func (r *Report) unanswered(say sayer) {
	states := map[string]bool{}
	if r.Engine != nil {
		states[r.Engine.State] = true
	}
	for _, t := range r.Versions {
		states[t.State] = true
	}
	user, noEngine := r.tryOf("v3"), slices.Contains(r.Off, "v3")
	ways := 2 // v1 and v2c
	for _, v := range r.Off {
		if v != "v3" {
			ways--
		}
	}
	denied := slices.IndexFunc(r.Versions, func(t Try) bool { return t.State == Denied })
	switch {
	case states[Refused]:
		say(Bad, "closed", "port", r.Port)
	case states[Unreachable] && r.Echo == nil:
	case states[Unreachable] && r.Echo.Back > 0:
		// An echo goes there: it is a firewall that says there is no way for this.
		say(Bad, "wayRefused", "port", r.Port)
	case states[Unreachable]:
		say(Bad, "noWay", "address", r.Address)
	case states[Failed]:
		why := ""
		if r.Engine != nil {
			why = r.Engine.Err
		}
		for _, t := range r.Versions {
			why = cmpOr(why, t.Err)
		}
		say(Bad, "notSent", "error", why)
	case r.Engine == nil && !noEngine || r.As.Version != "v3" && len(r.Versions) < ways || r.As.Version == "v3" && r.Engine.State == Answered && user == nil:
		// The answers are not all in.
	case denied >= 0:
		r.refused(say, &r.Versions[denied])
	case states[Denied]:
		say(Bad, "oddAnswer")
	case r.Engine != nil && r.Engine.State == Answered:
		if from := r.Engine.From; from != "" {
			say(Bad, "otherAddress", "address", from, "asked", r.Address)
		}
		switch {
		case user == nil:
			say(Bad, "communitySilent", "from", r.From)
		case r.Bare != nil && r.Bare.State == Denied && r.Bare.Why != WhyAccess:
			r.refused(say, r.Bare)
		case r.Bare != nil && r.Bare.State != Silent:
			say(Bad, "wrongContext")
		case slices.ContainsFunc(r.Lower, func(t Try) bool { return t.Level == "AuthNoPriv" && (t.ok() || t.Why == WhyAccess) }):
			// Signed alone it is answered, so what the device cannot read is what is encrypted.
			say(Bad, "cryptSilent", "protocol", r.As.Priv)
		default:
			say(Bad, "userSilent", "from", r.From)
		}
	case r.Echo == nil:
	case r.Echo.Back > 0:
		if r.As.Version == "v3" {
			say(Bad, "engineSilent", "port", r.Port, "from", r.From)
		} else {
			say(Bad, "portSilent", "port", r.Port, "from", r.From)
		}
	case r.Echo.Err != "":
		say(Bad, "allSilentNoEcho", "port", r.Port, "from", r.From)
	default:
		say(Bad, "allSilent", "port", r.Port, "from", r.From)
	}
}

// refused is an SNMPv3 user the device names a reason to refuse.
func (r *Report) refused(say sayer, t *Try) {
	switch t.Why {
	case WhyUser:
		say(Bad, "unknownUser")
	case WhyDigest:
		say(Bad, "wrongAuth", "protocol", r.As.Auth)
	case WhyCrypt:
		// A device that decrypts before it looks at the signature says this of either.
		if slices.ContainsFunc(r.Lower, func(t Try) bool { return t.Why == WhyDigest }) {
			say(Bad, "wrongAuth", "protocol", r.As.Auth)
		} else {
			say(Bad, "wrongPriv", "protocol", r.As.Priv)
		}
	case WhyLevel:
		say(Bad, "wrongLevel", "level", t.Level)
		for _, l := range r.Lower {
			if l.ok() {
				say(Note, "takesLevel", "level", l.Level)
				break
			}
		}
	case WhyWindow:
		if r.Engine != nil && r.Engine.Boots >= worst {
			say(Bad, "bootsFull")
		} else {
			say(Bad, "wrongTime")
		}
	case WhyEngine:
		say(Bad, "twoEngines")
	case WhyContext:
		say(Bad, "wrongContext")
	case WhyAccess:
		say(Bad, "noAccess", "level", t.Level)
	case WhyForged:
		say(Bad, "forged")
	default:
		say(Bad, "oddAnswer")
	}
}

// answered is a device that takes the identifiers: in what version, how well, and how much
// they open.
func (r *Report) answered(say sayer, spoken *Try) {
	if spoken.From != "" {
		say(Bad, "otherAddress", "address", spoken.From, "asked", r.Address)
	}
	late := spoken.TookMs > r.WaitMs
	if late {
		say(Bad, "late", "took", spoken.TookMs, "wait", whole(r.WaitMs)/1000)
	}
	if asked := r.tryOf(r.As.Version); asked != nil && !asked.ok() && asked.State != Stopped {
		say(Bad, "otherVersion", "version", r.As.Version, "answers", spoken.Version)
	}
	if !late && spoken.From == "" {
		say(Good, "answers", "version", spoken.Version, "took", spoken.TookMs)
	}
	if s := r.Speed; s != nil && s.Lost > 0 {
		say(Warn, "lost", "lost", s.Lost, "of", s.Sent)
	}
	if s := r.Speed; s != nil && !late && s.MostMs > r.WaitMs/2 {
		say(Warn, "slow", "took", s.MostMs, "wait", whole(r.WaitMs)/1000)
	}
	r.opened(say, spoken)
	r.sized(say)
}

func (r *Report) opened(say sayer, spoken *Try) {
	if len(r.Opens) == 0 {
		return
	}
	sees := map[string]string{}
	open := 0
	for _, s := range r.Opens {
		if sees[s.Name] = s.State; s.State == Answered {
			open++
		}
	}
	all := len(subtrees)
	if spoken.Version == "v1" {
		all--
	}
	switch {
	case len(r.Opens) < all && open == 0, sees[SeesInterfaces] == "":
		return // they are not all in
	case open == 0:
		say(Bad, "seesNothing")
	case len(r.Opens) == all && open == 1 && sees[SeesSystem] == Answered:
		say(Warn, "seesSystem")
	case sees[SeesInterfaces] == Answered && spoken.Version == "v1":
		say(Warn, "v1Counters")
	case sees[SeesInterfaces] == Answered && sees[SeesCounters64] == Nothing:
		say(Warn, "noCounters64")
	}
}

func (r *Report) sized(say sayer) {
	s := r.Size
	if s == nil || s.Held == 0 {
		return
	}
	one := onePacket(r.Address)
	switch {
	case s.Broke > 0 && s.Held > one:
		say(Warn, "largeLost", "held", s.Held, "broke", s.Broke)
	case s.Broke > 0 && r.Walk > 0 && r.Walk <= s.Values:
		// What a walk asks for already fits.
		say(Warn, "piecesSpared", "held", s.Held, "values", s.Values, "walk", r.Walk)
	case s.Broke > 0:
		say(Bad, "piecesLost", "held", s.Held, "values", s.Values)
	case s.Cut > 0:
		say(Good, "cutsItself", "octets", s.Held, "values", s.Cut)
	case s.Held > one:
		say(Good, "piecesPass", "octets", s.Held)
	}
}

// exposed is what the device lets others read, or take: of the identifiers and not of whether
// it answers them.
func (r *Report) exposed(say sayer, spoken *Try) {
	engine := r.Engine != nil && r.Engine.State == Answered
	switch {
	case r.As.Version == "v3" || spoken == nil:
	case r.Engine == nil:
		// Whether it has SNMPv3 is not known yet, or was not waited for.
	case engine:
		say(Warn, "clearHasV3")
	default:
		say(Warn, "clear")
	}
	open := func(level string) bool {
		return spoken != nil && slices.ContainsFunc(r.Lower, func(t Try) bool { return t.Level == level && t.ok() && !t.Empty })
	}
	switch {
	case open("NoAuthNoPriv"):
		say(Warn, "openUnsigned")
	case open("AuthNoPriv"):
		say(Warn, "openUnencrypted")
	}
	if r.As.Version == "v3" {
		switch r.As.Level {
		case "NoAuthNoPriv":
			say(Warn, "noSecret")
		case "AuthNoPriv":
			say(Note, "notEncrypted")
		}
		if r.As.Auth == "MD5" {
			say(Warn, "md5")
		}
		if r.As.Priv == "DES" {
			say(Warn, "des")
		}
	}
}

func whole(v float64) int { return int(math.Round(v)) }

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
