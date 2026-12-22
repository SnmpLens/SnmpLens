package snmp

import (
	"net"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
)

// A panic while handling one datagram must cost that datagram and nothing
// else. gosnmp's receive loop is a single goroutine with a recover in its
// DECODER and none around OnNewTrap, so an unguarded panic here unwinds
// through listenUDP and ends the process — taking every monitoring session,
// every threshold and the outbox drain with it, from a UDP packet nobody
// authenticated.
//
// Measured with a probe before the guard existed: unguarded, the process died
// with "exit status 2" and never received the second trap; guarded, it
// recovered and handled it.
//
// The panics here are ordinary ones, from the journal, and never a nil
// dereference: on Windows that is a hardware fault, and on an Intel processor
// with AMX Go cannot always recover one (golang/go#81238), which ended this
// package's tests in 14 of 298 CI runs.
func TestATrapHandlerPanicDoesNotEscape(t *testing.T) {
	var got events.Event
	panicked := false
	c := NewClient()
	c.SetRecorder(events.RecorderFunc(func(e events.Event, _ string) error {
		// The trap itself is what cannot be journalled: what is said of it
		// afterwards can.
		if e.Kind != events.KindSystemListenerError {
			panicked = true
			panic("a storage bug")
		}
		got = e
		return nil
	}))

	addr := &net.UDPAddr{IP: net.ParseIP("10.0.0.99"), Port: 4242}
	packet := &gosnmp.SnmpPacket{Version: gosnmp.Version2c, PDUType: gosnmp.SNMPv2Trap, Variables: []gosnmp.SnmpPDU{
		{Name: "." + snmpTrapOIDInstance, Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.6.3.1.1.5.3"},
	}}
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("the panic escaped handleTrap: %v", r)
			}
		}()
		c.handleTrap(packet, addr)
	}()
	// Or the rest of this test describes nothing.
	if !panicked {
		t.Fatal("handling the trap did not panic")
	}

	// And it must not be silent: a dropped trap with nothing in the journal is
	// indistinguishable from a trap that never arrived.
	if got.Kind != events.KindSystemListenerError {
		t.Fatalf("no system event was journalled: %+v", got)
	}
	if got.Source != "10.0.0.99" {
		t.Errorf("the event does not name the source: %q", got.Source)
	}
	if got.Severity != events.SevMajor.String() {
		t.Errorf("severity = %q, want major", got.Severity)
	}
	// Per source, so one device sending the same malformed varbind ten
	// thousand times is one alert rather than ten thousand.
	if got.DedupKey != "trap.panic|10.0.0.99" {
		t.Errorf("DedupKey = %q", got.DedupKey)
	}
	if !strings.Contains(got.Summary, "10.0.0.99") {
		t.Errorf("summary does not say which device: %q", got.Summary)
	}
}

// The recovery path runs when the process is already in a state nobody
// predicted, so it must not itself panic on a missing address or a recorder
// that fails.
func TestTheRecoveryPathSurvivesANilAddressAndAFailingRecorder(t *testing.T) {
	asked := false
	c := NewClient()
	c.SetRecorder(events.RecorderFunc(func(events.Event, string) error {
		asked = true
		panic("the journal is the thing that broke")
	}))

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("a panic escaped the recovery path: %v", r)
		}
		if !asked {
			t.Error("the recovery path did not reach the journal")
		}
	}()
	// The guard as handleTrap defers it, without handleTrap, which would
	// dereference the nil address before anything could panic otherwise.
	defer c.recoverTrapHandler(nil)
	panic("while handling a trap")
}
