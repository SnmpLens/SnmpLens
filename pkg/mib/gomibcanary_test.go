//go:build gomibcanary

package mib

// The canary .github/workflows/gomib-canary.yml runs: a large set of real
// vendor MIBs, loaded the way SnmpLens loads (gomibLoad), with the gomib
// go.mod requires and with gomib's latest commit. It fails on a load that
// panics or returns an error, and on fewer modules than the floor it is given,
// which is what a regression in gomib looks like before it reaches anybody.
//
//	GOMIB_CANARY_DIR=/path/to/netdisco-mibs GOMIB_CANARY_MIN_MODULES=4800 \
//	  go test -tags gomibcanary -run '^TestGomibCanary$' -v ./pkg/mib/

import (
	"context"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/gosnmp/gomib"
)

func TestGomibCanary(t *testing.T) {
	dir := os.Getenv("GOMIB_CANARY_DIR")
	if dir == "" {
		t.Skip("GOMIB_CANARY_DIR names no directory")
	}
	floor, err := strconv.Atoi(os.Getenv("GOMIB_CANARY_MIN_MODULES"))
	if err != nil || floor <= 0 {
		t.Fatalf("GOMIB_CANARY_MIN_MODULES must be a positive number of modules: %q", os.Getenv("GOMIB_CANARY_MIN_MODULES"))
	}

	src, err := gomib.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names, err := src.ListModules()
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	m, err := gomibLoad(context.Background(), src, names)
	elapsed := time.Since(t0)
	if err != nil {
		t.Fatalf("loading %d modules: %v", len(names), err)
	}

	bySeverity := map[string]int{}
	for _, d := range m.Diagnostics() {
		bySeverity[d.Severity.String()]++
	}
	severities := make([]string, 0, len(bySeverity))
	for s := range bySeverity {
		severities = append(severities, s)
	}
	sort.Strings(severities)
	t.Logf("%d modules listed, %d loaded, in %v", len(names), len(m.Modules()), elapsed.Round(time.Millisecond))
	for _, s := range severities {
		t.Logf("  %s: %d", s, bySeverity[s])
	}

	if got := len(m.Modules()); got < floor {
		t.Errorf("%d modules loaded, fewer than the floor of %d", got, floor)
	}
}
