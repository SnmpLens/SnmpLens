package mib

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gosnmp/gomib"
	gm "github.com/gosnmp/gomib/mib"
)

// A source that breaks inside gomib's pipeline: Find is what gomib calls for
// each module it reads.
type panickingSource struct{}

func (panickingSource) Find(string) (gomib.FindResult, error) { panic("a source that breaks") }
func (panickingSource) ListModules() ([]string, error)        { return []string{"BROKEN-MIB"}, nil }

// The boundary is the goroutine: gomibLoad recovers what happens on the
// caller's, and gives gomib the module names so that reading, checking and
// resolving all happen there. If a gomib release moved the named load onto
// goroutines of its own, this test would not fail — the test binary would die,
// which is the point at which the boundary is to be rethought.
func TestAPanicInTheMibEngineIsAFailedLoad(t *testing.T) {
	m, err := gomibLoad(context.Background(), panickingSource{}, []string{"BROKEN-MIB"})
	if !errors.Is(err, errGomibPanic) {
		t.Fatalf("err = %v, want errGomibPanic", err)
	}
	if !strings.Contains(err.Error(), "a source that breaks") {
		t.Errorf("err = %q, which does not say what broke", err)
	}
	if m != nil {
		t.Error("a load that panicked returned a Mib")
	}
}

// A notification whose last sub-identifier is zero, as Cisco's
// ACTONA-ACTASTOR-MIB has one, which gomib reports as severe ("last
// sub-identifier must not be zero"), beside a definition that is fine.
const trapZeroMib = `TRAPZERO-MIB DEFINITIONS ::= BEGIN
IMPORTS
    MODULE-IDENTITY, NOTIFICATION-TYPE, enterprises FROM SNMPv2-SMI;

trapZeroMib MODULE-IDENTITY
    LAST-UPDATED "202612080000Z"
    ORGANIZATION "SnmpLens"
    CONTACT-INFO "none"
    DESCRIPTION  "A notification numbered zero, beside a definition that is fine."
    ::= { enterprises 99999 }

exampleNotifications OBJECT IDENTIFIER ::= { trapZeroMib 0 }

exampleZeroNotification NOTIFICATION-TYPE
    STATUS      current
    DESCRIPTION "Numbered zero."
    ::= { exampleNotifications 0 }

exampleGood OBJECT IDENTIFIER ::= { trapZeroMib 1 }

END
`

func trapZeroSource(t *testing.T) gomib.Source {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "TRAPZERO-MIB"), []byte(trapZeroMib), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := gomib.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// What is wrong in a MIB is reported, not a failed load: one vendor file with
// one bad notification must not take every other definition with it. gomib's
// default fails the load at a severe diagnostic; the first half pins that, so
// the policy below keeps a reason to exist.
func TestASevereProblemIsReportedAndTheRestLoads(t *testing.T) {
	ctx := context.Background()
	_, err := gomib.Load(ctx, gomib.WithSource(trapZeroSource(t)), gomib.WithModules("TRAPZERO-MIB"),
		gomib.WithResolverStrictness(gm.ResolverPermissive))
	if !errors.Is(err, gomib.ErrDiagnosticThreshold) {
		t.Errorf("gomib's default no longer fails on a notification numbered zero (err = %v): gomibConfig may be relaxing nothing", err)
	}

	m, err := gomibLoad(ctx, trapZeroSource(t), []string{"TRAPZERO-MIB"})
	if err != nil {
		t.Fatalf("gomibLoad: %v", err)
	}
	if n := m.Node("exampleGood"); n == nil || n.OID().String() != "1.3.6.1.4.1.99999.1" {
		t.Errorf("exampleGood = %v, want it loaded at 1.3.6.1.4.1.99999.1", n)
	}
	severe := false
	for _, d := range m.Diagnostics() {
		if d.Module == "TRAPZERO-MIB" && d.Severity <= gm.SeveritySevere {
			severe = true
		}
	}
	if !severe {
		t.Errorf("the notification numbered zero is not reported: %v", m.Diagnostics())
	}
}

// An empty list loads nothing, as it does everywhere in pkg/mib: the policy
// that decides what is loaded is the caller's (App.LoadMibsWithDiagnostics).
func TestAnEmptyListLoadsNoModule(t *testing.T) {
	m, err := gomibLoad(context.Background(), trapZeroSource(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Module("TRAPZERO-MIB") != nil {
		t.Error("an empty list loaded the source's module")
	}
}

// gomibLoadAll loads every module src lists, through gomibLoad.
func gomibLoadAll(t testing.TB, src gomib.Source) *gm.Mib {
	t.Helper()
	names, err := src.ListModules()
	if err != nil {
		t.Fatal(err)
	}
	m, err := gomibLoad(context.Background(), src, names)
	if err != nil {
		t.Fatalf("gomib: %v", err)
	}
	return m
}
