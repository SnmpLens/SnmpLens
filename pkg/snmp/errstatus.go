package snmp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/netaddr"
)

// A Response whose error-status is not noError carries no values: RFC 3416
// 4.2.1 has the agent send the request's own varbinds back, each holding NULL,
// and RFC 1157 does the same for SNMPv1. gosnmp hands that packet over WITHOUT
// an error, so a reader that does not look at the status reads every NULL as a
// value — formatSnmpValue renders one as 0. That is how a GET refused with
// authorizationError came back as a successful read of nothing, how "Test
// connection" reported success to a device that had just refused it, and how a
// polling session charted zeros from a device that answered every round with a
// refusal. Every read here checks the status before it reads a varbind.

// statusName is an error-status as RFC 3416 spells it — authorizationError,
// noSuchName, tooBig — which is what net-snmp prints and what the documentation
// a person searches with says. gosnmp's String() gives the Go constant's name,
// capitalised.
func statusName(s gosnmp.SNMPError) string {
	name := s.String()
	if strings.HasPrefix(name, "SNMPError(") {
		// Not one RFC 3416 defines; the number is all there is to say.
		return fmt.Sprintf("error-status %d", uint8(s))
	}
	return strings.ToLower(name[:1]) + name[1:]
}

// statusMeanings says, in plain words, what the statuses a READ can earn mean.
// The others are a SET's, which reports them as it always has.
var statusMeanings = map[gosnmp.SNMPError]string{
	gosnmp.TooBig:              "its answer would not fit in one message",
	gosnmp.NoSuchName:          "it has no object by that name",
	gosnmp.GenErr:              "it could not process the request",
	gosnmp.NoAccess:            "these identifiers may not access it",
	gosnmp.ResourceUnavailable: "it lacked the resources to answer",
	// RFC 3413 3.2: the message passed the USM and the access control refused
	// it. The usual cause is a request below the level the user's group asks
	// for, which is net-snmp's "rouser NAME priv" met at authNoPriv. An object
	// merely outside the user's view is noSuchObject instead.
	gosnmp.AuthorizationError: "its access control refused these identifiers; in SNMPv3, usually a " +
		"security level below the one the user is configured with",
}

// setRefused begins what is said of a SET the device refused; its reason follows, by
// gosnmp's name for it.
const setRefused = "set failed with error: "

// SetRefusal is the reason a device gave for not doing a SET, from what is said of it, and
// whether that is what is said: NoAccess, WrongValue.
func SetRefusal(why string) (status string, ok bool) { return strings.CutPrefix(why, setRefused) }

// answered is the error a Response with error-status s stands for.
func answered(s gosnmp.SNMPError) error {
	msg := "the agent answered " + statusName(s)
	if why := statusMeanings[s]; why != "" {
		msg += " (" + why + ")"
	}
	return errors.New(msg)
}

// gosnmpNotAuthentic is how gosnmp ends an SNMPv3 request whose every answer
// failed authentication (v3.go, testAuthentication, which builds it with
// fmt.Errorf rather than a sentinel). TestGosnmpStillCallsARefusalNotAuthentic
// holds gosnmp to the wording.
const gosnmpNotAuthentic = "incoming packet is not authentic"

// errV3Refused is what that error means, said so that it can be acted on.
//
// A device that refuses an SNMPv3 request — a user it does not have, a level
// above the user's, a wrong digest, a wrong privacy key — says so in a Report,
// and a Report is not authenticated: it cannot be, since the keys are what is in
// question. At authNoPriv and authPriv gosnmp checks every answer at the level
// of the request, sets the Report aside and retries, and when the retries run
// out says "incoming packet is not authentic, discarding". So four different
// mistakes read the same, and the words describe gosnmp's last step rather than
// the device's refusal. Which check failed cannot be recovered: gosnmp has
// dropped the Report by then. gosnmp's words stay at the end, because they are
// what a search finds.
var errV3Refused = errors.New("the device refused these SNMPv3 identifiers (user name, security level, " +
	"authentication or privacy protocol or passphrase); its refusal is not authenticated, so it cannot " +
	"say which (gosnmp: " + gosnmpNotAuthentic + ")")

// explain says what an error from gosnmp means where its own words do not.
func explain(err error) error {
	if err != nil && strings.Contains(err.Error(), gosnmpNotAuthentic) {
		return errV3Refused
	}
	if netaddr.Refused(err) {
		return errNothingListens
	}
	return err
}

// errNothingListens is a port the host itself says is closed: an ICMP port
// unreachable, which the socket reports in the system's words, with this
// machine's port in them.
var errNothingListens = errors.New("nothing answers SNMP at this address: the host is reached and its port is closed (connection refused)")

// refusesAll says that the device turned away whoever was asking, and not what was
// asked for. gosnmp's are the Reports that answer a user without authentication;
// with it they are errV3Refused.
func refusesAll(err error) bool {
	for _, refusal := range []error{errNothingListens, errV3Refused, gosnmp.ErrUnknownUsername,
		gosnmp.ErrUnknownSecurityLevel, gosnmp.ErrWrongDigest, gosnmp.ErrDecryption} {
		if errors.Is(err, refusal) {
			return true
		}
	}
	return false
}

// silent says that nothing came back: gosnmp waited as often as it was told to, or
// the network said that nothing gets there ("no route to host", which is how a
// device switched off on the same network ends).
func silent(err error) bool {
	var op *net.OpError
	return errors.Is(err, gosnmp.ErrMaxRetriesExceeded) || errors.As(err, &op)
}

// notAsked begins what is said of an OID a device was not asked for, having failed
// as a whole just before; what it failed with follows.
const notAsked = "not asked, the device having just failed: "

// DeviceError is the device's own error in what is said of an OID: of one that was
// not asked, what the device failed with before it.
func DeviceError(why string) string { return strings.TrimPrefix(why, notAsked) }

// getFunc is one GET on the wire: gosnmp's, or a test's stand-in for an agent.
type getFunc func(oids []string) (*gosnmp.SnmpPacket, error)

// readOIDs reads oids from one agent, MaxVarbindsPerGet to a request, into
// results and errs, each keyed by the OID as it was ASKED for (see
// MultiResult). Every OID ends up in exactly one of the two.
//
// Two error-statuses are answered by asking again, as net-snmp's snmpget does:
//
//   - One that names a varbind (error-index 1 to n) is about THAT varbind: an
//     SNMPv1 agent answers noSuchName for one missing object, and the whole
//     Response then carries no values (RFC 1157 4.1.2). One OID the agent lacks
//     used to blank every other OID of its chunk — thirty readings in a
//     polling session, over one typo. That OID takes the error and the rest are
//     sent again, which is snmp_fix_pdu. SNMPv2c and v3 report a missing object
//     in its varbind (noSuchObject, noSuchInstance) with noError, and never get
//     here.
//   - tooBig has no index (RFC 3416 4.2.1): the answer to the whole request
//     would not fit. The chunk is halved and each half asked for; one OID whose
//     answer alone does not fit takes the error.
//
// authorizationError is the request's, whatever its index says — access
// control refused the identifiers, not an object — and so is any status whose
// index names no varbind of the request: every OID of the chunk takes it.
//
// A device that failed as a whole is not asked for the chunks left, each of which
// would be waited for as long as the first: 180 OIDs of a silent device took 12 s
// at one second and one retry. One that refuses whoever asks has said so. One that
// left a chunk unanswered may have lost that datagram, or not have been able to
// answer that much, so it is asked once more, for its uptime: if that comes back,
// the other chunks are asked for as if nothing had happened, and if it does not,
// they are left, each OID saying so (notAsked). Its uptime and none of the OIDs,
// since every agent has it, and those of a chunk may all belong to a part of the
// agent that hangs while the rest answers. An agent that answers small requests
// and never large ones is so waited for as long as it was before, and is asked one
// more small one a chunk.
//
// It terminates: every request either settles its whole chunk, settles one OID
// and gives back the rest, or splits a chunk of two or more in two. Counting
// 2n-1 for a chunk of n, each request lowers the total by at least one, so
// there are at most 2*len(oids) requests, and one for each chunk that was not
// answered.
func readOIDs(ctx context.Context, get getFunc, oids []string, results map[string]*Result, errs map[string]string) {
	var queue [][]string
	for from := 0; from < len(oids); from += MaxVarbindsPerGet {
		queue = append(queue, oids[from:min(from+MaxVarbindsPerGet, len(oids))])
	}
	fail := func(chunk []string, msg string) {
		for _, oid := range chunk {
			errs[oid] = msg
		}
	}
	cancelled := func() bool { return ctx != nil && ctx.Err() != nil }
	leave := func(why string) {
		for _, chunk := range queue {
			fail(chunk, notAsked+why)
		}
	}
	for len(queue) > 0 {
		chunk := queue[0]
		queue = queue[1:]

		// Between requests, because that is the granularity a serial loop can
		// offer: a cancelled poll stops here instead of paying every remaining
		// timeout.
		if cancelled() {
			fail(chunk, ctx.Err().Error())
			for _, rest := range queue {
				fail(rest, ctx.Err().Error())
			}
			return
		}

		packet, err := get(chunk)
		if err != nil {
			err = explain(err)
			why := fmt.Sprintf("get failed: %v", err)
			fail(chunk, why)
			if len(queue) == 0 || cancelled() {
				continue
			}
			if silent(err) {
				_, err = get([]string{oidSysUpTimeInstance})
				err = explain(err)
			}
			if (silent(err) || refusesAll(err)) && !cancelled() {
				leave(why)
				return
			}
			continue
		}
		status, at := packet.Error, int(packet.ErrorIndex)
		switch {
		case status == gosnmp.NoError:
			for i, oid := range chunk {
				if i >= len(packet.Variables) {
					errs[oid] = "no result returned"
					continue
				}
				v := packet.Variables[i]
				results[oid] = ResultOf(v)
			}
		case status == gosnmp.TooBig && len(chunk) > 1:
			half := len(chunk) / 2
			queue = append([][]string{chunk[:half], chunk[half:]}, queue...)
		case status != gosnmp.TooBig && status != gosnmp.AuthorizationError && at >= 1 && at <= len(chunk):
			errs[chunk[at-1]] = fmt.Sprintf("get failed: %v", answered(status))
			// A new slice: chunk shares the caller's backing array.
			if rest := slices.Concat(chunk[:at-1], chunk[at:]); len(rest) > 0 {
				queue = append([][]string{rest}, queue...)
			}
		default:
			why := fmt.Sprintf("get failed: %v", answered(status))
			fail(chunk, why)
			// Identifiers that have just read something are not refused: an agent
			// that says so then means this chunk.
			if status == gosnmp.AuthorizationError && len(results) == 0 {
				leave(why)
				return
			}
		}
	}
}
