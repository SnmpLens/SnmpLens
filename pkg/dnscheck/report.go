package dnscheck

import (
	"net/netip"
	"slices"
	"time"

	"SnmpLens/pkg/finding"
)

// Why nothing came back, or what came back is no answer.
const (
	Silent      = "silent"      // nothing came in time
	Closed      = "closed"      // the address says that nothing listens there
	Dropped     = "dropped"     // it took the question, and hung up
	Unreachable = "unreachable" // it could not be sent
	Unreadable  = "unreadable"
	NoTLS       = "noTLS"  // the connection could not be made secret
	NoPage      = "noPage" // DNS over HTTPS: the page is another's, or refuses
	NoAddress   = "noAddress"
)

// Where a server that is asked comes from.
const (
	Typed  = "typed"
	System = "system"
	Zone   = "zone"
)

// What is wrong with a certificate.
const (
	CertExpired   = "certExpired"
	CertName      = "certName"
	CertAuthority = "certAuthority"
	CertOther     = "certOther"
)

// Record is one record of an answer.
type Record struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTL   uint32 `json:"ttl"`
	Value string `json:"value"`
	// Unicode is how the name in the value reads when it is written in punycode.
	Unicode string `json:"unicode,omitempty"`
}

// Answer is what one server said of one type.
type Answer struct {
	Server  string `json:"server"` // as it was named
	Address string `json:"address,omitempty"`
	Origin  string `json:"origin"`
	Over    string `json:"over"`
	Type    string `json:"type"`
	// Code is the response code as dig writes it, empty when nothing came, and Why then says so.
	Code   string `json:"code,omitempty"`
	Why    string `json:"why,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Authoritative says that the server holds the zone, rather than having asked, Recursive
	// that it asks others, and Checked that it says it checked the signatures.
	Authoritative bool `json:"authoritative,omitempty"`
	Recursive     bool `json:"recursive,omitempty"`
	Checked       bool `json:"checked,omitempty"`
	// Cut says that the answer is not whole: it did not fit, and TCP was refused.
	Cut     bool     `json:"cut,omitempty"`
	Records []Record `json:"records,omitempty"`
	// Authority is what it names when it has no record: the zone's SOA, or the servers to ask.
	Authority []Record `json:"authority,omitempty"`
	// Reasons are the server's own words for what went wrong (RFC 8914).
	Reasons []string      `json:"reasons,omitempty"`
	Octets  int           `json:"octets,omitempty"`
	Took    time.Duration `json:"took"`

	said saying // what is compared
}

// Certificate is what a server shows of who it is.
type Certificate struct {
	Subject string    `json:"subject"`
	Issuer  string    `json:"issuer"`
	Until   time.Time `json:"until"`
}

// Secured is a connection nobody on the way can read.
type Secured struct {
	Server  string        `json:"server"`
	Took    time.Duration `json:"took"` // to make it, before anything was asked
	Version string        `json:"version,omitempty"`
	// HTTP is the protocol of the page, for DNS over HTTPS.
	HTTP        string       `json:"http,omitempty"`
	Certificate *Certificate `json:"certificate,omitempty"`
	// Refused says what is wrong with the certificate, and Detail in the words of whoever
	// checked it. The question is asked all the same: what a stranger could have written is
	// shown with that said.
	Refused string `json:"refused,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// Group is the servers that say the same.
type Group struct {
	Type    string   `json:"type"`
	Code    string   `json:"code"`
	Values  []string `json:"values,omitempty"`
	Servers []string `json:"servers"`
	// Own says that one that holds the zone is among them.
	Own bool `json:"own,omitempty"`
}

// Serial is which version of the zone one of its servers has.
type Serial struct {
	Server  string `json:"server"`
	Address string `json:"address,omitempty"`
	Serial  uint32 `json:"serial,omitempty"`
	Why     string `json:"why,omitempty"` // it gave none
	Late    bool   `json:"late,omitempty"`
}

// What a step of the way ends with.
const (
	Referral = "referral"
	Found    = "answer"
	Alias    = "alias"
	NoData   = "nodata"
	NoName   = "nxdomain"
	Stuck    = "stuck"
)

// Hop is one server asked on the way.
type Hop struct {
	Server  string        `json:"server"`
	Address string        `json:"address,omitempty"`
	Took    time.Duration `json:"took"`
	Code    string        `json:"code,omitempty"`
	Why     string        `json:"why,omitempty"`
	// Lame says that it was named for the zone and does not hold it, whatever it answers.
	Lame bool `json:"lame,omitempty"`
	said saying
}

// Step is one zone on the way from the root.
type Step struct {
	Name   string `json:"name"` // what is looked for: the name asked, or what it is an alias of
	Zone   string `json:"zone"`
	Asked  []Hop  `json:"asked"`
	Result string `json:"result"`
	Next   string `json:"next,omitempty"` // the zone below, or what the name is an alias of
	// Above is the servers the zone above names, and Own those the zone names itself.
	Above []string `json:"above,omitempty"`
	Own   []string `json:"own,omitempty"`
	// NoGlue is those inside the zone whose address the zone above does not give, and Nowhere
	// those that have no address at all.
	NoGlue  []string `json:"noGlue,omitempty"`
	Nowhere []string `json:"nowhere,omitempty"`
	// Circle says that the servers of the zone can only be found by asking them.
	Circle bool `json:"circle,omitempty"`
}

// How far a name can be believed.
const (
	Secure   = "secure"
	Insecure = "insecure" // proven not to be signed
	Broken   = "broken"
	Unknown  = "unknown"
)

// Why a chain breaks, or cannot be followed.
const (
	Expired     = "expired"
	Early       = "early"     // not valid yet
	Forged      = "forged"    // the signature is not that of the key
	NoKey       = "noKey"     // no key of the zone is the one that is named
	Unsigned    = "unsigned"  // it should be signed and is not
	NoProof     = "noProof"   // nothing proves that there is none
	NoAnswer    = "noAnswer"  // the question went unanswered
	Untold      = "algorithm" // signed in a way nothing here can check
	TooMuch     = "tooMuch"   // more work than a check is worth
	Alternative = "otherRoot" // the root is not the Internet's
)

// Digest is what the zone above says of a key.
type Digest struct {
	Tag       uint16 `json:"tag"`
	Algorithm string `json:"algorithm"`
	Kind      string `json:"kind"`
	Match     bool   `json:"match,omitempty"` // the zone has that key
}

// Key is one of a zone's.
type Key struct {
	Tag       uint16 `json:"tag"`
	Algorithm string `json:"algorithm"`
	Bits      int    `json:"bits,omitempty"`
	Entry     bool   `json:"entry,omitempty"`   // it signs the keys: the zone above names it
	Trusted   bool   `json:"trusted,omitempty"` // the zone above did
	Weak      bool   `json:"weak,omitempty"`
}

// Signature is one that was checked.
type Signature struct {
	Tag       uint16    `json:"tag"`
	Algorithm string    `json:"algorithm"`
	From      time.Time `json:"from"`
	Until     time.Time `json:"until"`
}

// Link is a zone of the chain, from the root to the name.
type Link struct {
	Zone      string     `json:"zone"`
	State     string     `json:"state"`
	Why       string     `json:"why,omitempty"`
	Digests   []Digest   `json:"digests,omitempty"`
	Keys      []Key      `json:"keys,omitempty"`
	Signature *Signature `json:"signature,omitempty"`
	// Proof is what says that the zone is not signed: NSEC, NSEC3, or opt-out.
	Proof string `json:"proof,omitempty"`
	// Rounds is how many times its names are hashed over again, which slows whoever checks
	// it and hides nothing (RFC 9276).
	Rounds int `json:"rounds,omitempty"`
}

// Seal is what became of one set of records of the answer, or of the proof that there is none.
type Seal struct {
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	Zone      string     `json:"zone,omitempty"`
	State     string     `json:"state"`
	Why       string     `json:"why,omitempty"`
	Signature *Signature `json:"signature,omitempty"`
	Absent    string     `json:"absent,omitempty"` // NoData or NoName, when that is what is proven
	Wildcard  bool       `json:"wildcard,omitempty"`
}

// Trust is the chain of keys, checked here.
type Trust struct {
	// Through is the server the keys were asked of, empty when they were asked of the zones'
	// own servers, from the root: Bare then says that the server asked first gives no signature.
	Through string `json:"through,omitempty"`
	Bare    string `json:"bare,omitempty"`
	State   string `json:"state,omitempty"`
	Links   []Link `json:"links,omitempty"`
	Seals   []Seal `json:"seals,omitempty"`
	// Checks says whether the server that was asked refuses what is broken, or says that it
	// checked what is not: "yes", "no", or nothing when it cannot be told.
	Checks string `json:"checks,omitempty"`
}

// What a server that was asked for something it should not give did.
const (
	Yes = "yes"
	No  = "no"
)

// Exam is what a server does, whatever it is asked.
type Exam struct {
	Server  string `json:"server"`
	Address string `json:"address,omitempty"`
	Public  bool   `json:"public,omitempty"` // its address is one of the Internet's
	Why     string `json:"why,omitempty"`    // it did not answer at all
	Code    string `json:"code,omitempty"`
	// EDNS says that it knows it, and Size how large a datagram it takes.
	EDNS    bool          `json:"edns,omitempty"`
	Size    int           `json:"size,omitempty"`
	Cookies bool          `json:"cookies,omitempty"`
	TCP     string        `json:"tcp,omitempty"`
	TCPTook time.Duration `json:"tcpTook,omitempty"`
	TCPWhy  string        `json:"tcpWhy,omitempty"`
	// Resolves says whether it found a name that is not its own.
	Resolves string `json:"resolves,omitempty"`
	// Transfer says whether it gave the zone, Records how many there were, and More that it
	// was left before its end.
	Zone     string        `json:"zone,omitempty"`
	Transfer string        `json:"transfer,omitempty"`
	Records  int           `json:"records,omitempty"`
	More     bool          `json:"more,omitempty"`
	Took     time.Duration `json:"took,omitempty"`
}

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

// Report is what a check found. Whoever is given one while it goes on may keep it: nothing in
// it is written again.
type Report struct {
	// Asked is the name on the wire, the reverse one for an address, and Unicode how it reads
	// when that is in punycode.
	Asked   string   `json:"asked"`
	Unicode string   `json:"unicode,omitempty"`
	Types   []string `json:"types"`
	// Zone is the one the name is in, when somebody had to find it.
	Zone    string    `json:"zone,omitempty"`
	At      time.Time `json:"at"`
	Answers []Answer  `json:"answers,omitempty"`
	Secured []Secured `json:"secured,omitempty"`
	Groups  []Group   `json:"groups,omitempty"`
	Serials []Serial  `json:"serials,omitempty"`
	Steps   []Step    `json:"steps,omitempty"`
	// Reached is what was found at the end of the way from the root, and Bounded says that it
	// was left before its end, having asked as much as a check may.
	Reached *Answer `json:"reached,omitempty"`
	Bounded bool    `json:"bounded,omitempty"`
	Trust   *Trust  `json:"trust,omitempty"`
	Exams   []Exam  `json:"exams,omitempty"`
	// Sent is how many questions left, those that were asked again included.
	Sent     int       `json:"sent"`
	Findings []Finding `json:"findings,omitempty"`
	Done     bool      `json:"done,omitempty"`
}

// Main is the answer to show of a type: the first that says something of the name, or else the
// first server's that said anything.
func (r *Report) Main(typ string) *Answer {
	var main *Answer
	worth := func(a *Answer) int {
		switch {
		case a.Good():
			return 2
		case a.Code != "":
			return 1
		}
		return 0
	}
	for i := range r.Answers {
		if a := &r.Answers[i]; a.Type == typ && (main == nil || worth(a) > worth(main)) {
			main = a
		}
	}
	return main
}

// Good says that a server said something of the name, that there is none included, and not
// that it would not or could not.
func (a *Answer) Good() bool { return a.Code == "NOERROR" || a.Code == "NXDOMAIN" }

// Public says that an address is reached from the Internet.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !slices.ContainsFunc(kept, func(p netip.Prefix) bool { return p.Contains(a) })
}

// kept is what is nobody's on the Internet, beside the private addresses: what providers share
// between their customers, and what documents use.
var kept = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("2001:db8::/32")}
