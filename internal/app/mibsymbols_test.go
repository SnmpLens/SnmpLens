package app

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mibindex"
)

// signedSymbols is LibreNMS's symbols built with the index of built: the
// one module of the workshop's index and two of its definitions.
func (k indexKey) signedSymbols(t *testing.T, source string, built time.Time) (data, sig []byte) {
	t.Helper()
	file := &mibindex.Symbols{Built: built, Engine: "test",
		Source: mibindex.BuiltSource{ID: source, Repo: "librenms/librenms", Commit: workshopCommit},
		Modules: []mibindex.SymbolModule{{Name: "EXAMPLE-SMI", SHA256: strings.Repeat("a", 64), Symbols: []mibindex.Symbol{
			{Name: "exampleRoot", Kind: mibindex.SymbolNode, OID: []uint32{1, 3, 6, 1, 4, 1, 99991}},
			{Name: "exampleThing", Kind: mibindex.SymbolScalar, OID: []uint32{1, 3, 6, 1, 4, 1, 99991, 5}},
		}}}}
	var buf bytes.Buffer
	if err := file.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	sig, err := mibindex.Sign(buf.Bytes(), k.priv)
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), sig
}

// publishByTag serves releases by their tags, the way GitHub does, and
// answers with the API's prefix for them.
func publishByTag(t *testing.T, releases map[string]map[string][]byte) string {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/tags/", func(w http.ResponseWriter, r *http.Request) {
		tag := strings.TrimPrefix(r.URL.Path, "/tags/")
		files, ok := releases[tag]
		if !ok {
			http.NotFound(w, r)
			return
		}
		var assets []string
		for name, data := range files {
			assets = append(assets, fmt.Sprintf(`{"name":%q,"size":%d,"browser_download_url":%q}`, name, len(data), srv.URL+"/files/"+tag+"/"+name))
		}
		fmt.Fprintf(w, `{"tag_name":%q,"assets":[%s]}`, tag, strings.Join(assets, ","))
	})
	mux.HandleFunc("/files/", func(w http.ResponseWriter, r *http.Request) {
		tag, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/files/"), "/")
		w.Write(releases[tag][name])
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/tags/"
}

func symbolsOf(t *testing.T, a *App) MibSymbolsState {
	t.Helper()
	states, err := a.MibSymbolsSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0].Source != "librenms" || states[0].Name != "LibreNMS" {
		t.Fatalf("sources %+v", states)
	}
	return states[0]
}

func TestASourcesSymbolsAreDownloadedKeptAndRemoved(t *testing.T) {
	k := newIndexKey(t)
	root := t.TempDir()
	a := sourcesApp(t, k, root)
	data, sig := k.signedSymbols(t, "librenms", builtEmbedded)
	a.workshop.releaseByTag = publishByTag(t, map[string]map[string][]byte{
		mibindex.ReleaseTag(builtEmbedded): {mibindex.SymbolsAsset("librenms"): data, mibindex.SymbolsAsset("librenms") + ".sig": sig},
	})

	if got := symbolsOf(t, a); got.State != symbolsAbsent {
		t.Errorf("before: %+v", got)
	}
	got, err := a.MibSymbolsFetch("librenms")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != symbolsKept || got.Built != builtEmbedded.Format(time.RFC3339) || got.Size != int64(len(data)) ||
		got.Modules != 1 || got.Symbols != 2 {
		t.Errorf("downloaded: %+v", got)
	}
	if got := symbolsOf(t, a); got.State != symbolsKept || got.Older || got.Size != int64(len(data)) {
		t.Errorf("listed: %+v", got)
	}
	// Started again on the same directory, they are still there.
	if got := symbolsOf(t, sourcesApp(t, k, root)); got.State != symbolsKept {
		t.Errorf("after a restart: %+v", got)
	}
	if _, err := a.MibSymbolsFetch("cisco"); err == nil {
		t.Error("downloaded the symbols of a source the index has not")
	}

	if got, err := a.MibSymbolsRemove("librenms"); err != nil || got.State != symbolsAbsent {
		t.Errorf("removed: %+v, %v", got, err)
	}
	dataPath, sigPath := a.symbolsPaths("librenms")
	for _, p := range []string{dataPath, sigPath} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
	if _, err := a.MibSymbolsRemove("../mib-index"); err == nil {
		t.Error("removed something for a source the index has not")
	}
}

// What sits in the directory is checked each time it is read: symbols
// changed there, or signed by another key, are set aside and said so.
func TestSymbolsThatNoLongerMatchTheirSignatureAreSetAside(t *testing.T) {
	k := newIndexKey(t)
	a := sourcesApp(t, k, t.TempDir())
	data, sig := k.signedSymbols(t, "librenms", builtEmbedded)
	os.MkdirAll(a.mibSymbolsDir(), 0o755)
	dataPath, sigPath := a.symbolsPaths("librenms")
	data[len(data)/2] ^= 1
	os.WriteFile(dataPath, data, 0o644)
	os.WriteFile(sigPath, sig, 0o644)
	if got := symbolsOf(t, a); got.State != symbolsSetAside || !strings.Contains(got.Problem, "signature") {
		t.Errorf("changed symbols: %+v", got)
	}
	// Another source's symbols, signed, under this one's name.
	other, otherSig := k.signedSymbols(t, "pysnmp", builtEmbedded)
	os.WriteFile(dataPath, other, 0o644)
	os.WriteFile(sigPath, otherSig, 0o644)
	if got := symbolsOf(t, a); got.State != symbolsSetAside || !strings.Contains(got.Problem, "pysnmp") {
		t.Errorf("another source's symbols: %+v", got)
	}
}

// A release from before the symbols has none: said, not failed. And symbols
// kept from an index older than the one answering still answer, said older.
func TestSymbolsFollowTheIndexAnswering(t *testing.T) {
	k := newIndexKey(t)
	a := sourcesApp(t, k, t.TempDir())
	data, sig := k.signedSymbols(t, "librenms", builtEmbedded)
	later, laterSig := k.signedIndex(t, builtLater)
	a.workshop.releaseByTag = publishByTag(t, map[string]map[string][]byte{
		mibindex.ReleaseTag(builtEmbedded): {mibindex.SymbolsAsset("librenms"): data, mibindex.SymbolsAsset("librenms") + ".sig": sig},
		mibindex.ReleaseTag(builtLater):    {mibindex.IndexAsset: later, mibindex.SignatureAsset: laterSig},
	})
	if _, err := a.MibSymbolsFetch("librenms"); err != nil {
		t.Fatal(err)
	}

	a.workshop.release = publish(t, later, laterSig)
	if got, err := a.MibIndexUpdate(); err != nil || !got.Updated {
		t.Fatalf("a newer index: %+v, %v", got, err)
	}
	if got := symbolsOf(t, a); got.State != symbolsKept || !got.Older || got.Built != builtEmbedded.Format(time.RFC3339) {
		t.Errorf("symbols of the index before: %+v", got)
	}
	got, err := a.MibSymbolsFetch("librenms")
	if err != nil || got.State != symbolsKept || !got.Older {
		t.Errorf("the newer index's release has no symbols, and the older ones stay: %+v, %v", got, err)
	}

	b := sourcesApp(t, k, t.TempDir())
	b.workshop.releaseByTag = a.workshop.releaseByTag
	b.workshop.release = a.workshop.release
	if _, err := b.MibIndexUpdate(); err != nil {
		t.Fatal(err)
	}
	if got, err := b.MibSymbolsFetch("librenms"); err != nil || got.State != symbolsUnpublished {
		t.Errorf("a release with no symbols: %+v, %v", got, err)
	}
	if _, err := os.Stat(b.mibSymbolsDir()); err == nil {
		t.Error("something was written")
	}
}
