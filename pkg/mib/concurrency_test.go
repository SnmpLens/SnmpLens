package mib

import (
	"os"
	"sync"
	"testing"
)

// Two READERS at once.
//
// gosmi had no read-only operations: GetSmiNode memoised, writing x.Oid and
// x.OidLen on first call, so two readers resolving the same OID wrote the same
// fields at once and pkg/mib held an exclusive mutex around it. A gomib world
// is read with no lock at all, which is exactly what this exercises. Run this
// with -race or it proves nothing.
func TestConcurrentReaders(t *testing.T) {
	if _, err := os.Stat("../../mibs"); err != nil {
		t.Skip("no corpus")
	}
	s := NewService("../../mibs")
	if _, err := s.LoadAll(); err != nil {
		t.Skip(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for k := 0; k < 40; k++ {
				s.Translate("1.3.6.1.2.1.1.1.0")
				s.ResolveOids([]string{"1.3.6.1.2.1.2.2.1.10", "1.3.6.1.2.1.1.3.0"})
				if info, err := s.Table("1.3.6.1.2.1.2.2"); err == nil {
					s.DecodeIndexes(info.Oid, []string{"1", "2", "3"})
					s.EncodeIndex(info.Oid, []string{"7"})
				}
				Symbols()
			}
		}(i)
	}
	wg.Wait()
}

// A reader running WHILE a rebuild replaces the world. This is the editor's
// ordinary case: saving a MIB rebuilds while the other tabs resolve OIDs.
func TestReadDuringRebuild(t *testing.T) {
	if _, err := os.Stat("../../mibs"); err != nil {
		t.Skip("no corpus")
	}
	s := NewService("../../mibs")
	files, err := ListMibFiles("../../mibs")
	if err != nil {
		t.Skip(err)
	}
	if _, err := s.LoadAll(); err != nil {
		t.Skip(err)
	}

	stop := make(chan struct{})
	var wrong int
	var mu sync.Mutex

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				// sysDescr must resolve to sysDescr or fail — never to
				// something else.
				if got := s.Translate("1.3.6.1.2.1.1.1.0").Name; got != "sysDescr" {
					mu.Lock()
					wrong++
					mu.Unlock()
				}
			}
		}()
	}

	for k := 0; k < 3; k++ {
		s.Rebuild(files)
	}
	close(stop)
	wg.Wait()

	if wrong > 0 {
		t.Errorf("%d reads answered with something other than sysDescr during a rebuild", wrong)
	}
}

// Two rebuilds at once. Under gosmi each one's Exit/Init destroyed what the
// other had just loaded, and the health probe then reported a failure that was
// not real — which internal/app/mibeditor.go records as a "major" system event
// and routes to every configured syslog, webhook and mail sink.
func TestConcurrentRebuilds(t *testing.T) {
	if _, err := os.Stat("../../mibs"); err != nil {
		t.Skip("no corpus")
	}
	s := NewService("../../mibs")
	files, err := ListMibFiles("../../mibs")
	if err != nil {
		t.Skip(err)
	}

	var mu sync.Mutex
	var failures []string

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := s.Rebuild(files)
			if !r.Health.Ok {
				mu.Lock()
				failures = append(failures, r.Health.Failures...)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(failures) > 0 {
		t.Errorf("concurrent rebuilds reported %d health failures on an unmodified corpus: %v",
			len(failures), failures)
	}
}
