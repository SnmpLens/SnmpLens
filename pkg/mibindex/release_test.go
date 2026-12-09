package mibindex

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// release serves a release of the index the way GitHub does: the API's
// description, and assets behind a redirect.
func release(t *testing.T, data, sig []byte) string {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/latest", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"index-1","assets":[` +
			`{"name":"mib-index.gz","browser_download_url":"` + srv.URL + `/download/mib-index.gz"},` +
			`{"name":"mib-index.gz.sig","browser_download_url":"` + srv.URL + `/download/mib-index.gz.sig"}]}`))
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/storage/"+strings.TrimPrefix(r.URL.Path, "/download/"), http.StatusFound)
	})
	mux.HandleFunc("/storage/mib-index.gz", func(w http.ResponseWriter, _ *http.Request) { w.Write(data) })
	mux.HandleFunc("/storage/mib-index.gz.sig", func(w http.ResponseWriter, _ *http.Request) { w.Write(sig) })
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/latest"
}

func TestTheLatestReleaseIsCheckedBeforeItIsRead(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	key := hex.EncodeToString(pub)
	data := encode(t, sample())
	sig, err := Sign(data, hex.EncodeToString(priv))
	if err != nil {
		t.Fatal(err)
	}

	rel, err := FetchLatest(context.Background(), nil, release(t, data, sig), key)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Tag != "index-1" || !bytes.Equal(rel.Data, data) || len(rel.Index.Modules) != 3 {
		t.Errorf("release = %s, %d bytes, %d modules", rel.Tag, len(rel.Data), len(rel.Index.Modules))
	}

	// Signed by another key, or the index changed after signing: refused.
	_, other, _ := ed25519.GenerateKey(nil)
	otherSig, _ := Sign(data, hex.EncodeToString(other))
	if _, err := FetchLatest(context.Background(), nil, release(t, data, otherSig), key); err == nil {
		t.Error("a release signed by another key was read")
	}
	changed := encode(t, func() *Index { ix := sample(); ix.Modules[0].Size++; return ix }())
	if _, err := FetchLatest(context.Background(), nil, release(t, changed, sig), key); err == nil {
		t.Error("an index changed after signing was read")
	}
	// The keys this build embeds do not know the test key.
	if _, err := FetchLatest(context.Background(), nil, release(t, data, sig)); err == nil {
		t.Error("a release signed by a key this build does not embed was read")
	}
}

// releaseWith serves one release by its tag, the way GitHub does: the API's
// description of it, with each file's size, and the files behind a redirect.
func releaseWith(t *testing.T, tag string, files map[string][]byte) string {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/tags/"+tag, func(w http.ResponseWriter, _ *http.Request) {
		var assets []string
		for name, data := range files {
			assets = append(assets, fmt.Sprintf(`{"name":%q,"size":%d,"browser_download_url":%q}`, name, len(data), srv.URL+"/download/"+name))
		}
		fmt.Fprintf(w, `{"tag_name":%q,"assets":[%s]}`, tag, strings.Join(assets, ","))
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/storage/"+strings.TrimPrefix(r.URL.Path, "/download/"), http.StatusFound)
	})
	mux.HandleFunc("/storage/", func(w http.ResponseWriter, r *http.Request) {
		w.Write(files[strings.TrimPrefix(r.URL.Path, "/storage/")])
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/tags/" + tag
}

// The tag is how a copy finds the release its index came from: mib-index.yml
// names it after the time the index was built.
func TestAReleaseIsTaggedByTheTimeItsIndexWasBuilt(t *testing.T) {
	if got := ReleaseTag(time.Date(2026, 12, 8, 18, 16, 47, 0, time.UTC)); got != "index-20261208-181647" {
		t.Errorf("tag %s", got)
	}
}

func TestASourcesSymbolsAreCheckedBeforeTheyAreKept(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	key := hex.EncodeToString(pub)
	file := sampleSymbols()
	data := encodeSymbols(t, file)
	sig, err := Sign(data, hex.EncodeToString(priv))
	if err != nil {
		t.Fatal(err)
	}
	tag := ReleaseTag(file.Built)
	files := map[string][]byte{IndexAsset: []byte("x"), SymbolsAsset("cisco"): data, SymbolsAsset("cisco") + ".sig": sig}
	api := releaseWith(t, tag, files)

	rel, err := FetchSymbols(context.Background(), nil, api, "cisco", file.Built, key)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Tag != tag || !bytes.Equal(rel.Data, data) || rel.Modules != 3 || rel.Count != 13 || rel.Header.Source.ID != "cisco" || rel.Header.Modules != nil {
		t.Errorf("release %s: %d modules, %d symbols, header %+v", rel.Tag, rel.Modules, rel.Count, rel.Header)
	}
	described, err := DescribeRelease(context.Background(), nil, api)
	if err != nil || described.asset(SymbolsAsset("cisco")) == nil || described.asset(SymbolsAsset("cisco")).Size != int64(len(data)) {
		t.Errorf("described as %+v, %v", described, err)
	}

	// Another source's symbols, asked for or served: not these.
	if _, err := FetchSymbols(context.Background(), nil, api, "pysnmp", file.Built, key); !errors.Is(err, ErrNoSymbols) {
		t.Errorf("a source the release has no symbols of: %v", err)
	}
	other := map[string][]byte{SymbolsAsset("pysnmp"): data, SymbolsAsset("pysnmp") + ".sig": sig}
	if _, err := FetchSymbols(context.Background(), nil, releaseWith(t, tag, other), "pysnmp", file.Built, key); err == nil ||
		!strings.Contains(err.Error(), "the symbols of cisco") {
		t.Errorf("cisco's symbols served as pysnmp's: %v", err)
	}
	// Built with another index: they belong to that one.
	if _, err := FetchSymbols(context.Background(), nil, api, "cisco", file.Built.Add(time.Hour), key); err == nil {
		t.Error("symbols of another build were taken")
	}
	// Signed by another key, or changed after signing.
	_, otherKey, _ := ed25519.GenerateKey(nil)
	otherSig, _ := Sign(data, hex.EncodeToString(otherKey))
	signedElsewhere := map[string][]byte{SymbolsAsset("cisco"): data, SymbolsAsset("cisco") + ".sig": otherSig}
	if _, err := FetchSymbols(context.Background(), nil, releaseWith(t, tag, signedElsewhere), "cisco", file.Built, key); err == nil {
		t.Error("symbols signed by another key were taken")
	}
	// A release from before the symbols.
	if _, err := FetchSymbols(context.Background(), nil, releaseWith(t, tag, map[string][]byte{IndexAsset: []byte("x")}), "cisco", file.Built, key); !errors.Is(err, ErrNoSymbols) {
		t.Errorf("a release with no symbols: %v", err)
	}
}
