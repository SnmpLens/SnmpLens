package mib

import "testing"

// An OID under enterprises that no loaded MIB names is shown as "enterprises"
// and nothing more; IANA's registry says whose it is (pkg/enterprise). Where a
// loaded MIB names the OID's place, the MIB says more than the registry and the
// vendor is not repeated.
func TestTheVendorNamesWhatNoLoadedMibDoes(t *testing.T) {
	s, dir := vendorDir(t, map[string]string{
		// A module under Juniper's number, standing for a vendor MIB loaded.
		"EXAMPLE-JUNIPER-MIB.mib": longOidModule("EXAMPLE-JUNIPER-MIB", "exampleJuniper",
			"{ enterprises 2636 99 }", "exampleJuniperValue"),
	})
	loadAll(t, s, dir)

	for _, c := range []struct {
		oid, name, vendor string
	}{
		// Cisco's subtree: no loaded MIB names any of it.
		{"1.3.6.1.4.1.9.9.109.1.1.1.1.8.1", "enterprises", "ciscoSystems"},
		{".1.3.6.1.4.1.9.1.2068", "enterprises", "ciscoSystems"},
		// Juniper's: the module names one branch of it, and not another.
		{"1.3.6.1.4.1.2636.99.1.0", "exampleJuniperValue", ""},
		{"1.3.6.1.4.1.2636.3.1.2.0", "enterprises", "Juniper Networks, Inc."},
		// enterprises itself, a number nobody holds, and outside enterprises.
		{"1.3.6.1.4.1", "enterprises", ""},
		{"1.3.6.1.4.1.0.1", "enterprises", ""},
		{"1.3.6.1.2.1.1.1.0", "sysDescr", ""},
	} {
		info := s.ResolveOid(c.oid)
		if info.Name != c.name || info.Vendor != c.vendor {
			t.Errorf("ResolveOid(%s) = %q, vendor %q; want %q, vendor %q", c.oid, info.Name, info.Vendor, c.name, c.vendor)
		}
		details := s.Translate(c.oid)
		if details.Vendor != c.vendor {
			t.Errorf("Translate(%s) vendor %q, want %q", c.oid, details.Vendor, c.vendor)
		}
	}
}
