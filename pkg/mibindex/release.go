package mibindex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	if !releaseFilesReadable {
		return Release{}, ErrReleaseFilesUnreadable
	}
	client = orDefault(client)
	rel, err := describe(ctx, client, api)
	if err != nil {
		return Release{}, err
	}
	index, signature := rel.asset(IndexAsset), rel.asset(SignatureAsset)
	if index == nil || signature == nil {
		return Release{}, fmt.Errorf("release %s has no %s and %s", rel.Tag, IndexAsset, SignatureAsset)
	}
	data, err := get(ctx, client, index.URL, MaxDecoded)
	if err != nil {
		return Release{}, err
	}
	sig, err := get(ctx, client, signature.URL, 4<<10)
	if err != nil {
		return Release{}, err
	}
	if err := Verify(data, sig, keys...); err != nil {
		return Release{}, fmt.Errorf("release %s: %w", rel.Tag, err)
	}
	ix, err := Decode(bytes.NewReader(data))
	if err != nil {
		return Release{}, fmt.Errorf("release %s: %w", rel.Tag, err)
	}
	return Release{Tag: rel.Tag, Data: data, Signature: sig, Index: ix}, nil
}

// ErrReleaseFilesUnreadable is a download a page cannot make
// (releaseFilesReadable): said as what it is, rather than as the browser's
// "Failed to fetch", which reads as a network that is down.
var ErrReleaseFilesUnreadable = errors.New("a web page cannot download the index's files: GitHub serves them without the header that lets a page read them. The desktop application downloads them")

// ReleaseByTag is where the API describes one release of the index, by tag.
const ReleaseByTag = "https://api.github.com/repos/SnmpLens/mib-index/releases/tags/"

// ReleaseTag is the tag of the release that published an index built at
// built: mib-index.yml tags each release by the time its index was built.
func ReleaseTag(built time.Time) string { return "index-" + built.UTC().Format("20060102-150405") }

// maxSymbolsDownload bounds a file of symbols as it arrives, compressed:
// pysnmp's was 8 MB.
const maxSymbolsDownload = 64 << 20

// ErrNoSymbols is a release published before the symbols were, or without
// the source asked for.
var ErrNoSymbols = errors.New("no symbols in this release of the index")

// SymbolsRelease is a source's symbols as a release published them, its
// signature checked and every line of it read.
type SymbolsRelease struct {
	Tag             string
	Data, Signature []byte
	// Header is the file's header, with no modules; Modules and Count are
	// how many modules and symbols it holds.
	Header         *Symbols
	Modules, Count int
}

// FetchSymbols downloads source's symbols from the release api describes —
// ReleaseByTag + ReleaseTag(built), unless a test serves another — checks
// their signature against keys and reads them whole, keeping nothing but
// their counts. A file of symbols belongs to the index it was built with, so
// one naming another source or another build is refused.
func FetchSymbols(ctx context.Context, client *http.Client, api, source string, built time.Time, keys ...string) (SymbolsRelease, error) {
	if !releaseFilesReadable {
		return SymbolsRelease{}, ErrReleaseFilesUnreadable
	}
	client = orDefault(client)
	rel, err := describe(ctx, client, api)
	if err != nil {
		return SymbolsRelease{}, err
	}
	file, signature := rel.asset(SymbolsAsset(source)), rel.asset(SymbolsAsset(source)+".sig")
	if file == nil || signature == nil {
		return SymbolsRelease{}, fmt.Errorf("release %s: %w for %s", rel.Tag, ErrNoSymbols, source)
	}
	data, err := get(ctx, client, file.URL, maxSymbolsDownload)
	if err != nil {
		return SymbolsRelease{}, err
	}
	sig, err := get(ctx, client, signature.URL, 4<<10)
	if err != nil {
		return SymbolsRelease{}, err
	}
	out, err := CheckSymbols(data, sig, source, built, keys...)
	if err != nil {
		return SymbolsRelease{}, fmt.Errorf("release %s: %w", rel.Tag, err)
	}
	out.Tag = rel.Tag
	return out, nil
}

// CheckSymbols checks a file of symbols against its signature and the keys,
// reads every line of it, and refuses one that is not source's, or not from
// the build of built when built is given. It is how a file is checked when
// it arrives and every time it is read again.
func CheckSymbols(data, sig []byte, source string, built time.Time, keys ...string) (SymbolsRelease, error) {
	if err := Verify(data, sig, keys...); err != nil {
		return SymbolsRelease{}, err
	}
	out := SymbolsRelease{Data: data, Signature: sig}
	head, err := ReadSymbols(bytes.NewReader(data), func(m SymbolModule) error {
		out.Modules++
		out.Count += len(m.Symbols)
		return nil
	})
	if err != nil {
		return SymbolsRelease{}, err
	}
	if head.Source.ID != source {
		return SymbolsRelease{}, fmt.Errorf("the symbols of %s, where %s's were asked for", head.Source.ID, source)
	}
	if !built.IsZero() && !head.Built.Equal(built) {
		return SymbolsRelease{}, fmt.Errorf("symbols built with the index of %s, not %s",
			head.Built.Format(time.RFC3339), built.UTC().Format(time.RFC3339))
	}
	out.Header = head
	return out, nil
}

// ReleaseAsset is a file a release carries, as its description gives it.
type ReleaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// PublishedRelease is a release as the API describes it.
type PublishedRelease struct {
	Tag    string         `json:"tag_name"`
	Assets []ReleaseAsset `json:"assets"`
}

func (r PublishedRelease) asset(name string) *ReleaseAsset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// DescribeRelease reads what the API says of a release — its tag and its
// files with their sizes — and downloads none of them.
func DescribeRelease(ctx context.Context, client *http.Client, api string) (PublishedRelease, error) {
	return describe(ctx, orDefault(client), api)
}

func describe(ctx context.Context, client *http.Client, api string) (PublishedRelease, error) {
	var rel PublishedRelease
	body, err := get(ctx, client, api, 1<<20)
	if err != nil {
		return rel, err
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return rel, fmt.Errorf("the release: %w", err)
	}
	return rel, nil
}

func orDefault(client *http.Client) *http.Client {
	if client == nil {
		return &http.Client{Timeout: 2 * time.Minute}
	}
	return client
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
