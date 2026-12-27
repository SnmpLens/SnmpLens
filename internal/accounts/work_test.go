//go:build !race

package accounts

import "testing"

// What is asked of a password in a SnmpLens that is released, whatever a test is content with
// (work_race.go). CI runs it, and one that signs in, without the race detector.
func TestAPasswordTakesWhatTheRFCAsks(t *testing.T) {
	if want := "$argon2id$v=19$m=65536,t=3,p=4$$"; written(ours, nil, nil) != want {
		t.Errorf("a password is kept as %s, not %s", written(ours, nil, nil), want)
	}
}
