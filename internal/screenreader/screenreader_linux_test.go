//go:build linux

package screenreader

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

// The property is a boolean; anything else a launcher might answer is no,
// and the window chosen opens.
func TestOnlyATrueBooleanIsAScreenReader(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{true, true},
		{false, false},
		{"true", false},
		{uint32(1), false},
	} {
		if got := enabled(dbus.MakeVariant(tc.v)); got != tc.want {
			t.Errorf("enabled(%#v) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

// Asking never fails the start: whatever this session has, an answer comes.
func TestAskingAlwaysAnswers(t *testing.T) {
	_ = Active()
}
