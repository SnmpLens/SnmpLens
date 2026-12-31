package snmpdiag

import (
	"slices"
	"time"
)

// Report is what a diagnosis found. Whoever is given one while it goes on may keep it:
// nothing in it is written again.
//
// It has no community, no passphrase and no key, and no user's name either: in a team whom a
// device is asked as is the administrators' to know.
type Report struct {
	Target    string    `json:"target"`
	Address   string    `json:"address"`
	Addresses []string  `json:"addresses,omitempty"` // all that the name has
	Port      int       `json:"port"`
	At        time.Time `json:"at"`
	As        As        `json:"as"`
	// From is the address of this computer the questions leave from: what the access list of
	// a device is to have.
	From string `json:"from,omitempty"`
	// WaitMs is how long SnmpLens waits for this device, and Walk how many values it asks
	// for in one request of a walk.
	WaitMs float64 `json:"waitMs"`
	Walk   int     `json:"walk,omitempty"`

	Echo   *Echo   `json:"echo,omitempty"`
	Engine *Engine `json:"engine,omitempty"`
	// Versions are those asked with the identifiers given, and Lower the same user asked
	// under its level.
	Versions []Try `json:"versions,omitempty"`
	Lower    []Try `json:"lower,omitempty"`
	// Bare is the same user again without the context it is asked in, which is tried when it
	// is met with silence: an agent need not say that it has no such context.
	Bare *Try `json:"bare,omitempty"`
	// Off are the versions that were not asked, being switched off in the settings.
	Off []string `json:"off,omitempty"`
	// Unusable says why the identifiers cannot be asked with at all.
	Unusable string    `json:"unusable,omitempty"`
	Device   *Device   `json:"device,omitempty"`
	Opens    []Subtree `json:"opens,omitempty"`
	Speed    *Speed    `json:"speed,omitempty"`
	Size     *Size     `json:"size,omitempty"`

	// Asked is how many questions it took, echoes left out.
	Asked    int       `json:"asked"`
	Findings []Finding `json:"findings,omitempty"`
	Done     bool      `json:"done,omitempty"`
}

// As is whom the device is asked as, without what it takes to be asked so.
type As struct {
	// Whose is one of the words below, and Name the profile's.
	Whose   string `json:"whose,omitempty"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version"`
	// Level and the protocols are an SNMPv3 user's, those its level uses.
	Level string `json:"level,omitempty"`
	Auth  string `json:"auth,omitempty"`
	Priv  string `json:"priv,omitempty"`
}

// Whose the identifiers are.
const (
	WhoseOwn      = "own" // the target's
	WhoseProfile  = "profile"
	WhoseDefaults = "defaults"
	WhoseTyped    = "typed"
)

// Echo is what became of a few echoes.
type Echo struct {
	Sent  int     `json:"sent"`
	Back  int     `json:"back"`
	AvgMs float64 `json:"avgMs,omitempty"`
	// Err is why none could be sent, which says nothing of the device.
	Err string `json:"err,omitempty"`
}

// Engine is what an SNMPv3 engine says of itself to whoever asks.
type Engine struct {
	State  string  `json:"state"`
	Err    string  `json:"err,omitempty"`
	TookMs float64 `json:"tookMs,omitempty"`
	From   string  `json:"from,omitempty"` // where it came from, when it is not where it was asked
	// ID is in hexadecimal, Vendor whose number it starts with, and Holds what is in the
	// rest of it: the MAC address, the IP address or the text it was made from.
	ID     string `json:"id,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	Holds  string `json:"holds,omitempty"`
	// Boots is how often it has started, and UpSec for how long it has been up.
	Boots int64 `json:"boots,omitempty"`
	UpSec int64 `json:"upSec,omitempty"`
	// Takes is the largest message it says it takes, in octets.
	Takes int64 `json:"takes,omitempty"`
}

// Try is one way to ask, and what came of it.
type Try struct {
	Version string `json:"version"`
	Level   string `json:"level,omitempty"`
	State   string `json:"state"`
	// Why is what a device that denies it says: a word below, or what SNMP calls it.
	Why    string  `json:"why,omitempty"`
	Err    string  `json:"err,omitempty"`
	TookMs float64 `json:"tookMs,omitempty"`
	From   string  `json:"from,omitempty"`
	// Empty says that it was answered with nothing: taken, and shown not even the time.
	Empty bool `json:"empty,omitempty"`
}

// ok says that the device took who was asking.
func (t Try) ok() bool { return t.State == Answered }

// Why a device refuses an SNMPv3 message: what its Report counts.
const (
	WhyLevel   = "level"     // the user has no key for that level
	WhyWindow  = "window"    // the boots and the time are not the engine's
	WhyUser    = "user"      // no such user
	WhyEngine  = "engine"    // it is not the engine it was a moment ago
	WhyDigest  = "digest"    // the signature is not what its key makes
	WhyCrypt   = "crypt"     // what is encrypted cannot be read with its key
	WhyContext = "context"   // no such context
	WhyAccess  = "access"    // the user is known, and may see nothing asked this way
	WhyForged  = "forged"    // the answer is not signed as it should be
	WhyOdd     = "malformed" // the answer cannot be read
)

// Device is what it says it is.
type Device struct {
	Name   string `json:"name,omitempty"`
	Text   string `json:"text,omitempty"`
	OID    string `json:"oid,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	UpSec  int64  `json:"upSec,omitempty"`
}

// Subtree is a part of what a device may have, and whether the identifiers show any of it.
type Subtree struct {
	Name  string `json:"name"`
	OID   string `json:"oid"`
	State string `json:"state"`
	Err   string `json:"err,omitempty"`
}

// The subtrees asked for, by the names the window words.
const (
	SeesSystem     = "system"
	SeesInterfaces = "interfaces"
	SeesCounters64 = "counters64"
	SeesIP         = "ip"
	SeesHost       = "host"
	SeesBridge     = "bridge"
	SeesEntity     = "entity"
	SeesLLDP       = "lldp"
	SeesVendor     = "vendor"
)

// Speed is the same small question several times.
type Speed struct {
	Sent int `json:"sent"`
	Lost int `json:"lost"`
	// TimesMs is how long each that was answered took, in the order they left.
	TimesMs []float64 `json:"timesMs,omitempty"`
	LeastMs float64   `json:"leastMs,omitempty"`
	HalfMs  float64   `json:"halfMs,omitempty"`
	MostMs  float64   `json:"mostMs,omitempty"`
}

// Size is how large the answers may be that come back.
type Size struct {
	Tries []SizeTry `json:"tries,omitempty"`
	// Held is the largest that came back, in octets, and Broke about how large the smallest
	// that did not would have been: 0 when all of them came.
	Held  int `json:"held,omitempty"`
	Broke int `json:"broke,omitempty"`
	// Cut is how many values the device puts in an answer at most, asked for more.
	Cut int `json:"cut,omitempty"`
	// Short says that these identifiers show too little to make a larger one.
	Short bool `json:"short,omitempty"`
	// Values is how many a walk may ask for at once so that its answers come back, when they
	// do not all.
	Values int `json:"values,omitempty"`
	// Untried is why no size was tried: "v1", which has no request for many values.
	Untried string `json:"untried,omitempty"`
}

// SizeTry is one of them: how many values were asked for, and how large what came was.
type SizeTry struct {
	Asked  int     `json:"asked"`
	Values int     `json:"values,omitempty"`
	Octets int     `json:"octets,omitempty"`
	About  int     `json:"about,omitempty"` // of one that did not come
	State  string  `json:"state"`
	TookMs float64 `json:"tookMs,omitempty"`
}

// tryOf is what came of a version, nil when it was not asked.
func (r *Report) tryOf(version string) *Try {
	if i := slices.IndexFunc(r.Versions, func(t Try) bool { return t.Version == version }); i >= 0 {
		return &r.Versions[i]
	}
	return nil
}

// Spoken is the version the device took the identifiers in: the one they are for, or
// another it answered. nil when it took none.
func (r *Report) Spoken() *Try {
	if t := r.tryOf(r.As.Version); t != nil && t.ok() {
		return t
	}
	for i := range r.Versions {
		if r.Versions[i].ok() {
			return &r.Versions[i]
		}
	}
	return nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
