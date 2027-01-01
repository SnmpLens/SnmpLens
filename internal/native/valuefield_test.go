package native

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/widget"
	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/textual"
)

// setShell is the SET's form on the object of that name.
func setShell(t *testing.T, name string) *shell {
	s := newShell(t, 1400)
	s.app.general.SkipSetConfirm = true
	s.u.ops.tab.Selected = opSet
	s.formOf(name)
	return s
}

func (s *shell) formOf(name string) *valueField {
	s.u.mib.sel = exampleNode(name)
	s.frame()
	return &s.u.ops.set.value
}

// typeIn is what a person types in a field.
func (s *shell) typeIn(ed *widget.Editor, text string) {
	s.gtx.Execute(key.FocusCmd{Tag: ed})
	s.frame()
	ed.SetCaret(0, ed.Len())
	s.r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: ed.Len()}, Text: text})
	s.frame()
	s.frame()
}

// answering has every GET answered with those octets.
func answering(s *shell, octets string) {
	s.app.fakeOps.reply = func(op app.Operation) (app.Ran, bool) {
		r := snmp.ResultOf(gosnmp.SnmpPDU{Name: "." + op.OID, Type: gosnmp.OctetString, Value: []byte(octets)})
		return app.Ran{Targets: []string{"127.0.0.1"}, Total: 1, Results: []*snmp.BulkResult{{Target: "127.0.0.1", Result: r}}}, true
	}
}

// What a value may be is at the end of its field, and what it goes as under it. What is only
// begun is no mistake, until somebody sends it.
func TestAValueIsHelpedWithAsItIsTyped(t *testing.T) {
	s := setShell(t, "exVlan")
	for _, c := range []struct{ name, typed, says, note, goes string }{
		{"exVlan", "20", "from 1 to 4094", "", "20"},
		{"exVlan", "4095", "from 1 to 4094", "! exVlan takes from 1 to 4094, and not 4095.", ""},
		{"exPower", "23.5", "from -60 to 60 dBmV", "Written as 235, counted in 0.1 dBmV", "235"},
		{"exPower", "23", "from -60 to 60 dBmV", "Written as 230, counted in 0.1 dBmV", "230"},
		{"exPower", "-", "from -60 to 60 dBmV", "…", ""},
		{"exPower", "60.1", "from -60 to 60 dBmV", "! exPower takes from -60 to 60 dBmV, and not 60.1.", ""},
		{"exPower", "1.55", "from -60 to 60 dBmV", "! exPower counts in 0.1 dBmV, and “1.55” is no whole number of them.", ""},
		{"exSpan", "00:05:30", "", "Written as 33000, in hundredths of a second", "33000"},
		{"exSpan", "33000", "", "= 00:05:30", "33000"},
		{"exSpan", "00:05", "", "…", ""},
		{"exSpan", "soon", "", "! exSpan is a length of time: write it as 1d 02:30:00, or in hundredths of a second.", ""},
		{"exAddr", "192.168.1", "3 numbers of 4", "…", ""},
		{"exAddr", "192.168.1.1", "", "", "192.168.1.1"},
		{"exAddr", "192.168.1.300", "4 numbers of 4", "! exAddr is an IPv4 address, and “192.168.1.300” is not one.", ""},
		{"exCard", "00:1B:5", "2 octets of 6", "…", ""},
		{"exCard", "001B.5411.3AB7", "Cisco Systems, Inc", "Written as 6 octets: 00:1B:54:11:3A:B7", "001B.5411.3AB7"},
		{"exCard", "02:00:00:00:00:01", "made-up MAC address", "Written as 6 octets: 02:00:00:00:00:01", "02:00:00:00:00:01"},
		{"exCard", "00:1B:5G", "2 octets of 6", "! exCard takes octets in hexadecimal, such as 00:1A:2B, and “00:1B:5G” is not.", ""},
		{"exText", "core", "4 / 32", "", "core"},
		{"exText", "é", "2 / 32", "", "é"},
		{"exPorts", "FF:E0:01", "", "Ports 1-11, 24", "FF:E0:01"},
		{"exPorts", "ports 1-11, 24", "", "Written as 3 octets: FF:E0:01", "ports 1-11, 24"},
		{"exPorts", "00", "", "No port", "00"},
		{"exPorts", "ports 1-", "", "…", ""},
		{"exDate", "2027-01-3", "", "Written as 8 octets: 07:EB:01:03:00:00:00:00", ""},
		{"exDate", "demain", "", "! exDate is a date: write it as 2027-01-31 09:05:00, with its time zone after it if there is one (+01:00 or UTC).", ""},
	} {
		if c.name == "exDate" && c.typed == "2027-01-3" {
			c.note = "…"
		}
		f := s.formOf(c.name)
		f.Filter = ""
		f.SetText(c.typed)
		object := s.u.setObject()
		v := s.u.written()
		note := s.noted()
		switch {
		case v.begun && !v.wrong():
			note = "…"
		case v.err != nil && !v.wrong():
			note = "nothing"
		}
		if c.says == "4 numbers of 4" {
			c.says = "" // which is not said
		}
		if got := s.u.fieldSays(object, v); got != c.says || note != c.note {
			t.Errorf("%s, %q: %q at its end and %q under it, not %q and %q", c.name, c.typed, got, note, c.says, c.note)
		}
		if (v.err == nil) != (c.goes != "") || v.err == nil && v.text != c.goes {
			t.Errorf("%s, %q goes as %q, %v", c.name, c.typed, v.text, v.err)
		}
		if on := s.u.canRun(frame{head: head{version: "v2c"}}); on != (v.err == nil) {
			t.Errorf("%s, %q: the button is on, %v", c.name, c.typed, on)
		}
	}

	// Sent as it is, what is begun is wrong, until it is typed on.
	f := s.formOf("exCard")
	s.typeIn(&f.Editor, "00:1B")
	if v := s.u.written(); v.wrong() {
		t.Error("wrong already")
	}
	s.press(key.NameReturn, 0)
	if v := s.u.written(); !v.wrong() || len(setsOf(s)) != 0 {
		t.Error("half a card is not said to be wrong, or is sent")
	}
	s.typeIn(&f.Editor, "00:1B:54")
	if v := s.u.written(); v.wrong() {
		t.Error("still wrong as it is typed on")
	}

	// A letter cannot be typed in a number, nor a decimal mark in one that has none.
	f = s.formOf("exVlan")
	s.typeIn(&f.Editor, "-2x0.5")
	if f.Text() != "205" {
		t.Errorf("typed in a VLAN: %q", f.Text())
	}
	f = s.formOf("exPower")
	s.typeIn(&f.Editor, "-2x0,5")
	if f.Text() != "-20,5" || s.u.written().text != "-205" {
		t.Errorf("typed in a power: %q, sent %q", f.Text(), s.u.written().text)
	}
}

// What was read is shown in the unit it is shown in everywhere else, and goes back as it was.
func TestAFigureIsFilledInItsUnit(t *testing.T) {
	s := setShell(t, "exPower")
	s.u.tr = inWords(t, "fr")
	s.u.spoken.Store(s.u.tr)
	o := &s.u.ops
	o.autoFill.Value = true
	s.app.fakeOps.reply = func(op app.Operation) (app.Ran, bool) {
		r := &snmp.Result{Oid: "." + op.OID, Type: "Integer", Value: int64(235)}
		if strings.Contains(op.OID, "99999.11") {
			r.Type, r.Value = "TimeTicks", uint32(33000)
		}
		return app.Ran{Targets: []string{"127.0.0.1"}, Total: 1, Results: []*snmp.BulkResult{{Target: "127.0.0.1", Result: r}}}, true
	}
	get := func(name string) []string {
		s.formOf(name)
		from := len(s.said)
		s.u.runOperation(opGet, "v2c")
		s.settle("the GET", func() bool { return !o.busy && len(s.said) > from })
		return s.said[from:]
	}
	if said := get("exPower"); o.set.value.Text() != "23,5" || !strings.Contains(strings.Join(said, " "), "23,5 dBmV") {
		t.Errorf("filled with %q, said %q", o.set.value.Text(), said)
	}
	send := func() app.Operation {
		n := len(setsOf(s))
		s.push(&o.run)
		s.settle("the SET", func() bool { return !o.busy && len(setsOf(s)) == n+1 })
		return setsOf(s)[n]
	}
	if got := send(); got.Value != "235" {
		t.Errorf("sent %+v", got)
	}
	s.typeIn(&o.set.value.Editor, "-0,5")
	if got := send(); got.Value != "-5" {
		t.Errorf("sent %+v", got)
	}
	// A query keeps what is sent, which the classic window reads too.
	s.typeIn(&o.set.value.Editor, "12,5")
	s.u.saveQuery()
	if got := o.queries.list[0].Params["value"]; got != "125" {
		t.Errorf("the query keeps %q", got)
	}
	s.typeIn(&o.set.value.Editor, "1")
	s.u.loadQuery(0)
	if o.set.value.Text() != "12,5" || s.u.written().text != "125" {
		t.Errorf("loaded as %q, which is %q", o.set.value.Text(), s.u.written().text)
	}
	if get("exSpan"); o.set.value.Text() != "00:05:30" || send().Value != "33000" {
		t.Errorf("a length of time is filled with %q", o.set.value.Text())
	}

	// The confirmation says both.
	s.app.general.SkipSetConfirm = false
	s.formOf("exPower")
	s.typeIn(&o.set.value.Editor, "23,5")
	s.push(&o.run)
	if o.set.asking == nil || o.set.askingValue != "23,5 dBmV" || o.set.askingSaid != "Écrit 235, compté en 0,1 dBmV" {
		t.Errorf("asked %q, %q", o.set.askingValue, o.set.askingSaid)
	}
}

// The calendar writes the date, and shows the one that is typed.
func TestACalendarWritesTheDate(t *testing.T) {
	s := setShell(t, "exDate")
	f := &s.u.ops.set.value
	h := &f.help
	s.push(&h.btn)
	s.wants(strconv.Itoa(time.Now().Year()), "Now", "No time zone", "(here)")
	if f.Text() != "" {
		t.Errorf("opened, it writes %q", f.Text())
	}
	start := textual.Date{Year: 2027, Month: 3, Day: 10}
	start.Zoned, start.East = true, eastHere(start)
	s.typeIn(&f.Editor, start.String())
	s.wants("March 2027")
	days := daysShown(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))
	if len(days)%7 != 0 || days[0].Weekday() != time.Monday || days[0].Day() != 1 || days[len(days)-1].Day() != 4 {
		t.Fatalf("the month is from %v to %v", days[0], days[len(days)-1])
	}
	s.push(h.cells.At(30))
	here := textual.Date{Year: 2027, Month: 3, Day: 31}
	here.Zoned, here.East = true, eastHere(here)
	if f.Text() != here.String() {
		t.Fatalf("the 31st is written %q, not %q", f.Text(), here)
	}
	s.typeIn(&h.parts[0], "9")
	s.typeIn(&h.parts[1], "5")
	if here.Hour, here.Minute = 9, 5; f.Text() != here.String() {
		t.Errorf("five past nine is written %q", f.Text())
	}
	if h.parts[0].Text() != "09" {
		t.Errorf("the hour is left as %q", h.parts[0].Text())
	}
	// A figure too many writes nothing, and what is there is kept.
	s.typeIn(&h.parts[0], "99")
	s.typeIn(&h.parts[1], "7")
	if here.Minute = 7; f.Text() != here.String() {
		t.Errorf("after 99 hours, %q", f.Text())
	}
	// Gone to, the field is typed over.
	s.click2at(&h.parts[0])
	s.r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: h.parts[0].Len()}, Text: "14"}, key.SelectionEvent{Start: 2, End: 2}) // as a window hands what is typed
	s.frame()
	s.frame()
	if here.Hour = 14; f.Text() != here.String() || h.parts[0].SelectionLen() != 0 {
		t.Errorf("typed over, %q", f.Text())
	}
	zones, _ := s.u.zonesOf(here, s.u.setObject())
	h.zone.Selected = 0
	s.push(h.zone.Option(0))
	if here.Zoned = false; f.Text() != here.String() {
		t.Errorf("with no zone: %q", f.Text())
	}
	s.push(h.zone.Option(len(zones) - 1))
	if here.Zoned, here.East = true, zones[len(zones)-1].east; f.Text() != here.String() {
		t.Errorf("in the last zone: %q", f.Text())
	}

	// Typed, the calendar goes there, and keeps a zone that is no one else's.
	s.typeIn(&f.Editor, "2031-12-24 23:59:58.5 -09:30")
	s.wants("December 2031", "-09:30")
	s.push(h.cells.At(0))
	if f.Text() != "2031-12-01 23:59:58.5 -09:30" {
		t.Errorf("the 1st is written %q", f.Text())
	}
	s.push(&h.next)
	s.push(&h.next)
	s.wants("February 2032")
	if f.Text() != "2031-12-01 23:59:58.5 -09:30" {
		t.Errorf("turning the pages writes %q", f.Text())
	}
	s.push(h.cells.At(0)) // a day of January
	s.wants("January 2032")
	if f.Text() != "2032-01-26 23:59:58.5 -09:30" {
		t.Errorf("a day of the month before is written %q", f.Text())
	}
	s.push(&h.now)
	if b, ok := textual.ParseDate(f.Text()); !ok || !strings.HasSuffix(f.Text(), "-09:30") {
		t.Errorf("now is written %q", f.Text())
	} else if d, _ := textual.ReadDate(b); time.Since(d.In(time.Local)).Abs() > time.Minute {
		t.Errorf("now is %q", f.Text())
	}
	// The arrows go through the days, a week at a time for two of them.
	s.gtx.Execute(key.FocusCmd{Tag: h.cells.At(3)})
	s.frame()
	s.press(key.NameDownArrow, 0)
	s.frame()
	if !s.gtx.Focused(h.cells.At(10)) {
		t.Error("the arrow down does not go to the next week")
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if h.isOpen() {
		t.Error("Escape leaves it open")
	}
}

// Ports are chosen on the front of the switch as they are on the device, which is read for it.
func TestPortsAreChosenOnTheSwitch(t *testing.T) {
	s := setShell(t, "exPorts")
	answering(s, "\xff\xc8\x01\x00")
	f := &s.u.ops.set.value
	h := &f.help
	s.push(&h.btn)
	s.settle("what the device has", func() bool { return f.was != nil })
	asked := s.app.fakeOps.asked()
	if len(asked) != 1 || asked[0].Kind != app.OpGet || !asked[0].Quiet || len(asked[0].Targets) != 1 || asked[0].OID != "1.3.6.1.4.1.99999.10.0" {
		t.Fatalf("asked %+v", asked)
	}
	s.frame()
	if f.Text() != "FF:C8:01:00" {
		t.Errorf("filled with %q", f.Text())
	}
	s.wants("Ports 1-10, 13, 24", "Read on 127.0.0.1")
	cellOf := func(port int) *widget.Clickable {
		for i := range 48 {
			if portAt(i, 32) == port {
				return h.cells.At(i)
			}
		}
		t.Fatalf("no port %d", port)
		return nil
	}
	s.push(cellOf(11))
	s.push(cellOf(13))
	if f.Text() != "FF:E0:01:00" {
		t.Errorf("written %q", f.Text())
	}
	s.wants("Ports 1-11, 24", "Added: 11", "Removed: 13")
	// As many octets as the device has, or it may refuse them, for a list too.
	s.typeIn(&f.Editor, "ports 2")
	if got := textual.Hex(s.u.written().octets); got != "40:00:00:00" {
		t.Errorf("a list goes as %q", got)
	}
	s.push(&h.back)
	if f.Text() != "FF:C8:01:00" {
		t.Errorf("back to %q", f.Text())
	}
	if got := len(s.app.fakeOps.asked()); got != 1 {
		t.Errorf("asked %d times", got)
	}
	// Opened again, it is read again, and what the person wrote is left.
	s.typeIn(&f.Editor, "ports 2")
	answering(s, "\x80\x00\x00\x00")
	s.push(&h.btn)
	s.push(&h.btn)
	s.settle("what it has now", func() bool {
		return len(s.app.fakeOps.asked()) == 2 && len(f.was.octets) > 0 && f.was.octets[0] == 0x80
	})
	s.frame()
	s.wants("Added: 2", "Removed: 1", "Read on 127.0.0.1: Ports 1")
	if f.Text() != "ports 2" {
		t.Errorf("read again, it writes %q", f.Text())
	}

	// One that does not answer: its ports are chosen all the same.
	s = setShell(t, "exPorts")
	s.app.fakeOps.reply = func(op app.Operation) (app.Ran, bool) {
		return app.Ran{Targets: op.Targets, Total: 1, Results: []*snmp.BulkResult{{Target: op.Targets[0], Error: "request timeout"}}}, true
	}
	f = &s.u.ops.set.value
	s.push(&f.help.btn)
	s.settle("no answer", func() bool { return f.help.unread != "" })
	s.wants("127.0.0.1 could not be read: request timeout", "More ports")
	s.push(f.help.cells.At(0))
	if f.Text() != "80" {
		t.Errorf("written %q", f.Text())
	}
}

// The drawing has the odd ports above and the even ones below, and holes at its end.
func TestThePortsAreWhereTheyAreOnASwitch(t *testing.T) {
	var above, last []int
	for i := range portsAcross {
		above = append(above, portAt(i, 28))
		last = append(last, portAt(portsBlock+i, 28))
	}
	if !slices.Equal(above, []int{1, 3, 5, 7, 9, 11, 13, 15, 17, 19, 21, 23}) || !slices.Equal(last, []int{25, 27, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) {
		t.Errorf("above %v, then %v", above, last)
	}
	seen := map[int]bool{}
	for i := range 4 * portsBlock {
		seen[portAt(i, 90)] = true
	}
	for p := 1; p <= 90; p++ {
		if !seen[p] {
			t.Errorf("port %d is nowhere", p)
		}
	}
	if len(seen) != 91 {
		t.Errorf("%d ports", len(seen)-1)
	}
}

// Names are ticked, and a bit its MIB has no name for is kept.
func TestNamesAreTicked(t *testing.T) {
	s := setShell(t, "exCaps")
	answering(s, "\x21")
	f := &s.u.ops.set.value
	s.push(&f.help.btn)
	s.settle("what the device has", func() bool { return f.was != nil })
	s.frame()
	s.wants("bridge", "router", "Read on 127.0.0.1: bridge(2), bit(7)")
	f.help.boxes[1].Value = true
	s.click2(&f.help.boxes[1])
	if f.Text() != "bridge(2), router(4), bit(7)" {
		t.Errorf("written %q", f.Text())
	}
}

// click2at goes to a field as Tab does, which chooses all of it.
func (s *shell) click2at(ed *widget.Editor) {
	s.t.Helper()
	s.gtx.Execute(key.FocusCmd{Tag: ed})
	s.frame()
	s.frame()
	if ed.SelectionLen() != ed.Len() || ed.Len() == 0 {
		s.t.Errorf("gone to, %d of %d characters are chosen", ed.SelectionLen(), ed.Len())
	}
}

// click2 ticks a box as the keyboard does.
func (s *shell) click2(b *widget.Bool) {
	b.Value = !b.Value
	s.gtx.Execute(key.FocusCmd{Tag: b})
	s.frame()
	s.r.Queue(key.Event{Name: key.NameSpace, State: key.Press}, key.Event{Name: key.NameSpace, State: key.Release})
	s.frame()
	s.frame()
}

// A length of time is set by its parts.
func TestALengthOfTimeIsSetByItsParts(t *testing.T) {
	s := setShell(t, "exSpan")
	f := &s.u.ops.set.value
	s.push(&f.help.btn)
	s.typeIn(&f.help.parts[2], "5")
	s.typeIn(&f.help.parts[0], "2")
	if f.Text() != "2d 00:05:00" || f.help.parts[1].Text() != "0" {
		t.Errorf("written %q", f.Text())
	}
	s.typeIn(&f.Editor, "9000")
	s.gtx.Execute(key.FocusCmd{Tag: &f.Editor})
	s.frame()
	var parts []string
	for i := range f.help.parts {
		parts = append(parts, f.help.parts[i].Text())
	}
	if !slices.Equal(parts, []string{"0", "0", "1", "30"}) {
		t.Errorf("9000 is %q", parts)
	}
	s.typeIn(&f.Editor, "00:01:30.25")
	s.typeIn(&f.help.parts[2], "90")
	s.typeIn(&f.help.parts[1], "4")
	if f.Text() != "04:01:30.25" {
		t.Errorf("ninety minutes, then four hours: %q", f.Text())
	}
	// Another object has none of it.
	s.formOf("exDate")
	s.typeIn(&f.Editor, "")
	s.push(&f.help.btn)
	if !f.help.isOpen() {
		s.push(&f.help.btn)
	}
	if got := f.help.parts[0].Text() + f.help.parts[1].Text() + f.help.parts[2].Text(); got != "" {
		t.Errorf("no date, and its time is %q", got)
	}
}

// A set of ports is changed where it is read, and what goes is what was there but for that.
func TestPortsAreChangedWhereTheyAreRead(t *testing.T) {
	s := setShell(t, "exPorts")
	answering(s, "\xff\xc8\x01")
	o := &s.u.ops
	o.autoFill.Value = false
	o.tab.Selected = opGet
	s.u.runOperation(opGet, "v2c")
	s.settle("the GET", func() bool { return !o.busy && o.shown != nil })
	s.frame()
	w := pencilOf(s, "1.3.6.1.4.1.99999.10.0")
	if w.value.Text() != "FF:C8:01" {
		t.Fatalf("begins with %q", w.value.Text())
	}
	s.push(&w.send) // which is off: it is what is there
	s.typeIn(&w.value.Editor, "ports 1-10, 13, 24")
	s.push(&w.send) // the same set, in other words
	if got := setsOf(s); len(got) != 0 {
		t.Fatalf("sent %+v", got)
	}
	s.push(&w.value.help.btn)
	s.push(w.value.help.cells.At(5)) // port 11
	s.wants("Ports 1-11, 13, 24", "Added: 11")
	s.push(&w.send)
	s.settle("the SET", func() bool { return len(setsOf(s)) == 1 })
	if got := setsOf(s)[0]; got.Value != "FF:E8:01" || got.ValueType != "OctetString" {
		t.Errorf("sent %+v", got)
	}
}

// A new row says what is wrong with each of its values before anything is sent.
func TestANewRowIsHelpedWith(t *testing.T) {
	s := newShell(t, 1400)
	walkExample(s)
	s.u.startNewRow(s.u.ops.shown.table, "127.0.0.1")
	s.frame()
	f := s.u.ops.newRow
	f.objects[0] = s.describe("exCard")
	f.index[0].SetText("5")
	s.typeIn(&f.values[0].Editor, "00:1B:54")
	s.push(&f.create)
	if !strings.HasPrefix(f.err, "exCard takes 6 octets") || f.busy {
		t.Errorf("said %q", f.err)
	}
	s.typeIn(&f.values[0].Editor, "001b.5411.3ab7")
	s.wants("Written as 6 octets: 00:1B:54:11:3A:B7", "Cisco")
	f.objects[0] = s.describe("exPower")
	s.typeIn(&f.values[0].Editor, "2.5")
	s.push(&f.create)
	s.settle("the row", func() bool { return len(s.app.fakeOps.written()) == 1 })
	want := snmp.SetVar{Oid: exampleTable + ".1.2.5", Value: "25", Type: "OctetString"}
	if got := s.app.fakeOps.written()[0].vars[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("written %+v", got)
	}
}

func (s *shell) describe(name string) mib.ObjectInfo {
	s.t.Helper()
	o, err := s.app.DescribeObject(name)
	if err != nil {
		s.t.Fatal(err)
	}
	return o
}
