package native

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/moment/momenttest"
)

// hintTree is what the suggestions are tried on: MIB-II's beginning, a vendor's branch and
// what no operation reads.
func hintTree() *mibTree {
	n := func(name, oid, kind, access string, kids ...*mib.Node) *mib.Node {
		return &mib.Node{Name: name, Oid: oid, MibType: kind, Access: access, Children: kids, Modules: []string{"IF-MIB"}}
	}
	const ro, rw, na = "ReadOnly", "ReadWrite", "NotAccessible"
	descr := n("sysDescr", "1.3.6.1.2.1.1.1", "Scalar", ro)
	descr.Description = "A textual description of the entity. The temperature is\n   not in it."
	system := n("system", "1.3.6.1.2.1.1", "Node", "", descr, n("sysName", "1.3.6.1.2.1.1.5", "Scalar", rw))
	for _, x := range append(system.Children, system) {
		x.Modules = []string{"SNMPv2-MIB"}
	}
	t := &mibTree{}
	t.init()
	t.load(mib.MibLoadResponse{Tree: []*mib.Node{n("iso", "1", "Node", "", n("org", "1.3", "Node", "", n("dod", "1.3.6", "Node", "", n("internet", "1.3.6.1", "Node", "",
		n("mgmt", "1.3.6.1.2", "Node", "", n("mib-2", "1.3.6.1.2.1", "Node", "", system,
			n("interfaces", "1.3.6.1.2.1.2", "Node", "",
				n("ifNumber", "1.3.6.1.2.1.2.1", "Scalar", ro),
				n("ifTable", "1.3.6.1.2.1.2.2", "Table", na, n("ifEntry", "1.3.6.1.2.1.2.2.1", "Row", na,
					n("ifIndex", "1.3.6.1.2.1.2.2.1.1", "Column", ro), n("ifDescr", "1.3.6.1.2.1.2.2.1.2", "Column", ro),
					n("ifAdminStatus", "1.3.6.1.2.1.2.2.1.7", "Column", rw), n("ifOperStatus", "1.3.6.1.2.1.2.2.1.8", "Column", ro)))),
			n("snmp", "1.3.6.1.2.1.11", "Node", ""), n("host", "1.3.6.1.2.1.25", "Node", ""),
			n("ifMIB", "1.3.6.1.2.1.31", "Node", "", n("linkUp", "1.3.6.1.2.1.31.9", "Notification", "")))),
		n("private", "1.3.6.1.4", "Node", "", n("enterprises", "1.3.6.1.4.1", "Node", ""))))))}})
	return t
}

func hintWords(at *mib.Node, found []oidHints) string {
	var out []string
	if at != nil {
		out = append(out, "in "+at.Name)
	}
	for _, g := range found {
		var names []string
		for _, h := range g.hints {
			names = append(names, h.n.Name)
		}
		title := strings.TrimPrefix(g.title, "native.hints.")
		if g.more > 0 {
			title += fmt.Sprintf("+%d", g.more)
		}
		out = append(out, title+": "+strings.Join(names, " "))
	}
	return strings.Join(out, "; ")
}

func TestWhatIsTypedIsProposed(t *testing.T) {
	tr := hintTree()
	for _, c := range []struct {
		text string
		k    int
		want string
	}{
		// By figures: what the last one may be, then what is below.
		{"1.3.6.1.2.1.", opGet, "in mib-2; below: system interfaces snmp host ifMIB"},
		{".1.3.6.1.2.1.2.", opWalk, "in interfaces; below: ifNumber ifTable"},
		{"1.3.6.1.2.1.2", opGet, "in mib-2; below: interfaces host"},
		{"1.3.6.1.2.1.25", opGet, "in host"},
		{"1.3.6.1.2.1.1", opGet, "in mib-2; below: system snmp"},
		{"1.3.6.1.2.1.31", opGet, "in ifMIB; below: linkUp"},
		{"1.3.6.1.2.1.1.5.0", opGet, ""},
		{"1.3.6.1.2.1.77", opGet, ""},
		{"1.3.6.1.4.1.9.9.42", opGet, ""},
		{"2", opGet, ""},
		// By a name: filed by what they are, those an operation is asked of most first.
		{"if", opGet, "values: ifNumber; columns: ifIndex ifDescr ifOperStatus ifAdminStatus; tables: ifTable; branches: ifMIB ifEntry"},
		{"if", opWalk, "tables: ifTable; branches: ifMIB ifEntry; columns: ifIndex ifDescr ifOperStatus ifAdminStatus; values: ifNumber"},
		{"if", opSet, "columns: ifAdminStatus"},
		{"STATUS", opGet, "columns: ifOperStatus ifAdminStatus"},
		{"descr", opGet, "values: sysDescr; columns: ifDescr"},
		{"linkUp", opGet, ""},
		{"nothing", opGet, ""},
		// By a path of names, or in a module.
		{"interfaces.", opGet, "in interfaces; below: ifNumber ifTable"},
		{"interfaces.iftable.ifentry.ifo", opGet, "in ifEntry; below: ifOperStatus"},
		{"mib-2.system.sysN", opGet, "in system; below: sysName"},
		{"system.interfaces.if", opGet, ""},
		{"SNMPv2-MIB::", opGet, "values: sysName sysDescr; branches: system"},
		{"snmpv2-mib::sysd", opGet, "values: sysDescr"},
		{"IF-MIB::sysDescr", opGet, ""},
		// An instance is of the device's, and no MIB names one.
		{"ifDescr.3", opGet, "in ifDescr"},
	} {
		if got := hintWords(tr.hintsFor(c.text, c.k)); got != c.want {
			t.Errorf("%q for operation %d: %q, want %q", c.text, c.k, got, c.want)
		}
	}
	if at, found := tr.hintsFor("ifop", opGet); at != nil || found[0].hints[0].from != 0 || found[0].hints[0].to != 4 {
		t.Errorf("what was typed of the name: %+v", found[0].hints[0])
	}
}

func TestTheDescriptionsAreReadForAWord(t *testing.T) {
	tr := hintTree()
	for text, want := range map[string]bool{"temperature": true, "ent": false, "1.3.6.1.4": false, "system.temp": false, "SNMPv2-MIB::entity": true} {
		if got := readsDescriptions(text, nil); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
	if readsDescriptions("status", []oidHints{{hints: make([]oidHint, 2), more: 10}}) {
		t.Error("read although the names were enough")
	}
	all := func() bool { return true }
	g, whole := describedAs(tr.hintNames(), "TEMPERATURE", opGet, all)
	if got := hintWords(nil, []oidHints{g}); !whole || got != "said: sysDescr" {
		t.Errorf("found %q", got)
	}
	if g, _ := describedAs(tr.hintNames(), "temperature", opSet, all); len(g.hints) != 0 {
		t.Errorf("a SET is proposed what is only read: %v", g.hints)
	}
	if _, whole := describedAs(tr.hintNames(), "temperature", opGet, func() bool { return false }); whole {
		t.Error("read to its end though nobody waits for it")
	}
}

func TestTheOIDTheCaretIsIn(t *testing.T) {
	for _, c := range []struct {
		text  string
		caret int
		want  oidTyped
	}{
		{"", 0, oidTyped{alone: true}},
		{"  ifd", 5, oidTyped{text: "ifd", from: 2, to: 5, alone: true}},
		{"1.3.6, ifd", 10, oidTyped{text: "ifd", from: 7, to: 10}},
		{"1.3.6, ifd", 2, oidTyped{text: "1.3.6", from: 0, to: 5}},
		{"é;sys b", 4, oidTyped{text: "sys", from: 2, to: 5}},
		{"a, ", 3, oidTyped{from: 3, to: 3}},
	} {
		if got := typedAt(c.text, c.caret); got != c.want {
			t.Errorf("%q at %d: %+v", c.text, c.caret, got)
		}
	}
}

func TestAnOIDIsCalledByItsObject(t *testing.T) {
	tr := hintTree()
	for oid, want := range map[string]string{
		"1.3.6.1.2.1.1.5.0": "sysName.0", ".1.3.6.1.2.1.1.5": "sysName", "1.3.6.1.2.1.2.2.1.2.10.0.0.1": "ifDescr.10.0.0.1",
		"1.3.6.1.2.1.2": "interfaces", "1.3.6.1.2.1.2.9": "", "1.3.6.1.4.1.9": "", "sysName": "", "1.3.6.1.2.1.1.5.0, 1.3": "", "": "",
	} {
		if got := tr.nameOfOID(oid); got != want {
			t.Errorf("%q is called %q, want %q", oid, got, want)
		}
	}
}

// A vendor's folder is a hundred thousand names, and each letter typed looks at them all: they
// are put in lower case once for a load, and what is not shown is counted and not kept.
func TestALargeLibraryIsLookedThroughAsOneTypes(t *testing.T) {
	roots := []*mib.Node{}
	for m := range 200 {
		root := &mib.Node{Name: fmt.Sprintf("vendor%d", m), Oid: fmt.Sprintf("1.%d", m), MibType: "Node"}
		for i := range 600 {
			root.Children = append(root.Children, &mib.Node{Name: fmt.Sprintf("vendor%dObject%dStatus", m, i), Oid: fmt.Sprintf("1.%d.%d", m, i), MibType: "Scalar", Access: "ReadOnly"})
		}
		roots = append(roots, root)
	}
	tr := &mibTree{}
	tr.init()
	tr.load(mib.MibLoadResponse{Tree: roots})
	tr.hintNames()
	look := func() {
		if _, found := tr.hintsFor("o", opGet); found[0].more+len(found[0].hints) != 120000 {
			t.Fatalf("%d found", found[0].more+len(found[0].hints))
		}
	}
	if n := testing.AllocsPerRun(3, look); n > 1000 {
		t.Errorf("%.0f allocations for a letter", n)
	}
	// A shared Mac under the race detector takes a seventh of it.
	momenttest.Within(t, time.Second, look)
}
