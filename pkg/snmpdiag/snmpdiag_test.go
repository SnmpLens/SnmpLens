package snmpdiag

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

func TestMain(m *testing.M) {
	// Not every computer may send an echo, and a test of what silence is needs one that
	// goes as it says.
	echo = func(context.Context, string, time.Duration) Echo { return echoed }
	m.Run()
}

var echoed = Echo{Sent: 3, Back: 3, AvgMs: 0.2}

func inJSON(t *testing.T, r Report) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func codes(r Report) []string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, f.Code)
	}
	return out
}

// found holds a report to what it must say, and to what it must not.
func found(t *testing.T, r Report, want ...string) {
	t.Helper()
	have := codes(r)
	for _, w := range want {
		if no, not := strings.CutPrefix(w, "-"); not {
			if slices.Contains(have, no) {
				t.Errorf("it says %s: %v", no, have)
			}
		} else if !slices.Contains(have, w) {
			t.Errorf("it does not say %s: %v\n%s", w, have, inJSON(t, r))
		}
	}
}

func community(target, version, community string) Request {
	return Request{Target: target, Version: version, Community: community, Whose: WhoseTyped}
}

func as(target string, u snmp.V3Params) Request {
	return Request{Target: target, Version: "v3", V3: u, Whose: WhoseTyped}
}

func TestADeviceThatAnswersSaysWhatItOpens(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v1", "v2c", "v3"}, Users: has(ops)})
	r := diagnosed(t, community(d.Target(), "v2c", "public"))
	found(t, r, "answers", "clearHasV3", "-clear", "-seesSystem", "-noCounters64", "-lost", "piecesPass")
	if r.Findings[len(r.Findings)-1].Grade != Good || r.From != "127.0.0.1" || r.Address != "127.0.0.1" || r.Port != d.Port {
		t.Errorf("%s", inJSON(t, r))
	}
	if e := r.Engine; e == nil || e.State != Answered || e.ID != d.EngineID || e.Vendor == "" || e.Boots != 1 || e.Takes < 484 || e.Holds == "" {
		t.Errorf("the engine %+v of %s", e, d.EngineID)
	}
	if r.Device == nil || r.Device.Name != d.Name || r.Device.Vendor == "" || r.Device.Text == "" {
		t.Errorf("the device %+v", r.Device)
	}
	if len(r.Versions) != 2 || !r.Versions[0].ok() || !r.Versions[1].ok() || r.Versions[0].Version != "v1" {
		t.Errorf("the versions %+v", r.Versions)
	}
	if s := r.Speed; s == nil || s.Sent != timings || s.Lost != 0 || len(s.TimesMs) != timings || s.HalfMs <= 0 || s.MostMs < s.HalfMs {
		t.Errorf("the times %+v", s)
	}
	if s := r.Size; s == nil || s.Held < 4000 || s.Broke != 0 || s.Values != 0 {
		t.Errorf("the sizes %+v", s)
	}
}

func TestTheVersionTheIdentifiersAreForIsTheOneAsked(t *testing.T) {
	old := simtest.Start(t, simulator.Device{Versions: []string{"v1"}})
	r := diagnosed(t, community(old.Target(), "v2c", "public"))
	found(t, r, "otherVersion", "v1Counters", "clear", "-communitySilent")
	if r.Size == nil || r.Size.Untried != "v1" || r.tryOf("v2c").State != Silent || r.Engine.State != Silent {
		t.Errorf("%s", inJSON(t, r))
	}
	if r := diagnosed(t, community(old.Target(), "v1", "public")); r.Findings[0].Grade != Warn {
		t.Errorf("asked in its version: %v", codes(r))
	}
}

func TestAWrongCommunityIsSaidAsTheSilenceItIs(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v2c", "v3"}, Users: has(ops)})
	r := diagnosed(t, community(d.Target(), "v2c", "not-the-one"))
	found(t, r, "communitySilent", "-portSilent", "-clear", "-closed")
	// With SNMPv3 off there is nothing left that answers.
	d = simtest.Start(t, simulator.Device{Versions: []string{"v2c"}})
	found(t, diagnosed(t, community(d.Target(), "v2c", "not-the-one")), "portSilent", "-communitySilent")
	defer func(was Echo) { echoed = was }(echoed)
	echoed = Echo{Sent: 3}
	found(t, diagnosed(t, community(d.Target(), "v2c", "not-the-one")), "allSilent", "-portSilent")
	echoed = Echo{Err: "not permitted"}
	found(t, diagnosed(t, community(d.Target(), "v2c", "not-the-one")), "allSilentNoEcho")
}

func TestAClosedPortIsSaid(t *testing.T) {
	port := simtest.FreePort(t, "127.0.0.1")
	at := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	r := diagnosed(t, community(at, "v2c", "public"))
	found(t, r, "closed", "-portSilent")
	if r.Asked != 3 {
		t.Errorf("%d questions to a port that is closed", r.Asked)
	}
	found(t, diagnosed(t, as(at, ops)), "closed")
}

func TestAUserIsTriedAtItsLevelAndUnderIt(t *testing.T) {
	r := diagnosed(t, as(secure(t, ops).Target(), ops))
	found(t, r, "answers", "piecesPass", "-openUnsigned", "-openUnencrypted", "-md5", "-des", "-clear", "-seesSystem")
	if len(r.Lower) != 2 || r.Lower[0].Why != WhyAccess || r.Lower[1].Why != WhyAccess {
		t.Errorf("under its level: %+v", r.Lower)
	}
	if r.As.Level != "AuthPriv" || r.As.Auth != "SHA" || r.As.Priv != "AES" {
		t.Errorf("%+v", r.As)
	}
	weak := ops
	weak.AuthProto, weak.PrivProto = "MD5", "DES"
	found(t, diagnosed(t, as(secure(t, weak).Target(), weak)), "answers", "md5", "des")
	signed := ops
	signed.SecLevel = "AuthNoPriv"
	r = diagnosed(t, as(secure(t, signed).Target(), signed))
	if found(t, r, "answers", "notEncrypted", "-des"); r.As.Priv != "" || len(r.Lower) != 1 {
		t.Errorf("%+v %+v", r.As, r.Lower)
	}
	open := snmp.V3Params{User: "ops", SecLevel: "NoAuthNoPriv", AuthProto: "MD5", PrivProto: "DES"}
	found(t, diagnosed(t, as(secure(t, open).Target(), open)), "answers", "noSecret", "-md5", "-des")
}

func TestARefusedUserIsToldWhy(t *testing.T) {
	d := secure(t, ops)
	signed := ops
	signed.SecLevel = "AuthNoPriv"
	for what, c := range map[string]struct {
		change func(*snmp.V3Params)
		of     *simtest.Device
		want   []string
	}{
		"another name":       {func(u *snmp.V3Params) { u.User = "nobody" }, d, []string{"unknownUser"}},
		"another password":   {func(u *snmp.V3Params) { u.AuthPass = "some-other-one" }, d, []string{"wrongAuth", "-wrongPriv"}},
		"another protocol":   {func(u *snmp.V3Params) { u.AuthProto = "MD5" }, d, []string{"wrongAuth"}},
		"another passphrase": {func(u *snmp.V3Params) { u.PrivPass = "some-other-one" }, d, []string{"wrongPriv", "-wrongAuth"}},
		"another cipher":     {func(u *snmp.V3Params) { u.PrivProto = "AES256" }, d, []string{"wrongPriv"}},
		"under its level":    {func(u *snmp.V3Params) { u.SecLevel = "AuthNoPriv" }, d, []string{"noAccess"}},
		"over its level":     {func(*snmp.V3Params) {}, secure(t, signed), []string{"wrongLevel", "takesLevel"}},
		"another context":    {func(u *snmp.V3Params) { u.ContextName = "vlan-7" }, d, []string{"wrongContext"}},
	} {
		u := ops
		c.change(&u)
		r := diagnosed(t, as(c.of.Target(), u))
		found(t, r, append(c.want, "-answers", "-userSilent")...)
		if r.Findings[0].Grade != Bad {
			t.Errorf("%s: %+v", what, r.Findings)
		}
	}
}

func TestWhatIsMissingOfTheIdentifiersIsSaid(t *testing.T) {
	d := secure(t, ops)
	for want, change := range map[string]func(*snmp.V3Params){
		"noUser":     func(u *snmp.V3Params) { u.User = "" },
		"noAuthPass": func(u *snmp.V3Params) { u.AuthPass = "" },
		"noPrivPass": func(u *snmp.V3Params) { u.PrivPass = "" },
		"noProtocol": func(u *snmp.V3Params) { u.AuthProto = "" },
	} {
		u := ops
		change(&u)
		r := diagnosed(t, as(d.Target(), u))
		if found(t, r, want, "-userSilent"); r.Engine.State != Answered || len(r.Versions) != 0 {
			t.Errorf("%s: %s", want, inJSON(t, r))
		}
	}
	found(t, diagnosed(t, community(d.Target(), "v2c", "")), "noCommunity", "-communitySilent")
	if _, err := Diagnose(context.Background(), community(d.Target(), "v4", "public"), nil); err == nil {
		t.Error("SNMPv4 is asked")
	}
	if _, err := Diagnose(context.Background(), community("-h", "v2c", "public"), nil); err == nil {
		t.Error("an option is asked")
	}
}

func TestAnAnswerFromAnotherAddressIsSeen(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v2c", "v3"}, Users: has(ops)})
	at := through(t, d.Target(), &relay{elsewhere: true})
	r := diagnosed(t, community(at, "v2c", "public"))
	found(t, r, "otherAddress", "-answers", "-communitySilent")
	if v := r.tryOf("v2c"); v.From == "" || v.From == at || r.Engine.From != v.From || r.Speed.Lost != 0 {
		t.Errorf("%s", inJSON(t, r))
	}
	found(t, diagnosed(t, as(at, ops)), "otherAddress")
	// The identifiers are wrong as well: both are said.
	found(t, diagnosed(t, community(at, "v2c", "not-the-one")), "otherAddress", "communitySilent")
}

func TestLateIsToldFromSilent(t *testing.T) {
	d := simtest.Start(t, simulator.Device{})
	r := diagnosed(t, community(through(t, d.Target(), &relay{late: 500 * time.Millisecond}), "v2c", "public"))
	found(t, r, "late", "-answers", "-portSilent", "-slow")
	if r.Speed == nil || r.Speed.Sent != 3 || r.Speed.HalfMs < 500 || r.Opens != nil {
		t.Errorf("%s", inJSON(t, r))
	}
	r = diagnosed(t, community(through(t, d.Target(), &relay{late: 250 * time.Millisecond}), "v2c", "public"))
	found(t, r, "slow", "answers", "-late")
}

func TestWhatIsLostIsCounted(t *testing.T) {
	d := simtest.Start(t, simulator.Device{})
	lossy := &relay{}
	lossy.ask = func(n int, _ []byte) bool { return n%4 != 0 }
	r := diagnosed(t, community(through(t, d.Target(), lossy), "v2c", "public"))
	found(t, r, "answers", "lost", "-piecesLost", "-seesSystem")
	if r.Speed.Lost == 0 || r.Speed.Lost > 4 || r.Speed.Sent != timings || r.Size.Broke != 0 {
		t.Errorf("%+v %+v", r.Speed, r.Size)
	}
}

func TestAnswersInPiecesThatAreThrownAwayGiveASizeToAWalk(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	wall := func(most int) *relay {
		return &relay{back: func(_ int, msg []byte) bool { return len(msg) <= most }}
	}
	q := community(through(t, d.Target(), wall(1472)), "v2c", "public")
	q.Walk = 50
	r := diagnosed(t, q)
	found(t, r, "piecesLost", "answers", "-piecesPass", "-lost")
	s := r.Size
	if s.Held < 1300 || s.Held > 1472 || s.Broke <= s.Held || s.Broke > 1700 || s.Values < 5 || s.Values > 60 {
		t.Fatalf("%+v", s)
	}
	// Asked for that many, a walk goes to its end.
	req := snmp.SnmpRequest{Targets: []string{q.Target}, OID: "1.3.6.1.2.1.2", Community: "public", Version: "v2c", Port: 161, Timeout: 1, Repetitions: s.Values}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rows, _, err := snmp.NewClient().WalkPage(ctx, req, "", 5000)
	if err != nil || len(rows) < 100 {
		t.Errorf("a walk of %d values at a time gives %d: %v", s.Values, len(rows), err)
	}
	q.Walk = 5
	found(t, diagnosed(t, q), "piecesSpared", "-piecesLost")
	found(t, diagnosed(t, community(through(t, d.Target(), wall(3000)), "v2c", "public")), "largeLost", "-piecesLost")
}

func TestASmallViewIsSeenAsOne(t *testing.T) {
	r := diagnosed(t, community(small(t, system...), "v2c", "public"))
	found(t, r, "answers", "seesSystem", "-seesNothing", "-noCounters64")
	if r.Device == nil || r.Device.Text != "a device of the lab" || r.Device.Vendor != "ciscoSystems" || r.Engine.Holds != "lab" {
		t.Errorf("%+v %+v", r.Device, r.Engine)
	}
	// The little there is, asked for several times over, still makes a large answer.
	if s := r.Size; s == nil || s.Held < 1472 {
		t.Errorf("%+v", s)
	}
	interfaces := append(slices.Clone(system), simulator.Object{OID: "1.3.6.1.2.1.2.1.0", Type: 0x02, Value: simulator.Const(4)})
	found(t, diagnosed(t, community(small(t, interfaces...), "v2c", "public")), "noCounters64", "-seesSystem")
	r = diagnosed(t, community(small(t, simulator.Object{OID: "1.3.6.1.2.1.99.1.0", Type: 0x02, Value: simulator.Const(4)}), "v2c", "public"))
	found(t, r, "seesNothing", "-seesSystem")
}

func TestADiagnosisIsStoppedWithWhatItHas(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v2c", "v3"}, Users: has(ops)})
	at := through(t, d.Target(), &relay{late: 100 * time.Millisecond})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	began := time.Now()
	q := community(at, "v2c", "public")
	q.Wait = 300 * time.Millisecond
	r, err := Diagnose(ctx, q, func(r Report) {
		if len(r.Opens) == 2 {
			stop()
		}
	})
	if err != nil || r.Done || len(r.Opens) < 2 || len(r.Opens) > 3 || r.Speed != nil || time.Since(began) > 20*time.Second {
		t.Errorf("%v %s", err, inJSON(t, r))
	}
	stop()
	// Stopped, or shown, while SNMPv3 is still being waited for, nothing says that there is none.
	old := simtest.Start(t, simulator.Device{Versions: []string{"v2c"}})
	ctx2, stop2 := context.WithCancel(context.Background())
	defer stop2()
	q = community(old.Target(), "v2c", "public")
	q.Wait = 2 * time.Second
	r, err = Diagnose(ctx2, q, func(r Report) {
		if r.Spoken() != nil {
			stop2()
		}
	})
	if err != nil || r.Engine != nil || !slices.Contains(codes(r), "answers") || slices.Contains(codes(r), "clear") {
		t.Errorf("%v %s", err, inJSON(t, r))
	}
	// Stopped before anything came, there is no telling silence from what was not waited for.
	// A closed port would say so, however little it is waited for.
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	r, err = Diagnose(ctx, community(silent.LocalAddr().String(), "v2c", "public"), nil)
	if err == nil && (r.Done || len(r.Findings) != 0) {
		t.Errorf("%s", inJSON(t, r))
	}
}

func TestNothingSecretIsInAReport(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v1", "v2c", "v3"}, Community: "the-community", Users: has(ops)})
	for _, q := range []Request{community(d.Target(), "v2c", "the-community"), community(d.Target(), "v2c", "the-other-community"), as(d.Target(), ops)} {
		text := inJSON(t, diagnosed(t, q))
		for _, secret := range []string{"community", ops.AuthPass, ops.PrivPass, `"ops"`} {
			if secret == "community" {
				secret = q.Community
			}
			if secret != "" && strings.Contains(text, secret) {
				t.Errorf("%q is in %s", secret, text)
			}
		}
	}
}
