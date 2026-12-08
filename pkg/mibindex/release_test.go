package mibindex

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
