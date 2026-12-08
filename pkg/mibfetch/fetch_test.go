package mibfetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/pkg/mibindex"
)

var commit = strings.Repeat("c", 40)

// repository serves files by the path a request names, decoded, and counts
// the requests.
type repository struct {
	files    map[string][]byte
	requests atomic.Int32
}

func (r *repository) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.requests.Add(1)
	switch req.URL.Path {
	case "/elsewhere":
		w.Write([]byte("a file from somewhere else"))
		return
	case "/o/a/" + commit + "/moved":
		http.Redirect(w, req, "/elsewhere", http.StatusFound)
		return
	}
	data, ok := r.files[req.URL.Path]
	if !ok {
		http.NotFound(w, req)
		return
	}
	w.Write(data)
}

func module(name, path string, data []byte) mibindex.Module {
	sum := sha256.Sum256(data)
	return mibindex.Module{Source: "a", Name: name, Path: path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}
}

func setup(t *testing.T, modules ...mibindex.Module) (*Fetcher, *mibindex.Lookup, *repository) {
	t.Helper()
	repo := &repository{files: map[string][]byte{}}
	srv := httptest.NewServer(repo)
	t.Cleanup(srv.Close)
	f := New()
	f.Base = srv.URL
	ix := &mibindex.Index{Built: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), Engine: "test",
		Sources: []mibindex.BuiltSource{{ID: "a", Repo: "o/a", Commit: commit}}, Modules: modules}
	return f, mibindex.NewLookup(ix), repo
}

func TestAFileIsFetchedAtTheIndexedCommit(t *testing.T) {
	smi := []byte("EXAMPLE-SMI DEFINITIONS ::= BEGIN END\n")
	mib := []byte("EXAMPLE-MIB DEFINITIONS ::= BEGIN END\n")
	a, b := module("EXAMPLE-SMI", "v2/EXAMPLE-SMI.my", smi), module("EXAMPLE-MIB", "v2/the example/EXAMPLE-MIB", mib)
	f, l, repo := setup(t, a, b)
	repo.files["/o/a/"+commit+"/v2/EXAMPLE-SMI.my"] = smi
	repo.files["/o/a/"+commit+"/v2/the example/EXAMPLE-MIB"] = mib

	got, err := f.Fetch(context.Background(), l, []mibindex.Module{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || string(got[0].Data) != string(smi) || got[1].Module.Name != "EXAMPLE-MIB" || string(got[1].Data) != string(mib) {
		t.Errorf("Fetch = %+v", got)
	}
	if u := f.URL(l.Index.Sources[0], b.Path); !strings.HasSuffix(u, "/o/a/"+commit+"/v2/the%20example/EXAMPLE-MIB") {
		t.Errorf("URL = %s", u)
	}
}

func TestOnlyTheFileTheIndexNamesIsTaken(t *testing.T) {
	good := []byte("EXAMPLE-MIB DEFINITIONS ::= BEGIN END\n")
	for _, c := range []struct {
		name   string
		served []byte
		path   string
		reason string
	}{
		{"changed at its source", []byte("EXAMPLE-MIB DEFINITIONS ::= BEGIN -- changed\nEND\n")[:len(good)], "m", ReasonChecksum},
		{"longer", append(append([]byte{}, good...), "-- and more\n"...), "m", ReasonSize},
		{"shorter", good[:10], "m", ReasonSize},
		{"gone", nil, "absent", ReasonStatus},
		{"redirected", nil, "moved", ReasonNetwork},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := module("EXAMPLE-MIB", c.path, good)
			other := module("OTHER-MIB", "other", []byte("OTHER"))
			f, l, repo := setup(t, m, other)
			if c.served != nil {
				repo.files["/o/a/"+commit+"/"+c.path] = c.served
			}
			repo.files["/o/a/"+commit+"/other"] = []byte("OTHER")
			got, err := f.Fetch(context.Background(), l, []mibindex.Module{m, other})
			var p *Problem
			if !errors.As(err, &p) || p.Reason != c.reason || p.Module != "EXAMPLE-MIB" {
				t.Fatalf("Fetch = %v, %v; want a %s problem", got, err, c.reason)
			}
			if got != nil {
				t.Error("files came back with a problem: the caller imports all or nothing")
			}
		})
	}
}

func TestAFetchStopsWhenAskedTo(t *testing.T) {
	data := []byte("EXAMPLE-MIB")
	m := module("EXAMPLE-MIB", "m", data)
	f, l, repo := setup(t, m)
	repo.files["/o/a/"+commit+"/m"] = data
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Fetch(ctx, l, []mibindex.Module{m}); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled fetch: %v", err)
	}
}

func TestASourceTheIndexDoesNotDescribeIsNotFetched(t *testing.T) {
	m := module("EXAMPLE-MIB", "m", []byte("x"))
	f, l, repo := setup(t)
	m.Source = "elsewhere"
	_, err := f.Fetch(context.Background(), l, []mibindex.Module{m})
	var p *Problem
	if !errors.As(err, &p) || p.Reason != ReasonSource || repo.requests.Load() != 0 {
		t.Errorf("Fetch: %v, %d requests", err, repo.requests.Load())
	}
}
