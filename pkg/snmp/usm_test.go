package snmp

import (
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/events"

	"github.com/gosnmp/gosnmp"
)

// The trap listener accepts SEVERAL SNMPv3 users at once.
//
// Driven end to end — a real gosnmp sender with an engine of its own, a real
// socket, the real listener — because what the listener relies on is gosnmp's
// table trying every entry and re-localising the keys to the SENDER's engine
// ID. A test of our own table-building would pass just as well if gosnmp tried
// only the first entry, or kept the keys it was given.

var (
	alice = V3Params{User: "alice", SecLevel: "AuthPriv",
		AuthProto: "SHA", AuthPass: "alice-auth-123", PrivProto: "AES", PrivPass: "alice-priv-123"}
	bob = V3Params{User: "bob", SecLevel: "AuthNoPriv",
		AuthProto: "SHA256", AuthPass: "bob-auth-1234"}
	carol = V3Params{User: "carol", SecLevel: "AuthPriv",
		AuthProto: "SHA512", AuthPass: "carol-auth-12", PrivProto: "AES256C", PrivPass: "carol-priv-12"}
)

// Two devices, two engines. RFC 3411 bounds an engine ID to 5..32 octets.
const (
	engineA = "\x80\x00\x4e\x20\x04device-a"
	engineB = "\x80\x00\x4e\x20\x04device-b"
)

// trapLog records the trap OID of every notification the listener journals.
type trapLog struct {
	mu   sync.Mutex
	oids []string
}

func (l *trapLog) record(ev events.Event, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.oids = append(l.oids, strings.TrimPrefix(ev.OID, "."))
	return nil
}

func (l *trapLog) has(oid string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, o := range l.oids {
		if o == oid {
			return true
		}
	}
	return false
}

func (l *trapLog) waitFor(oid string, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if l.has(oid) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func listenerWithLog(t *testing.T) (*Client, *trapLog) {
	t.Helper()
	c := NewClient()
	l := &trapLog{}
	c.SetRecorder(events.RecorderFunc(l.record))
	return c, l
}

// sendV3Trap sends one notification as u, from engineID — what a device does:
// for a trap the SENDER is the authoritative engine.
func sendV3Trap(t *testing.T, port int, u V3Params, engineID, trapOID string) {
	t.Helper()
	sp, level, err := usmFor(u)
	if err != nil {
		t.Fatalf("usmFor(%s): %v", u.User, err)
	}
	sp.AuthoritativeEngineID = engineID
	sp.AuthoritativeEngineBoots = 1
	sp.AuthoritativeEngineTime = 1000

	g := &gosnmp.GoSNMP{
		Target:             "127.0.0.1",
		Port:               uint16(port),
		Version:            gosnmp.Version3,
		SecurityModel:      gosnmp.UserSecurityModel,
		MsgFlags:           level,
		SecurityParameters: sp,
		Timeout:            2 * time.Second,
	}
	if err := g.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer g.Conn.Close()

	trap := gosnmp.SnmpTrap{Variables: []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(42)},
		{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: trapOID},
	}}
	if _, err := g.SendTrap(trap); err != nil {
		t.Fatalf("SendTrap as %s: %v", u.User, err)
	}
}

func TestTheTrapListenerAcceptsEveryUserItIsGiven(t *testing.T) {
	c, got := listenerWithLog(t)
	port := freePort(t)

	info, err := c.StartTrapListener(port, []V3Params{alice, bob})
	if err != nil {
		t.Skipf("cannot bind a trap listener: %v", err)
	}
	defer c.StopTrapListener()
	waitBound(t, c)

	if info.Users != 2 || len(info.Refused) != 0 {
		t.Fatalf("expected both users accepted, got %+v", info)
	}

	sendV3Trap(t, port, alice, engineA, "1.3.6.1.4.1.99999.0.1")
	// Nobody configured carol. Sent BETWEEN the two good ones, so the second
	// arriving also proves the receive loop survived an unknown user.
	sendV3Trap(t, port, carol, engineB, "1.3.6.1.4.1.99999.0.3")
	sendV3Trap(t, port, bob, engineB, "1.3.6.1.4.1.99999.0.2")
	wrong := alice
	wrong.AuthPass = "not-alices-passphrase"
	sendV3Trap(t, port, wrong, engineA, "1.3.6.1.4.1.99999.0.4")
	// alice's name and no authentication at all. Before v1.47.0, gosnmp took
	// the security level from the message whenever a table was in use, and
	// delivered this without checking any digest (GHSA-w96x-5v55-24xx).
	unsigned := V3Params{User: alice.User, SecLevel: "NoAuthNoPriv"}
	sendV3Trap(t, port, unsigned, engineA, "1.3.6.1.4.1.99999.0.5")

	if !got.waitFor("1.3.6.1.4.1.99999.0.1", 3*time.Second) {
		t.Error("the first user's trap (AuthPriv, SHA/AES) was not received")
	}
	if !got.waitFor("1.3.6.1.4.1.99999.0.2", 3*time.Second) {
		t.Error("the SECOND user's trap was not received — the listener is still " +
			"accepting a single user")
	}
	time.Sleep(300 * time.Millisecond)
	if got.has("1.3.6.1.4.1.99999.0.3") {
		t.Error("a trap from a user nobody configured was accepted")
	}
	if got.has("1.3.6.1.4.1.99999.0.4") {
		t.Error("a trap signed with the wrong passphrase was accepted")
	}
	if got.has("1.3.6.1.4.1.99999.0.5") {
		t.Error("an unauthenticated trap naming a user who requires authentication was accepted")
	}
}

// One unusable user must not cost the others their traps, and must not be
// dropped without a word either.
func TestAnUnusableUserIsRefusedAndTheOthersStillWork(t *testing.T) {
	c, got := listenerWithLog(t)
	port := freePort(t)

	noPrivPass := V3Params{User: "dave", SecLevel: "AuthPriv",
		AuthProto: "SHA", AuthPass: "dave-auth-123", PrivProto: "AES"}
	noAuthProto := V3Params{User: "erin", SecLevel: "AuthNoPriv", AuthPass: "erin-auth-123"}
	badLevel := V3Params{User: "frank", SecLevel: "authPriv"}

	info, err := c.StartTrapListener(port, []V3Params{noPrivPass, alice, noAuthProto, badLevel})
	if err != nil {
		t.Skipf("cannot bind a trap listener: %v", err)
	}
	defer c.StopTrapListener()
	waitBound(t, c)

	if info.Users != 1 {
		t.Errorf("expected one usable user, got %d", info.Users)
	}
	reasons := map[string]string{}
	for _, r := range info.Refused {
		reasons[r.User] = r.Reason
	}
	for user, want := range map[string]string{
		"dave":  "privacy passphrase",
		"erin":  "authentication protocol",
		"frank": "invalid security level",
	} {
		if !strings.Contains(reasons[user], want) {
			t.Errorf("%s: refusal should name %q, got %q", user, want, reasons[user])
		}
	}

	sendV3Trap(t, port, alice, engineA, "1.3.6.1.4.1.99999.1.1")
	if !got.waitFor("1.3.6.1.4.1.99999.1.1", 3*time.Second) {
		t.Error("the usable user lost its traps because another one was broken")
	}
}

// A table must never reach the listener without SecurityParameters beside it:
// they carry the engine ID gosnmp's receive loop compares every v3
// notification with. Before v1.47.0 a nil there was also a panic on a
// goroutine no recover of ours covers.
func TestATableNeverTravelsWithoutSecurityParameters(t *testing.T) {
	for _, users := range [][]V3Params{
		{alice},
		{V3Params{User: "broken", SecLevel: "AuthPriv"}, bob},
		{bob, alice, carol},
	} {
		sec := newTrapSecurity(users, gosnmp.Logger{})
		if sec.table != nil && sec.first == nil {
			t.Errorf("%d users: a table with no SecurityParameters", len(users))
		}
	}
	if sec := newTrapSecurity(nil, gosnmp.Logger{}); sec.table != nil || sec.first != nil {
		t.Error("no users must mean no table at all: the listener then hears v1 and v2c as before")
	}
}

// What is remembered and compared is what RECEIVING uses. Two profiles that
// differ only in a context name are one user, and nothing above the security
// level is kept — a remembered set holds no passphrase the listener ignores.
func TestTrapUsersKeepOnlyWhatReceivingUses(t *testing.T) {
	u := V3Params{User: "u", SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: "auth-pass-1",
		PrivProto: "DES", PrivPass: "leftover-priv", ContextName: "vlan-100"}
	got := trapUser(u)
	if got.PrivProto != "" || got.PrivPass != "" {
		t.Errorf("privacy kept at AuthNoPriv: %+v", got)
	}
	if got.ContextName != "" {
		t.Errorf("the context name was kept: %+v", got)
	}

	other := u
	other.ContextName = "vrf-MGMT"
	if n := newTrapSecurity([]V3Params{u, other}, gosnmp.Logger{}).info.Users; n != 1 {
		t.Errorf("two profiles differing only in context gave %d users", n)
	}

	plain := trapUser(V3Params{User: "p", SecLevel: "NoAuthNoPriv", AuthProto: "MD5", AuthPass: "x"})
	if plain.AuthProto != "" || plain.AuthPass != "" {
		t.Errorf("authentication kept at NoAuthNoPriv: %+v", plain)
	}
}

// Changing the users restarts the listener — only when the accepted set really
// changed — and a user taken away stops authenticating at once.
func TestUpdateTrapUsersRestartsOnlyWhenTheSetChanged(t *testing.T) {
	c, got := listenerWithLog(t)

	// Nothing listening: it only reports what the users would be.
	info, err := c.UpdateTrapUsers([]V3Params{alice, bob})
	if err != nil || info.Restarted || info.Users != 2 {
		t.Fatalf("with no listener: info %+v, err %v", info, err)
	}

	port := freePort(t)
	if _, err := c.StartTrapListener(port, []V3Params{alice}); err != nil {
		t.Skipf("cannot bind a trap listener: %v", err)
	}
	defer c.StopTrapListener()
	waitBound(t, c)

	// The same set, and the same set written differently, cost nothing.
	withContext := alice
	withContext.ContextName = "ctx"
	if info, err := c.UpdateTrapUsers([]V3Params{withContext}); err != nil || info.Restarted {
		t.Fatalf("an unchanged set restarted the listener: %+v, %v", info, err)
	}

	// Adding bob restarts, and bob is heard.
	info, err = c.UpdateTrapUsers([]V3Params{alice, bob})
	if err != nil || !info.Restarted {
		t.Fatalf("adding a user did not restart: %+v, %v", info, err)
	}
	waitBound(t, c)
	sendV3Trap(t, port, bob, engineB, "1.3.6.1.4.1.99999.2.1")
	if !got.waitFor("1.3.6.1.4.1.99999.2.1", 3*time.Second) {
		t.Error("a user added while listening is not heard")
	}

	// Listing them in another order is the same set.
	if info, err := c.UpdateTrapUsers([]V3Params{bob, alice}); err != nil || info.Restarted {
		t.Errorf("reordering the users restarted the listener: %+v, %v", info, err)
	}

	// Taking alice away: her traps stop at once, bob's do not.
	if info, err := c.UpdateTrapUsers([]V3Params{bob}); err != nil || !info.Restarted {
		t.Fatalf("removing a user did not restart: %+v, %v", info, err)
	}
	waitBound(t, c)
	sendV3Trap(t, port, alice, engineA, "1.3.6.1.4.1.99999.2.2")
	sendV3Trap(t, port, bob, engineB, "1.3.6.1.4.1.99999.2.3")
	if !got.waitFor("1.3.6.1.4.1.99999.2.3", 3*time.Second) {
		t.Error("the remaining user's trap was not received after the restart")
	}
	time.Sleep(300 * time.Millisecond)
	if got.has("1.3.6.1.4.1.99999.2.2") {
		t.Error("a user that was taken away still authenticates")
	}
}

// An authenticated notification sent WITHOUT privacy, under the name of a user
// configured with it, is not journalled. gosnmp v1.47.0 checks the digest when
// the user has authentication and lets the missing encryption through
// (checkAuthenticated); before belowItsLevel this trap was journalled.
func TestAPrivacyUserIsNotHeardInClear(t *testing.T) {
	c, got := listenerWithLog(t)
	port := freePort(t)
	if _, err := c.StartTrapListener(port, []V3Params{alice, bob}); err != nil {
		t.Skipf("cannot bind a trap listener: %v", err)
	}
	defer c.StopTrapListener()
	waitBound(t, c)

	clear := alice
	clear.SecLevel = "AuthNoPriv"
	sendV3Trap(t, port, clear, engineA, "1.3.6.1.4.1.99999.3.1")
	// Then the same user encrypted, and bob at the level he is configured
	// with: both heard, so the receive loop went on after the refusal.
	sendV3Trap(t, port, alice, engineA, "1.3.6.1.4.1.99999.3.2")
	sendV3Trap(t, port, bob, engineB, "1.3.6.1.4.1.99999.3.3")

	if !got.waitFor("1.3.6.1.4.1.99999.3.2", 3*time.Second) {
		t.Fatal("alice's encrypted trap was not received")
	}
	if !got.waitFor("1.3.6.1.4.1.99999.3.3", 3*time.Second) {
		t.Fatal("bob's trap, at the level he is configured with, was not received")
	}
	time.Sleep(300 * time.Millisecond)
	if got.has("1.3.6.1.4.1.99999.3.1") {
		t.Error("an authNoPriv trap under an authPriv user's name was journalled")
	}
}

// sendV3Inform sends an INFORM as u to the listener standing for engineID — for
// an INFORM the RECEIVER is the authoritative engine — and reports whether it
// was acknowledged.
func sendV3Inform(t *testing.T, port int, u V3Params, engineID, trapOID string, wait time.Duration) bool {
	t.Helper()
	sp, level, err := usmFor(u)
	if err != nil {
		t.Fatalf("usmFor(%s): %v", u.User, err)
	}
	sp.AuthoritativeEngineID = engineID
	sp.AuthoritativeEngineBoots = 1
	sp.AuthoritativeEngineTime = 1000

	g := &gosnmp.GoSNMP{
		Target:             "127.0.0.1",
		Port:               uint16(port),
		Version:            gosnmp.Version3,
		SecurityModel:      gosnmp.UserSecurityModel,
		MsgFlags:           level,
		SecurityParameters: sp,
		Timeout:            wait,
		Retries:            0,
	}
	if err := g.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer g.Conn.Close()
	_, err = g.SendTrap(gosnmp.SnmpTrap{IsInform: true, Variables: []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(42)},
		{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: trapOID},
	}})
	return err == nil
}

// Refused for its level, an INFORM is not acknowledged either: an answer would
// tell the sender it was heard. The encrypted one beside it is, which is what
// makes the refusal mean something.
func TestAnInformInClearFromAPrivacyUserIsNotAcknowledged(t *testing.T) {
	const listenerEngine = "\x80\x00\x00\x00\x05listener"
	c, got := listenerWithLog(t)
	c.SetTrapEngineID([]byte(listenerEngine))
	port := freePort(t)
	if _, err := c.StartTrapListener(port, []V3Params{alice}); err != nil {
		t.Skipf("cannot bind a trap listener: %v", err)
	}
	defer c.StopTrapListener()
	waitBound(t, c)

	if !sendV3Inform(t, port, alice, listenerEngine, "1.3.6.1.4.1.99999.4.1", 30*time.Second) {
		t.Fatal("alice's encrypted INFORM was not acknowledged")
	}
	clear := alice
	clear.SecLevel = "AuthNoPriv"
	if sendV3Inform(t, port, clear, listenerEngine, "1.3.6.1.4.1.99999.4.2", 800*time.Millisecond) {
		t.Error("an INFORM in clear under an authPriv user's name was acknowledged")
	}
	if !got.has("1.3.6.1.4.1.99999.4.1") || got.has("1.3.6.1.4.1.99999.4.2") {
		t.Errorf("journalled: %v", got.oids)
	}
}

// heardAt is a v3 packet as gosnmp hands it over: the entry it matched, with
// that entry's protocols and passphrases, and the level the message came at.
func heardAt(u V3Params, came gosnmp.SnmpV3MsgFlags) *gosnmp.SnmpPacket {
	sp, _, _ := usmFor(u)
	return &gosnmp.SnmpPacket{Version: gosnmp.Version3, MsgFlags: came | gosnmp.Reportable, SecurityParameters: sp}
}

// Which level a message is held to when one user name is configured more than
// once: the level of an entry with the key that authenticated it. gosnmp tries
// the entries in turn and stops at the first that verifies, so a message at
// the lower level may come matched to the higher one.
func TestAUserIsHeldToTheLevelOfTheKeyItSignedWith(t *testing.T) {
	sameKey := V3Params{User: "alice", SecLevel: "AuthNoPriv", AuthProto: alice.AuthProto, AuthPass: alice.AuthPass}
	otherKey := V3Params{User: "alice", SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: "another-auth-key"}
	noAuth := V3Params{User: "alice", SecLevel: "NoAuthNoPriv"}

	for _, c := range []struct {
		name     string
		accepted []V3Params
		matched  V3Params
		came     gosnmp.SnmpV3MsgFlags
		refused  bool
	}{
		{"authPriv at authPriv", []V3Params{alice}, alice, gosnmp.AuthPriv, false},
		{"authPriv in clear", []V3Params{alice}, alice, gosnmp.AuthNoPriv, true},
		{"authNoPriv at authNoPriv", []V3Params{bob}, bob, gosnmp.AuthNoPriv, false},
		{"the same key also configured authNoPriv", []V3Params{alice, sameKey}, alice, gosnmp.AuthNoPriv, false},
		{"another key configured authNoPriv", []V3Params{alice, otherKey}, alice, gosnmp.AuthNoPriv, true},
		{"the name also configured without authentication", []V3Params{alice, noAuth}, noAuth, gosnmp.NoAuthNoPriv, false},
		{"a v2c notification", []V3Params{alice}, alice, gosnmp.NoAuthNoPriv, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := heardAt(c.matched, c.came)
			if c.name == "a v2c notification" {
				p = &gosnmp.SnmpPacket{Version: gosnmp.Version2c}
			}
			why := belowItsLevel(c.accepted, p)
			if (why != "") != c.refused {
				t.Errorf("refused = %q, want refused %v", why, c.refused)
			}
		})
	}
	if why := belowItsLevel([]V3Params{alice}, heardAt(alice, gosnmp.AuthNoPriv)); !strings.Contains(why, "AuthPriv") ||
		!strings.Contains(why, "AuthNoPriv") || !strings.Contains(why, `"alice"`) {
		t.Errorf("the refusal does not say who and which levels: %q", why)
	}
}

// A refusal is said once per source and user every refusalQuiet, however many
// datagrams repeat it, and says how many it held back when it speaks again.
func TestARefusalIsNotLoggedPerDatagram(t *testing.T) {
	var q quietLog
	now := time.Now()
	if _, ok := q.allow("10.0.0.1|alice", now); !ok {
		t.Fatal("the first refusal was held back")
	}
	for i := 0; i < 5; i++ {
		if _, ok := q.allow("10.0.0.1|alice", now.Add(time.Second)); ok {
			t.Fatal("a repeat inside the quiet period was said")
		}
	}
	if _, ok := q.allow("10.0.0.2|alice", now.Add(time.Second)); !ok {
		t.Error("another source was held back by the first")
	}
	held, ok := q.allow("10.0.0.1|alice", now.Add(refusalQuiet+time.Second))
	if !ok || held != 5 {
		t.Errorf("after the quiet period: said %v, held %d, want true and 5", ok, held)
	}
	for i := 0; i < 3*quietLogKeys; i++ {
		q.allow(strings.Repeat("x", i%7)+string(rune('a'+i%26))+time.Duration(i).String(), now)
	}
	if n := len(q.last); n > quietLogKeys {
		t.Errorf("%d keys remembered, more than %d", n, quietLogKeys)
	}
}
