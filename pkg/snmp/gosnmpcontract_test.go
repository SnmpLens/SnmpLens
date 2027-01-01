package snmp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"

	"github.com/gosnmp/gosnmp"
)

// What this repository depends on gosnmp DOING, asserted against gosnmp
// itself rather than described beside a version number.
//
// A citation is evidence the next reader can check once; a test is evidence
// CI checks on every commit, and it fails on the upgrade that breaks the
// claim rather than on whoever next reads the paragraph. So everything
// reachable through gosnmp's exported API is pinned here. What is not
// reachable -- that the receive loop is a single goroutine, that listenUDP
// dereferences a failed type assertion anyway -- stays a cited observation,
// held to the version we build against by citedversion_test.go.

const probeCommunity = "s3cr3t-community"

// scrubSecrets rewrites gosnmp's two community lines BY PATTERN, and the
// patterns are written against gosnmp's exact wording: `Community:.*?,
// PDUType:` and `Parsed community .*`. A change to either -- a space after
// the colon, a reordered field, a different verb -- would stop them matching
// with nothing else going wrong anywhere.
//
// The secrets list is deliberately EMPTY here. Passing the community would
// let the literal replacement mask exactly the failure this test is for: the
// community on "Parsed community" arrives from an INCOMING packet and is
// never in that list, so the pattern is the only thing between a trap
// sender's community and the debug panel.
func TestGosnmpStillPrintsTheCommunityInTheShapeWeScrub(t *testing.T) {
	sending := "SENDING PACKET: " + (&gosnmp.SnmpPacket{
		Version:   gosnmp.Version2c,
		Community: probeCommunity,
		PDUType:   gosnmp.GetRequest,
	}).SafeString()

	for _, line := range []string{sending, parsedCommunityLine(t)} {
		if !strings.Contains(line, probeCommunity) {
			t.Fatalf("gosnmp no longer prints the community here. That may be good news, but\n"+
				"it means this test is proving nothing and the patterns need re-reading:\n%s", line)
		}
		got := scrubSecrets(line, nil)
		if strings.Contains(got, probeCommunity) {
			t.Errorf("the community survived scrubbing by pattern alone:\n%s", got)
		}
		if !strings.Contains(got, redacted) {
			t.Errorf("nothing was marked as redacted:\n%s", got)
		}
	}
}

// parsedCommunityLine is gosnmp's own line, produced by round-tripping a v2c
// notification through the call the trap listener decodes with -- rather than
// a copy of it kept in this file, which is what used to stand in for it and
// could not notice a change.
func parsedCommunityLine(t *testing.T) string {
	t.Helper()

	raw, err := (&gosnmp.SnmpPacket{
		Version:   gosnmp.Version2c,
		Community: probeCommunity,
		PDUType:   gosnmp.SNMPv2Trap,
		RequestID: 1,
		Variables: []gosnmp.SnmpPDU{
			{Name: "1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(42)},
		},
	}).MarshalMsg()
	if err != nil {
		t.Fatalf("marshalling a v2c notification: %v", err)
	}

	var logged bytes.Buffer
	g := &gosnmp.GoSNMP{
		Version:   gosnmp.Version2c,
		Community: probeCommunity,
		Logger:    gosnmp.NewLogger(log.New(&logged, "", 0)),
	}
	if _, err := g.UnmarshalTrap(raw, false); err != nil {
		t.Fatalf("decoding it again: %v", err)
	}
	for _, line := range strings.Split(logged.String(), "\n") {
		if strings.HasPrefix(line, "Parsed community ") {
			return line
		}
	}
	t.Fatalf("gosnmp logged no \"Parsed community\" line at all:\n%s", logged.String())
	return ""
}

// handleTrap puts gosnmp's own version string on the event, and the Traps tab
// filters by that value. They are "1", "2c" and "3" -- not "SNMPv2c" -- and a
// filter written for the longer spelling matches nothing and empties the list.
func TestGosnmpNamesTheVersionsTheTrapListFiltersBy(t *testing.T) {
	for _, c := range []struct {
		version gosnmp.SnmpVersion
		want    string
	}{
		{gosnmp.Version1, "1"},
		{gosnmp.Version2c, "2c"},
		{gosnmp.Version3, "3"},
	} {
		if got := c.version.String(); got != c.want {
			t.Errorf("version string is %q, want %q", got, c.want)
		}
	}
}

// gosnmp's user table takes what it is given: Add localises the keys it can
// and says nothing about whether the result could ever authenticate. Both
// users below are accepted and then authenticate nothing at all, which is why
// checkTrapUser refuses them BEFORE the table sees them and names the missing
// field -- gosnmp's own account arrives later, as "hashPassword: password is
// empty" or as a v3 notification silently dropped.
func TestGosnmpsUserTableAcceptsAUserThatCanNeverAuthenticate(t *testing.T) {
	for _, c := range []struct {
		name string
		make func() *gosnmp.UsmSecurityParameters
	}{
		{"no authentication protocol", func() *gosnmp.UsmSecurityParameters {
			return &gosnmp.UsmSecurityParameters{
				UserName:                 "u",
				AuthenticationProtocol:   gosnmp.NoAuth,
				AuthenticationPassphrase: "a-passphrase",
			}
		}},
		{"no authentication passphrase", func() *gosnmp.UsmSecurityParameters {
			return &gosnmp.UsmSecurityParameters{
				UserName:                 "u",
				AuthenticationProtocol:   gosnmp.SHA,
				AuthenticationPassphrase: "",
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := V3Params{User: "u", SecLevel: "AuthNoPriv"}
			if err := checkTrapUser(u, c.make(), gosnmp.AuthNoPriv); err == nil {
				t.Error("checkTrapUser accepted a user that cannot authenticate")
			}
			table := gosnmp.NewSnmpV3SecurityParametersTable(gosnmp.Logger{})
			if err := table.Add("u", c.make()); err != nil {
				t.Fatalf("gosnmp refused this user itself, so checkTrapUser is no longer the\n"+
					"only thing standing between it and a listener that hears nothing: %v", err)
			}
		})
	}
}

// rawV3 is gosnmp itself, unwrapped by this package, as ops at level against d.
func rawV3(t *testing.T, d *simtest.Device, level gosnmp.SnmpV3MsgFlags, authPass string) *gosnmp.GoSNMP {
	t.Helper()
	g := &gosnmp.GoSNMP{
		Target: d.Address, Port: uint16(d.Port), Version: gosnmp.Version3, Timeout: time.Second,
		SecurityModel: gosnmp.UserSecurityModel, MsgFlags: level,
		SecurityParameters: &gosnmp.UsmSecurityParameters{UserName: "ops",
			AuthenticationProtocol: gosnmp.SHA256, AuthenticationPassphrase: authPass,
			PrivacyProtocol: gosnmp.AES, PrivacyPassphrase: "privpass-1"},
	}
	if level&gosnmp.AuthPriv != gosnmp.AuthPriv {
		usp := g.SecurityParameters.(*gosnmp.UsmSecurityParameters)
		usp.PrivacyProtocol, usp.PrivacyPassphrase = gosnmp.NoPriv, ""
	}
	if err := g.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Conn.Close() })
	return g
}

// Every read checks the error-status itself (errstatus.go), and walk.go
// replaces gosnmp's walk, because gosnmp reports neither: a refused GET comes
// back as an answer carrying NULLs with no error, and a refused walk ends with
// no error and nothing visited. The day gosnmp reports them, this fails, and
// walk.go can go back to being gosnmp's.
func TestGosnmpHandsOverARefusalAsAnAnswer(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{opsUser}})
	g := rawV3(t, d, gosnmp.AuthNoPriv, "authpass-1")
	g.Timeout = 30 * time.Second // it answers

	packet, err := g.Get([]string{oidSysDescr})
	if err != nil || packet.Error != gosnmp.AuthorizationError {
		t.Fatalf("a GET below the user's level: %v, error-status %v", err, packet)
	}
	if v := packet.Variables; len(v) != 1 || v[0].Type != gosnmp.Null {
		t.Errorf("the refusal carries %+v, not the request's NULL", v)
	}

	visited := 0
	err = g.BulkWalk("1.3.6.1.2.1.1", func(gosnmp.SnmpPDU) error { visited++; return nil })
	if err != nil || visited != 0 {
		t.Errorf("gosnmp's walk now reports a refusal (%v, %d visited): walk.go may not be needed", err, visited)
	}
}

// explain recognises a refused SNMPv3 request by gosnmp's words, which gosnmp
// builds with fmt.Errorf and no sentinel. Reworded, the error would reach the
// person as gosnmp says it, with nothing failing anywhere — so the words are
// held here, from a real refusal.
func TestGosnmpStillCallsARefusalNotAuthentic(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{opsUser}})
	_, err := rawV3(t, d, gosnmp.AuthPriv, "not-the-passphrase").Get([]string{oidSysDescr})
	if err == nil || !strings.Contains(err.Error(), gosnmpNotAuthentic) {
		t.Errorf("a wrong passphrase now ends in %v, which explain does not recognise", err)
	}
}

// readOIDs gives a device up by what gosnmp's errors ARE (silent, refusesAll) and
// not by their words: one that never answers, whatever the version, one without
// the user asked as, and a request that was given up, which is neither.
func TestGosnmpStillTellsSilenceFromARefusal(t *testing.T) {
	host, port := deadTarget(t)
	nobody := &gosnmp.UsmSecurityParameters{UserName: "nobody"}
	dead := func(ctx context.Context, version gosnmp.SnmpVersion) *gosnmp.GoSNMP {
		g := &gosnmp.GoSNMP{Target: host, Port: uint16(port), Version: version, Community: "public", Context: ctx, Timeout: 200 * time.Millisecond, Retries: 1}
		if version == gosnmp.Version3 {
			g.SecurityModel, g.SecurityParameters = gosnmp.UserSecurityModel, nobody.Copy()
		}
		if err := g.Connect(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { g.Conn.Close() })
		return g
	}
	for _, version := range []gosnmp.SnmpVersion{gosnmp.Version1, gosnmp.Version2c, gosnmp.Version3} {
		if _, err := dead(t.Context(), version).Get([]string{oidSysDescr}); !errors.Is(err, gosnmp.ErrMaxRetriesExceeded) {
			t.Errorf("a silent device asked in v%s now ends in %v", version, err)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	g := dead(ctx, gosnmp.Version2c)
	stop()
	if _, err := g.Get([]string{oidSysDescr}); err == nil || silent(err) || refusesAll(err) {
		t.Errorf("a request given up now ends in %v, which reads as the device's", err)
	}

	d := simtest.Start(t, simulator.Device{Versions: []string{"v3"}, Users: []simulator.User{opsUser}})
	for user, want := range map[string]error{"nobody": gosnmp.ErrUnknownUsername, "ops": nil} {
		g := rawV3(t, d, gosnmp.NoAuthNoPriv, "authpass-1")
		g.Timeout = 30 * time.Second // it answers
		usp := g.SecurityParameters.(*gosnmp.UsmSecurityParameters)
		usp.UserName, usp.AuthenticationProtocol = user, gosnmp.NoAuth
		// A user it has, asked as below its level, is refused by the access control.
		if p, err := g.Get([]string{oidSysDescr}); !errors.Is(err, want) || want == nil && p.Error != gosnmp.AuthorizationError {
			t.Errorf("asked without authentication as %s: %v", user, err)
		}
	}
}

// gosnmp holds a v3 notification to its user's AUTHENTICATION and not to its
// privacy: checkAuthenticated lets an authenticated message without encryption
// through for a user configured with both ("USM does not treat the configured
// protocols as a minimum security level"). That is the whole reason
// belowItsLevel exists. This fails the day gosnmp refuses such a message
// itself — the moment to re-read the trap listener's paragraph in CLAUDE.md and
// decide whether SnmpLens's own check still earns its place.
func TestGosnmpHearsAPrivacyUserInClear(t *testing.T) {
	sec := newTrapSecurity([]V3Params{alice}, gosnmp.Logger{})
	sec.first.AuthoritativeEngineID = "\x80\x00\x00\x00\x05listener"
	port := freePort(t)

	tl := gosnmp.NewTrapListener()
	tl.Params = &gosnmp.GoSNMP{Port: uint16(port), Version: gosnmp.Version3,
		SecurityModel: gosnmp.UserSecurityModel, MsgFlags: sec.flags, SecurityParameters: sec.first}
	tl.Params.SetTrapSecurityParametersTable(sec.table)
	heard := make(chan gosnmp.SnmpV3MsgFlags, 4)
	tl.OnNewTrap = func(p *gosnmp.SnmpPacket, _ *net.UDPAddr) { heard <- p.MsgFlags }
	go func() { _ = tl.Listen(fmt.Sprintf("127.0.0.1:%d", port)) }()
	t.Cleanup(tl.Close)
	select {
	case <-tl.Listening():
	case <-time.After(30 * time.Second):
		t.Fatal("the listener never bound")
	}

	clear := alice
	clear.SecLevel = "AuthNoPriv"
	sendV3Trap(t, port, clear, engineA, "1.3.6.1.4.1.99999.5.1")
	select {
	case flags := <-heard:
		if flags&gosnmp.AuthPriv != gosnmp.AuthNoPriv {
			t.Errorf("gosnmp delivered msgFlags %v, not the authNoPriv sent", flags)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("gosnmp now refuses an unencrypted notification from a user configured with " +
			"privacy on its own: belowItsLevel may no longer be the only thing doing it")
	}
}
