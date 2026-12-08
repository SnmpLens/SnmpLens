package mib

import (
	"sort"
	"strings"
)

// Imports SnmpLens satisfies without the module they name.
//
// RFC 1213 defined MIB-II, and the modules that replaced it — SNMPv2-MIB,
// IF-MIB, IP-MIB, TCP-MIB, SNMPv2-TC — define its objects again at the same
// OIDs. Vendor SMIv1 MIBs still import them FROM RFC1213-MIB, and SnmpLens
// does not ship that module: `DisplayString FROM RFC1213-MIB` has always been
// read as SNMPv2-TC's DisplayString, `ifIndex FROM RFC1213-MIB` as IF-MIB's.
// gosmi did it by rewriting the import (smi/internal/import.go,
// importConversions, gosmi v0.4.4); gomib does not, and without it a vendor
// MIB's objects under `system` or `interfaces` had no OID and its INDEX no
// object.
//
// So when no file declares RFC1213-MIB, the library serves one of SnmpLens's
// own (successorModule) that defines nothing and IMPORTS each of these names
// from its successor, and gomib resolves an import of it through that import
// (it follows an import re-exported by the module named). Only these names:
// `ifInOctets FROM RFC1213-MIB` is not one of them and still needs the real
// RFC1213-MIB, so a module that is merely "one of the SMIv1 ones" is not
// enough. gomibcontract_test.go holds the list to what gomib resolves.
//
// The other SMIv1 modules gosmi rewrote from — RFC1155-SMI, RFC1065-SMI,
// RFC-1212, RFC-1215 — are built into gomib, and loaded with every load.
var successors = map[string]map[string]string{
	"RFC1213-MIB": {
		"mib-2": "SNMPv2-SMI", "transmission": "SNMPv2-SMI",
		"DisplayString": "SNMPv2-TC", "PhysAddress": "SNMPv2-TC",
		"snmp": "SNMPv2-MIB", "system": "SNMPv2-MIB", "sysContact": "SNMPv2-MIB", "sysDescr": "SNMPv2-MIB",
		"sysLocation": "SNMPv2-MIB", "sysName": "SNMPv2-MIB", "sysObjectID": "SNMPv2-MIB", "sysUpTime": "SNMPv2-MIB",
		"interfaces": "IF-MIB", "ifAdminStatus": "IF-MIB", "ifDescr": "IF-MIB", "ifEntry": "IF-MIB",
		"ifInErrors": "IF-MIB", "ifIndex": "IF-MIB", "ifOperStatus": "IF-MIB", "ifOutDiscards": "IF-MIB",
		"ifOutErrors": "IF-MIB", "ifPhysAddress": "IF-MIB",
		"ip": "IP-MIB", "ipAdEntAddr": "IP-MIB", "ipAddrEntry": "IP-MIB", "ipNetToMediaIfIndex": "IP-MIB",
		"ipNetToMediaNetAddress": "IP-MIB", "ipNetToMediaPhysAddress": "IP-MIB",
		"tcpConnLocalAddress": "TCP-MIB", "tcpConnLocalPort": "TCP-MIB", "tcpConnRemAddress": "TCP-MIB",
		"tcpConnRemPort": "TCP-MIB",
	},
}

// lostImports are names SnmpLens has always read from a successor that does
// not define them. `ipRouteDest FROM RFC1213-MIB` went to IP-MIB, which has no
// route table: RFC 1213 is the only module that ever defined one. The import
// resolves to nothing whichever MIBs are loaded, short of RFC1213-MIB itself,
// so the editor says that rather than asking for a file that would change
// nothing (checkLostImports).
var lostImports = map[string]map[string]bool{
	"RFC1213-MIB": set("ipRouteDest"),
}

// successorPath is the path gomib is given for a module of SnmpLens's own, so
// that nothing takes it for a file.
const successorPath = "snmplens:"

// successorModule is the module SnmpLens serves under name when no file
// declares it, or "" for a name it serves nothing under.
func successorModule(name string) string {
	names := successors[name]
	if len(names) == 0 {
		return ""
	}
	byModule := map[string][]string{}
	for symbol, module := range names {
		byModule[module] = append(byModule[module], symbol)
	}
	modules := make([]string, 0, len(byModule))
	for module := range byModule {
		modules = append(modules, module)
	}
	sort.Strings(modules)
	var b strings.Builder
	b.WriteString(name + " DEFINITIONS ::= BEGIN\nIMPORTS")
	for i, module := range modules {
		symbols := byModule[module]
		sort.Strings(symbols)
		if i > 0 {
			b.WriteString("\n       ")
		}
		b.WriteString(" " + strings.Join(symbols, ", ") + " FROM " + module)
	}
	b.WriteString(";\nEND\n")
	return b.String()
}

// isSuccessorModule reports whether a loaded module is one of SnmpLens's own.
// It defines nothing, and no catalogue offers it: the editor still asks for
// RFC1213-MIB itself when a name it does not forward is imported from it.
func isSuccessorModule(sourcePath string) bool { return strings.HasPrefix(sourcePath, successorPath) }

func set(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// notConverted is what an import from module still needs module itself for.
// ok is false when SnmpLens reads nothing of it from elsewhere, which makes
// every name count.
func notConverted(module string, names []string) (needed []string, ok bool) {
	forwarded, ok := successors[module]
	if !ok {
		return names, false
	}
	for _, n := range names {
		if _, f := forwarded[n]; !f && !lostImports[module][n] {
			needed = append(needed, n)
		}
	}
	return needed, true
}
