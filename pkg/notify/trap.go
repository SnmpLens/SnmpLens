package notify

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/snmp"
)

// TrapConfig is another manager the traps received here are sent on to, in the
// version it hears. What proves who sends — the community, the passphrases —
// is a TrapSecret and is not in here.
type TrapConfig struct {
	Host string `json:"host"`
	// Port is 162 when zero.
	Port    int    `json:"port"`
	Version string `json:"version"` // v1, v2c or v3
	// Inform waits for the manager to acknowledge each one, and tries again when
	// it does not: a trap that is lost is lost in silence. Not in v1.
	Inform bool `json:"inform,omitempty"`

	// --- v3 ---
	User      string `json:"user,omitempty"`
	SecLevel  string `json:"secLevel,omitempty"`
	AuthProto string `json:"authProto,omitempty"`
	PrivProto string `json:"privProto,omitempty"`
	// EngineID is the manager's, in hex, for an INFORM. Left empty, the manager
	// is asked for it, which another SnmpLens does not answer.
	EngineID string `json:"engineId,omitempty"`
}

// TrapSecret is what a trap destination keeps in the one secret a sink has.
type TrapSecret struct {
	Community string `json:"community,omitempty"`
	AuthPass  string `json:"authPass,omitempty"`
	PrivPass  string `json:"privPass,omitempty"`
}

// ReadTrapSecret reads what String wrote, and nothing from anything else.
func ReadTrapSecret(stored string) TrapSecret {
	var s TrapSecret
	json.Unmarshal([]byte(stored), &s)
	return s
}

// String is s as it is stored, empty when it holds nothing.
func (s TrapSecret) String() string {
	if s == (TrapSecret{}) {
		return ""
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// MergeTrapSecret is what was typed over what is stored: a form never receives
// a credential, so a field it leaves empty is one it does not change.
func MergeTrapSecret(stored, typed string) string {
	s, t := ReadTrapSecret(stored), ReadTrapSecret(typed)
	for _, f := range []struct{ to, from *string }{
		{&s.Community, &t.Community}, {&s.AuthPass, &t.AuthPass}, {&s.PrivPass, &t.PrivPass},
	} {
		if *f.from != "" {
			*f.to = *f.from
		}
	}
	return s.String()
}

// ValidateTrap says what is wrong with a trap destination as it is written,
// short of its credentials: a backup opened without its passphrase brings one
// back without them, and it is worth keeping.
func ValidateTrap(cfg TrapConfig) error {
	return TrapSink{Config: cfg, Secret: TrapSecret{Community: "-", AuthPass: "-", PrivPass: "-"}}.Check()
}

func (c TrapConfig) forward(s TrapSecret) (snmp.Forward, error) {
	if c.Port < 0 || c.Port > 65535 {
		return snmp.Forward{}, fmt.Errorf("%d is not a valid port", c.Port)
	}
	id, err := hex.DecodeString(strings.NewReplacer(":", "", " ", "", "0x", "").Replace(c.EngineID))
	if err != nil {
		return snmp.Forward{}, errors.New("the receiver's engine ID is not a valid hexadecimal text")
	}
	return snmp.Forward{
		Host: c.Host, Port: c.Port, Version: c.Version, Inform: c.Inform, Community: s.Community,
		V3: snmp.V3Params{User: c.User, SecLevel: c.SecLevel,
			AuthProto: c.AuthProto, AuthPass: s.AuthPass, PrivProto: c.PrivProto, PrivPass: s.PrivPass},
		ReceiverEngineID: id,
	}, nil
}

// TrapSink sends a received notification on to another manager. Its body is
// the notification itself, as snmp.Relay prepares it when it is routed.
type TrapSink struct {
	Config TrapConfig
	Secret TrapSecret
	// Engine is what an SNMPv3 trap is sent as, and Listening the port of this
	// machine's own trap listener: the caller's to fill in, since neither is the
	// destination's.
	Engine    *snmp.SenderEngine
	Listening int
	// Disabled are the versions of SNMP that are off: nothing is sent in one.
	Disabled snmp.Versions
}

// Check says what would keep every notification from being sent.
func (t TrapSink) Check() error {
	f, err := t.forward()
	if err != nil {
		return err
	}
	return f.Check()
}

func (t TrapSink) forward() (snmp.Forward, error) {
	f, err := t.Config.forward(t.Secret)
	f.Engine, f.Listening, f.Disabled = t.Engine, t.Listening, t.Disabled
	return f, err
}

func (t TrapSink) Send(e events.Event, _, body string) error {
	f, err := t.forward()
	if err != nil {
		return err
	}
	err = f.Send(body, e.Source)
	if errors.Is(err, snmp.ErrCameFrom) {
		return fmt.Errorf("%w: %w", ErrNothingToSend, err)
	}
	for _, s := range []string{t.Secret.Community, t.Secret.AuthPass, t.Secret.PrivPass} {
		err = scrubSecret(err, s)
	}
	return err
}

func (t TrapSink) Describe() string { return "trap " + t.Config.Version + " " + t.Config.Address() }

// Address is the manager's host and port.
func (c TrapConfig) Address() string {
	port := c.Port
	if port == 0 {
		port = snmp.DefaultTrapPort
	}
	return net.JoinHostPort(strings.Trim(c.Host, "[] "), strconv.Itoa(port))
}
