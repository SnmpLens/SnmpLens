package ntp

import (
	"time"

	"SnmpLens/pkg/certificate"
)

// Certificate is one that a server shows.
type Certificate = certificate.Certificate

// Why a certificate is refused, as far as somebody who sets a clock has to know: the tool
// that looks at TLS says the rest.
const (
	CertExpired   = "expired"   // or not yet good: by this computer's clock, which may be what is wrong
	CertName      = "name"      // it is another server's
	CertAuthority = "authority" // nobody known signed it
	CertOther     = "other"
)

// Secured is the connection the keys are agreed on.
type Secured struct {
	Version      string        `json:"version"`
	Cipher       string        `json:"cipher"`
	Took         time.Duration `json:"took"`
	Certificates []Certificate `json:"certificates,omitempty"`
	// Refused is why the certificate is not to be trusted, "" when it is, and Detail what
	// Go says of it.
	Refused string `json:"refused,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// Old says that it takes a version of TLS before 1.3, which NTS forbids.
	Old bool `json:"old,omitempty"`
}

// Offer is an algorithm that was asked for by itself.
type Offer struct {
	ID    uint16 `json:"id"`
	Name  string `json:"name"`
	Taken bool   `json:"taken"`
}

// Agreed is what the key exchange ended with.
type Agreed struct {
	Algorithm uint16 `json:"algorithm"`
	Cookies   int    `json:"cookies"`
	// Length is how long a cookie is.
	Length int `json:"length"`
	// Server is where the time is to be asked, when it is not where the keys were.
	Server   string `json:"server,omitempty"`
	Port     int    `json:"port,omitempty"`
	Warnings []int  `json:"warnings,omitempty"`
}

// SealedReading is a time asked for with NTS.
type SealedReading struct {
	Exchange
	// Sealed says that the answer was sealed with the keys, for that question, and Cookies
	// how many came with it.
	Sealed  bool `json:"sealed"`
	Cookies int  `json:"cookies"`
}

// NTSReport is what a test of NTS found. As a Report, nothing in one that was given is
// written again.
type NTSReport struct {
	Server    string    `json:"server"`
	Address   string    `json:"address"`
	Addresses []string  `json:"addresses,omitempty"`
	Port      int       `json:"port"`
	At        time.Time `json:"at"`
	Secured   *Secured  `json:"secured,omitempty"`
	Agreed    *Agreed   `json:"agreed,omitempty"`
	Offers    []Offer   `json:"offers,omitempty"`
	// TimeServer is the address that was asked the time.
	TimeServer string          `json:"timeServer,omitempty"`
	Readings   []SealedReading `json:"readings,omitempty"`
	// Damaged is a question whose cookie was changed, Forged one sealed with other keys,
	// and Plain one without NTS.
	Damaged *Exchange `json:"damaged,omitempty"`
	Forged  *Exchange `json:"forged,omitempty"`
	Plain   *Exchange `json:"plain,omitempty"`
	// Failed is where it stopped, a code of nts.*, with what the system said of it.
	Failed   string    `json:"failed,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
	Done     bool      `json:"done,omitempty"`
}

// Best is the sealed reading that took the least time, nil when none is good.
func (r *NTSReport) Best() *SealedReading {
	var best *SealedReading
	for i := range r.Readings {
		if e := &r.Readings[i]; e.Good() && e.Sealed && (best == nil || e.Delay < best.Delay) {
			best = e
		}
	}
	return best
}

// soon is how long before the end of a certificate it is said.
const soon = 14 * 24 * time.Hour

func (r *NTSReport) judge(now time.Time) []Finding {
	var out []Finding
	say := func(g Grade, code string, args ...any) { out = append(out, Finding{Grade: g, Code: code, Args: args}) }
	switch r.Failed {
	case "":
	case stayed:
		say(Note, "nts.stayed", "server", r.Agreed.Server)
	default:
		say(Bad, r.Failed)
	}
	if s := r.Secured; s != nil {
		if s.Refused != "" {
			say(Bad, "nts.cert."+s.Refused)
		} else if len(s.Certificates) > 0 {
			if left := s.Certificates[0].Until.Sub(now); left < soon {
				say(Warn, "nts.certSoon", "days", int(left.Hours()/24))
			} else {
				say(Good, "nts.cert")
			}
		}
		if s.Old {
			say(Warn, "nts.oldTLS")
		}
	}
	if a := r.Agreed; a != nil {
		if len(a.Warnings) > 0 {
			say(Warn, "nts.warned", "code", a.Warnings[0])
		}
		if a.Cookies < 8 {
			say(Note, "nts.fewCookies", "count", a.Cookies)
		}
	}
	good, unsealed, came := 0, 0, 0
	for i := range r.Readings {
		e := &r.Readings[i]
		if e.Answer != nil {
			came++
		}
		if e.Good() && e.Sealed {
			good++
		} else if e.Answer != nil {
			unsealed++
		}
	}
	switch {
	case len(r.Readings) == 0:
	case came == 0:
		say(Bad, "nts.noTime")
	case unsealed > 0:
		say(Bad, "nts.unsealed", "count", unsealed)
	default:
		say(Good, "nts.sealed", "count", good)
	}
	if best := r.Best(); best != nil {
		if !best.Answer.Set() {
			say(Bad, "notSet")
		}
		if best.Offset.Abs() > step+best.Delay/2 {
			say(Warn, "apart", "ms", int64(best.Offset/time.Millisecond))
		}
	}
	for _, e := range []*Exchange{r.Damaged, r.Forged} {
		switch {
		case e == nil:
		case e.Good():
			say(Bad, "nts.fooled")
		case e.Answer == nil && good > 0:
			say(Note, "nts.noNak")
		}
	}
	sorted := make([]Finding, 0, len(out))
	for g := Bad; g >= Good; g-- {
		for _, f := range out {
			if f.Grade == g {
				sorted = append(sorted, f)
			}
		}
	}
	return sorted
}
