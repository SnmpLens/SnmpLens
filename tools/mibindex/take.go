package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"SnmpLens/pkg/mibindex"
)

// latestRelease is SnmpLens/mib-index's latest release, which is what a copy
// of SnmpLens reads too.
const latestRelease = "https://api.github.com/repos/SnmpLens/mib-index/releases/latest"

const (
	indexAsset = "mib-index.gz"
	sigAsset   = "mib-index.gz.sig"
)

// take writes the latest published index into dir, once it has checked it.
func take(args []string) error {
	fs := flag.NewFlagSet("take", flag.ExitOnError)
	dir := fs.String("dir", filepath.Join("pkg", "mibindex", "index"), "where the tree keeps the index it embeds")
	key := fs.String("key", "", "a public key in hex, instead of the ones this tree embeds")
	api := fs.String("api", latestRelease, "the release to take")
	fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	body, err := get(ctx, *api, 1<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return fmt.Errorf("the release: %w", err)
	}
	urls := map[string]string{}
	for _, a := range rel.Assets {
		urls[a.Name] = a.URL
	}
	if urls[indexAsset] == "" || urls[sigAsset] == "" {
		return fmt.Errorf("release %s has no %s and %s", rel.TagName, indexAsset, sigAsset)
	}
	data, err := get(ctx, urls[indexAsset], mibindex.MaxDecoded)
	if err != nil {
		return err
	}
	sig, err := get(ctx, urls[sigAsset], 4<<10)
	if err != nil {
		return err
	}
	var keys []string
	if *key != "" {
		keys = []string{*key}
	}
	if err := mibindex.Verify(data, sig, keys...); err != nil {
		return fmt.Errorf("release %s: %w", rel.TagName, err)
	}
	ix, err := mibindex.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("release %s: %w", rel.TagName, err)
	}

	indexPath := filepath.Join(*dir, indexAsset)
	if old, err := readIndex(indexPath); err == nil {
		if current, _ := os.ReadFile(indexPath); bytes.Equal(current, data) {
			fmt.Printf("%s is already %s, built %s\n", indexPath, rel.TagName, ix.Built.Format(time.RFC3339))
			return nil
		}
		if !ix.Built.After(old.Built) {
			return fmt.Errorf("release %s was built %s, and the index in the tree %s: an index is never replaced by an older one",
				rel.TagName, ix.Built.Format(time.RFC3339), old.Built.Format(time.RFC3339))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The signature last: a tree holding the new index and the old signature
	// fails its test, never the other way round unnoticed.
	if err := writeAtomically(indexPath, data); err != nil {
		return err
	}
	if err := writeAtomically(filepath.Join(*dir, sigAsset), sig); err != nil {
		return err
	}
	fmt.Printf("took %s, built %s: %d modules from %d sources\n", rel.TagName, ix.Built.Format(time.RFC3339), len(ix.Modules), len(ix.Sources))
	return nil
}

// get reads a URL, refusing more than limit bytes.
func get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SnmpLens-mibindex")
	resp, err := http.DefaultClient.Do(req)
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

func writeAtomically(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
