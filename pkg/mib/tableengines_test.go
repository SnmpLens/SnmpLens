package mib

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/gosnmp/gomib"
	gm "github.com/gosnmp/gomib/mib"
)

// tableEngine is what the table tests ask of a MIB engine. *Service answers
// from the loaded MIBs, read through SnmpLens's library (loader.go: the
// repairs, the forwarded imports, one file per module); gomibTables answers
// from the same files handed to gomib as they are. Each table test runs
// against both, so that nothing the library does to a file changes a table.
type tableEngine interface {
	Table(oid string) (*TableInfo, error)
	DecodeIndexes(tableOid string, instances []string) []DecodedIndex
	EncodeIndex(tableOid string, values []string) (string, error)
}

type gomibTables struct{ m *gm.Mib }

func (g gomibTables) Table(oid string) (*TableInfo, error) { return gomibTableInfo(g.m, oid) }
func (g gomibTables) DecodeIndexes(tableOid string, instances []string) []DecodedIndex {
	return gomibDecodeIndexes(g.m, tableOid, instances)
}
func (g gomibTables) EncodeIndex(tableOid string, values []string) (string, error) {
	return gomibEncodeIndex(g.m, tableOid, values)
}

var (
	bundledGomibOnce sync.Once
	bundledGomib     *gm.Mib
	bundledGomibErr  error
)

// bundledGomibMib is the bundled MIBs loaded by gomib, once: a *gm.Mib is
// immutable, so the tests can share one.
func bundledGomibMib(t testing.TB) *gm.Mib {
	t.Helper()
	if _, err := os.Stat("../../mibs"); err != nil {
		t.Skip("no bundled corpus")
	}
	bundledGomibOnce.Do(func() {
		src, err := gomib.Dir("../../mibs")
		if err == nil {
			var names []string
			if names, err = src.ListModules(); err == nil {
				bundledGomib, err = gomibLoad(context.Background(), src, names)
			}
		}
		bundledGomibErr = err
	})
	if bundledGomibErr != nil {
		t.Fatal(bundledGomibErr)
	}
	return bundledGomib
}

// eachBundledEngine runs test against the bundled MIBs as each engine loads
// them, as subtests named after the engine.
func eachBundledEngine(t *testing.T, test func(t *testing.T, s tableEngine)) {
	t.Run("service", func(t *testing.T) { test(t, loadedService(t)) })
	t.Run("gomib", func(t *testing.T) { test(t, gomibTables{bundledGomibMib(t)}) })
}

// eachFixtureEngine runs test against the modules of files as each engine
// loads them, both with gomib's own SNMPv2-SMI.
func eachFixtureEngine(t *testing.T, files map[string]string, test func(t *testing.T, s tableEngine)) {
	var modules []string
	for name := range files {
		modules = append(modules, name)
	}
	t.Run("service", func(t *testing.T) {
		s := diagDir(t, files)
		for _, d := range s.LoadWithDiagnostics(modules).Diagnostics {
			if !d.Success {
				t.Fatalf("%s did not load: %s", d.FileName, d.Error)
			}
		}
		test(t, s)
	})
	t.Run("gomib", func(t *testing.T) {
		dir := t.TempDir()
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		src, err := gomib.Dir(dir)
		if err != nil {
			t.Fatal(err)
		}
		test(t, gomibTables{gomibLoadAll(t, src)})
	})
}

// gomibWithBundled is files and the bundled MIBs, loaded by gomib as they are:
// what vendorDir gives the Service, without the library.
func gomibWithBundled(t *testing.T, files map[string]string) *gm.Mib {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	own, err := gomib.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := gomib.Dir("../../mibs")
	if err != nil {
		t.Skip("no bundled corpus")
	}
	return gomibLoadAll(t, gomib.Multi(own, bundled))
}

// An instance is chosen by the agent that answered the walk, so whatever it
// is, the two loads decode it the same — and neither panics. The seeds run
// with every `go test`; `go test -fuzz FuzzIndexDecodingAgrees ./pkg/mib/`
// searches further.
func FuzzIndexDecodingAgrees(f *testing.F) {
	for _, seed := range []string{
		"1", "42", "0", "4294967295",
		"10.0.0.5.161.192.168.1.9.50000", "3.10.0.0.254", "3.10.0.0.300",
		"1.4.10.0.0.1", "3.8.169.254.0.1.0.0.0.3", "16.2.97.98", "1.4.10.0.0.1.24", "2.16.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1",
		"1.4294967295.1", "1.2147483648.1", "1.255", ".1.2", "1..2", "", "x", "-1",
	} {
		f.Add(seed)
	}
	fromService := loadedService(f)
	fromGomib := gomibTables{bundledGomibMib(f)}
	f.Fuzz(func(t *testing.T, instance string) {
		for _, table := range simulatedTables {
			a := fromService.DecodeIndexes(table, []string{instance})[0]
			b := fromGomib.DecodeIndexes(table, []string{instance})[0]
			if !reflect.DeepEqual(a, b) {
				t.Errorf("%s, %q: service %+v, gomib %+v", table, instance, a, b)
			}
		}
	})
}
