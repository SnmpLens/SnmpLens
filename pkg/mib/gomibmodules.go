package mib

// What else reads the loaded tree, from a gomib load: the fifth step of the
// migration. Each function answers as the Service method it is named after
// answers from gosmi, and gomibmodules_test.go compares the two live.

import (
	"strconv"
	"strings"

	gm "github.com/gosnmp/gomib/mib"
)

// gomibRowStatusColumn is Service.RowStatusColumn's answer from gomib: the
// column instance lies in, if its SYNTAX is RowStatus. An instance is strictly
// under its column; the column itself is not one.
func gomibRowStatusColumn(m *gm.Mib, instance string) (string, bool) {
	id, err := gm.ParseOID(strings.TrimPrefix(instance, "."))
	if err != nil {
		return "", false
	}
	n := m.LongestPrefixByOID(id)
	if n == nil || n.Kind() != gm.KindColumn || len(n.OID()) >= len(id) {
		return "", false
	}
	if o := n.Object(); o == nil || o.Type() == nil || o.Type().Name() != "RowStatus" {
		return "", false
	}
	return n.OID().String(), true
}

// gomibModuleRoot is Service.ModuleRoot's answer from gomib.
func gomibModuleRoot(m *gm.Mib, module string) string {
	mod := m.Module(module)
	if mod == nil {
		return ""
	}
	if oid := mod.OID(); len(oid) > 0 {
		return oid.String()
	}
	var oids []string
	defined := map[string]bool{}
	for _, n := range mod.Nodes() {
		oid := n.OID().String()
		if oid == "" || defined[oid] || isASN1Root(n) {
			continue
		}
		defined[oid] = true
		oids = append(oids, oid)
	}
	return subtreeRoot(oids, defined)
}

// gomibLoadedOf is which of modules a gomib load holds, for moduleGraph.
func gomibLoadedOf(m *gm.Mib) func(modules []string) map[string]bool {
	return func(modules []string) map[string]bool {
		loaded := make(map[string]bool, len(modules))
		for _, module := range modules {
			loaded[module] = m.Module(module) != nil
		}
		return loaded
	}
}

// asn1Roots are the arcs ASN.1 itself names. gomib files iso under SNMPv2-SMI
// and keeps ccitt and joint-iso-ccitt as unnamed arcs it resolves by name, but
// no module defines any of the three and none can be imported: the catalogue
// keeps them where gosmi kept them, under wellKnownModule, which
// Catalogue.index leaves out of what may be imported.
var asn1Roots = []struct {
	name string
	arc  uint32
}{{"ccitt", 0}, {"iso", 1}, {"joint-iso-ccitt", 2}}

// wellKnownModule is the pseudo-module gosmi files the ASN.1 roots under.
const wellKnownModule = "<well-known>"

func isASN1Root(n *gm.Node) bool {
	if len(n.OID()) != 1 {
		return false
	}
	for _, r := range asn1Roots {
		if r.name == n.Name() {
			return true
		}
	}
	return false
}

// asn1Types are ASN.1's own types, which gomib files under SNMPv2-SMI. They
// are keywords of the grammar, never imported, and gosmi's catalogue never
// offered them.
var asn1Types = map[string]bool{"INTEGER": true, "OCTET STRING": true, "OBJECT IDENTIFIER": true, "BITS": true}

// gomibSymbols is the symbol catalogue of a gomib load, as symbolsLocked
// builds it from gosmi's: every module, every node a module defines, every
// type.
//
// A *gm.Mib does not change once loaded, so the catalogue of one never goes
// stale and needs no invalidation — only building again for a new load.
func gomibSymbols(m *gm.Mib) Catalogue {
	cat := Catalogue{Modules: []string{wellKnownModule}, Symbols: []Symbol{}}
	for _, r := range asn1Roots {
		cat.Symbols = append(cat.Symbols, Symbol{
			Name: r.name, Module: wellKnownModule, Kind: "node", Oid: strconv.FormatUint(uint64(r.arc), 10),
		})
	}
	seen := map[string]bool{}
	for _, mod := range m.Modules() {
		name := mod.Name()
		if name == "" {
			continue
		}
		cat.Modules = append(cat.Modules, name)
		for _, n := range mod.Nodes() {
			key := name + "." + n.Name()
			if n.Name() == "" || seen[key] || isASN1Root(n) {
				continue
			}
			seen[key] = true
			cat.Symbols = append(cat.Symbols, Symbol{
				Name: n.Name(), Module: name, Kind: "node",
				Oid:         n.OID().String(),
				Description: firstLine(rawDescription(n)),
			})
		}
		for _, t := range mod.Types() {
			key := name + "." + t.Name()
			if t.Name() == "" || seen[key] || asn1Types[t.Name()] {
				continue
			}
			seen[key] = true
			cat.Symbols = append(cat.Symbols, Symbol{
				Name: t.Name(), Module: name, Kind: "type",
				Description: firstLine(t.Description()),
			})
		}
	}
	sortCatalogue(&cat)
	return cat
}

// gomibModuleQuality is moduleQuality's answer from gomib.
//
// An object whose type nothing defines is in the module with no type, as it
// was from gosmi. A definition whose parent nothing defines is not in the
// module at all: gomib leaves it out and says so in an oid-orphan diagnostic,
// whose message names it first (orphanName). gosmi kept it with an empty OID
// outside the module's nodes, where moduleQuality never looked, so the load
// succeeded and the object was gone without a word; this reports it.
func gomibModuleQuality(m *gm.Mib, module string) []Diagnostic {
	mod := m.Module(module)
	if mod == nil {
		return nil
	}
	var untyped, unplaced []string
	for _, o := range mod.Objects() {
		if (o.Kind() == gm.KindScalar || o.Kind() == gm.KindColumn) && o.Type() == nil {
			untyped = append(untyped, o.Name())
		}
	}
	seen := map[string]bool{}
	for _, d := range m.Diagnostics() {
		if d.Module != module || d.Code != gomibOidOrphan {
			continue
		}
		if name := orphanName(d); !seen[name] {
			seen[name] = true
			unplaced = append(unplaced, name)
		}
	}
	return qualityDiagnostics(untyped, unplaced)
}

// gomibOidOrphan is the code of gomib's diagnostic for a definition whose
// parent nothing defines.
const gomibOidOrphan = "oid-orphan"

// orphanName is the definition an oid-orphan diagnostic is about: the first
// quoted name in its message ("unresolved model.OID: %q references unknown
// parent %q", gomib v0.13.3-0.20261119144159-7184e8af4c20), or its line when
// the message no longer reads so. TestGomibModuleQualityAgainstGosmi pins the
// form.
func orphanName(d gm.Diagnostic) string {
	if i := strings.IndexByte(d.Message, '"'); i >= 0 {
		if q, err := strconv.QuotedPrefix(d.Message[i:]); err == nil {
			if name, err := strconv.Unquote(q); err == nil && name != "" {
				return name
			}
		}
	}
	return "line " + strconv.Itoa(d.Line)
}
