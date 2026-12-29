package datadir

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The window and an agent's process share files, and an antivirus opens every one of them:
// what is written takes its place although somebody has the old one open, which Windows
// refuses at first.
func TestAFileIsReplacedWhileSomebodyReadsIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	if err := Write(path, []byte("the first")); err != nil {
		t.Fatal(err)
	}
	reading, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { reading.Close() })
	if err := Write(path, []byte("the second")); err != nil {
		t.Fatalf("written while it was read: %v", err)
	}
	if got, err := Read(path); err != nil || string(got) != "the second" {
		t.Errorf("then it holds %q (%v)", got, err)
	}
}

// Whoever reads a file that is being replaced has the one before or the one after, whole.
func TestAFileBeingReplacedIsReadWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	bodies := []string{strings.Repeat("a", 5000), strings.Repeat("b", 9000)}
	if err := Write(path, []byte(bodies[0])); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var readers sync.WaitGroup
	for range 2 {
		readers.Go(func() {
			for {
				select {
				case <-done:
					return
				case <-time.After(time.Millisecond):
				}
				if got, err := Read(path); err != nil || string(got) != bodies[0] && string(got) != bodies[1] {
					t.Errorf("read %d bytes: %v", len(got), err)
					return
				}
			}
		})
	}
	for i := range 60 {
		if err := Write(path, []byte(bodies[i%2])); err != nil {
			t.Errorf("write %d: %v", i, err)
			break
		}
	}
	close(done)
	readers.Wait()
}

// What is not there is said at once.
func TestAFileThatIsNotThere(t *testing.T) {
	if _, err := Read(filepath.Join(t.TempDir(), "none")); !os.IsNotExist(err) {
		t.Errorf("read: %v", err)
	}
	if err := Replace(filepath.Join(t.TempDir(), "none"), filepath.Join(t.TempDir(), "other")); !os.IsNotExist(err) {
		t.Errorf("replaced: %v", err)
	}
}
