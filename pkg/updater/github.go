package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// github is the releases of this repository, there where they are published.
type github struct {
	owner, repo string
	client      *http.Client
	// tag is the release that is wanted, "" for the latest.
	tag string
	rel ghRelease
}

// Published is the source that gives a version from GitHub, "" for the latest there is.
func (s *Service) Published(version string) Source {
	if version != "" {
		version = normalizeVersion(version)
	}
	return &github{owner: s.owner, repo: s.repo, client: s.client, tag: version}
}

// ghRelease is the subset of the GitHub "release" object we consume.
type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt string    `json:"published_at"`
	Prerelease  bool      `json:"prerelease"`
	Draft       bool      `json:"draft"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// assetURL returns the download URL of the named asset, or "" if absent.
func (r *ghRelease) assetURL(name string) string {
	for _, a := range r.Assets {
		if a.Name == name {
			return a.BrowserDownloadURL
		}
	}
	return ""
}

// Latest asks the GitHub REST API for the release: the latest published one, neither a
// draft nor a pre-release, or the one that is wanted.
func (g *github) Latest(ctx context.Context) (Release, error) {
	at := "latest"
	if g.tag != "" {
		at = "tags/" + url.PathEscape(g.tag)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/%s", g.owner, g.repo, at), nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "SnmpLens-updater")

	resp, err := g.client.Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("contacting GitHub: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return Release{}, fmt.Errorf("GitHub API returned %s: %s", resp.Status, body)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&g.rel); err != nil {
		return Release{}, fmt.Errorf("decoding release: %w", err)
	}
	r := Release{Version: g.rel.TagName, Notes: g.rel.Body, URL: g.rel.HTMLURL, PublishedAt: g.rel.PublishedAt}
	for _, a := range g.rel.Assets {
		r.Files = append(r.Files, a.Name)
	}
	return r, nil
}

// Open downloads one of its files.
func (g *github) Open(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	at := g.rel.assetURL(name)
	if at == "" {
		return nil, 0, fmt.Errorf("the release %s has no %s", g.rel.TagName, name)
	}
	if err := checkReleaseHost(at); err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "SnmpLens-updater")
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, 0, fmt.Errorf("downloading %s: unexpected status %s", name, resp.Status)
	}
	return resp.Body, resp.ContentLength, nil
}
