package native

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

func exampleNode(name string) *mib.Node {
	for _, o := range fakeObjects {
		if o.Name == name {
			return &mib.Node{Oid: o.Oid, Name: o.Name, MibType: o.Kind, Access: o.Access, Syntax: o.Syntax, EnumValues: o.EnumValues}
		}
	}
	panic(name)
}

// noted draws the note under the value and is what it says, without its choice.
func (s *shell) noted() string {
	s.t.Helper()
	s.frame()
	v := s.u.written()
	if v.err != nil {
		return "! " + s.u.reason(v.err)
	}
	return v.said(s.u, s.u.setObject())
}

// The form says what the value goes as, sends the octets a person means, and nothing at all
// when it cannot be written.
func TestTheSetFormSaysWhatGoes(t *testing.T) {
	s := newShell(t, 1400)
	s.app.general.SkipSetConfirm = true
	o := &s.u.ops
	o.tab.Selected = opSet
	at := func(name string) { s.u.mib.sel = exampleNode(name); s.frame() }
	sent := func(want app.Operation) {
		t.Helper()
		n := len(s.app.fakeOps.asked())
		s.push(&o.run)
		s.settle("the SET", func() bool { return !o.busy && len(s.app.fakeOps.asked()) == n+1 })
		if got := s.app.fakeOps.asked()[n]; !reflect.DeepEqual(got, want) {
			t.Errorf("sent %+v, not %+v", got, want)
		}
	}

	at("exCard")
	if o.set.value.SetText("0011.2233.4455"); s.noted() != "Written as 6 octets: 00:11:22:33:44:55" {
		t.Errorf("a card: %q", s.noted())
	}
	sent(app.Operation{Kind: app.OpSet, OID: "1.3.6.1.4.1.99999.4.0", Value: "0011.2233.4455", ValueType: "MacAddress"})
	o.set.value.SetText("00:11:22")
	if got := s.noted(); got != "! exCard takes 6 octets, and this is 3." {
		t.Errorf("half a card: %q", got)
	}
	n := len(s.app.fakeOps.asked())
	s.push(&o.run) // which is off
	s.gtx.Execute(key.FocusCmd{Tag: &o.set.value.Editor})
	s.frame()
	s.press(key.NameReturn, 0)
	s.settle("the refusal", func() bool { return slices.Contains(s.said, "exCard takes 6 octets, and this is 3.") })
	if len(s.app.fakeOps.asked()) != n {
		t.Error("half a card is sent")
	}

	// Several names at once, which no list would offer.
	at("exCaps")
	if o.set.of.EnumValues != nil || o.set.value.Text() != "" {
		t.Errorf("bits are offered one at a time: %q", o.set.value.Text())
	}
	if o.set.value.SetText("bridge(2), router(4)"); s.noted() != "Written as 1 octet: 28" {
		t.Errorf("bits: %q", s.noted())
	}

	// A text that may be octets too: the form asks, and only then.
	at("exPlain")
	if o.set.value.SetText("core"); s.noted() != "" || s.u.written().either {
		t.Errorf("a text: %q", s.noted())
	}
	o.set.value.SetText("AB:CD")
	if s.noted() != "Written as this text, letter by letter" || !s.u.written().either {
		t.Errorf("a text like octets: %q", s.noted())
	}
	sent(app.Operation{Kind: app.OpSet, OID: "1.3.6.1.4.1.99999.5.0", Value: "AB:CD", ValueType: "OCTET STRING", Reading: mib.AsText})
	o.set.value.as.Selected = 1
	if got := s.noted(); got != "Written as 2 octets: AB:CD" {
		t.Errorf("octets: %q", got)
	}
	sent(app.Operation{Kind: app.OpSet, OID: "1.3.6.1.4.1.99999.5.0", Value: "AB:CD", ValueType: "OCTET STRING", Reading: mib.AsHex})
	// Chosen, it is still asked while what is typed is no octets yet.
	if o.set.value.SetText("AB:C"); !s.u.written().either || !strings.HasPrefix(s.noted(), "! exPlain takes octets in hexadecimal") {
		t.Errorf("half typed: %q", s.noted())
	}

	// A query keeps the choice, and another object has none.
	o.set.value.SetText("AB:CD")
	s.u.saveQuery()
	at("exCard")
	if o.set.value.as.Selected != 0 {
		t.Error("the choice stays for another object")
	}
	s.u.loadQuery(0)
	if s.noted() != "Written as 2 octets: AB:CD" {
		t.Errorf("the query is loaded as %q", s.noted())
	}
}

// What a GET fills goes back as the octets that were read, until it is changed.
func TestWhatWasReadGoesBackAsItWas(t *testing.T) {
	s := newShell(t, 1400)
	s.app.general.SkipSetConfirm = true
	o := &s.u.ops
	o.autoFill.Value = true
	fill := func(name, octets string) {
		t.Helper()
		s.app.fakeOps.reply = func(op app.Operation) (app.Ran, bool) {
			r := snmp.ResultOf(gosnmp.SnmpPDU{Name: "." + op.OID, Type: gosnmp.OctetString, Value: []byte(octets)})
			return app.Ran{Targets: []string{"10.0.0.1"}, Results: []*snmp.BulkResult{{Target: "10.0.0.1", Result: r}}}, true
		}
		s.u.mib.sel = exampleNode(name)
		s.frame()
		o.tab.Selected = opGet
		s.u.runOperation(opGet, "v2c")
		s.settle("the GET", func() bool { return !o.busy })
		o.tab.Selected = opSet
	}
	for _, c := range []struct{ name, octets, shown, note string }{
		{"exCard", "abcdef", "abcdef", "The octets that were read: 61:62:63:64:65:66 (6)"},
		{"exPlain", "\x80\x01", "80:01", "The octets that were read: 80:01 (2)"},
		{"exPlain", "printer\x00", "70:72:69:6E:74:65:72:00", "The octets that were read: 70:72:69:6E:74:65:72:00 (8)"},
		{"exPlain", "AB:CD", "AB:CD", "The octets that were read: 41:42:3A:43:44 (5)"},
		{"exPlain", "core", "core", ""},
	} {
		fill(c.name, c.octets)
		if got := s.noted(); o.set.value.Text() != c.shown || got != c.note || s.u.written().either {
			t.Errorf("%q read: shown %q, said %q", c.octets, o.set.value.Text(), got)
		}
		n := len(s.app.fakeOps.asked())
		s.push(&o.run)
		s.settle("the SET", func() bool { return !o.busy && len(s.app.fakeOps.asked()) == n+1 })
		if got := s.app.fakeOps.asked()[n]; string(got.Octets) != c.octets && got.Value != c.octets {
			t.Errorf("%q read goes back as %+v", c.octets, got)
		}
	}
	// Changed, what was shown in hexadecimal is still meant so.
	fill("exPlain", "\x80\x01")
	o.set.value.SetText("80:02")
	if s.noted() != "Written as 2 octets: 80:02" || !s.u.written().either {
		t.Errorf("changed: %q", s.noted())
	}
	// And a text that was read stays one.
	fill("exPlain", "core")
	o.set.value.SetText("AB:CD")
	if got := s.noted(); got != "Written as this text, letter by letter" {
		t.Errorf("a text changed: %q", got)
	}
}

// The confirmation shows what goes, and a row whose value cannot be written stays open.
func TestWhatGoesIsSaidBeforeItIsSent(t *testing.T) {
	s := newShell(t, 1400)
	s.u.ops.tab.Selected = opSet
	s.u.mib.sel = exampleNode("exCard")
	s.frame()
	s.u.ops.set.value.SetText("00-11-22-33-44-55")
	s.push(&s.u.ops.run)
	if got := s.u.ops.set.askingSaid; s.u.ops.set.asking == nil || got != "Written as 6 octets: 00:11:22:33:44:55" {
		t.Errorf("the confirmation says %q", got)
	}
	for why, want := range map[string]string{
		mib.NotDate: "exDate is a date", mib.NotAddress: "exDate is an address, and “x”", mib.NotBits: "or “none”: a, b", mib.NotHint: "“x” is not written as the MIB says exDate is (a, b)",
		mib.NotOctets: "such as 00:1A:2B, and “x” is not", mib.TwoWays: "“x” may be a text", mib.WrongSize: "takes a, b octets, and this is 3",
		mib.WrongRange: "exDate takes a, b, and not x.", mib.NotNumber: "counts in a, b, and “x” is no whole number", mib.NotSpan: "exDate is a length of time", mib.NotIPv4: "“x” is not one", mib.NotPorts: "“ports 1-11, 24”",
	} {
		if got := s.u.reason(&mib.TypedError{Name: "exDate", Text: "x", Why: why, Octets: 3, Allowed: "a, b"}); !strings.Contains(got, want) {
			t.Errorf("%s is said %q", why, got)
		}
	}
}
