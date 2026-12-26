package mib

import "SnmpLens/pkg/logs"

// Reloaded reports what a rebuild produced.
type Reloaded struct {
	Tree        []*Node         `json:"tree"`
	Diagnostics []MibLoadResult `json:"diagnostics"`
	// Health is the answer to the only question that matters after editing a
	// MIB the rest of the app depends on: does the tree still resolve.
	Health Health `json:"health"`
}

// Health is a smoke test of the rebuilt tree.
type Health struct {
	Ok bool `json:"ok"`
	// Failures name the probes that did not resolve, in a form a person can
	// act on.
	Failures []string `json:"failures"`
	// Modules is how many are loaded, so "0" is visible rather than implied.
	Modules int `json:"modules"`
}

// healthProbes are OIDs that must resolve in any working installation. They
// come from the core modules every other MIB imports from, so if these fail
// the tree is broken regardless of which file was edited.
var healthProbes = []struct{ oid, want string }{
	{"1.3.6.1.2.1.1.1", "sysDescr"},
	{"1.3.6.1.2.1.1.3", "sysUpTime"},
	{"1.3.6.1.2.1.2.2.1.10", "ifInOctets"},
}

// Rebuild loads the given files again, into a new world, and swaps it in.
//
// gosmi had no unload, so this used to tear its world down and build it back
// up, holding the package lock from the teardown to the health probe: released
// any earlier, readers were let into a world holding only the core modules —
// measured, 12 reads of sysDescr came back with a DIFFERENT NAME during three
// rebuilds — and two rebuilds interleaved, each destroying what the other had
// loaded, so the probe reported a failure that was not real and the editor
// routed it to every sink as a "major" event. A gomib world is built beside
// the one in use and replaces it whole, so a reader sees the old MIBs or the
// new ones and never a world being built; loads are serialised, so two
// rebuilds still cannot interleave.
func (s *Service) Rebuild(fileNames []string) Reloaded {
	loadMu.Lock()
	defer loadMu.Unlock()

	w, results := s.loadFiles(fileNames)
	// The core modules are named first when they do not load: everything else
	// imports from them, and a broken one shows up as itself rather than as a
	// hundred confusing failures in unrelated files.
	var diagnostics []MibLoadResult
	for _, core := range []string{"SNMPv2-SMI", "SNMPv2-TC"} {
		if w.mib.Module(core) == nil {
			diagnostics = append(diagnostics, MibLoadResult{
				FileName: core, Success: false,
				Error: "core module failed to load: " + core + " is not in the loaded MIBs",
			})
			logs.Warnf("mib: core module %s failed to reload", core)
		}
	}
	current.Store(w)

	return Reloaded{
		Tree:        w.tree(),
		Diagnostics: append(diagnostics, results...),
		Health:      w.health(),
	}
}

// checkHealth resolves a few OIDs that must work, in the loaded MIBs.
func checkHealth() Health { return loaded().health() }

// health resolves a few OIDs that must work, in w.
func (w *world) health() Health {
	h := Health{Ok: true, Failures: []string{}, Modules: len(w.mib.Modules())}
	for _, probe := range healthProbes {
		n := w.mib.Node(probe.want)
		got := ""
		if n != nil {
			got = n.OID().String()
		}
		switch {
		case n == nil:
			h.Ok = false
			h.Failures = append(h.Failures, probe.want+" ("+probe.oid+") no longer resolves")

		case got != probe.oid:
			// The OID, which the probe has always carried and once never
			// compared: gutting SNMPv2-SMI left every dependent module loaded
			// with its objects present BY NAME and an empty OID, the tree with
			// 0 roots, and this reported ok over a destroyed tree.
			h.Ok = false
			if got == "" {
				got = "nothing"
			}
			h.Failures = append(h.Failures,
				probe.want+" resolves to "+got+" instead of "+probe.oid+
					" — a module it depends on is missing or empty")
		}
	}
	return h
}
