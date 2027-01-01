package snmp

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/textual"

	"github.com/gosnmp/gosnmp"
)

// DefaultPort is the SNMP agent port used when none is given.
const DefaultPort = 161

// normalisePort clamps a port into the range a uint16 can hold.
//
// gosnmp takes a uint16, and Go truncates silently on conversion: a port of
// 70000 becomes 4464 and the request goes somewhere nobody asked for. The
// value arrives from the renderer, so it is not this package's to trust.
func normalisePort(port int, fallback uint16) uint16 {
	if port <= 0 || port > 65535 {
		return fallback
	}
	return uint16(port)
}

// V3Params holds all security parameters for an SNMPv3 connection.
type V3Params struct {
	User        string `json:"User"`
	AuthProto   string `json:"AuthProto"`
	AuthPass    string `json:"AuthPass"`
	PrivProto   string `json:"PrivProto"`
	PrivPass    string `json:"PrivPass"`
	SecLevel    string `json:"SecLevel"`
	ContextName string `json:"ContextName"`
}

// Result represents the outcome of an SNMP operation.
type Result struct {
	Oid   string      `json:"oid"`
	Type  string      `json:"type"`
	Value interface{} `json:"value"`
	// Sent are the octets of an OCTET STRING or an Opaque in hexadecimal, when
	// Value is not enough to have them back: one octet, 0xA0, is shown as a text of
	// two letters is. What is written of a result, the history, keeps it so.
	Sent string `json:"octets,omitempty"`
	// octets are what an OCTET STRING or an Opaque was sent as: Value is what
	// is shown of it. Unexported, so nothing that writes a Result carries them.
	octets []byte
}

// Octets are what an OCTET STRING or an Opaque was sent as, and false for any
// other value and for one that does not say: read back from a history, where
// "A0" may be the letters or the octet.
func (r *Result) Octets() ([]byte, bool) {
	if r == nil || r.Type != gosnmp.OctetString.String() && r.Type != gosnmp.Opaque.String() {
		return nil, false
	}
	if r.octets != nil {
		return r.octets, true
	}
	if r.Sent != "" {
		b, err := hex.DecodeString(r.Sent)
		return b, err == nil
	}
	shown, ok := r.Value.(string)
	if !ok || oneOctet.MatchString(shown) {
		return nil, false
	}
	return octetsShown(shown), true
}

// oneOctet is what one octet that is no text is shown as.
var oneOctet = regexp.MustCompile(`^[0-9A-F]{2}$`)

// octetsShown are the octets a value is most likely the sight of.
func octetsShown(shown string) []byte {
	if shownInHex.MatchString(shown) {
		if b, err := hex.DecodeString(strings.ReplaceAll(shown, ":", "")); err == nil {
			return b
		}
	}
	return []byte(shown)
}

// keep holds the octets a value was sent as, and says them beside it when it
// does not.
func (r *Result) keep(octets []byte) {
	r.octets, r.Sent = octets, ""
	if shown, ok := r.Value.(string); ok && octets != nil && !bytes.Equal(octetsShown(shown), octets) {
		r.Sent = hex.EncodeToString(octets)
	}
}

// shownInHex is octets as formatOctetString writes them.
var shownInHex = regexp.MustCompile(`^[0-9A-F]{2}(:[0-9A-F]{2})+$`)

// Typable says that what is shown of it, typed back, is what it was sent as: a text of one
// line, and not octets shown in hexadecimal, which would be written as the letters.
func (r *Result) Typable() bool {
	shown, text := r.Value.(string)
	switch {
	case !text:
		return true
	case strings.ContainsAny(shown, "\r\n\t"):
		return false
	case r.octets == nil: // the octets were not kept, so by what it looks like
		return !shownInHex.MatchString(shown)
	}
	return shown == string(r.octets)
}

// BulkResult wraps the result of an SNMP operation for a single target.
type BulkResult struct {
	Target         string  `json:"target"`
	Result         *Result `json:"result"`
	Error          string  `json:"error,omitempty"`
	ResponseTimeMs int64   `json:"responseTimeMs"`
	// Partial is what ended a walk before its end, whose Result is what was read
	// until then: Stopped, OutOfTime, or the error. A watched one's only.
	Partial string `json:"partial,omitempty"`
}

// DebugEntry represents a single SNMP debug log entry.
type DebugEntry struct {
	Timestamp string `json:"timestamp"`
	Message   string `json:"message"`
}

// Client handles SNMP operations.
type Client struct {
	// scans are the sockets the scans under way share.
	scans sockets
	// disabled says which versions are off (SetDisabled), and live is what is open.
	disabled func() Versions
	live     underWay

	// trapMu guards trapListener, which is written by StartTrapListener on the
	// caller's goroutine, set to nil by the listener goroutine when Listen
	// returns, and read by StopTrapListener. Nothing guarded the three and they
	// raced reproducibly under -race — and visibly without it, since a Start
	// following a Stop could be refused by a listener that had not cleared
	// itself yet, or clobber one that was still running.
	//
	// trapBound and trapDone belong to the SAME listener as trapListener and are
	// replaced with it. gosnmp's own Listening() cannot be used for this by more
	// than one waiter: it is `make(chan bool, 1)` carrying a VALUE, not a channel
	// that closes, so the first receiver takes it and every other one waits for
	// ever. These two are closed, which is a broadcast.
	trapMu       sync.Mutex
	trapListener *gosnmp.TrapListener
	// trapSaid is why it did not bind, as the log last said it.
	trapSaid  string
	trapBound chan struct{} // closed once the socket is bound
	trapDone  chan struct{} // closed once Listen has returned
	// trapPort and trapUsers are what the running listener was started with,
	// under trapMu: UpdateTrapUsers restarts on the same port, and only when
	// the users differ.
	trapPort  int
	trapUsers []V3Params
	// trapEngineID is the snmpEngineID the listener stands for
	// (SetTrapEngineID), under trapMu.
	trapEngineID string
	// trapResult is what the running listener's Listen returned, written
	// before trapDone closes (TrapListenerBound).
	trapResult *listenResult
	// trapFailed is why the last listener ended without binding, kept once
	// it has cleared itself and until another starts: a port that cannot be
	// opened fails Listen at once, and its goroutine can unwind before
	// anybody asks TrapListenerBound why.
	trapFailed error
	// refusals keeps a notification refused for its security level from being
	// logged once per datagram (refuseBelowItsLevel).
	refusals quietLog
	// unheard are the notifications refused for their version (refuseDisabled).
	unheard refusedVersions
	// trapLife serialises the listener's LIFECYCLE — start, stop, and a change
	// of users, which is a stop and a start back to back; another start or
	// stop landing between the two would be undone by the second. Separate
	// from trapMu because a stop waits for the listen goroutine, and that
	// goroutine takes trapMu to clear the field.
	trapLife     sync.Mutex
	debugEnabled bool
	debugLog     []DebugEntry
	debugMu      sync.Mutex
	// recorder durably journals received traps. Defaults to events.Nop so a
	// trap listener goroutine can always call it without a nil check.
	recorder events.Recorder
	// emitter is where the trap listener says what it heard, and that it could
	// not listen, to whatever shows it. Nil says nothing: a test, a client that
	// only asks. The package knows no window: the engine hands its own.
	emitter func(name string, data ...interface{})
}

// NewClient creates a new SNMP client.
func NewClient() *Client {
	return &Client{recorder: events.Nop{}}
}

// SetEmitter makes the client say what happens through emit. Set before the
// client is used.
func (c *Client) SetEmitter(emit func(name string, data ...interface{})) {
	c.emitter = emit
}

// emit says what happened to whatever shows this client, if anything does.
func (c *Client) emit(name string, data ...interface{}) {
	if c.emitter != nil {
		c.emitter(name, data...)
	}
}

// SetRecorder wires the event journal. Without it, received traps exist only as
// a runtime event emitted at the webview: with no window listening they vanish
// with no error at all.
func (c *Client) SetRecorder(r events.Recorder) {
	if r == nil {
		r = events.Nop{}
	}
	c.recorder = r
}

// SetDebugMode enables or disables SNMP packet debug logging.
func (c *Client) SetDebugMode(enabled bool) {
	c.debugEnabled = enabled
}

// GetDebugLog returns a copy of the current debug log buffer.
func (c *Client) GetDebugLog() []DebugEntry {
	c.debugMu.Lock()
	defer c.debugMu.Unlock()
	out := make([]DebugEntry, len(c.debugLog))
	copy(out, c.debugLog)
	return out
}

// ClearDebugLog empties the debug log buffer.
func (c *Client) ClearDebugLog() {
	c.debugMu.Lock()
	defer c.debugMu.Unlock()
	c.debugLog = nil
}

// concurrentExecute runs fn for each target in parallel and collects BulkResults.
func concurrentExecute(targets []string, fn func(target string) *BulkResult) []*BulkResult {
	var wg sync.WaitGroup
	resultsChan := make(chan *BulkResult, len(targets))

	for _, target := range targets {
		wg.Add(1)
		go func(t string) {
			defer wg.Done()
			resultsChan <- fn(t)
		}(target)
	}

	wg.Wait()
	close(resultsChan)

	results := make([]*BulkResult, 0, len(targets))
	for res := range resultsChan {
		results = append(results, res)
	}
	return results
}

// newGoSNMP creates and configures a GoSNMP instance.
func (c *Client) newGoSNMP(target, community, version string, port, timeoutSec, retries int, v3 V3Params) (*gosnmp.GoSNMP, error) {
	// Everything that asks a device goes through here, a scan's attempts included.
	if err := c.off(version); err != nil {
		return nil, err
	}
	// A target may name its own port ("127.0.0.1:1162"), which then wins over
	// the port field (netaddr.SplitTarget).
	host, port := netaddr.SplitTarget(target, port)
	g := &gosnmp.GoSNMP{
		Target:    host,
		Port:      normalisePort(port, DefaultPort),
		Community: community,
		Timeout:   time.Duration(timeoutSec) * time.Second,
		Retries:   retries,
	}

	switch version {
	case "v1":
		g.Version = gosnmp.Version1
	case "v2c":
		g.Version = gosnmp.Version2c
	case "v3":
		g.Version = gosnmp.Version3
		g.ContextName = v3.ContextName

		usm, secLevel, err := usmFor(v3)
		if err != nil {
			return nil, err
		}
		g.SecurityModel = gosnmp.UserSecurityModel
		g.MsgFlags = secLevel
		g.SecurityParameters = usm
	default:
		return nil, fmt.Errorf("unsupported SNMP version: %s", version)
	}

	// Attach debug logger if enabled
	if c.debugEnabled {
		g.Logger = gosnmp.NewLogger(log.New(&ringLogWriter{
			client:  c,
			secrets: []string{community, v3.AuthPass, v3.PrivPass},
		}, "", 0))
	}

	return g, nil
}

// ringLogWriter adapts ringLogger as io.Writer for log.New
type ringLogWriter struct {
	client *Client
	// secrets are the credential values of the request that created this
	// writer, removed from every line before it is buffered.
	secrets []string
}

func (w *ringLogWriter) Write(p []byte) (n int, err error) {
	msg := scrubSecrets(strings.TrimSpace(string(p)), w.secrets)
	if msg == "" {
		return len(p), nil
	}
	w.client.debugMu.Lock()
	defer w.client.debugMu.Unlock()
	w.client.debugLog = append(w.client.debugLog, DebugEntry{
		Timestamp: time.Now().Format("15:04:05.000"),
		Message:   msg,
	})
	if len(w.client.debugLog) > 500 {
		w.client.debugLog = w.client.debugLog[len(w.client.debugLog)-500:]
	}
	return len(p), nil
}

// --- Security helpers ---

func getSecurityLevel(level string) (gosnmp.SnmpV3MsgFlags, error) {
	switch level {
	case "NoAuthNoPriv":
		return gosnmp.NoAuthNoPriv, nil
	case "AuthNoPriv":
		return gosnmp.AuthNoPriv, nil
	case "AuthPriv":
		return gosnmp.AuthPriv, nil
	default:
		return gosnmp.NoAuthNoPriv, fmt.Errorf("invalid security level: %s", level)
	}
}

func getAuthProtocol(proto string) (gosnmp.SnmpV3AuthProtocol, error) {
	switch strings.ToUpper(proto) {
	case "MD5":
		return gosnmp.MD5, nil
	case "SHA":
		return gosnmp.SHA, nil
	case "SHA224":
		return gosnmp.SHA224, nil
	case "SHA256":
		return gosnmp.SHA256, nil
	case "SHA384":
		return gosnmp.SHA384, nil
	case "SHA512":
		return gosnmp.SHA512, nil
	case "NONE", "":
		return gosnmp.NoAuth, nil
	default:
		return gosnmp.NoAuth, fmt.Errorf("invalid authentication protocol: %s", proto)
	}
}

func getPrivProtocol(proto string) (gosnmp.SnmpV3PrivProtocol, error) {
	switch strings.ToUpper(proto) {
	case "DES":
		return gosnmp.DES, nil
	case "AES", "AES128":
		return gosnmp.AES, nil
	case "AES192":
		return gosnmp.AES192, nil
	case "AES256":
		return gosnmp.AES256, nil
	case "AES192C":
		return gosnmp.AES192C, nil
	case "AES256C":
		return gosnmp.AES256C, nil
	case "NONE", "":
		return gosnmp.NoPriv, nil
	default:
		return gosnmp.NoPriv, fmt.Errorf("invalid privacy protocol: %s", proto)
	}
}

func formatSnmpValue(variable gosnmp.SnmpPDU) interface{} {
	switch variable.Type {
	case gosnmp.OctetString:
		b, ok := variable.Value.([]byte)
		if !ok {
			return fmt.Sprintf("%v", variable.Value)
		}
		return formatOctetString(b)
	case gosnmp.ObjectIdentifier:
		// OID values are strings (e.g. ".1.3.6.1.6.3.1.1.5.3") — return as-is
		return fmt.Sprintf("%v", variable.Value)
	case gosnmp.IPAddress:
		if variable.Value == nil {
			return "" // of no octets
		}
		return fmt.Sprintf("%v", variable.Value)
	case gosnmp.Opaque:
		// Arbitrary octets, shown as an OCTET STRING's are.
		if b, ok := variable.Value.([]byte); ok {
			return formatOctetString(b)
		}
		return fmt.Sprintf("%v", variable.Value)
	case gosnmp.OpaqueFloat, gosnmp.OpaqueDouble:
		return floatValue(variable.Value)
	case gosnmp.NoSuchObject:
		return "noSuchObject"
	case gosnmp.NoSuchInstance:
		return "noSuchInstance"
	case gosnmp.EndOfMibView:
		return "endOfMibView"
	default:
		// Convert *big.Int to primitive types for reliable JSON serialization
		// through the Wails bridge. *big.Int can serialize as an object instead
		// of a number, breaking frontend numeric parsing and chart rendering.
		bi := gosnmp.ToBigInt(variable.Value)
		if bi.IsInt64() {
			return bi.Int64()
		}
		if bi.IsUint64() {
			return bi.Uint64()
		}
		// Fallback for extremely large values
		return bi.String()
	}
}

// floatValue is the number an Opaque Float or Double carries. gosnmp's ToBigInt
// knows integers only and answers 0 for it, so net-snmp's laLoadFloat, and
// every sensor that reports a decimal, read as 0 and charted a flat line.
//
// A Float is given as its shortest decimal, 0.35 and not 0.3499999940395355,
// from which its 32 bits are had back exactly. What JSON has no number for is
// said in words: encoding/json refuses a NaN, and the whole answer with it.
func floatValue(v any) any {
	bits, f := 64, 0.0
	switch n := v.(type) {
	case float32:
		bits, f = 32, float64(n)
	case float64:
		f = n
	default:
		return fmt.Sprintf("%v", v)
	}
	s := strconv.FormatFloat(f, 'g', -1, bits)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return s
	}
	f, _ = strconv.ParseFloat(s, 64)
	return f
}

// formatOctetString renders an OCTET STRING as text when it is printable, or as
// colon-separated uppercase hex otherwise (the convention for MAC/PhysAddress
// and other binary values) — mirroring what snmpwalk does for strings without a
// DISPLAY-HINT. The raw bytes are only available here, so this decision must be
// made on the Go side: once the value crosses the bridge as a mangled string the
// original bytes cannot be recovered.
func formatOctetString(b []byte) string {
	if textual.Printable(b) {
		return string(b)
	}
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = fmt.Sprintf("%02X", c)
	}
	return strings.Join(parts, ":")
}

// redacted is what a credential looks like in the debug log.
const redacted = "[redacted]"

// Fields gosnmp prints in the clear. SnmpPacket.SafeString is not safe: it
// formats "Community:%s" on every SENDING PACKET (marshal.go:159), and
// unmarshalling logs "Parsed community %s" (marshal.go:1010).
var (
	// gosnmp's SafeString prints "…, Community:%s, PDUType:%s, …", so the
	// community is bounded by the NEXT FIELD NAME, not by the next comma. It
	// used to be matched as `Community:[^,]*`, which is right until a community
	// contains a comma — and then everything after it survived into the buffer
	// the debug panel shows. A community is an arbitrary octet string; nothing
	// stops an operator, or a trap sender, from putting a comma in one.
	//
	// Anchored first, loose second: the anchored pattern is exact for the shape
	// gosnmp actually logs, and the loose one still covers any other line that
	// names the field.
	communityInPacket = regexp.MustCompile(`Community:.*?, PDUType:`)
	communityField    = regexp.MustCompile(`Community:[^,
]*`)
	// "Parsed community %s" ends the line, so everything to the end of it is
	// the value. `\S*` stopped at the first space and leaked the rest of a
	// community containing one.
	parsedCommunity = regexp.MustCompile(`Parsed community .*`)
	// A raw packet, rendered by fmt as decimal bytes. gosnmp prints whole
	// datagrams this way — "GET RESPONSE OK: %+v" on a []byte (marshal.go:313),
	// and the same shape at "Last 4 Bytes" and "Enterprise" — and in SNMPv1 and
	// v2c the community IS in those bytes, by protocol design. There is no
	// scrubbing a packet dump: the credential is the payload.
	//
	// Four numbers minimum, so an ordinary "[1 2]" in a message is left alone.
	byteDump = regexp.MustCompile(`\[\d{1,3}( \d{1,3}){3,}\]`)
)

// scrubSecrets removes credential values from one debug line.
//
// At the writer, not at the display. The buffer is read by SnmpGetDebugLog and
// shown in the debug panel, where Anonymous Mode masked IP addresses and
// nothing else — so a screen share or a screenshot with debug enabled put the
// community string on someone else's monitor. Keeping it out of the buffer
// also covers every future reader of that buffer, which masking at one panel
// does not.
//
// Both halves matter. The patterns catch a community this writer was not told
// about — a trap sender's, say. The values catch a credential printed in a
// shape the patterns do not know, which is the failure mode a gosnmp upgrade
// would introduce silently.
func scrubSecrets(msg string, secrets []string) string {
	msg = communityInPacket.ReplaceAllString(msg, "Community:"+redacted+", PDUType:")
	msg = communityField.ReplaceAllString(msg, "Community:"+redacted)
	msg = parsedCommunity.ReplaceAllString(msg, "Parsed community "+redacted)
	msg = byteDump.ReplaceAllStringFunc(msg, redactBytes)

	for _, secret := range secrets {
		// Below three characters a value is as likely to be ordinary text as a
		// credential, and replacing every "a" in the log would destroy it.
		// Those are still covered by the patterns above.
		if len(secret) < 3 {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, redacted)
	}
	return msg
}

// redactBytes replaces a decimal packet dump with its length.
//
// The length is the part worth keeping: "did the response arrive, and how big
// was it" is what the dump is read for, while the bytes themselves carry the
// community verbatim on every v1 and v2c exchange. Redacting only the
// credential inside would need to know it, and the listener does not know a
// trap sender's.
func redactBytes(match string) string {
	n := strings.Count(match, " ") + 1
	return fmt.Sprintf("[%d bytes %s]", n, redacted)
}
