package native

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

const (
	nameOfOne  = exampleTable + ".1.2.1"
	stateOfOne = exampleTable + ".1.3.1"
	rowOfOne   = exampleTable + ".1.4.1"
)

// answersSets has the device answer a SET that way, an error for a refusal, over the walk
// of the examples.
func answersSets(s *shell, refusal *atomic.Pointer[string]) {
	walked := s.app.fakeOps.reply
	s.app.fakeOps.reply = func(op app.Operation) (app.Ran, bool) {
		if op.Kind != app.OpSet {
			return walked(op)
		}
		r := &snmp.BulkResult{Target: op.Targets[0], Result: &snmp.Result{Oid: "." + op.OID, Type: op.ValueType, Value: op.Value}}
		if why := refusal.Load(); why != nil {
			r.Result, r.Error = nil, *why
		}
		return app.Ran{Targets: op.Targets, Total: 1, Results: []*snmp.BulkResult{r}}, true
	}
}

// pencilOf presses the pencil of the value at that OID.
func pencilOf(s *shell, oid string) *writing {
	s.t.Helper()
	w := &s.u.ops.writing
	p := w.pencils["127.0.0.1 ."+oid]
	if p == nil {
		s.t.Fatalf("no pencil at %s, among %d", oid, len(w.pencils))
	}
	s.push(&p.click)
	s.frame()
	if w.to == nil || w.to.oid != oid {
		s.t.Fatalf("the pencil at %s asks for %+v", oid, w.to)
	}
	return w
}

// setsOf are the SETs that were sent.
func setsOf(s *shell) []app.Operation {
	return slices.DeleteFunc(s.app.fakeOps.asked(), func(op app.Operation) bool { return op.Kind != app.OpSet })
}

// A value that may be written has a pencil, which asks for the new one beside the old; it
// goes to that device alone, and what is said of the thing is read again.
func TestAValueIsWrittenWhereItIsRead(t *testing.T) {
	s := newShell(t, 1400)
	walkWhole(s, 1)
	var refusal atomic.Pointer[string]
	answersSets(s, &refusal)
	pickView(s, viewInstance)
	pencils := s.u.ops.writing.pencils
	for oid, want := range map[string]bool{nameOfOne: true, stateOfOne: true, exampleXInfo.Columns[0].Oid + ".1": true,
		exampleTable + ".1.1.1": false, exampleXInfo.Columns[1].Oid + ".1": false, exampleXInfo.Columns[2].Oid + ".1": false} {
		if got := pencils["127.0.0.1 ."+oid] != nil; got != want {
			t.Errorf("%s has a pencil: %v", oid, got)
		}
	}

	w := pencilOf(s, stateOfOne)
	s.wants("exState", "port-1", "Now")
	if len(w.to.names) != 2 || w.to.names[w.few.Selected].name != "up" {
		t.Fatalf("asked among %+v, on %d", w.to.names, w.few.Selected)
	}
	// What it is already is nothing to write.
	s.u.write()
	if n := len(setsOf(s)); n != 0 {
		t.Fatalf("%d SETs of the value there is", n)
	}
	s.push(w.few.Option(1))
	s.frame()
	asked := len(s.app.fakeOps.asked())
	s.push(&w.send)
	said := s.settle("the SET", func() bool {
		return w.to == nil && len(s.app.fakeOps.asked()) >= asked+2 && !s.u.ops.shown.refresh.running
	})
	want := app.Operation{Kind: app.OpSet, Targets: []string{"127.0.0.1"}, OID: stateOfOne, Value: "2", ValueType: "Integer"}
	if got := setsOf(s); len(got) != 1 || got[0].OID != want.OID || got[0].Value != want.Value || got[0].ValueType != want.ValueType || !slices.Equal(got[0].Targets, want.Targets) {
		t.Fatalf("sent %+v", got)
	}
	if !slices.ContainsFunc(said, func(m string) bool { return strings.Contains(m, "exState") && strings.Contains(m, "down(2)") }) {
		t.Errorf("said %q", said)
	}
	again := s.app.fakeOps.asked()[asked+1]
	if again.Kind != app.OpGet || !again.Quiet || !slices.Equal(again.Targets, want.Targets) || !strings.Contains(again.OID, nameOfOne) || !strings.Contains(again.OID, exampleXInfo.Columns[2].Oid+".1") {
		t.Errorf("read again: %+v", again)
	}
}

// A device that refuses says why where the value was asked for, which is still there to be
// corrected; and typing takes the reason away.
func TestARefusalLeavesWhatWasTyped(t *testing.T) {
	s := newShell(t, 1400)
	walkWhole(s, 1)
	var refusal atomic.Pointer[string]
	no := "set failed with error: NoAccess"
	refusal.Store(&no)
	answersSets(s, &refusal)
	pickView(s, viewInstance)
	w := pencilOf(s, nameOfOne)
	if w.value.Text() != "port-1" {
		t.Fatalf("begins with %q", w.value.Text())
	}
	w.value.SetText("uplink")
	s.frame()
	s.push(&w.send)
	s.settle("the refusal", func() bool { return w.err != "" })
	s.wants("may read this value but not write it. (NoAccess)")
	if w.to == nil || !w.pop.IsOpen() || w.value.Text() != "uplink" || w.to.busy {
		t.Errorf("after a refusal: %+v, %q", w.to, w.value.Text())
	}
	refusal.Store(nil)
	s.push(&w.send)
	s.settle("the SET", func() bool { return w.to == nil })
	if got := setsOf(s); len(got) != 2 || got[1].Value != "uplink" || got[1].ValueType != "OctetString" {
		t.Errorf("sent %+v", got)
	}
}

// Closed while the device is asked, how it went is said all the same, and another value can
// be written.
func TestAPanelClosedWhileItIsSentHoldsNothingUp(t *testing.T) {
	s := newShell(t, 1400)
	walkWhole(s, 1)
	var refusal atomic.Pointer[string]
	no := "set failed with error: WrongValue"
	refusal.Store(&no)
	answersSets(s, &refusal)
	pickView(s, viewInstance)
	answers, reply := make(chan struct{}), s.app.fakeOps.reply
	s.app.fakeOps.reply = func(op app.Operation) (app.Ran, bool) {
		if op.Kind == app.OpSet {
			<-answers
		}
		return reply(op)
	}
	w := pencilOf(s, nameOfOne)
	w.value.SetText("a")
	s.frame()
	s.push(&w.send)
	w.pop.Close()
	s.frame()
	if w.to != nil {
		t.Fatal("still asked for")
	}
	pencilOf(s, stateOfOne)
	from := len(s.said)
	close(answers)
	s.settle("the refusal", func() bool { return len(s.said) > from })
	if said := s.said[from]; !strings.Contains(said, "exName") || !strings.Contains(said, "(WrongValue)") {
		t.Errorf("said %q", said)
	}
	if w.to == nil || w.to.oid != stateOfOne || w.err != "" || !w.pop.IsOpen() {
		t.Errorf("the other panel: %+v, %q", w.to, w.err)
	}
}

// Pressed twice, a value that may be written is asked for, and one that is only read goes
// into GET; the menu says the same.
func TestAValuePressedTwiceIsWrittenOrRead(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 1)
	at := func(oid string) int {
		return slices.IndexFunc(c.walked, func(w walkRow) bool { return strings.TrimPrefix(w.oid, ".") == oid })
	}
	o := &s.u.ops
	s.u.writeOrUse(c, at(exampleXInfo.Columns[1].Oid+".1"))
	if o.writing.to != nil || o.tab.Selected != opGet || !strings.Contains(o.oid[opGet].Text(), exampleXInfo.Columns[1].Oid+".1") {
		t.Errorf("a counter: %+v, GET of %q", o.writing.to, o.oid[opGet].Text())
	}
	s.u.writeOrUse(c, at(stateOfOne))
	if o.writing.to == nil || o.writing.to.of != "port-1" {
		t.Errorf("a state: %+v", o.writing.to)
	}
	o.menuCard, o.menuRow = 0, at(stateOfOne)
	if s.u.opMenuItems()[0].Off {
		t.Error("the menu does not offer to write a state")
	}
	o.menuRow = at(exampleXInfo.Columns[1].Oid + ".1")
	if !s.u.opMenuItems()[0].Off {
		t.Error("the menu offers to write a counter")
	}
}

// Of a row there is, its status is one of two: made and deleted, a row has its own menu.
func TestARowsStatusIsNotHowItIsDeleted(t *testing.T) {
	s := newShell(t, 1400)
	walkWhole(s, 1)
	pickView(s, viewInstance)
	w := pencilOf(s, rowOfOne)
	var names []string
	for _, e := range w.to.names {
		names = append(names, e.name)
	}
	if !slices.Equal(names, []string{"active", "notInService"}) {
		t.Errorf("a row may be %q", names)
	}
}

// What cannot be written from here has no pencil: what came from a file, and what somebody
// may only look at.
func TestWhatMayNotBeWrittenHasNoPencil(t *testing.T) {
	s := newShell(t, 1400)
	c := walkWhole(s, 1)
	oid := "." + stateOfOne
	if !s.u.mayWriteAt(c, oid) {
		t.Fatal("a window of its own may not write")
	}
	s.u.ops.shown.file = "switch.snmprec"
	if s.u.mayWriteAt(c, oid) {
		t.Error("written to a file")
	}
	s.u.ops.shown.file = ""
	s.as(accounts.Operator) // who may not write to devices unless told so
	if s.u.mayWriteAt(c, oid) {
		t.Error("offered to somebody who may not write")
	}
}

// What can be typed is a number, a name or a text: octets shown in hexadecimal would be
// written as the letters they are shown with.
func TestOctetsAreNotTyped(t *testing.T) {
	for _, c := range []struct {
		wire, syntax string
		want         bool
	}{
		{"Integer", "INTEGER", true}, {"Gauge32", "Gauge32", true}, {"IpAddress", "IpAddress", true}, {"ObjectIdentifier", "OBJECT IDENTIFIER", true},
		{"OctetString", "DisplayString", true}, {"OctetString", "OCTET STRING", true},
		{"OctetString", "PhysAddress", false}, {"OctetString", "MacAddress", false}, {"OctetString", "BITS", false}, {"OctetString", "PortList", false},
		{"Opaque", "Opaque", false}, {"", "", false},
	} {
		if got := typable(mib.ObjectInfo{WireType: c.wire, Syntax: c.syntax}); got != c.want {
			t.Errorf("%s %s: %v", c.wire, c.syntax, got)
		}
	}
}

// Whether a text's own value can be is told by the octets it came as, and still is once it
// was read again: one octet that is no letter is shown as two.
func TestAValueOfOctetsHasNoPencil(t *testing.T) {
	s := newShell(t, 1400)
	name := "." + nameOfOne
	as := func(octets string) {
		t.Helper()
		ops := &s.app.fakeOps
		ops.reply = func(app.Operation) (app.Ran, bool) {
			r := snmp.ResultOf(gosnmp.SnmpPDU{Name: name, Type: gosnmp.OctetString, Value: []byte(octets)})
			return app.Ran{Targets: []string{"10.0.0.1"}, Results: []*snmp.BulkResult{{Target: "10.0.0.1", Result: r}}}, true
		}
	}
	as("80")
	sh := s.send(opGet, name)
	if c := sh.cards[0]; c.walked[0].raw != "80" || !s.u.mayWriteAt(c, name) {
		t.Fatalf("the text %q cannot be written", c.walked[0].raw)
	}
	as("\x80")
	sh.refresh.once = true
	s.u.refresh(sh)
	s.settle("the octet is offered to be typed", func() bool {
		c := sh.cards[0]
		return c.walked[0].raw == "80" && !s.u.mayWriteAt(c, name)
	})
}

// A refusal is said in words, with the protocol's own at the end; a silence is not one.
func TestARefusalIsSaidInWords(t *testing.T) {
	s := newShell(t, 1400)
	said := map[string]string{}
	for _, status := range []string{"NoAccess", "AuthorizationError", "NoSuchName", "NotWritable", "ReadOnly", "WrongLength", "WrongValue", "WrongType",
		"WrongEncoding", "BadValue", "InconsistentValue", "InconsistentName", "NoCreation", "GenErr", "CommitFailed", "UndoFailed", "ResourceUnavailable"} {
		got := s.u.refusalSaid("set failed with error: " + status)
		if !strings.HasSuffix(got, " ("+status+")") || strings.Contains(got, "set failed") || strings.Contains(got, "native.") {
			t.Errorf("%s: %q", status, got)
		}
		said[got[:len(got)-len(status)-3]] = status
	}
	if len(said) != 7 {
		t.Errorf("%d ways of saying it: %v", len(said), said)
	}
	if got := s.u.refusalSaid("request timeout (after 1 retries)"); !strings.Contains(got, "may have been written") {
		t.Errorf("a silence: %q", got)
	}
	if got := s.u.refusalSaid("no route to host"); got != "no route to host" {
		t.Errorf("anything else: %q", got)
	}
}

// A long table that is scrolled does not keep a pencil for every row it was drawn with.
func TestPencilsNoLongerDrawnAreLetGo(t *testing.T) {
	s := newShell(t, 1400)
	walkWhole(s, 1)
	pickView(s, viewInstance)
	first := len(s.u.ops.writing.pencils)
	v := &s.u.ops.shown.cards[0].inst
	s.push(&v.next)
	for range 3 {
		s.frame()
	}
	if s.u.ops.writing.pencils["127.0.0.1 ."+stateOfOne] != nil || first == 0 {
		t.Errorf("%d pencils at first, and still that of the first port", first)
	}
}
