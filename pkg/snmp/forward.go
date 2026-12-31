package snmp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Relay prepares a journalled notification to be sent on, from the payload the
// journal keeps and the address it came from. body is what Forward.Send takes.
// Whoever receives it sees this machine's address on the datagram, so the
// device's goes in snmpTrapAddress.0, which is what RFC 3584 has it for — unless
// a proxy already wrote one there. An IPv6 device has no form in it. The
// community a proxy may have appended stays here (isTrapCommunity).
//
// identity is the same for one notification however many ways it arrived: the
// device, and every varbind but what a proxy adds. sysUpTime.0 is among them,
// so the same thing happening again is another notification.
func Relay(payload, source string) (body, identity string, err error) {
	kept, err := readKept(payload)
	if err != nil {
		return "", "", err
	}
	device, _ := netip.ParseAddr(source)
	device = device.Unmap()

	h := sha256.New()
	out := make([]keptVarbind, 0, len(kept)+1)
	at := -1
	for _, k := range kept {
		switch {
		case isTrapCommunity(k.Oid):
			continue
		case sameOID(k.Oid, oidSnmpTrapAddress):
			at = len(out)
		case sameOID(k.Oid, oidSnmpTrapEnterprise):
		default:
			octets := ""
			if k.Octets != nil {
				octets = *k.Octets
			}
			fmt.Fprintf(h, "%q %q %q %s\n", strings.Trim(k.Oid, "."), k.Type, fmt.Sprint(k.Value), octets)
		}
		out = append(out, k)
	}
	if at >= 0 {
		// 0.0.0.0 says to look at where the datagram came from, which stops
		// being the device once it is sent on.
		if a, err := netip.ParseAddr(fmt.Sprint(out[at].Value)); err == nil && !a.IsUnspecified() {
			device = a
		} else if device.Is4() {
			out[at].Type, out[at].Value = gosnmp.IPAddress.String(), device.String()
		}
	} else if device.Is4() {
		out = append(out, keptVarbind{Result: Result{
			Oid: oidSnmpTrapAddress, Type: gosnmp.IPAddress.String(), Value: device.String()}})
	}
	fmt.Fprintf(h, "from %s", device)

	b, err := json.Marshal(out)
	return string(b), hex.EncodeToString(h.Sum(nil)), err
}

// The notification a test sends: under the enterprise number RFC 5612 keeps for
// documentation, since SnmpLens has none of its own and no vendor's is its to
// use, with a text saying what it is.
const (
	testNotificationOID = ".1.3.6.1.4.1.32473.0.1"
	testTextOID         = ".1.3.6.1.4.1.32473.1.1.0"
)

// TestRelay is a notification to try a destination with, as Relay prepares
// one: text says that it is a test and what it stands for.
//
// It never has the OID of what it stands for. A manager takes a linkDown for a
// link that went down whatever else the trap carries, and keeps an alarm open
// until a linkUp nobody will send. What that one carried, in payload as the
// journal keeps it, comes after the text.
func TestRelay(text, payload, source string) (string, error) {
	out := []keptVarbind{
		{Result: Result{Oid: oidSysUpTimeInstance, Type: gosnmp.TimeTicks.String(), Value: 0}},
		{Result: Result{Oid: oidSnmpTrapOID, Type: gosnmp.ObjectIdentifier.String(), Value: testNotificationOID}},
		{Result: Result{Oid: testTextOID, Type: gosnmp.OctetString.String(), Value: text}},
	}
	if payload != "" {
		relayed, _, err := Relay(payload, source)
		if err != nil {
			return "", err
		}
		kept, err := readKept(relayed)
		if err != nil {
			return "", err
		}
		for _, k := range kept {
			switch {
			case sameOID(k.Oid, oidSysUpTimeInstance):
				out[0] = k
			case sameOID(k.Oid, oidSnmpTrapOID), sameOID(k.Oid, oidSnmpTrapEnterprise):
			default:
				out = append(out, k)
			}
		}
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// Forward is where notifications are sent on to, and as whom.
type Forward struct {
	Host    string
	Port    int
	Version string // v1, v2c or v3
	// Inform asks for an acknowledgement, which SNMPv1 has not.
	Inform    bool
	Community string
	V3        V3Params
	// ReceiverEngineID is the receiver's snmpEngineID, for an SNMPv3 INFORM: it
	// is discovered when empty, which not every receiver lets a sender do.
	ReceiverEngineID []byte
	// Engine is what an SNMPv3 trap is sent as.
	Engine *SenderEngine
	// Listening is the port this machine's own trap listener is on, 0 without
	// one.
	Listening int
	// Disabled are the versions that are off (SetDisabled).
	Disabled Versions
	// Timeout is how long one attempt at an INFORM waits, 3 s when zero. There
	// is one more: the outbox has its own, spread over half an hour.
	Timeout time.Duration
}

// Check says what is missing or contradictory before anything is sent.
func (f Forward) Check() error {
	if strings.TrimSpace(f.Host) == "" {
		return cannotForward{"the destination address is empty"}
	}
	if port := normalisePort(f.Port, DefaultTrapPort); int(port) == f.Listening && loopbackName(f.Host) {
		return ownListener(f.Listening)
	}
	switch f.Version {
	case "v1", "v2c":
		if f.Version == "v1" && f.Inform {
			return cannotForward{"SNMPv1 has no INFORM, so nothing can be acknowledged"}
		}
		if f.Community == "" {
			return cannotForward{"the community is empty"}
		}
		return nil
	case "v3":
	default:
		return cannotForward{fmt.Sprintf("%q is not a version of SNMP", f.Version)}
	}
	if strings.TrimSpace(f.V3.User) == "" {
		return cannotForward{"the SNMPv3 user is empty"}
	}
	sp, level, err := usmFor(f.V3)
	if err == nil {
		err = checkTrapUser(f.V3, sp, level)
	}
	if err != nil {
		return cannotForward{err.Error()}
	}
	if n := len(f.ReceiverEngineID); n != 0 && (n < 5 || n > 32) {
		return cannotForward{"an engine ID is 5 to 32 octets"} // RFC 3411, SnmpEngineID
	}
	return nil
}

// ErrCameFrom is a notification that would go back to where it came from.
// Sending it there tells nobody anything, and between two machines that forward
// to each other it would go round for ever.
var ErrCameFrom = errors.New("this notification came from the destination it would be forwarded to")

// Send sends on what Relay prepared, from the address the notification came
// from ("" for one made here).
func (f Forward) Send(body, source string) error {
	if err := f.Check(); err != nil {
		return err
	}
	if f.Disabled.Has(f.Version) {
		return VersionDisabled{f.Version}
	}
	kept, err := readKept(body)
	if err != nil {
		return cannotForward{err.Error()}
	}
	vars, err := varbinds(kept)
	if err != nil {
		return cannotForward{err.Error()}
	}

	timeout := f.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	g := &gosnmp.GoSNMP{
		Target:    strings.TrimSpace(f.Host),
		Port:      normalisePort(f.Port, DefaultTrapPort),
		Transport: "udp",
		Timeout:   timeout,
		Retries:   1,
	}
	var trap gosnmp.SnmpTrap
	switch f.Version {
	case "v1":
		g.Version, g.Community = gosnmp.Version1, f.Community
		if trap, err = v1From(vars); err != nil {
			return err
		}
	case "v2c":
		g.Version, g.Community = gosnmp.Version2c, f.Community
		trap.Variables = uptimeFirst(vars)
	case "v3":
		if err := f.signAs(g); err != nil {
			return err
		}
		trap.Variables = uptimeFirst(vars)
	}
	trap.IsInform = f.Inform

	// Connecting a UDP socket sends nothing: it resolves the name and picks the
	// route, which is what says where this would really go.
	if err := g.Connect(); err != nil {
		return oneLine(err)
	}
	defer g.Conn.Close()
	if err := f.checkRoute(g.Conn, vars, source); err != nil {
		return err
	}
	res, err := g.SendTrap(trap)
	switch {
	case err != nil && f.Inform && strings.Contains(err.Error(), "timeout"):
		return noAnswer{"the receiver did not acknowledge the notification"}
	case err != nil:
		return oneLine(explain(err))
	case !f.Inform:
		return nil
	case res == nil:
		return noAnswer{"the receiver did not acknowledge the notification"}
	case res.Error != gosnmp.NoError:
		return fmt.Errorf("the receiver answered %s", statusName(res.Error))
	}
	return nil
}

// signAs gives g the SNMPv3 user, and the engine that is authoritative for the
// message (RFC 3414 1.5.1): SnmpLens's own for a trap, which is how its receiver
// must know the user, and the receiver's for an INFORM.
func (f Forward) signAs(g *gosnmp.GoSNMP) error {
	sp, level, err := usmFor(f.V3)
	if err != nil {
		return cannotForward{err.Error()}
	}
	g.Version, g.SecurityModel, g.MsgFlags = gosnmp.Version3, gosnmp.UserSecurityModel, level
	g.SecurityParameters = sp
	if f.Engine != nil {
		g.ContextEngineID = string(f.Engine.id)
	}
	if f.Inform {
		sp.AuthoritativeEngineID = string(f.ReceiverEngineID)
		return nil
	}
	if f.Engine == nil || len(f.Engine.id) == 0 {
		return errors.New("SnmpLens has no engine ID to send an SNMPv3 trap as")
	}
	sp.AuthoritativeEngineID = string(f.Engine.id)
	sp.AuthoritativeEngineBoots, sp.AuthoritativeEngineTime = f.Engine.clock()
	return nil
}

// checkRoute refuses to send a notification to whoever it came from, or to the
// listener that would hear it here and forward it again.
func (f Forward) checkRoute(conn net.Conn, vars []gosnmp.SnmpPDU, source string) error {
	to, ok := conn.RemoteAddr().(*net.UDPAddr)
	if !ok {
		return nil
	}
	dest := to.AddrPort().Addr().Unmap()
	here := dest.IsLoopback()
	if from, ok := conn.LocalAddr().(*net.UDPAddr); ok && from.AddrPort().Addr().Unmap() == dest {
		here = true
	}
	if here && f.Listening != 0 && to.Port == f.Listening {
		return ownListener(to.Port)
	}
	if dest.IsLoopback() {
		return nil // where every program of this machine answers
	}
	if a, err := netip.ParseAddr(source); err == nil && a.Unmap() == dest {
		return ErrCameFrom
	}
	for _, v := range vars {
		if b, ok := v.Value.([]byte); ok && sameOID(v.Name, oidSnmpTrapAddress) {
			if a, ok := netip.AddrFromSlice(b); ok && a.Unmap() == dest {
				return ErrCameFrom
			}
		}
	}
	return nil
}

func ownListener(port int) error {
	return cannotForward{fmt.Sprintf("port %d of this machine is SnmpLens's own trap listener, "+
		"which would receive again everything it forwards", port)}
}

// loopbackName reports whether host is this machine by any configuration: what
// can be said of a destination before looking its name up.
func loopbackName(host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	a, err := netip.ParseAddr(host)
	return strings.EqualFold(host, "localhost") || err == nil && a.Unmap().IsLoopback()
}

// uptimeFirst puts sysUpTime.0 first, where RFC 3416 4.2.6 has it: gosnmp adds
// one of its own in front of anything else, and it counts from 1970.
func uptimeFirst(vars []gosnmp.SnmpPDU) []gosnmp.SnmpPDU {
	first := gosnmp.SnmpPDU{Name: oidSysUpTimeInstance, Type: gosnmp.TimeTicks, Value: uint32(0)}
	out := make([]gosnmp.SnmpPDU, 1, len(vars)+1)
	found := false
	for _, v := range vars {
		if !found && v.Type == gosnmp.TimeTicks && sameOID(v.Name, oidSysUpTimeInstance) {
			first, found = v, true
			continue
		}
		out = append(out, v)
	}
	out[0] = first
	return out
}

// v1From is a notification as an SNMPv1 Trap-PDU, by RFC 3584 3.2, which is
// v1AsV2 read backwards: a trap that came in v1 leaves with the header it had.
//
// One that carries a Counter64 has no SNMPv1 form and is refused, as the RFC
// has it: without the object it would be another notification.
func v1From(vars []gosnmp.SnmpPDU) (gosnmp.SnmpTrap, error) {
	t := gosnmp.SnmpTrap{AgentAddress: "0.0.0.0", Enterprise: oidSnmpTraps}
	var trapOID, enterprise string
	for _, v := range vars {
		switch {
		case v.Type == gosnmp.Counter64:
			return t, cannotForward{fmt.Sprintf("SNMPv1 cannot carry %s, a Counter64: "+
				"forward this notification in v2c or v3", v.Name)}
		case sameOID(v.Name, oidSnmpTrapOID):
			trapOID, _ = v.Value.(string)
		case sameOID(v.Name, oidSnmpTrapEnterprise):
			enterprise, _ = v.Value.(string)
		}
	}
	arcs := strings.Split(strings.Trim(trapOID, "."), ".")
	last := len(arcs) - 1
	specific, err := strconv.ParseUint(arcs[last], 10, 32)
	if last < 2 || err != nil {
		return t, cannotForward{"the notification names no snmpTrapOID.0, which an SNMPv1 trap is made from"}
	}
	if generic, ok := strings.CutPrefix("."+strings.Join(arcs, "."), oidSnmpTraps+"."); ok &&
		!strings.Contains(generic, ".") && specific >= 1 && specific <= 6 {
		t.GenericTrap = int(specific) - 1
		if strings.Trim(enterprise, ".") != "" {
			t.Enterprise = enterprise
		}
	} else {
		if specific > math.MaxInt32 {
			return t, cannotForward{fmt.Sprintf("SNMPv1 cannot carry a specific-trap of %d", specific)}
		}
		// Less the zero before the last arc, which is how SMIv2 writes what an
		// SNMPv1 trap was.
		if arcs[last-1] == "0" {
			last--
		}
		t.GenericTrap, t.SpecificTrap = 6, int(specific)
		t.Enterprise = "." + strings.Join(arcs[:last], ".")
	}

	timed := false
	for _, v := range vars {
		switch {
		case sameOID(v.Name, oidSnmpTrapOID):
			continue
		case !timed && sameOID(v.Name, oidSysUpTimeInstance):
			if ticks, ok := v.Value.(uint32); ok {
				t.Timestamp, timed = uint(ticks), true
				continue
			}
		case sameOID(v.Name, oidSnmpTrapAddress):
			// In the header, and on the list too only if it does not fit there.
			if b, ok := v.Value.([]byte); ok && len(b) == net.IPv4len {
				t.AgentAddress = net.IP(b).String()
				continue
			}
		case sameOID(v.Name, oidSnmpTrapEnterprise) && sameOID(enterprise, t.Enterprise):
			continue
		}
		t.Variables = append(t.Variables, v)
	}
	return t, nil
}

// SenderEngine is the engine SnmpLens sends SNMPv3 traps as.
//
// Its receivers remember the boots and the time they last heard from it, and
// drop what is older (RFC 3414 3.2.7), a trap in silence. Boots is therefore
// taken from the date — the seconds since 2024 when the count started, which
// fits its 31 bits until 2092 — rather than counted in a file: it rises across
// restarts, and when the engine ID moves to the system service or to another
// computer by a backup, with nothing to carry along. The clock is the system's
// and not the process's, which stops while the computer sleeps; put back, it
// starts a new count.
type SenderEngine struct {
	id []byte

	mu      sync.Mutex
	boots   uint32
	started int64
	last    int64
	now     func() int64
}

// NewSenderEngine is the engine named id.
func NewSenderEngine(id []byte) *SenderEngine {
	return &SenderEngine{id: id, now: func() int64 { return time.Now().Unix() }}
}

var bootsEpoch = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

func (e *SenderEngine) clock() (boots, seconds uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	if e.boots == 0 || now-e.started < e.last {
		since := min(max(now-bootsEpoch, 1), math.MaxInt32-1)
		e.boots, e.started, e.last = max(e.boots+1, uint32(since)), now, 0
	}
	e.last = now - e.started
	return e.boots, uint32(e.last)
}

// cannotForward is a failure every attempt would meet: the outbox gives up on
// one at once rather than half an hour later (notify.Permanent).
type cannotForward struct{ why string }

func (e cannotForward) Error() string { return e.why }

// Permanent is what notify.Permanent asks.
func (e cannotForward) Permanent() bool { return true }

// noAnswer is an INFORM nobody acknowledged: a net.Error, as a connection that
// timed out is, so the outbox takes it for the destination's and not for this
// notification's.
type noAnswer struct{ why string }

func (e noAnswer) Error() string { return e.why }
func (noAnswer) Timeout() bool   { return true }
func (noAnswer) Temporary() bool { return true }

// oneLine keeps what an error says and drops the stack gosnmp writes after it
// when it recovers from a panic of its own: the delivery log shows it.
func oneLine(err error) error {
	first, rest, _ := strings.Cut(err.Error(), "\n")
	if rest == "" {
		return err
	}
	return errors.New(first)
}

func sameOID(a, b string) bool { return strings.Trim(a, ".") == strings.Trim(b, ".") }
