package tlscheck

import (
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/certificate"
	"SnmpLens/pkg/finding"
)

// Request is a server to look at.
type Request struct {
	Server string `json:"server"`
	// Port is the usual one of the protocol when it is 0, and Protocol the usual one of the
	// port when it is "".
	Port     int    `json:"port,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	// Name is who is asked for, when it is not the server's own name.
	Name string `json:"name,omitempty"`
	// CA is an authority to trust beside the system's, in PEM.
	CA      string        `json:"ca,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
}

// What a version of TLS is to a server.
const (
	Accepted = "accepted"
	Refused  = "refused"
	Unknown  = "unknown" // the server stopped answering first
)

// Who chooses among the ciphers both ends have.
const (
	ByServer = "server"
	ByClient = "client"
)

// Version is one of the protocol, and the ciphers that are taken in it.
type Version struct {
	Name  string `json:"name"`
	State string `json:"state,omitempty"`
	// Suites are in the order the server prefers them when Order says that it is the one that
	// chooses.
	Suites []Suite `json:"suites,omitempty"`
	Order  string  `json:"order,omitempty"`
	// As names the newer version whose ciphers were asked for one by one, when that was not
	// done again in this one: Suites are then those it has beyond them.
	As string `json:"as,omitempty"`
	// Partial says that there may be more ciphers than all those.
	Partial bool `json:"partial,omitempty"`

	number uint16
}

// Connection is what an ordinary client of today gets.
type Connection struct {
	Version string        `json:"version"`
	Suite   string        `json:"suite"`
	Group   string        `json:"group,omitempty"`
	Took    time.Duration `json:"took"`
	// ALPN are the protocols it takes of those that were asked for.
	ALPN []string `json:"alpn,omitempty"`
}

// Staple is the answer of the authority that a server gives with its certificate, so that
// nobody has to ask for it (OCSP).
type Staple struct {
	Status string    `json:"status"` // good, revoked, unknown or unread
	At     time.Time `json:"at"`
	Until  time.Time `json:"until"`
}

// Client is a certificate asked of the client.
type Client struct {
	Required    bool     `json:"required"`
	Authorities []string `json:"authorities,omitempty"`
}

// Web is what a web server adds to its answer.
type Web struct {
	Status int `json:"status"`
	// HSTS is the header as it was sent, and HSTSDays how long it has browsers refuse HTTP.
	HSTS     string `json:"hsts,omitempty"`
	HSTSDays int    `json:"hstsDays,omitempty"`
}

// Report is what is known of a server. Nothing in one that was given is written again.
type Report struct {
	// Server is the host alone: an address is pasted with a password in it, or a path.
	Server    string    `json:"server"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Addresses []string  `json:"addresses,omitempty"`
	Port      int       `json:"port"`
	Protocol  string    `json:"protocol"`
	At        time.Time `json:"at"`

	Certificate *certificate.Chain `json:"certificate,omitempty"`
	// Others are the certificates it shows as well: one for each kind of key, or those of the
	// machines behind one address.
	Others     []certificate.Chain `json:"others,omitempty"`
	Connection *Connection         `json:"connection,omitempty"`
	Versions   []Version           `json:"versions,omitempty"`
	Groups     []Group             `json:"groups,omitempty"`
	// Prime is the shortest one it makes keys with by Diffie-Hellman, in bits.
	Prime         int     `json:"prime,omitempty"`
	Staple        *Staple `json:"staple,omitempty"`
	Client        *Client `json:"client,omitempty"`
	Web           *Web    `json:"web,omitempty"`
	Renegotiation string  `json:"renegotiation,omitempty"` // safe or unsafe
	Compressed    bool    `json:"compressed,omitempty"`

	// Asked is how many connections were made, and Cut that the server stopped answering
	// before the end.
	Asked int  `json:"asked"`
	Cut   bool `json:"cut,omitempty"`
	// Refusal is why a client of today cannot connect to a server that has TLS.
	Refusal string `json:"refusal,omitempty"`
	// Failed is where it stopped, a code of tls.*, with what was said.
	Failed   string            `json:"failed,omitempty"`
	Detail   string            `json:"detail,omitempty"`
	Findings []finding.Finding `json:"findings,omitempty"`
	Done     bool              `json:"done,omitempty"`
}

// PEM is every certificate that was seen, as a file.
func (r *Report) PEM() string {
	var b strings.Builder
	if r.Certificate != nil {
		b.WriteString(r.Certificate.PEM())
	}
	for i := range r.Others {
		b.WriteString(r.Others[i].PEM())
	}
	return b.String()
}

func (r *Report) judge() []finding.Finding {
	var out []finding.Finding
	say := func(g finding.Grade, code string, args ...any) {
		out = append(out, finding.Finding{Grade: g, Code: "tls." + code, Args: args})
	}
	if r.Failed != "" {
		say(finding.Bad, r.Failed, "said", r.Detail)
	}
	if r.Certificate != nil {
		out = append(out, r.Certificate.Findings...)
	}
	for _, o := range r.Others {
		if o.Refused != "" && (r.Certificate == nil || o.Refused != r.Certificate.Refused) {
			say(finding.Bad, "otherRefused", "name", o.Certificates[0].Subject)
		}
	}
	r.judgeVersions(say)
	if r.Refusal != "" {
		say(finding.Warn, "refusal", "error", r.Refusal)
	}
	if r.Prime > 0 && r.Prime < 2048 {
		grade := finding.Warn
		if r.Prime < 1024 {
			grade = finding.Bad
		}
		say(grade, "prime", "bits", r.Prime)
	}
	r.judgeGroups(say)
	if r.Renegotiation == "unsafe" {
		say(finding.Warn, "renegotiation")
	}
	if r.Compressed {
		say(finding.Bad, "compressed")
	}
	if s := r.Staple; s != nil {
		switch {
		case s.Status == "revoked":
			say(finding.Bad, "revoked")
		case s.Status == "good" && !s.Until.IsZero() && r.At.After(s.Until):
			say(finding.Warn, "stapleOld")
		}
	}
	if w := r.Web; w != nil {
		if w.HSTSDays > 0 {
			say(finding.Good, "hsts", "days", w.HSTSDays)
		} else {
			say(finding.Note, "noHSTS")
		}
	}
	if c := r.Client; c != nil {
		if c.Required {
			say(finding.Note, "clientRequired")
		} else {
			say(finding.Note, "clientAsked")
		}
	}
	if r.Cut {
		say(finding.Warn, "cut", "count", r.Asked)
	}
	slices.SortStableFunc(out, func(a, b finding.Finding) int { return int(b.Grade) - int(a.Grade) })
	return out
}

// judgeVersions says what is wrong with what is accepted, each thing once.
func (r *Report) judgeVersions(say func(finding.Grade, string, ...any)) {
	accepted := map[uint16]bool{}
	var old []string
	why := map[string]bool{}
	forward, partial, asked := false, false, false
	for _, v := range r.Versions {
		asked = asked || v.State != ""
		if v.State != Accepted {
			continue
		}
		accepted[v.number] = true
		if v.number == tls10 || v.number == tls11 {
			old = append(old, v.Name)
		}
		partial = partial || v.Partial
		for _, s := range v.Suites {
			why[s.Why] = true
			forward = forward || s.Why != Static && s.Why != Null && s.Why != Export || ephemeral(s.Name, "DH") || ephemeral(s.Name, "ECDH")
		}
	}
	if len(accepted) == 0 {
		return
	}
	if accepted[ssl30] {
		say(finding.Bad, "ssl3")
	}
	if len(old) > 0 {
		say(finding.Warn, "old", "versions", strings.Join(old, ", "))
	}
	weak := false
	if why[Anonymous] && r.Protocol == SMTP {
		// Between mail servers nobody looks at the certificate, and Postfix has them of itself.
		say(finding.Note, "anonymousMail")
		weak, why[Anonymous] = true, false
	}
	for _, w := range []string{Null, Export, Anonymous, DES, RC2, RC4} {
		if why[w] {
			say(finding.Bad, "suite."+w)
			weak = true
		}
	}
	for _, w := range []string{TripleDES, IDEA} {
		if why[w] {
			say(finding.Warn, "suite."+w)
			weak = true
		}
	}
	if why[Static] {
		weak = true
		if forward {
			say(finding.Warn, "suite.static")
		} else {
			say(finding.Bad, "noForward")
		}
	}
	if partial {
		say(finding.Note, "partial")
	}
	if !r.Done {
		return
	}
	switch {
	case !accepted[tls13] && !accepted[tls12]:
		say(finding.Bad, "onlyOld")
	case !accepted[tls13]:
		say(finding.Note, "no13")
	default:
		say(finding.Good, "has13")
	}
	if !weak && len(old) == 0 && !accepted[ssl30] && !partial && !r.Cut {
		say(finding.Good, "clean")
	}
}

func (r *Report) judgeGroups(say func(finding.Grade, string, ...any)) {
	var weak, quantum []string
	for _, g := range r.Groups {
		if g.Grade == finding.Bad {
			weak = append(weak, g.Name)
		}
		if g.Quantum {
			quantum = append(quantum, g.Name)
		}
	}
	if len(weak) > 0 {
		say(finding.Warn, "curve", "names", strings.Join(weak, ", "))
	}
	switch {
	case len(quantum) > 0:
		say(finding.Good, "quantum", "names", strings.Join(quantum, ", "))
	case r.Done && !r.Cut && len(r.Groups) > 0:
		say(finding.Note, "noQuantum")
	}
}
