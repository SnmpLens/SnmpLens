package mib

import (
	"slices"
	"testing"
)

func TestAnObjectIsDescribedByName(t *testing.T) {
	s := loadedService(t)
	for query, want := range map[string]struct{ oid, name, instance string }{
		"ifOperStatus":            {"1.3.6.1.2.1.2.2.1.8", "ifOperStatus", ""},
		"IF-MIB::ifOperStatus.3":  {"1.3.6.1.2.1.2.2.1.8", "ifOperStatus", "3"},
		".1.3.6.1.2.1.2.2.1.8.12": {"1.3.6.1.2.1.2.2.1.8", "ifOperStatus", "12"},
		" ifTable ":               {"1.3.6.1.2.1.2.2", "ifTable", ""},
	} {
		got, err := s.Describe(query)
		if err != nil {
			t.Errorf("%q: %v", query, err)
			continue
		}
		if got.Oid != want.oid || got.Name != want.name || got.Instance != want.instance || got.Module != "IF-MIB" {
			t.Errorf("%q is %+v", query, got)
		}
	}
	st, _ := s.Describe("ifOperStatus")
	if st.Kind != "Column" || st.Access != "ReadOnly" || st.EnumValues["up"] != 1 || st.Description == "" {
		t.Errorf("ifOperStatus is described as %+v", st)
	}
	if table, _ := s.Describe("ifTable"); !slices.Equal(table.Children, []string{"ifEntry"}) {
		t.Errorf("below ifTable: %v", table.Children)
	}
	for _, bad := range []string{"", "noSuchName", "NO-MIB::ifDescr", "ifDescr.x"} {
		if got, err := s.Describe(bad); err == nil {
			t.Errorf("%q was described as %+v", bad, got)
		}
	}
	// Whose an OID is, when no MIB says.
	if got, err := s.Describe("1.3.6.1.4.1.9.1.1"); err != nil || got.Vendor == "" {
		t.Errorf("a Cisco OID: %+v, %v", got, err)
	}
}

func TestObjectsAreFoundByNameThenDescription(t *testing.T) {
	s := loadedService(t)
	found, total := s.SearchObjects("ifOperStatus", 5)
	if total == 0 || found[0].Name != "ifOperStatus" {
		t.Fatalf("%d found, first %+v", total, found)
	}
	// Words in any order and apart, and found by what the description says.
	found, total = s.SearchObjects("octets received interface", 50)
	if total == 0 || !slices.ContainsFunc(found, func(o ObjectInfo) bool { return o.Name == "ifInOctets" }) {
		t.Errorf("ifInOctets is not among the %d found by its description", total)
	}
	if found, total := s.SearchObjects("if", 3); len(found) != 3 || total <= 3 {
		t.Errorf("a limit of 3 gave %d of %d", len(found), total)
	}
	if _, total := s.SearchObjects("  ", 3); total != 0 {
		t.Errorf("no word at all found %d", total)
	}
}
