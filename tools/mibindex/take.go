package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"SnmpLens/pkg/mibindex"
)

// take writes the latest published index into dir, once it has checked it.
func take(args []string) error {
	fs := flag.NewFlagSet("take", flag.ExitOnError)
	dir := fs.String("dir", filepath.Join("pkg", "mibindex", "index"), "where the tree keeps the index it embeds")
	key := fs.String("key", "", "a public key in hex, instead of the ones this tree embeds")
	api := fs.String("api", mibindex.LatestRelease, "the release to take")
	fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var keys []string
	if *key != "" {
		keys = []string{*key}
	}
	rel, err := mibindex.FetchLatest(ctx, http.DefaultClient, *api, keys...)
	if err != nil {
		return err
	}
	data, sig, ix := rel.Data, rel.Signature, rel.Index

	indexPath := filepath.Join(*dir, mibindex.IndexAsset)
	if old, err := readIndex(indexPath); err == nil {
		if current, _ := os.ReadFile(indexPath); bytes.Equal(current, data) {
			fmt.Printf("%s is already %s, built %s\n", indexPath, rel.Tag, ix.Built.Format(time.RFC3339))
			return nil
		}
		if !ix.Built.After(old.Built) {
			return fmt.Errorf("release %s was built %s, and the index in the tree %s: an index is never replaced by an older one",
				rel.Tag, ix.Built.Format(time.RFC3339), old.Built.Format(time.RFC3339))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The signature last: a tree holding the new index and the old signature
	// fails its test, never the other way round unnoticed.
	if err := writeAtomically(indexPath, data); err != nil {
		return err
	}
	if err := writeAtomically(filepath.Join(*dir, mibindex.SignatureAsset), sig); err != nil {
		return err
	}
	fmt.Printf("took %s, built %s: %d modules from %d sources\n", rel.Tag, ix.Built.Format(time.RFC3339), len(ix.Modules), len(ix.Sources))
	return nil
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
