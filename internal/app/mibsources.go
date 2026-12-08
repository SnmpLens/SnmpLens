package app

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/mibindex"
)

// The MIB Workshop's sources (design/mib-workshop.md, step 5): which the
// person asks and in what order, the index answering, a newer one downloaded,
// and where the files of the MIB folder came from.

// mibIndexDirName holds an index downloaded since this build was made: a
// sibling of the MIB folder, never inside it, which would load it as a MIB.
const mibIndexDirName = "mib-index"

// mibIndexUpdateTimeout bounds downloading an index: 1.6 MB and its signature.
const mibIndexUpdateTimeout = 3 * time.Minute

// Where the index answering comes from.
const (
	indexEmbedded   = "embedded"
	indexDownloaded = "downloaded"
)

// MibSourcePrefs are the sources the person asks, as the renderer keeps them
// with its settings (stores/mibSources.js) and gives them with every
// question. Both lists are absent-means-yes: a source neither names is asked,
// after the others.
type MibSourcePrefs struct {
	// Order is the order the copies of one module are preferred in, after a
	// copy the engine reads without an error. A source it does not name
	// comes after those it does, in the index's order: a source a newer index
	// adds is asked, last.
	Order []string `json:"order"`
	// Off are the sources switched off: never offered, never fetched from.
	Off []string `json:"off"`
}

// asked lists the index's sources these preferences ask, preferred first.
// Never nil: an empty list asks none (mibindex.Lookup's ranking).
func (p MibSourcePrefs) asked(ix *mibindex.Index) []string {
	off := map[string]bool{}
	for _, id := range p.Off {
		off[id] = true
	}
	known := map[string]bool{}
	for _, s := range ix.Sources {
		known[s.ID] = true
	}
	out := []string{}
	seen := map[string]bool{}
	add := func(id string) {
		if known[id] && !off[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range p.Order {
		add(id)
	}
	for _, s := range ix.Sources {
		add(s.ID)
	}
	return out
}

// heldIndex is the index answering: the one this build carries, or a newer
// one downloaded since. Its bytes are kept, compressed and checked, so the
// settings can count it without decoding it; the lookup is decoded on first
// use.
type heldIndex struct {
	data   []byte
	header *mibindex.Index
	origin string
	// embeddedBuilt is when the index this build carries was built.
	embeddedBuilt time.Time
	// problem says why an index downloaded is not the one answering.
	problem string
	lookup  func() (*mibindex.Lookup, error)
	counts  func() (map[string]int, error)
}

func newHeldIndex(data []byte, header *mibindex.Index, origin string, embeddedBuilt time.Time, decode func() (*mibindex.Lookup, error)) *heldIndex {
	return &heldIndex{
		data: data, header: header, origin: origin, embeddedBuilt: embeddedBuilt,
		lookup: sync.OnceValues(decode),
		counts: sync.OnceValues(func() (map[string]int, error) {
			_, counts, err := mibindex.Count(data)
			return counts, err
		}),
	}
}

func (a *App) mibIndexDir() string {
	return filepath.Join(filepath.Dir(a.persistentMibDir), mibIndexDirName)
}

func (a *App) embeddedIndexFiles() (data, signature []byte) {
	if a.workshop.embedded != nil {
		return a.workshop.embedded()
	}
	return mibindex.EmbeddedFiles()
}

// heldMibIndex is the index answering, chosen on first use.
func (a *App) heldMibIndex() (*heldIndex, error) {
	a.workshop.indexMu.Lock()
	defer a.workshop.indexMu.Unlock()
	if a.workshop.index == nil {
		h, err := a.chooseMibIndex()
		if err != nil {
			return nil, err
		}
		a.workshop.index = h
	}
	return a.workshop.index, nil
}

// chooseMibIndex takes the newer of the index this build carries and the one
// downloaded, if any. A downloaded index is checked against the index's key
// every time it is read, since anything able to write the configuration
// directory can write it; one that fails is set aside with what failed, and
// the embedded one answers.
func (a *App) chooseMibIndex() (*heldIndex, error) {
	data, _ := a.embeddedIndexFiles()
	head, err := mibindex.Header(data)
	if err != nil {
		return nil, fmt.Errorf("the MIB index this build carries: %w", err)
	}
	decodeEmbedded := mibindex.Embedded
	if a.workshop.embedded != nil {
		decodeEmbedded = func() (*mibindex.Lookup, error) { return decodeLookup(data) }
	}
	embedded := newHeldIndex(data, head, indexEmbedded, head.Built, decodeEmbedded)

	dir := a.mibIndexDir()
	dl, err := os.ReadFile(filepath.Join(dir, mibindex.IndexAsset))
	if errors.Is(err, fs.ErrNotExist) {
		return embedded, nil
	}
	setAside := func(err error) (*heldIndex, error) {
		log.Printf("MIB index: the one downloaded is not used: %v", err)
		embedded.problem = err.Error()
		return embedded, nil
	}
	if err != nil {
		return setAside(err)
	}
	sig, err := os.ReadFile(filepath.Join(dir, mibindex.SignatureAsset))
	if err != nil {
		return setAside(err)
	}
	if err := mibindex.Verify(dl, sig, a.workshop.keys...); err != nil {
		return setAside(err)
	}
	dlHead, err := mibindex.Header(dl)
	if err != nil {
		return setAside(err)
	}
	if !dlHead.Built.After(head.Built) {
		// This build carries a newer one: SnmpLens was updated since.
		return embedded, nil
	}
	return newHeldIndex(dl, dlHead, indexDownloaded, head.Built, func() (*mibindex.Lookup, error) { return decodeLookup(dl) }), nil
}

func decodeLookup(data []byte) (*mibindex.Lookup, error) {
	ix, err := mibindex.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return mibindex.NewLookup(ix), nil
}

// MibIndexInfo is the index answering and its sources, for the settings.
type MibIndexInfo struct {
	// Built is when the index answering was built, RFC 3339; Origin says
	// whether this build carries it or it was downloaded since.
	Built  string `json:"built"`
	Origin string `json:"origin"`
	// EmbeddedBuilt is when the index this build carries was built.
	EmbeddedBuilt string `json:"embeddedBuilt"`
	// Problem says why an index downloaded is not the one answering.
	Problem string           `json:"problem,omitempty"`
	Sources []MibIndexSource `json:"sources"`
}

// MibIndexSource is one source as the index read it.
type MibIndexSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Repo string `json:"repo"`
	URL  string `json:"url"`
	// Licence is what the source says of its files; empty for a source a
	// newer index added that this build does not declare.
	Licence string `json:"licence"`
	// Commit is the commit the index read, which a file is fetched at.
	Commit  string `json:"commit"`
	Modules int    `json:"modules"`
}

// MibIndexSources describes the index answering and its sources, in the
// index's order. It counts the modules from the compressed index without
// decoding it, so opening the settings does not cost what a search does.
func (a *App) MibIndexSources() (MibIndexInfo, error) {
	h, err := a.heldMibIndex()
	if err != nil {
		return MibIndexInfo{}, err
	}
	counts, err := h.counts()
	if err != nil {
		return MibIndexInfo{}, err
	}
	declared := map[string]mibindex.Source{}
	for _, s := range mibindex.Sources() {
		declared[s.ID] = s
	}
	out := MibIndexInfo{
		Built: h.header.Built.Format(time.RFC3339), Origin: h.origin,
		EmbeddedBuilt: h.embeddedBuilt.Format(time.RFC3339), Problem: h.problem, Sources: []MibIndexSource{},
	}
	for _, s := range h.header.Sources {
		d := declared[s.ID]
		out.Sources = append(out.Sources, MibIndexSource{
			ID: s.ID, Name: cmp.Or(d.Name, s.ID), Repo: s.Repo, URL: cmp.Or(d.URL, "https://github.com/"+s.Repo),
			Licence: d.Licence, Commit: s.Commit, Modules: counts[s.ID],
		})
	}
	return out, nil
}

// MibIndexUpdateResult is what asking for a newer index did.
type MibIndexUpdateResult struct {
	// Updated: the latest release was newer than the index answering, and
	// answers now.
	Updated bool `json:"updated"`
	// Built is when the index answering now was built, and Latest when the
	// latest release's was, RFC 3339.
	Built  string `json:"built"`
	Latest string `json:"latest"`
}

// MibIndexUpdate downloads SnmpLens/mib-index's latest release and, once its
// signature is checked against the index's key, keeps it beside the MIB
// folder and answers from it — unless it is not newer than the index
// answering: a signature says who made an index, not that it is the latest.
func (a *App) MibIndexUpdate() (MibIndexUpdateResult, error) {
	a.workshop.updating.Lock()
	defer a.workshop.updating.Unlock()
	h, err := a.heldMibIndex()
	if err != nil {
		return MibIndexUpdateResult{}, err
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, mibIndexUpdateTimeout)
	defer cancel()
	rel, err := mibindex.FetchLatest(ctx, a.workshop.client, cmp.Or(a.workshop.release, mibindex.LatestRelease), a.workshop.keys...)
	if err != nil {
		return MibIndexUpdateResult{}, err
	}
	out := MibIndexUpdateResult{Built: h.header.Built.Format(time.RFC3339), Latest: rel.Index.Built.Format(time.RFC3339)}
	if !rel.Index.Built.After(h.header.Built) {
		return out, nil
	}
	dir := a.mibIndexDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return out, err
	}
	// The signature last: a crash between the two leaves an index its
	// signature does not match, which is set aside at the next start, never
	// one taken on an old signature.
	if err := writeFileAtomic(filepath.Join(dir, mibindex.IndexAsset), rel.Data); err != nil {
		return out, err
	}
	if err := writeFileAtomic(filepath.Join(dir, mibindex.SignatureAsset), rel.Signature); err != nil {
		return out, err
	}
	lookup := mibindex.NewLookup(rel.Index)
	next := newHeldIndex(rel.Data, rel.Index, indexDownloaded, h.embeddedBuilt, func() (*mibindex.Lookup, error) { return lookup, nil })
	a.workshop.indexMu.Lock()
	a.workshop.index = next
	a.workshop.indexMu.Unlock()
	log.Printf("MIB index: took %s, built %s", rel.Tag, out.Latest)
	out.Updated, out.Built = true, out.Latest
	return out, nil
}

// MibOrigin is where a file of the MIB folder came from: a source holding
// the very same file.
type MibOrigin struct {
	File       string `json:"file"`
	Source     string `json:"source"`
	SourceName string `json:"sourceName"`
	// Path is the file in the source's repository.
	Path string `json:"path"`
	// Also names the other sources holding the same file.
	Also []string `json:"also,omitempty"`
}

// ListMibOrigins says, for each file of the MIB folder that is a copy of a
// source's, which source holds it. It compares checksums, so it needs no
// record of what was fetched: a file fetched by the Workshop is found, and so
// is one somebody downloaded by hand from the same source; a file edited
// since is not, and is no longer theirs. The index is read as it streams,
// keeping only the modules whose checksum is the library's.
func (a *App) ListMibOrigins() ([]MibOrigin, error) {
	out := []MibOrigin{}
	names, err := mib.ListMibFiles(a.persistentMibDir)
	if err != nil {
		return out, nil
	}
	byHash := map[string][]string{}
	for _, name := range names {
		path, err := mib.SafeMibPath(a.persistentMibDir, name)
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(raw)
		key := hex.EncodeToString(sum[:])
		byHash[key] = append(byHash[key], name)
	}
	if len(byHash) == 0 {
		return out, nil
	}
	h, err := a.heldMibIndex()
	if err != nil {
		return out, err
	}
	sums := map[string]bool{}
	for k := range byHash {
		sums[k] = true
	}
	ix, err := mibindex.WithChecksums(h.data, sums)
	if err != nil {
		return out, err
	}
	names2 := sourceNames()
	found := map[string]*MibOrigin{}
	var order []string
	for _, m := range ix.Modules {
		for _, file := range byHash[m.SHA256] {
			if o := found[file]; o != nil {
				if o.Source != m.Source {
					o.Also = append(o.Also, cmp.Or(names2[m.Source], m.Source))
				}
				continue
			}
			found[file] = &MibOrigin{File: file, Source: m.Source, SourceName: cmp.Or(names2[m.Source], m.Source), Path: m.Path}
			order = append(order, file)
		}
	}
	for _, file := range order {
		out = append(out, *found[file])
	}
	return out, nil
}
