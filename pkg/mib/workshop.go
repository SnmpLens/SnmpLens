package mib

import "strings"

// What the MIB Workshop asks of the library before it looks an OID up in the
// index (pkg/mibindex) and fetches a module: how deep the loaded MIBs name the
// OID already, and which modules need no fetching because the library or the
// engine has them.

// NamedAt is what the loaded MIBs name an OID after — the node at it, or the
// closest one above it that has a name, as Translate answers — and that
// node's OID. Both are "" when nothing names it.
func (s *Service) NamedAt(oid string) (name, at string) {
	n, _, err := gomibLookup(loaded().mib, strings.TrimPrefix(oid, "."))
	if err != nil || n == nil {
		return "", ""
	}
	return n.Name(), n.OID().String()
}

// LibraryModules is every module a file of the library declares, the MIB
// folder's and the added folders', switched on or not: a module the library
// holds is switched on, never fetched again.
func (s *Service) LibraryModules() map[string]bool {
	lib := s.library()
	out := map[string]bool{}
	for _, name := range lib.order {
		if module := declaredModuleName(lib.files[name]); module != "" {
			out[module] = true
		}
	}
	return out
}

// EngineCarries says whether a load has a module with no file declaring it:
// gomib's base modules, and RFC1213-MIB, which SnmpLens forwards to its
// successors (successorModule) when no file declares it. A source's copy of
// one is never fetched: the engine's own is what every other module was read
// against when the index was built.
func EngineCarries(module string) bool {
	return gomibBaseModules[module] || successorModule(module) != ""
}
