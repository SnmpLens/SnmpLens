package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/mibindex"
)

// published is a release of SnmpLens/mib-index as the API describes it, with
// its two files.
type published struct {
	index, sig []byte
}

func (p *published) serve(t *testing.T) string {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			fmt.Fprintf(w, `{"tag_name":"index-test","assets":[{"name":"mib-index.gz","browser_download_url":"%[1]s/a/mib-index.gz"},`+
				`{"name":"mib-index.gz.sig","browser_download_url":"%[1]s/a/mib-index.gz.sig"}]}`, srv.URL)
		case "/a/mib-index.gz":
			w.Write(p.index)
		case "/a/mib-index.gz.sig":
			w.Write(p.sig)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/latest"
}

func signedIndex(t *testing.T, priv ed25519.PrivateKey, built time.Time) published {
	t.Helper()
	ix := &mibindex.Index{Built: built, Engine: "test",
		Sources: []mibindex.BuiltSource{{ID: "cisco", Repo: "cisco/cisco-mibs", Commit: strings.Repeat("a", 40)}}}
	var buf bytes.Buffer
	if err := ix.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	sig, err := mibindex.Sign(buf.Bytes(), hex.EncodeToString(priv))
	if err != nil {
		t.Fatal(err)
	}
	return published{index: buf.Bytes(), sig: sig}
}

func TestTheLatestIndexIsTakenIntoTheTreeOnceChecked(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	key := hex.EncodeToString(pub)
	dir := t.TempDir()
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	rel := signedIndex(t, priv, day)
	api := rel.serve(t)
	run := func() error {
		_, err := silently(t, func() error { return take([]string{"-dir", dir, "-api", api, "-key", key}) })
		return err
	}

	if err := run(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "mib-index.gz")); !bytes.Equal(got, rel.index) {
		t.Fatal("the index was not written")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "mib-index.gz.sig")); !bytes.Equal(got, rel.sig) {
		t.Fatal("the signature was not written")
	}
	// The same release again changes nothing.
	if err := run(); err != nil {
		t.Errorf("the same release: %v", err)
	}

	// An older one is refused, and the tree keeps what it has.
	rel = signedIndex(t, priv, day.Add(-time.Hour))
	api = rel.serve(t)
	if err := run(); err == nil || !strings.Contains(err.Error(), "never replaced by an older one") {
		t.Errorf("an older index: %v", err)
	}
	// A newer one signed with another key is refused too.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	rel = signedIndex(t, other, day.Add(time.Hour))
	api = rel.serve(t)
	if err := run(); err == nil {
		t.Error("took an index signed with a key the tree does not trust")
	}
	if got, _ := readIndex(filepath.Join(dir, "mib-index.gz")); got == nil || !got.Built.Equal(day) {
		t.Errorf("the tree's index changed: %v", got)
	}

	// A newer one, signed: taken.
	rel = signedIndex(t, priv, day.Add(time.Hour))
	api = rel.serve(t)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if got, _ := readIndex(filepath.Join(dir, "mib-index.gz")); got == nil || !got.Built.Equal(day.Add(time.Hour)) {
		t.Errorf("the newer index was not taken: %v", got)
	}
}
