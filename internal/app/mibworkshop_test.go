package app

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibfetch"
	"SnmpLens/pkg/mibindex"
)

const workshopCommit = "0123456789abcdef0123456789abcdef01234567"

// A vendor's two modules as a source holds them: the vendor's root, and a
// module of objects under it.
var workshopFiles = map[string]string{
	"EXAMPLE-SMI": "EXAMPLE-SMI DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\n" +
		"example OBJECT IDENTIFIER ::= { enterprises 99991 }\nEND\n",
	"EXAMPLE-PROC-MIB": "EXAMPLE-PROC-MIB DEFINITIONS ::= BEGIN\n" +
		"IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI example FROM EXAMPLE-SMI;\n" +
		"exProc OBJECT IDENTIFIER ::= { example 1 }\n" +
		"exCpu OBJECT-TYPE SYNTAX Integer32 MAX-ACCESS read-only STATUS current DESCRIPTION \"CPU load\" ::= { exProc 1 }\n" +
		"END\n",
}

// workshopApp is an app with an empty MIB folder, an index of the two modules
// above, and a source that serves served (by module) — the real files unless
// a test changes them.
func workshopApp(t *testing.T, served map[string]string) (*App, string) {
	t.Helper()
	root := t.TempDir()
	mibDir := filepath.Join(root, "SnmpLens", "mibs")
	if err := os.MkdirAll(mibDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ix := &mibindex.Index{Built: time.Date(2026, 12, 8, 18, 16, 47, 0, time.UTC), Engine: "test",
		Sources: []mibindex.BuiltSource{{ID: "librenms", Repo: "librenms/librenms", Commit: workshopCommit}}}
	srv := http.NewServeMux()
	for _, name := range []string{"EXAMPLE-PROC-MIB", "EXAMPLE-SMI"} {
		text := workshopFiles[name]
		sum := sha256.Sum256([]byte(text))
		m := mibindex.Module{Source: "librenms", Name: name, Path: "mibs/example/" + name, SHA256: hex.EncodeToString(sum[:]),
			Size: int64(len(text)), Imports: []string{"SNMPv2-SMI"}, Subtrees: []string{"1.3.6.1.4.1.99991"}}
		if name == "EXAMPLE-PROC-MIB" {
			m.Imports = []string{"EXAMPLE-SMI", "SNMPv2-SMI"}
			m.Subtrees = []string{"1.3.6.1.4.1.99991.1"}
		}
		ix.Modules = append(ix.Modules, m)
		body := text
		if s, ok := served[name]; ok {
			body = s
		}
		srv.HandleFunc("/librenms/librenms/"+workshopCommit+"/mibs/example/"+name, func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(body))
		})
	}
	if err := ix.Validate(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	fetcher := mibfetch.New()
	fetcher.Base = server.URL

	a := &App{dataDir: filepath.Dir(mibDir), mibService: mib.NewService(mibDir), mibs: mibs}
	a.workshop.lookup = func() (*mibindex.Lookup, error) { return mibindex.NewLookup(ix), nil }
	a.workshop.fetcher = fetcher
	a.mibService.LoadWithDiagnostics(nil) // nothing but what the engine carries
	return a, mibDir
}

func TestAnOIDNoMIBNamesIsFoundAndFetched(t *testing.T) {
	a, mibDir := workshopApp(t, nil)
	const oid = "1.3.6.1.4.1.99991.1.1.0"

	found, err := a.MibIndexFind("."+oid, MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	if found.OID != oid || found.Named != "enterprises" || found.At != "1.3.6.1.4.1" || found.IndexBuilt != "2026-12-08T18:16:47Z" {
		t.Errorf("finding = %+v", found)
	}
	if len(found.Candidates) != 2 || found.Candidates[0].Module != "EXAMPLE-PROC-MIB" || !found.Candidates[0].Deepest ||
		found.Candidates[0].SourceName != "LibreNMS" || found.Candidates[1].Module != "EXAMPLE-SMI" || found.Candidates[1].Deepest {
		t.Errorf("candidates = %+v", found.Candidates)
	}

	got, err := a.MibIndexFetch("librenms", "EXAMPLE-PROC-MIB", MibSourcePrefs{})
	if err != nil || got.Problem != nil {
		t.Fatalf("fetch: %v %+v", err, got.Problem)
	}
	if len(got.Fetched) != 2 || got.Fetched[0].Module != "EXAMPLE-PROC-MIB" || got.Fetched[1].Module != "EXAMPLE-SMI" {
		t.Errorf("fetched = %+v", got.Fetched)
	}
	for _, r := range got.Imported {
		if r.Outcome != ImportOutcomeImported || !strings.HasPrefix(r.FileName, "librenms: mibs/example/") || r.Source != "" {
			t.Errorf("import = %+v", r)
		}
	}
	for name, text := range workshopFiles {
		if raw, err := os.ReadFile(filepath.Join(mibDir, name)); err != nil || string(raw) != text {
			t.Errorf("%s in the MIB folder: %v", name, err)
		}
	}
	if staged, _ := os.ReadDir(filepath.Join(filepath.Dir(mibDir), mibTempDirName)); len(staged) != 0 {
		t.Errorf("the staging folder was left behind: %v", staged)
	}

	// Loaded, the OID has its name, and nothing is left to look for.
	a.mibService.LoadWithDiagnostics([]string{"EXAMPLE-PROC-MIB", "EXAMPLE-SMI"})
	found, err = a.MibIndexFind(oid, MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	if found.Named != "exCpu" || found.At != "1.3.6.1.4.1.99991.1.1" || len(found.Candidates) != 0 {
		t.Errorf("after the fetch: %+v", found)
	}
	if _, err := a.MibIndexFetch("librenms", "EXAMPLE-PROC-MIB", MibSourcePrefs{}); err == nil || !strings.Contains(err.Error(), "in the library already") {
		t.Errorf("fetched a module the library holds: %v", err)
	}
}

// A file that is not the one the index names takes the whole fetch with it:
// the module without its root, or the root without the module, is not worth
// importing.
func TestAFileTheIndexDoesNotNameImportsNothing(t *testing.T) {
	changed := strings.Replace(workshopFiles["EXAMPLE-SMI"], "99991", "99992", 1)
	a, mibDir := workshopApp(t, map[string]string{"EXAMPLE-SMI": changed})
	got, err := a.MibIndexFetch("librenms", "EXAMPLE-PROC-MIB", MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Problem == nil || got.Problem.Module != "EXAMPLE-SMI" || got.Problem.Reason != mibfetch.ReasonChecksum {
		t.Fatalf("problem = %+v", got.Problem)
	}
	if entries, _ := os.ReadDir(mibDir); len(entries) != 0 || len(got.Imported) != 0 {
		t.Errorf("imported %v with a file that failed its checksum", entries)
	}
}

// A module a file of the library declares is switched on, not fetched again,
// and a fetch that needs it leaves it where it is.
func TestAModuleTheLibraryHoldsIsNotFetched(t *testing.T) {
	a, mibDir := workshopApp(t, nil)
	if err := os.WriteFile(filepath.Join(mibDir, "vendor-root.txt"), []byte(workshopFiles["EXAMPLE-SMI"]), 0o644); err != nil {
		t.Fatal(err)
	}
	found, err := a.MibIndexFind("1.3.6.1.4.1.99991.1.1.0", MibSourcePrefs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Candidates) != 2 || found.Candidates[0].InLibrary || !found.Candidates[1].InLibrary {
		t.Errorf("candidates = %+v", found.Candidates)
	}
	got, err := a.MibIndexFetch("librenms", "EXAMPLE-PROC-MIB", MibSourcePrefs{})
	if err != nil || got.Problem != nil {
		t.Fatalf("fetch: %v %+v", err, got.Problem)
	}
	if len(got.Fetched) != 1 || got.Fetched[0].Module != "EXAMPLE-PROC-MIB" {
		t.Errorf("fetched = %+v", got.Fetched)
	}
	if _, err := a.MibIndexFetch("librenms", "EXAMPLE-SMI", MibSourcePrefs{}); err == nil {
		t.Error("fetched a module the library holds")
	}
}

func TestWhatIsNotAnOIDOrNotInTheIndexIsRefused(t *testing.T) {
	a, _ := workshopApp(t, nil)
	for _, oid := range []string{"", "1.3.6.01", "iso.org", "1..3"} {
		if _, err := a.MibIndexFind(oid, MibSourcePrefs{}); err == nil {
			t.Errorf("MibIndexFind(%q) answered", oid)
		}
	}
	if _, err := a.MibIndexFetch("librenms", "NOWHERE-MIB", MibSourcePrefs{}); err == nil {
		t.Error("fetched a module the index does not have")
	}
	if _, err := a.MibIndexFetch("cisco", "EXAMPLE-SMI", MibSourcePrefs{}); err == nil {
		t.Error("fetched a module from a source that does not hold it")
	}
	if _, err := a.MibIndexFetch("librenms", "SNMPv2-SMI", MibSourcePrefs{}); err == nil {
		t.Error("fetched a module the engine carries")
	}
}
