package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNothingIsAllowedUntilItIs(t *testing.T) {
	dir := t.TempDir()
	a, err := Load(dir)
	if err != nil || a.Enabled || a.Allows("10.0.0.1") {
		t.Fatalf("with no file: %+v, %v", a, err)
	}
	if _, err := Change(dir, func(a *Access) { a.Targets = []string{"10.0.0.1"} }); err != nil {
		t.Fatal(err)
	}
	if a, _ := Load(dir); a.Allows("10.0.0.1") {
		t.Error("a target ticked is allowed while the agent's access is off")
	}
	if _, err := Change(dir, func(a *Access) { a.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	a, err = Load(dir)
	if err != nil || !a.Allows("10.0.0.1") || a.Allows("10.0.0.2") {
		t.Errorf("one target ticked: %+v, %v", a, err)
	}
}

func TestADamagedFileAllowsNothing(t *testing.T) {
	dir := t.TempDir()
	for _, body := range []string{"", "{", `{"enabled": true, "targets": "10.0.0.1"}`} {
		if err := os.WriteFile(Path(dir), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := Load(dir)
		if err == nil || a.Enabled || len(a.Targets) != 0 {
			t.Errorf("%q is read as %+v, %v", body, a, err)
		}
	}
}

func TestTheCallsAreRecordedNewestFirst(t *testing.T) {
	dir := t.TempDir()
	if calls, err := Recent(dir, 5); err != nil || len(calls) != 0 {
		t.Fatalf("before any call: %v, %v", calls, err)
	}
	for i := range 4 {
		if err := Record(dir, Call{Time: time.Now(), Tool: fmt.Sprintf("tool-%d", i), Outcome: Answered}); err != nil {
			t.Fatal(err)
		}
	}
	calls, err := Recent(dir, 3)
	if err != nil || len(calls) != 3 || calls[0].Tool != "tool-3" || calls[2].Tool != "tool-1" {
		t.Errorf("the newest three: %+v, %v", calls, err)
	}
}

// The record is bounded, and starting a new file loses none of the newest.
func TestTheRecordIsBounded(t *testing.T) {
	dir := t.TempDir()
	asked := strings.Repeat("x", 64<<10)
	const n = 100
	for i := range n {
		if err := Record(dir, Call{Tool: fmt.Sprint(i), Asked: asked, Outcome: Answered}); err != nil {
			t.Fatal(err)
		}
	}
	var size int64
	for _, name := range []string{LogName, LogName + ".1"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		size += info.Size()
	}
	if size > 2*(maxLog+128<<10) {
		t.Errorf("the record holds %d bytes", size)
	}
	// A file's worth is always there: thirty-two calls of 64 KiB.
	calls, err := Recent(dir, 32)
	if err != nil || len(calls) != 32 {
		t.Fatalf("%d calls, %v", len(calls), err)
	}
	for i, c := range calls {
		if c.Tool != fmt.Sprint(n-1-i) {
			t.Fatalf("call %d is %s", i, c.Tool)
		}
	}
}
