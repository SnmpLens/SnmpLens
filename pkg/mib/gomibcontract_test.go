package mib

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gosnmp/gomib"
	gm "github.com/gosnmp/gomib/mib"
)

// What pkg/mib assumes about gomib, asserted against gomib itself.

// importProbe is one name imported from one module.
type importProbe struct{ module, name string }

// probeModules writes, into dir, one module per probe importing the name from
// its module and using it — as the SYNTAX of an object for a type, as the
// parent of a node otherwise — and says which object each one defines. A
// module imports for itself alone, so nothing one probe brings in reaches
// another, and all of them load at once.
func probeModules(t *testing.T, dir string, probes []importProbe) (modules, objects []string) {
	t.Helper()
	for i, p := range probes {
		module := fmt.Sprintf("CONTRACT-USER-%d-MIB", i)
		obj := fmt.Sprintf("contractObj%d", i)
		text := module + " DEFINITIONS ::= BEGIN\nIMPORTS OBJECT-TYPE, enterprises FROM SNMPv2-SMI\n    " +
			p.name + " FROM " + p.module + ";\n"
		if isTypeName(p.name) {
			// An OID of its own: one OID is one node, whichever module
			// defines it, and the others would not be found.
			text += obj + " OBJECT-TYPE\n    SYNTAX " + p.name +
				"\n    MAX-ACCESS read-only\n    STATUS current\n    DESCRIPTION \"x\"\n    ::= { enterprises " +
				fmt.Sprint(99100+i) + " }\nEND\n"
		} else {
			text += obj + " OBJECT IDENTIFIER ::= { " + p.name + " 99 }\nEND\n"
		}
		if err := os.WriteFile(filepath.Join(dir, module), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		modules = append(modules, module)
		objects = append(objects, obj)
	}
	return modules, objects
}

func isTypeName(name string) bool { return name[0] >= 'A' && name[0] <= 'Z' }

// resolved reports whether the probe object obj, in module, resolved: a type
// for a type, an OID under the name for a node.
func resolved(m *gm.Mib, module, obj string, typed bool) bool {
	mod := m.Module(module)
	if mod == nil {
		return false
	}
	for _, n := range mod.Nodes() {
		if n.Name() != obj {
			continue
		}
		if typed {
			return n.Object() != nil && n.Object().Type() != nil
		}
		return len(n.OID()) > 2
	}
	return false
}

// implicit.go forwards RFC1213-MIB's names to their successors through a module
// of SnmpLens's own, which relies on gomib resolving an import through the
// imports of the module named. Every forwarded name must resolve through it
// and every lost one must not, or the editor's warning about it is false; a
// name forwarded nowhere must not either, or the test cannot tell a listed
// name from any other. And without the forwarding the nodes must not resolve:
// the day gomib rewrites RFC1213-MIB's imports itself, the forwarding can go.
func TestGomibResolvesExactlyTheImportsSnmpLensForwards(t *testing.T) {
	dir, _ := corpusCopy(t)
	// The bundled MIBs carry RFC1213-MIB, and a file declaring it is served
	// instead of the forwarding: the forwarding is for a library without one.
	if err := os.Remove(filepath.Join(dir, "RFC1213-MIB")); err != nil {
		t.Fatal(err)
	}

	var probes []importProbe
	for module, names := range successors {
		for name := range names {
			probes = append(probes, importProbe{module, name})
		}
	}
	sort.Slice(probes, func(i, j int) bool { return probes[i].module+probes[i].name < probes[j].module+probes[j].name })
	// ipRouteDest among them: gosmi rewrote it to IP-MIB, which does not
	// define it, so it needs the real module as the others do.
	controls := []importProbe{{"RFC1213-MIB", "ifInOctets"}, {"RFC1213-MIB", "ipInReceives"}, {"RFC1213-MIB", "ipRouteDest"}}
	all := append(append([]importProbe{}, probes...), controls...)
	modules, objects := probeModules(t, dir, all)

	m, err := gomibLoad(context.Background(), newLibrarySource(newLibrary(dir, nil)), modules)
	if m == nil {
		t.Fatal(err)
	}
	for i, p := range all {
		got := resolved(m, modules[i], objects[i], isTypeName(p.name))
		_, forwarded := successors[p.module][p.name]
		switch {
		case forwarded && !got:
			t.Errorf("%s FROM %s is forwarded and does not resolve", p.name, p.module)
		case !forwarded && got:
			t.Errorf("%s FROM %s is not forwarded and resolves: list it in successors", p.name, p.module)
		}
	}

	src, err := gomib.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := gomibLoad(context.Background(), src, modules)
	if plain == nil {
		t.Fatal("gomib did not load the probes without the forwarding")
	}
	// mib-2 and transmission resolve anyway: gomib takes them as global roots
	// of the OID tree, imported or not. The others are what the forwarding is
	// for.
	var bare, needed []string
	for i, p := range probes {
		if _, forwarded := successors[p.module][p.name]; !forwarded || isTypeName(p.name) {
			continue
		}
		if resolved(plain, modules[i], objects[i], false) {
			bare = append(bare, p.name)
		} else {
			needed = append(needed, p.name)
		}
	}
	t.Logf("resolved without the forwarding: %s", strings.Join(bare, ", "))
	if len(needed) == 0 {
		t.Error("without the forwarding module gomib resolves every node SnmpLens forwards FROM RFC1213-MIB: " +
			"re-read gomib, the forwarding may go")
	}
}

// A file declaring RFC1213-MIB is RFC1213-MIB: the forwarding is served only
// when no file is, so a vendor folder holding the real module gets all of it.
func TestARealRFC1213MIBReplacesTheForwarding(t *testing.T) {
	dir, _ := corpusCopy(t)
	real := `RFC1213-MIB DEFINITIONS ::= BEGIN
IMPORTS mib-2 FROM RFC1155-SMI OBJECT-TYPE FROM RFC-1212;
ip OBJECT IDENTIFIER ::= { mib-2 4 }
ipRouteTable OBJECT IDENTIFIER ::= { ip 21 }
ipRouteEntry OBJECT IDENTIFIER ::= { ipRouteTable 1 }
ipRouteDest OBJECT-TYPE
    SYNTAX  IpAddress
    ACCESS  read-write
    STATUS  mandatory
    ::= { ipRouteEntry 1 }
END
`
	if err := os.WriteFile(filepath.Join(dir, "RFC1213-MIB"), []byte(real), 0o600); err != nil {
		t.Fatal(err)
	}
	modules, objects := probeModules(t, dir, []importProbe{{"RFC1213-MIB", "ipRouteDest"}})
	m, err := gomibLoad(context.Background(), newLibrarySource(newLibrary(dir, nil)), modules)
	if m == nil {
		t.Fatal(err)
	}
	if !resolved(m, modules[0], objects[0], false) {
		t.Error("ipRouteDest does not resolve from a real RFC1213-MIB")
	}
	if mod := m.Module("RFC1213-MIB"); mod == nil || isSuccessorModule(mod.SourcePath()) {
		t.Error("the forwarding was served beside a file declaring RFC1213-MIB")
	}
}

// newWorld panics rather than hand out a world with no Mib, because gomib
// loading its own embedded base modules is something no file can break. This
// holds it to that.
func TestTheEmptyWorldHoldsTheBaseModules(t *testing.T) {
	w := newWorld(nil, nil)
	for _, base := range []string{"SNMPv2-SMI", "SNMPv2-TC", "SNMPv2-CONF", "RFC1155-SMI", "RFC-1212", "RFC-1215"} {
		if w.mib.Module(base) == nil {
			t.Errorf("%s is not built in", base)
		}
	}
	if got := len(w.tree()); got != 0 {
		t.Errorf("a world nobody asked anything of has a tree of %d roots", got)
	}
}

// The index never serves a source's copy of a module gomib carries
// (gomibBaseModules, index.go), and needs the list gomib keeps internal: the
// modules an empty load holds are exactly those, every one marked as base.
func TestTheIndexKnowsGomibsBaseModules(t *testing.T) {
	w := newWorld(nil, nil)
	held := map[string]bool{}
	for _, m := range w.mib.Modules() {
		held[m.Name()] = true
		if !m.IsBase() {
			t.Errorf("an empty load holds %s, which is not a base module", m.Name())
		}
		if !gomibBaseModules[m.Name()] {
			t.Errorf("gomib carries %s, which gomibBaseModules does not list", m.Name())
		}
	}
	for name := range gomibBaseModules {
		if !held[name] {
			t.Errorf("gomibBaseModules lists %s, which gomib does not carry", name)
		}
	}
}
