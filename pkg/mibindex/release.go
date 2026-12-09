package mibindex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// LatestRelease is SnmpLens/mib-index's latest release: what a copy of
// SnmpLens downloads when asked for a newer index, and what the tree takes
// before a release (tools/mibindex take). Never this repository's releases,
// whose latest is what the updater reads.
const LatestRelease = "https://api.github.com/repos/SnmpLens/mib-index/releases/latest"

// The assets a release of the index carries.
const (
	IndexAsset     = "mib-index.gz"
	SignatureAsset = "mib-index.gz.sig"
)

// SymbolsAsset is the asset of a release holding one source's symbols, beside
// the light index and built with it; its signature is the same name + ".sig".
func SymbolsAsset(source string) string { return "mib-symbols-" + source + ".gz" }

// Release is an index as a release published it, its signature checked and
// its content decoded.
type Release struct {
	Tag       string
	Data      []byte
	Signature []byte
	Index     *Index
}

// FetchLatest downloads the release api describes (LatestRelease, unless a
// test serves another), checks its signature against keys — PublicKeys when
// none are given — and decodes it. A release that fails either is refused
// whole.
func FetchLatest(ctx context.Context, client *http.Client, api string, keys ...string) (Release, error) {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	body, err := get(ctx, client, api, 1<<20)
	if err != nil {
		return Release{}, err
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return Release{}, fmt.Errorf("the release: %w", err)
	}
	urls := map[string]string{}
	for _, a := range rel.Assets {
		urls[a.Name] = a.URL
	}
	if urls[IndexAsset] == "" || urls[SignatureAsset] == "" {
		return Release{}, fmt.Errorf("release %s has no %s and %s", rel.TagName, IndexAsset, SignatureAsset)
	}
	data, err := get(ctx, client, urls[IndexAsset], MaxDecoded)
	if err != nil {
		return Release{}, err
	}
	sig, err := get(ctx, client, urls[SignatureAsset], 4<<10)
	if err != nil {
		return Release{}, err
	}
	if err := Verify(data, sig, keys...); err != nil {
		return Release{}, fmt.Errorf("release %s: %w", rel.TagName, err)
	}
	ix, err := Decode(bytes.NewReader(data))
	if err != nil {
		return Release{}, fmt.Errorf("release %s: %w", rel.TagName, err)
	}
	return Release{Tag: rel.TagName, Data: data, Signature: sig, Index: ix}, nil
}

// get reads a URL, refusing more than limit bytes. A release's assets are
// served through a redirect to GitHub's storage, which is followed: what
// arrives is checked against the signature, wherever it came from.
func get(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SnmpLens-mibindex")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: more than %d bytes", url, limit)
	}
	return data, nil
}
