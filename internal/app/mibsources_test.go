package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibindex"
)

func TestTheSourcesAskedFollowThePreferences(t *testing.T) {
	ix := &mibindex.Index{Sources: []mibindex.BuiltSource{{ID: "cisco"}, {ID: "netdisco"}, {ID: "librenms"}, {ID: "pysnmp"}}}
	for _, c := range []struct {
		prefs MibSourcePrefs
		want  []string
	}{
		{MibSourcePrefs{}, []string{"cisco", "netdisco", "librenms", "pysnmp"}},
		// Named first, the rest after in the index's order; an ID the index
		// does not know, and one named twice, change nothing.
		{MibSourcePrefs{Order: []string{"pysnmp", "gone", "librenms", "pysnmp"}}, []string{"pysnmp", "librenms", "cisco", "netdisco"}},
		{MibSourcePrefs{Order: []string{"pysnmp"}, Off: []string{"cisco", "pysnmp"}}, []string{"netdisco", "librenms"}},
		{MibSourcePrefs{Off: []string{"cisco", "netdisco", "librenms", "pysnmp"}}, []string{}},
	} {
		if got := c.prefs.asked(ix); !slices.Equal(got, c.want) || got == nil {
			t.Errorf("%+v asks %v, want %v", c.prefs, got, c.want)
		}
	}
}

// A source switched off is neither offered nor fetched from, and the finding
// says nothing was asked rather than that nothing was found.
func TestASourceSwitchedOffIsNotAsked(t *testing.T) {
	a, _ := workshopApp(t, nil)
	off := MibSourcePrefs{Off: []string{"librenms"}}
	found, err := a.MibIndexFind("1.3.6.1.4.1.99991.1.1.0", off)
	if err != nil {
		t.Fatal(err)
	}
	if found.Asked != 0 || len(found.Candidates) != 0 {
		t.Errorf("with LibreNMS off: %+v", found)
	}
	if _, err := a.MibIndexFetch("librenms", "EXAMPLE-PROC-MIB", off); err == nil || !strings.Contains(err.Error(), "switched off") {
		t.Errorf("fetched from a source switched off: %v", err)
	}
	if found, _ := a.MibIndexFind("1.3.6.1.4.1.99991.1.1.0", MibSourcePrefs{}); found.Asked != 1 || len(found.Candidates) != 2 {
		t.Errorf("with every source on: %+v", found)
	}
}

// indexKey signs the indexes of these tests; the app is told to trust it.
type indexKey struct {
	pub  string
	priv string
}

func newIndexKey(t *testing.T) indexKey {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return indexKey{hex.EncodeToString(pub), hex.EncodeToString(priv)}
}

// signedIndex is the workshop's index of EXAMPLE-SMI, built at the time given.
func (k indexKey) signedIndex(t *testing.T, built time.Time) (data, sig []byte) {
	t.Helper()
	text := workshopFiles["EXAMPLE-SMI"]
	sum := sha256.Sum256([]byte(text))
	ix := &mibindex.Index{Built: built, Engine: "test",
		Sources: []mibindex.BuiltSource{{ID: "librenms", Repo: "librenms/librenms", Commit: workshopCommit}},
		Modules: []mibindex.Module{{Source: "librenms", Name: "EXAMPLE-SMI", Path: "mibs/example/EXAMPLE-SMI",
			SHA256: hex.EncodeToString(sum[:]), Size: int64(len(text)), Imports: []string{"SNMPv2-SMI"},
			Subtrees: []string{"1.3.6.1.4.1.99991"}}}}
	var buf bytes.Buffer
	if err := ix.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	sig, err := mibindex.Sign(buf.Bytes(), k.priv)
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), sig
}

// publish serves a release of data the way GitHub does, and answers with the
// API's URL for it.
func publish(t *testing.T, data, sig []byte) string {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/latest", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"index-test","assets":[` +
			`{"name":"mib-index.gz","browser_download_url":"` + srv.URL + `/mib-index.gz"},` +
			`{"name":"mib-index.gz.sig","browser_download_url":"` + srv.URL + `/mib-index.gz.sig"}]}`))
	})
	mux.HandleFunc("/mib-index.gz", func(w http.ResponseWriter, _ *http.Request) { w.Write(data) })
	mux.HandleFunc("/mib-index.gz.sig", func(w http.ResponseWriter, _ *http.Request) { w.Write(sig) })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/latest"
}

var (
	builtEmbedded = time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	builtLater    = builtEmbedded.Add(7 * 24 * time.Hour)
	builtEarlier  = builtEmbedded.Add(-7 * 24 * time.Hour)
)

// sourcesApp is an app whose build carries an index built at builtEmbedded,
// trusting k, in a configuration directory of its own (or root's, to start
// it again on the same one).
func sourcesApp(t *testing.T, k indexKey, root string) *App {
	t.Helper()
	mibDir := filepath.Join(root, "SnmpLens", "mibs")
	if err := os.MkdirAll(mibDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, sig := k.signedIndex(t, builtEmbedded)
	a := &App{persistentMibDir: mibDir, mibService: mib.NewService(mibDir), mibs: mibs}
	a.workshop.embedded = func() ([]byte, []byte) { return data, sig }
	a.workshop.keys = []string{k.pub}
	return a
}

func TestANewerIndexIsTakenAndKeptAcrossARestart(t *testing.T) {
	k := newIndexKey(t)
	root := t.TempDir()
	a := sourcesApp(t, k, root)

	info, err := a.MibIndexSources()
	if err != nil {
		t.Fatal(err)
	}
	if info.Origin != indexEmbedded || info.Built != builtEmbedded.Format(time.RFC3339) || len(info.Sources) != 1 ||
		info.Sources[0].Name != "LibreNMS" || info.Sources[0].Modules != 1 || info.Sources[0].Commit != workshopCommit ||
		info.Sources[0].Licence == "" {
		t.Errorf("before: %+v", info)
	}

	// An index no newer than the one answering is not taken.
	older, olderSig := k.signedIndex(t, builtEarlier)
	a.workshop.release = publish(t, older, olderSig)
	got, err := a.MibIndexUpdate()
	if err != nil || got.Updated || got.Latest != builtEarlier.Format(time.RFC3339) {
		t.Errorf("an older release: %+v, %v", got, err)
	}
	if _, err := os.Stat(a.mibIndexDir()); err == nil {
		t.Error("an older release was written")
	}

	// A newer one is, and answers.
	later, laterSig := k.signedIndex(t, builtLater)
	a.workshop.release = publish(t, later, laterSig)
	got, err = a.MibIndexUpdate()
	if err != nil || !got.Updated || got.Built != builtLater.Format(time.RFC3339) {
		t.Fatalf("a newer release: %+v, %v", got, err)
	}
	if info, _ := a.MibIndexSources(); info.Origin != indexDownloaded || info.Built != got.Built || info.EmbeddedBuilt != builtEmbedded.Format(time.RFC3339) {
		t.Errorf("after: %+v", info)
	}
	if found, err := a.MibIndexFind("1.3.6.1.4.1.99991.5", MibSourcePrefs{}); err != nil || found.IndexBuilt != got.Built {
		t.Errorf("the search answers from %+v, %v", found, err)
	}

	// Started again on the same directory, SnmpLens reads it back.
	b := sourcesApp(t, k, root)
	if info, _ := b.MibIndexSources(); info.Origin != indexDownloaded || info.Built != got.Built || info.Problem != "" {
		t.Errorf("after a restart: %+v", info)
	}
	// And an update to SnmpLens carrying a newer index supersedes it.
	c := sourcesApp(t, k, root)
	newer, newerSig := k.signedIndex(t, builtLater.Add(time.Hour))
	c.workshop.embedded = func() ([]byte, []byte) { return newer, newerSig }
	if info, _ := c.MibIndexSources(); info.Origin != indexEmbedded || info.Problem != "" {
		t.Errorf("a newer build: %+v", info)
	}
}

func TestAReleaseThatFailsItsSignatureIsNotTaken(t *testing.T) {
	k := newIndexKey(t)
	a := sourcesApp(t, k, t.TempDir())
	data, _ := k.signedIndex(t, builtLater)
	_, otherSig := newIndexKey(t).signedIndex(t, builtLater)
	a.workshop.release = publish(t, data, otherSig)
	if got, err := a.MibIndexUpdate(); err == nil || got.Updated {
		t.Errorf("a release signed by another key: %+v, %v", got, err)
	}
	if _, err := os.Stat(a.mibIndexDir()); err == nil {
		t.Error("it was written")
	}
}

// What sits in the directory is checked each time it is read: a file
// replaced there is set aside, said, and the index this build carries answers.
func TestADownloadedIndexThatNoLongerMatchesItsSignatureIsSetAside(t *testing.T) {
	k := newIndexKey(t)
	root := t.TempDir()
	a := sourcesApp(t, k, root)
	dir := a.mibIndexDir()
	os.MkdirAll(dir, 0o755)
	data, sig := k.signedIndex(t, builtLater)
	data[len(data)/2] ^= 1
	os.WriteFile(filepath.Join(dir, mibindex.IndexAsset), data, 0o644)
	os.WriteFile(filepath.Join(dir, mibindex.SignatureAsset), sig, 0o644)
	info, err := a.MibIndexSources()
	if err != nil {
		t.Fatal(err)
	}
	if info.Origin != indexEmbedded || !strings.Contains(info.Problem, "signature") {
		t.Errorf("a changed index: %+v", info)
	}
}

func TestTheMibFolderSaysWhereItsFilesCameFrom(t *testing.T) {
	k := newIndexKey(t)
	a := sourcesApp(t, k, t.TempDir())
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(a.persistentMibDir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("EXAMPLE-SMI", workshopFiles["EXAMPLE-SMI"])
	write("vendor-root.txt", workshopFiles["EXAMPLE-SMI"]) // the same file, under another name
	write("EXAMPLE-EDITED", strings.Replace(workshopFiles["EXAMPLE-SMI"], "99991", "99992", 1))
	got, err := a.ListMibOrigins()
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(x, y MibOrigin) int { return strings.Compare(x.File, y.File) })
	if len(got) != 2 || got[0].File != "EXAMPLE-SMI" || got[1].File != "vendor-root.txt" ||
		got[0].SourceName != "LibreNMS" || got[0].Path != "mibs/example/EXAMPLE-SMI" {
		t.Errorf("origins = %+v", got)
	}

	// An empty folder asks nothing of the index.
	empty := sourcesApp(t, k, t.TempDir())
	empty.workshop.embedded = func() ([]byte, []byte) { t.Error("the index was read for an empty folder"); return nil, nil }
	if got, err := empty.ListMibOrigins(); err != nil || len(got) != 0 {
		t.Errorf("an empty folder: %v, %v", got, err)
	}
}
