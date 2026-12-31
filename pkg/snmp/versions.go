package snmp

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
)

// Which versions of SNMP may be spoken (design/snmp-versions.md). A version that is
// off is neither sent nor heard, whatever asks for it: what sends is refused before a
// socket is opened, since a community leaves in clear with the first datagram.

// Versions is a set of versions of SNMP.
type Versions uint8

// VersionNames are the versions there are, in their order.
var VersionNames = []string{"v1", "v2c", "v3"}

// VersionsOf is the set of those named. A name that is none of a version is left out.
func VersionsOf(names []string) (v Versions) {
	for i, name := range VersionNames {
		if slices.Contains(names, name) {
			v |= 1 << i
		}
	}
	return v
}

// Has says whether a version is one of them.
func (v Versions) Has(name string) bool {
	i := slices.Index(VersionNames, name)
	return i >= 0 && v&(1<<i) != 0
}

// Names are they, in their order: an empty list for none, never a nil one.
func (v Versions) Names() []string {
	return slices.DeleteFunc(slices.Clone(VersionNames), func(name string) bool { return !v.Has(name) })
}

// All says that it is every version there is.
func (v Versions) All() bool { return v == 1<<len(VersionNames)-1 }

// VersionDisabled is what is answered to whoever asks for a version that is off.
type VersionDisabled struct{ Version string }

// disabledSays begins its text, and is how what crosses as a text is known again
// (DisabledVersion).
const disabledSays = "SNMP version disabled by policy: SNMP"

func (e VersionDisabled) Error() string {
	return disabledSays + e.Version + " is switched off in the settings, and nothing was sent"
}

// Permanent says that trying again changes nothing (pkg/notify).
func (VersionDisabled) Permanent() bool { return true }

// DisabledVersion is the version an error says is off, "" when it says another thing. An
// error of an operation is a text once it has crossed to a window.
func DisabledVersion(text string) string {
	_, after, ok := strings.Cut(text, disabledSays)
	if !ok {
		return ""
	}
	version, _, _ := strings.Cut(after, " ")
	if !slices.Contains(VersionNames, version) {
		return ""
	}
	return version
}

// versionName is a version as the settings name it.
func versionName(v gosnmp.SnmpVersion) string {
	switch v {
	case gosnmp.Version1:
		return "v1"
	case gosnmp.Version2c:
		return "v2c"
	case gosnmp.Version3:
		return "v3"
	}
	return ""
}

// SetDisabled gives the client what says which versions are off, asked before anything is
// sent and of each notification heard: it is to answer at once. Set before the client is
// used.
func (c *Client) SetDisabled(disabled func() Versions) { c.disabled = disabled }

// off says why a version is not to be spoken, nil when it may be.
func (c *Client) off(version string) error {
	if c.disabled != nil && c.disabled().Has(version) {
		return VersionDisabled{version}
	}
	return nil
}

// underWay are the exchanges a client has open, each with what ends it.
type underWay struct {
	mu   sync.Mutex
	open map[*exchange]struct{}
}

type exchange struct {
	version string
	end     func()
}

func (u *underWay) add(e *exchange) (gone func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.open == nil {
		u.open = map[*exchange]struct{}{}
	}
	u.open[e] = struct{}{}
	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		delete(u.open, e)
	}
}

// Enforce ends what is under way in a version that is off now: a walk goes on for minutes
// after somebody switched its version off.
func (c *Client) Enforce() {
	c.live.mu.Lock()
	defer c.live.mu.Unlock()
	for e := range c.live.open {
		if c.off(e.version) != nil {
			e.end()
		}
	}
}

// refusedVersions keeps what is journalled of the notifications refused for their version
// to a line for each device and version every refusalQuiet, and to refusedMost of those:
// a notification is a datagram anybody can send, under any address.
type refusedVersions struct {
	quiet quietLog

	mu    sync.Mutex
	since time.Time
	told  int
}

const refusedMost = 100

// room says whether one more may be journalled, and whether it is the last.
func (r *refusedVersions) room(now time.Time) (ok, last bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.Sub(r.since) >= refusalQuiet {
		r.since, r.told = now, 0
	}
	if r.told == refusedMost {
		return false, false
	}
	r.told++
	return true, r.told == refusedMost
}

// refuseDisabled drops a notification in a version that is off, before anything of it is
// journalled as a trap or shown, and leaves an INFORM unanswered. That it was refused is
// journalled, once in a while for each device: it is what is left to configure.
func (c *Client) refuseDisabled(packet *gosnmp.SnmpPacket, source string) bool {
	version := versionName(packet.Version)
	if c.off(version) == nil {
		return false
	}
	what := "trap"
	if withholdAcknowledgement(packet) {
		what = "INFORM"
	}
	now := time.Now()
	held, ok := c.unheard.quiet.allow(version+"|"+source, now)
	if !ok {
		return true
	}
	room, last := c.unheard.room(now)
	if !room {
		return true
	}
	params := map[string]any{"version": version, "notification": what, "device": source, "count": held + 1}
	e := events.Event{Category: events.CategorySystem, Kind: events.KindSystemTrapRefused, Severity: events.SevWarning.String(), Source: source,
		TitleKey: "events.kind." + events.KindSystemTrapRefused, Params: params, DedupKey: "version|" + version + "|" + source,
		Summary: fmt.Sprintf("Refused an SNMP%s %s from %s: this version is switched off in the settings", version, what, source)}
	if held > 0 {
		e.Summary += fmt.Sprintf(" (%d since the last time this was said)", held+1)
	}
	if last {
		e.Summary += fmt.Sprintf(". %d devices were said in ten minutes: the others are not", refusedMost)
	}
	if err := c.recorder.Record(e, ""); err != nil {
		logs.Warnf("%s; and that could not be journalled: %v", e.Summary, err)
	}
	return true
}
