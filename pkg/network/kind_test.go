package network

import "testing"

func TestWhatATextIs(t *testing.T) {
	for text, want := range map[string]string{
		"192.0.2.7": KindAddress, "192.0.2.7:8443": KindAddress, "[2001:db8::1]:161": KindAddress, "2001:db8::1": KindAddress,
		"nas.example": KindName, "nas.example:443": KindName, "nas": KindName,
		"192.0.2.0/24": KindRange, "2001:db8::/32": KindRange,
		"00:00:5e:00:53:01": KindMAC, "0000.5e00.5301": KindMAC, "00005e005301": KindMAC,
		"": "", "two words": "", "-h": "", "192.0.2.0/33": "",
	} {
		if got := KindOf(text); got != want {
			t.Errorf("%q is %q, want %q", text, got, want)
		}
	}
}
