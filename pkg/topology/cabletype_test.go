package topology

import (
	"testing"

	"SnmpLens/pkg/layers"
)

// A type is written as everybody writes it, however somebody typed it, and one of their own
// is left as it is.
func TestCableTypes(t *testing.T) {
	for written, want := range map[string][2]string{
		"cat6a": {"Cat 6A", TwistedPair}, "CAT-5E": {"Cat 5e", TwistedPair}, "Category 7": {"Cat 7", TwistedPair}, "Cat.8": {"Cat 8", TwistedPair},
		"om4": {"OM4", Multimode}, " OM 3 ": {"OM3", Multimode}, "os2": {"OS2", SingleMode}, "OS1a": {"OS1a", SingleMode}, "dac": {"DAC", Direct},
		"MPO-12 trunk": {"MPO-12 trunk", ""}, "Cat 9": {"Cat 9", ""}, "": {"", ""}, "OM": {"OM", ""}, "scat 6": {"scat 6", ""},
	} {
		got, of := CableType(written)
		family := ""
		if of != nil {
			family = of.ID
		}
		if got != want[0] || family != want[1] {
			t.Errorf("%q is %q of %q, not %v", written, got, family, want)
		}
	}
	// None is offered that is not known again.
	for _, f := range CableFamilies {
		for _, written := range f.Types {
			if got, of := CableType(written); got != written || of == nil || of.ID != f.ID {
				t.Errorf("%q is read as %q of %v", written, got, of)
			}
		}
	}
}

func TestWhatAPortHasAgainstAType(t *testing.T) {
	sx, lr := &layers.Port{Type: "1000BASE-SX", Medium: layers.Fibre}, &layers.Port{Module: "SFP-10G-LR", Medium: layers.Fibre}
	fibre := func(a, b *layers.Port) *Cable { return &Cable{Medium: layers.Fibre, AtA: a, AtB: b} }
	for what, c := range map[string]struct {
		cable *Cable
		of    string
		want  Mismatch
	}{
		"a single-mode fibre in a short module":  {fibre(sx, nil), "OS2", Mismatch{Module: "1000BASE-SX", Family: Multimode}},
		"a multimode fibre in a long one":        {fibre(nil, lr), "om4", Mismatch{Module: "SFP-10G-LR", Family: SingleMode}},
		"the right one":                          {fibre(sx, sx), "OM3", Mismatch{}},
		"one that goes through both":             {fibre(&layers.Port{Type: "1000BASE-LX"}, nil), "OM4", Mismatch{}},
		"copper where the ports say fibre":       {fibre(nil, nil), "Cat 6", Mismatch{Medium: layers.Fibre}},
		"fibre where they say copper":            {&Cable{Medium: layers.Copper}, "OM4", Mismatch{Medium: layers.Copper}},
		"where they say nothing":                 {&Cable{}, "OM4", Mismatch{}},
		"a cable that comes with its modules":    {&Cable{Medium: layers.Copper}, "DAC", Mismatch{}},
		"a type of their own":                    {fibre(sx, nil), "MPO trunk", Mismatch{}},
		"copper, whose name has two letters too": {&Cable{Medium: layers.Copper, AtA: &layers.Port{Type: "10GBASE-T", Module: "SFP-10G-SR"}}, "Cat 6A", Mismatch{}},
		"a link nothing is known of":             {nil, "OM4", Mismatch{}},
	} {
		got := c.cable.Against(c.of)
		if got == nil {
			got = &Mismatch{}
		}
		if *got != c.want {
			t.Errorf("%s: %+v, not %+v", what, *got, c.want)
		}
	}
}

// The ports of the common modules, as the switches name them.
func TestWhatAModuleIsMadeFor(t *testing.T) {
	for said, want := range map[string]string{
		"1000BASE-SX": Multimode, "10GBASE-SR": Multimode, "SFP-10G-SR-S": Multimode, "QSFP-40G-SR4": Multimode, "100GBASE-SR10": Multimode,
		"10GBASE-LR": SingleMode, "QSFP-100G-LR4-S": SingleMode, "GLC-LH-SMD": "", "1000BASE-LX": "", "1000BASE-LX10": SingleMode, "SFP-10G-ER": SingleMode,
		"10GBASE-T": "", "SFP-H10GB-CU3M": "", "": "", "1000BASE-T": "", "SFP+ 850nm": "",
	} {
		if got := fibreFor(said); got != want {
			t.Errorf("%s is for %q, not %q", said, got, want)
		}
	}
}
