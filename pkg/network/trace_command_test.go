//go:build !linux && !js

package network

import "testing"

func TestIPv6TargetDetection(t *testing.T) {
	cases := map[string]bool{
		"2001:db8::1":  true,
		"::1":          true,
		"fe80::1%eth0": true,
		"192.168.1.1":  false,
		"8.8.8.8":      false,
	}
	for in, want := range cases {
		if got := isIPv6Target(in); got != want {
			t.Errorf("isIPv6Target(%q) = %v, want %v", in, got, want)
		}
	}
}
