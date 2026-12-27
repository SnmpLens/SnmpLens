//go:build !race

package backup

import "testing"

// What the key of a backup takes in a SnmpLens that is released, whatever a test is content
// with (work_race.go). CI runs it without the race detector.
func TestABackupsKeyTakesWhatTheRFCAsks(t *testing.T) {
	if k := newKDF(); k.KDF != "argon2id" || k.Time != 3 || k.Memory != 64*1024 || k.Threads != 4 {
		t.Errorf("a backup is sealed with %+v", k)
	}
}
