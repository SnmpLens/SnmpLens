package mib

import (
	"fmt"
	"math/rand/v2"
	"sort"
	"strings"
	"testing"

	"github.com/gosnmp/gomib"
)

// differences collects what two engines answered differently, by kind: the
// accepted ones are counted and logged, any other fails the test.
type differences struct {
	t        *testing.T
	accepted map[string][]string
}

func (d *differences) add(accepted bool, kind, format string, args ...any) {
	d.t.Helper()
	line := fmt.Sprintf(format, args...)
	if !accepted {
		d.t.Errorf("%s: %s", kind, line)
		return
	}
	d.accepted[kind] = append(d.accepted[kind], line)
}

func (d *differences) log() {
	var kinds []string
	for k := range d.accepted {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		lines := d.accepted[k]
		sort.Strings(lines)
		d.t.Logf("accepted, %s: %d", k, len(lines))
		for i, line := range lines {
			if i == 4 {
				d.t.Logf("   ...")
				break
			}
			d.t.Logf("   %s", line)
		}
	}
}

// smiChoices are the CHOICEs SNMPv2-SMI defines, which gosmi gives no type and
// leaves out of its catalogue.
var smiChoices = map[string]bool{"ObjectSyntax": true, "SimpleSyntax": true, "ApplicationSyntax": true}

// The migration's measure for what reads the loaded tree: ModuleRoot,
// moduleQuality, RowStatusColumn, ModuleGraph's loaded flags and the symbol
// catalogue, from gosmi live against their gomib counterparts, on the bundled
// MIBs and the constructs and SMIv1 modules. Every difference is one of the
// accepted kinds, each a correction or what gomib's built-in modules add:
//
//   - the SMIv1 modules gomib carries (RFC1155-SMI, RFC1065-SMI, RFC-1212,
//     RFC-1215) are loaded with no file, and in the catalogue with their
//     definitions. gosmi resolved their imports without them (implicit.go);
//   - SNMPv2-SMI's CHOICEs are in the catalogue, and its base types have
//     descriptions;
//   - gosmi's invented node for an SMIv1 trap's enterprise, `example#`, is not;
//   - `<well-known>` is a module no file declares, so it has no root to show.
func TestGomibModulesAgainstGosmi(t *testing.T) {
	s, dir := vendorDir(t, map[string]string{
		"EXAMPLE-CONSTRUCTS-MIB": constructsMib,
		"example-v1.mib":         v1Module,
	})
	names, err := ListMibFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := s.LoadSpecific(names)
	if err != nil {
		t.Fatal(err)
	}
	src, err := gomib.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := gomibLoadAll(t, src)
	diffs := &differences{t: t, accepted: map[string][]string{}}
	builtIn := func(module string) bool {
		mod := m.Module(module)
		return mod != nil && mod.IsBase()
	}

	cat := Symbols()
	for _, module := range cat.Modules {
		if a, b := s.ModuleRoot(module), gomibModuleRoot(m, module); a != b {
			diffs.add(module == wellKnownModule, "ModuleRoot", "%s: gosmi %q, gomib %q", module, a, b)
		}
		gosmiMu.Lock()
		a := moduleQuality(module)
		gosmiMu.Unlock()
		if b := gomibModuleQuality(m, module); fmt.Sprint(a) != fmt.Sprint(b) {
			diffs.add(false, "moduleQuality", "%s: gosmi %v, gomib %v", module, a, b)
		}
	}

	var columns []string
	var walk func([]*Node)
	walk = func(ns []*Node) {
		for _, n := range ns {
			if n.MibType == "Column" {
				columns = append(columns, n.Oid)
			}
			walk(n.Children)
		}
	}
	walk(tree)
	rowStatus := 0
	for _, col := range columns {
		for _, oid := range []string{col, col + ".1", "." + col + ".5.6"} {
			ac, aok := s.RowStatusColumn(oid)
			bc, bok := gomibRowStatusColumn(m, oid)
			if aok {
				rowStatus++
			}
			if strings.TrimPrefix(ac, ".") != strings.TrimPrefix(bc, ".") || aok != bok {
				diffs.add(false, "RowStatusColumn", "%s: gosmi %q %v, gomib %q %v", oid, ac, aok, bc, bok)
			}
		}
	}
	if rowStatus == 0 {
		t.Error("no column was a RowStatus: the comparison compared nothing")
	}
	t.Logf("%d columns, %d instances of a RowStatus", len(columns), rowStatus)

	graphGosmi, err := s.ModuleGraph()
	if err != nil {
		t.Fatal(err)
	}
	graphGomib, err := s.moduleGraph(gomibLoadedOf(m))
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range graphGosmi {
		if b := graphGomib[i]; a.Module != b.Module || a.Loaded != b.Loaded {
			diffs.add(a.Module == b.Module && !a.Present && builtIn(a.Module) && b.Loaded,
				"ModuleGraph loaded", "%s: gosmi %v, gomib %v", a.Module, a.Loaded, b.Loaded)
		}
	}

	other := gomibSymbols(m)
	inModules := func(c Catalogue) map[string]bool {
		out := map[string]bool{}
		for _, mod := range c.Modules {
			out[mod] = true
		}
		return out
	}
	am, bm := inModules(cat), inModules(other)
	for mod := range am {
		if !bm[mod] {
			diffs.add(false, "catalogue module", "%s: gosmi only", mod)
		}
	}
	for mod := range bm {
		if !am[mod] {
			diffs.add(builtIn(mod), "catalogue module", "%s: gomib only", mod)
		}
	}
	bySymbol := func(c Catalogue) map[string]Symbol {
		out := map[string]Symbol{}
		for _, sym := range c.Symbols {
			out[sym.Module+"."+sym.Name+" "+sym.Kind] = sym
		}
		return out
	}
	as, bs := bySymbol(cat), bySymbol(other)
	for k, a := range as {
		b, ok := bs[k]
		switch {
		case !ok:
			diffs.add(strings.HasSuffix(a.Name, "#"), "catalogue symbol, gosmi only", "%s %s", k, a.Oid)
		case a.Oid != b.Oid:
			diffs.add(false, "catalogue OID", "%s: gosmi %s, gomib %s", k, a.Oid, b.Oid)
		case a.Description != b.Description:
			diffs.add(a.Description == "" && builtIn(a.Module), "catalogue description",
				"%s: gosmi %q, gomib %q", k, a.Description, b.Description)
		}
	}
	for k, b := range bs {
		if _, ok := as[k]; !ok {
			diffs.add(builtIn(b.Module) && (b.Module != "SNMPv2-SMI" || smiChoices[b.Name]),
				"catalogue symbol, gomib only", "%s %s", k, b.Oid)
		}
	}
	t.Logf("catalogue: gosmi %d modules %d symbols, gomib %d modules %d symbols",
		len(cat.Modules), len(cat.Symbols), len(other.Modules), len(other.Symbols))
	diffs.log()
}

// brokenQualityMib has an object whose type nothing defines and one whose
// parent nothing defines, under it a second one, and an object that is fine.
const brokenQualityMib = `BROKEN-Q-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;

qRoot OBJECT IDENTIFIER ::= { enterprises 99960 }

qUntyped OBJECT-TYPE
    SYNTAX      NoSuchType
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A type nobody defines."
    ::= { qRoot 1 }

qUnplaced OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Under a parent nobody defines."
    ::= { noSuchParent 1 }

qFine OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Fine."
    ::= { qRoot 2 }
END
`

// What resolved to nothing is reported by both engines, and gomib reports what
// gosmi lost. gosmi keeps the object under an unknown parent with an empty OID
// and leaves it out of the module's nodes, so moduleQuality never saw it: the
// load succeeded and the object was gone without a word. gomib leaves it out
// too and says so in a diagnostic whose message names it (orphanName) — a
// wording gomib could change, which this fails on before the warning starts
// naming a line instead.
func TestGomibModuleQualityAgainstGosmi(t *testing.T) {
	s, dir := vendorDir(t, map[string]string{"BROKEN-Q-MIB": brokenQualityMib})
	if _, err := s.LoadSpecific([]string{"BROKEN-Q-MIB"}); err != nil {
		t.Fatal(err)
	}
	gosmiMu.Lock()
	fromGosmi := moduleQuality("BROKEN-Q-MIB")
	gosmiMu.Unlock()
	if len(fromGosmi) != 1 || fromGosmi[0].Code != CodeNoType {
		t.Fatalf("gosmi reports %v, want the missing type alone", fromGosmi)
	}

	src, err := gomib.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := gomibModuleQuality(gomibLoadAll(t, src), "BROKEN-Q-MIB")
	want := append(fromGosmi, qualityDiagnostics(nil, []string{"qUnplaced"})...)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("gomib reports\n  %v\nwant\n  %v", got, want)
	}
}

// A name several SMIs define is offered from the one that replaced the others,
// whatever order the catalogue lists them in; an ASN.1 root and an ASN.1 type
// are never offered at all.
func TestTheCatalogueOffersTheSMIThatReplacedTheOthers(t *testing.T) {
	cat := gomibSymbols(bundledGomibMib(t))
	want := map[string]string{
		"enterprises": "SNMPv2-SMI", "IpAddress": "SNMPv2-SMI", "TimeTicks": "SNMPv2-SMI",
		"Counter": "RFC1155-SMI", "NetworkAddress": "RFC1155-SMI",
		"iso": "", "ccitt": "", "joint-iso-ccitt": "", "INTEGER": "", "OCTET STRING": "",
	}
	for range 20 {
		for name, module := range want {
			if got := cat.index()[name]; got != module {
				t.Fatalf("%s is offered from %q, want %q", name, got, module)
			}
		}
		rand.Shuffle(len(cat.Symbols), func(i, j int) { cat.Symbols[i], cat.Symbols[j] = cat.Symbols[j], cat.Symbols[i] })
	}
	for _, root := range []string{"iso", "ccitt", "joint-iso-ccitt"} {
		if !cat.defined()[root] {
			t.Errorf("%s is not a name the catalogue knows", root)
		}
	}
}

// A module under { iso 3 6 1 … } that imports nothing for it is missing no
// import: gomib files iso under SNMPv2-SMI, and taken from there the editor
// asked for `iso FROM SNMPv2-SMI`.
func TestIsoNeedsNoImportFromTheGomibCatalogue(t *testing.T) {
	const module = `ISO-ROOTED-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI;
isoRooted OBJECT IDENTIFIER ::= { iso 3 6 1 4 1 99961 }
isoValue OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A value."
    ::= { isoRooted 1 }
END
`
	if missing := CheckImports(module, gomibSymbols(bundledGomibMib(t))); len(missing) != 0 {
		t.Errorf("missing imports reported: %+v", missing)
	}
}
