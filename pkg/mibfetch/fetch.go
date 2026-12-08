// Package mibfetch fetches the files the MIB index names (pkg/mibindex) from
// the repositories it names, at the commit the index was built from, and
// checks each against the size and the SHA-256 the index carries.
//
// A file changed at its source since the index was built does not get in: its
// checksum is not the index's. That is the point of fetching at a commit
// rather than at a branch — and why a file of a source whose history was
// rewritten cannot be fetched until the index has been rebuilt.
//
// What is fetched is public, and so is what a fetch says about the person:
// which module of which collection they wanted. No OID of their network is
// sent anywhere; the index answered that question on the machine.
package mibfetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/mibindex"
)

// DefaultBase serves a repository's files as they are at a commit:
// <base>/<owner>/<repo>/<commit>/<path>.
const DefaultBase = "https://raw.githubusercontent.com"

// parallel is how many files are fetched at once.
const parallel = 4

// Fetcher fetches files.
type Fetcher struct {
	// Base is where files are read from: DefaultBase, or a test's server.
	Base   string
	Client *http.Client
}

// errRedirect refuses every redirect: the host serves a file at a commit
// directly, and a file that would come from anywhere else is not one the
// index names, whatever its checksum turns out to be.
var errRedirect = errors.New("redirected")

// New is a Fetcher of DefaultBase.
func New() *Fetcher {
	return &Fetcher{Base: DefaultBase, Client: &http.Client{
		Timeout:       time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errRedirect },
	}}
}

// File is one module's file, as the index describes it.
type File struct {
	Module mibindex.Module
	Data   []byte
}

// Why a file was not fetched.
const (
	ReasonNetwork  = "network"  // the request failed
	ReasonStatus   = "status"   // the host answered something else than the file
	ReasonSize     = "size"     // not the size the index says
	ReasonChecksum = "checksum" // not the bytes the index says
	ReasonSource   = "source"   // a source the index does not describe
)

// Problem is a file that was not fetched, or not the file the index names.
type Problem struct {
	Module string `json:"module"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

func (p *Problem) Error() string {
	return fmt.Sprintf("%s (%s: %s): %s", p.Module, p.Source, p.Path, p.Detail)
}

// Fetch fetches every module's file, a few at once, and fails on the first
// that cannot be fetched or is not the file the index names. A fetch is a
// module with what it imports, and part of that is not worth importing: the
// caller imports all of it or nothing.
func (f *Fetcher) Fetch(ctx context.Context, l *mibindex.Lookup, modules []mibindex.Module) ([]File, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := make([]File, len(modules))
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
		slots = make(chan struct{}, parallel)
	)
	fail := func(err error) {
		once.Do(func() { first = err; cancel() })
	}
	for i, m := range modules {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			data, err := f.one(ctx, l, m)
			if err != nil {
				fail(err)
				return
			}
			out[i] = File{Module: m, Data: data}
		}()
	}
	wg.Wait()
	if first != nil {
		return nil, first
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// URL is where a module's file is fetched from.
func (f *Fetcher) URL(src mibindex.BuiltSource, path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return f.Base + "/" + src.Repo + "/" + src.Commit + "/" + strings.Join(parts, "/")
}

func (f *Fetcher) one(ctx context.Context, l *mibindex.Lookup, m mibindex.Module) ([]byte, error) {
	problem := func(reason, format string, args ...any) error {
		return &Problem{Module: m.Name, Source: m.Source, Path: m.Path, Reason: reason, Detail: fmt.Sprintf(format, args...)}
	}
	src, ok := l.SourceOf(m.Source)
	if !ok {
		return nil, problem(ReasonSource, "the index does not describe the source %s", m.Source)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL(src, m.Path), nil)
	if err != nil {
		return nil, problem(ReasonNetwork, "%v", err)
	}
	req.Header.Set("User-Agent", "SnmpLens")
	resp, err := f.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, problem(ReasonNetwork, "%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, problem(ReasonStatus, "%s answered %s", req.URL.Host, resp.Status)
	}
	if resp.ContentLength > m.Size {
		return nil, problem(ReasonSize, "%d bytes, where the index says %d", resp.ContentLength, m.Size)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, m.Size+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, problem(ReasonNetwork, "%v", err)
	}
	switch n := int64(len(data)); {
	case n > m.Size:
		return nil, problem(ReasonSize, "more than the %d bytes the index says", m.Size)
	case n < m.Size:
		return nil, problem(ReasonSize, "%d bytes, where the index says %d", n, m.Size)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != m.SHA256 {
		return nil, problem(ReasonChecksum, "not the file the index names: its SHA-256 is %s", hex.EncodeToString(sum[:]))
	}
	return data, nil
}
