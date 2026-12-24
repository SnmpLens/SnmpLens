package netaddr

import "testing"

func TestMaskBits(t *testing.T) {
	for mask, want := range map[string]int{"255.255.255.0": 24, "255.255.255.255": 32, "0.0.0.0": 0, "255.255.252.0": 22, "255.0.255.0": -1, "": -1} {
		if got := MaskBits(mask); got != want {
			t.Errorf("%q is %d, want %d", mask, got, want)
		}
	}
}

func TestAnAddressIsReadFromItsIndex(t *testing.T) {
	for index, want := range map[string]string{
		"1.4.10.0.0.1": "10.0.0.1",
		"2.16.253.32.0.0.0.0.0.10.0.0.0.0.0.0.0.2":         "fd20:0:0:a::2",
		"4.20.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1.0.0.0.3": "fe80::1",
		"1.4.10.0.0": "", "1.4.10.0.0.256": "", "16.4.10.0.0.1": "", "": "",
	} {
		got := ""
		if a := OfIndex(index); a.IsValid() {
			got = a.String()
		}
		if got != want {
			t.Errorf("%q is %q, want %q", index, got, want)
		}
	}
}
