package radius

import (
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/finding"
)

// What it came to.
const (
	Accepted    = "accepted"
	Rejected    = "rejected"
	Challenged  = "challenged" // it asks for something else, a code most of the time
	Alive       = "alive"      // the answer to Status-Server
	Silent      = "silent"
	Refused     = "refused"     // nothing listens there
	Unreachable = "unreachable" // it could not be sent
	Secret      = "secret"      // what answers has another secret
	Unreadable  = "unreadable"  // what answers does not speak RADIUS
	Closed      = "closed"      // the server ended RadSec
	LinkFailed  = "link"        // RadSec could not be opened
	Distrusted  = "distrusted"  // its certificate is not to be trusted, and nothing was given
	Broken      = "broken"      // an exchange of EAP that does not follow
)

// Where EAP was when it ended.
const (
	PhaseName   = "name"   // only a name was given
	PhaseMethod = "method" // it was told which method is wanted
	PhaseTLS    = "tls"    // the tunnel was being opened
	PhaseInner  = "inner"  // the account was given
)

// What became of the keys that the server gives to an access point.
const (
	KeysGood      = "good"
	KeysMissing   = "missing"
	KeysDifferent = "different"
	KeysUnknown   = "unchecked" // the version of TLS gives no way to know
)

// Round is a packet, and what answered it.
type Round struct {
	Sent string `json:"sent"`
	// Said is what it carries of EAP, and Back what the answer does.
	Said     string        `json:"said,omitempty"`
	Octets   int           `json:"octets"`
	Tries    int           `json:"tries"` // how many times the same was sent
	Answer   string        `json:"answer,omitempty"`
	Back     string        `json:"back,omitempty"`
	Received int           `json:"received,omitempty"`
	Took     time.Duration `json:"took"`
	Why      string        `json:"why,omitempty"` // no answer to be believed
	// Signed says that the answer has a Message-Authenticator.
	Signed bool `json:"signed,omitempty"`
	// Foreign are answers signed with another secret, and Unread what is no answer at all.
	Foreign int `json:"foreign,omitempty"`
	Unread  int `json:"unread,omitempty"`
}

// Finding is something to know about a server or an account.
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

// Report is what a try came to. Neither the password, nor the secret, nor a key is in it.
// Whoever is given one while it goes on may keep it: nothing in it is written again.
type Report struct {
	Server    string        `json:"server"`
	Address   string        `json:"address"`
	Addresses []string      `json:"addresses,omitempty"`
	Port      int           `json:"port"`
	TLS       bool          `json:"tls,omitempty"`
	Method    string        `json:"method"`
	User      string        `json:"user,omitempty"`
	Outer     string        `json:"outer,omitempty"`
	At        time.Time     `json:"at"`
	Took      time.Duration `json:"took"`
	Outcome   string        `json:"outcome,omitempty"`
	Phase     string        `json:"phase,omitempty"`
	// Link is what the server showed to open RadSec, and Tunnel what it showed inside EAP.
	Link   *Shown `json:"link,omitempty"`
	Tunnel *Shown `json:"tunnel,omitempty"`
	MTU    int    `json:"mtu,omitempty"` // what the server was told of the size of its packets
	// Sent is what was said of whoever asks, Attributes what the server decided with, and
	// Message what it says to the person.
	Sent       []Attribute `json:"sent,omitempty"`
	Attributes []Attribute `json:"attributes,omitempty"`
	Message    string      `json:"message,omitempty"`
	// VLAN is where the server puts who comes in, and Whole says that the answer has all that
	// a switch wants to do it.
	VLAN  string `json:"vlan,omitempty"`
	Whole bool   `json:"whole,omitempty"`
	Keys  string `json:"keys,omitempty"`
	// State goes back with the answer to what the server asks.
	State []byte `json:"state,omitempty"`
	// Offered is another method the server began with, and Wanted one it asked for inside the
	// tunnel.
	Offered string `json:"offered,omitempty"`
	Wanted  string `json:"wanted,omitempty"`
	// ChapError is why MS-CHAPv2 failed, by the number of Windows, and Proven says that the
	// server showed that it knows the password as well.
	ChapError int  `json:"chapError,omitempty"`
	Proven    bool `json:"proven,omitempty"`
	// Unbound says that who is in the tunnel is not who answered inside it.
	Unbound bool `json:"unbound,omitempty"`
	// Unsigned says that an answer had no Message-Authenticator, and NoSuccess that EAP did
	// not end with a success.
	Unsigned  bool `json:"unsigned,omitempty"`
	NoSuccess bool `json:"noSuccess,omitempty"`
	// Alert is what the server says is wrong with TLS (RFC 8446, 6), Failed that this side
	// ended it, and Detail either in words.
	Alert    int       `json:"alert,omitempty"`
	Failed   bool      `json:"failed,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Rounds   []Round   `json:"rounds,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
	Done     bool      `json:"done,omitempty"`
}

const (
	soon = 14 * 24 * time.Hour
	// slow is what an access point begins to send again after, and what people notice.
	slow = time.Second
	// large is a packet that is cut in two on the way, and around what RADIUS puts around EAP.
	large  = 1472
	around = 120
)

// judge says what is to be known: what it came to and why, then the rest, the worst first.
func (r *Report) judge(now time.Time) []Finding {
	var first, rest []Finding
	say := func(g Grade, code string, args ...any) {
		first = append(first, Finding{Grade: g, Code: code, Args: args})
	}
	also := func(g Grade, code string, args ...any) {
		rest = append(rest, Finding{Grade: g, Code: code, Args: args})
	}
	last := Round{}
	if n := len(r.Rounds); n > 0 {
		last = r.Rounds[n-1]
	}
	switch r.Outcome {
	case Accepted:
		say(Good, "accepted", "user", r.User, "ms", inMS(r.Took))
	case Alive:
		say(Good, "alive", "ms", inMS(r.Took))
	case Rejected:
		say(Bad, "rejected", "user", r.User)
		r.whyRejected(say)
	case Challenged:
		say(Note, "challenged")
	case Silent:
		switch {
		case r.Method == Status:
			say(Bad, "status.silent", "n", last.Tries, "ms", inMS(last.Took))
		case len(r.Rounds) < 2:
			say(Bad, "silent", "n", last.Tries, "ms", inMS(last.Took))
		case last.Octets > large:
			say(Bad, "stalled.sent", "octets", last.Octets)
		case r.Phase == PhaseTLS && r.MTU+around > large && r.largest() <= large:
			say(Bad, "stalled.large", "n", len(r.Rounds))
		default:
			say(Bad, "stalled", "n", len(r.Rounds))
		}
	case Refused:
		say(Bad, "refused", "port", r.Port)
	case Unreachable:
		say(Bad, "unreachable", "detail", r.Detail)
	case Secret:
		say(Bad, "secret")
	case Unreadable:
		say(Bad, "unreadable")
	case Closed:
		say(Bad, "closed")
	case LinkFailed:
		say(Bad, "link.failed", "detail", r.Detail)
	case Distrusted:
		say(Bad, "distrusted")
	case Broken:
		say(Bad, "broken", "detail", r.Detail)
	}
	if r.Alert != 0 {
		alert := "alert.other"
		switch r.Alert {
		case 42, 43, 46:
			alert = "alert.certificate"
		case 44:
			alert = "alert.revoked"
		case 45:
			alert = "alert.expired"
		case 48:
			alert = "alert.authority"
		case 40, 71:
			alert = "alert.handshake"
		case 70:
			alert = "alert.version"
		case 116:
			alert = "alert.required"
		}
		say(Bad, alert, "detail", r.Detail)
	}
	if r.Failed {
		say(Bad, "tls.failed", "detail", r.Detail)
	}
	if r.Outcome == Accepted {
		r.howAccepted(also)
	}
	if r.Unbound {
		also(Bad, "unbound")
	}
	if r.Unsigned {
		if InTunnel(r.Method) {
			also(Bad, "unsigned.eap")
		} else {
			also(Warn, "unsigned")
		}
	}
	if worst := r.slowest(); worst > slow {
		also(Warn, "slow", "ms", inMS(worst))
	}
	r.Link.judge(true, now, also)
	r.Tunnel.judge(false, now, also)
	slices.SortStableFunc(rest, func(a, b Finding) int { return int(b.Grade - a.Grade) })
	return append(first, rest...)
}

// What a finding says crosses as JSON, and is worded there.
func inMS(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
func day(t time.Time) string       { return t.UTC().Format(time.DateOnly) }

func (r *Report) whyRejected(say func(Grade, string, ...any)) {
	switch r.ChapError {
	case 0:
	case 646:
		say(Bad, "chap.hours")
	case 647:
		say(Bad, "chap.disabled")
	case 648:
		say(Bad, "chap.expired")
	case 649:
		say(Bad, "chap.dialin")
	case 691:
		say(Bad, "chap.password")
	default:
		say(Bad, "chap.other", "code", r.ChapError)
	}
	switch {
	case r.Alert != 0, r.Failed, r.ChapError != 0:
	case r.Phase == PhaseName:
		say(Note, "rejected.name")
	case r.Phase == PhaseMethod:
		say(Note, "rejected.method", "offered", r.Offered)
	case r.Phase == PhaseTLS:
		say(Note, "rejected.tls")
	case r.Method == EAPTLS:
		say(Note, "rejected.certificate")
	case r.Wanted != "":
		say(Note, "rejected.inner", "offered", r.Wanted)
	default:
		say(Note, "rejected.account")
	}
}

func (r *Report) howAccepted(also func(Grade, string, ...any)) {
	inTunnel := InTunnel(r.Method)
	switch {
	case inTunnel && r.Phase != PhaseInner:
		also(Bad, "unasked")
	case !r.Proven && (r.Method == PEAP || r.Method == TTLSMSCHAP || r.Method == MSCHAP):
		also(Bad, "unproven")
	}
	if inTunnel && r.NoSuccess {
		also(Bad, "noSuccess")
	}
	switch r.Keys {
	case KeysGood:
		also(Good, "keys.good")
	case KeysMissing:
		also(Bad, "keys.missing")
	case KeysDifferent:
		also(Bad, "keys.different")
	case KeysUnknown:
		also(Note, "keys.unchecked")
	}
	switch {
	case r.VLAN != "" && r.Whole:
		also(Good, "vlan", "vlan", r.VLAN)
	case r.VLAN != "":
		also(Warn, "vlan.partial", "vlan", r.VLAN)
	}
}

// largest is the largest packet the server sent.
func (r *Report) largest() (n int) {
	for _, a := range r.Rounds {
		n = max(n, a.Received)
	}
	return n
}

// slowest is the answer that took the longest. The last does not count when it is a refusal,
// which servers hold back for a second on purpose.
func (r *Report) slowest() (d time.Duration) {
	for i, a := range r.Rounds {
		if a.Answer != "" && (i < len(r.Rounds)-1 || r.Outcome != Rejected) {
			d = max(d, a.Took)
		}
	}
	return d
}

func (s *Shown) judge(link bool, now time.Time, also func(Grade, string, ...any)) {
	if s == nil || len(s.Certificates) == 0 {
		return
	}
	leaf := s.Certificates[0]
	say := func(g Grade, code string, args ...any) { also(g, code, append(args, "link", link)...) }
	for _, why := range s.Refused {
		switch why {
		case CertExpired:
			if now.Before(leaf.From) {
				say(Bad, "cert.early", "from", day(leaf.From))
			} else if now.After(leaf.Until) {
				say(Bad, "cert.expired", "until", day(leaf.Until))
			} else {
				say(Bad, "cert.chainExpired")
			}
		case CertAuthority:
			if s.Alone {
				say(Bad, "cert.alone", "issuer", leaf.Issuer)
			} else {
				say(Bad, "cert.authority", "issuer", leaf.Issuer)
			}
		case CertName:
			names := strings.Join(leaf.Names, ", ")
			if names == "" {
				names = leaf.Subject
			}
			say(Bad, "cert.name", "name", s.Name, "names", names)
		case CertUnnamed:
			say(Note, "cert.unnamed")
		case CertUsage:
			say(Bad, "cert.usage")
		case CertWeak:
			say(Bad, "cert.unsafe", "how", s.WeakSign)
		}
	}
	switch s.By {
	case ByPerson:
		say(Note, "cert.pinned")
	case BySystem:
		say(Good, "cert.system", "name", s.Name)
	case ByGiven:
		say(Good, "cert.given", "name", s.Name)
	}
	if left := leaf.Until.Sub(now); left > 0 && left < soon {
		say(Warn, "cert.soon", "days", int(left.Hours()/24))
	}
	if s.OnlyCN {
		say(Warn, "cert.onlyCN")
	}
	if s.WeakKey != 0 {
		say(Warn, "cert.weakKey", "bits", s.WeakKey)
	}
	if s.WeakSign != "" && !slices.Contains(s.Refused, CertWeak) {
		say(Warn, "cert.weakSignature", "how", s.WeakSign)
	}
	if s.Old {
		say(Warn, "tls.old", "version", s.Version)
	}
	if s.Others {
		say(Warn, "client.others")
	}
	if link && s.Bare {
		say(Note, "client.asked")
	}
}
