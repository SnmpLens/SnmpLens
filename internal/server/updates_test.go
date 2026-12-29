package server

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/updater"
	"SnmpLens/pkg/updater/updatertest"
)

const aPackage = "SnmpLens-windows-amd64-setup.exe"

// gave has a server of a place given a release.
func gave(t *testing.T, p Place, version, was string, files map[string][]byte) {
	t.Helper()
	f, err := os.Open(updatertest.Bundle(t, version, files))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := updater.ReadBundle(f)
	if err != nil {
		t.Fatal(err)
	}
	k, err := p.Keep(b.List)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Drop()
	if err := b.Each(t.Context(), func(name string, _ int64, from io.Reader) error {
		if !updater.ForWindows(name) {
			return nil
		}
		return k.Take(name, from)
	}); err != nil {
		t.Fatal(err)
	}
	if err := k.Done(was); err != nil {
		t.Fatal(err)
	}
}

// taken reads a file of an update a piece after the other.
func taken(t *testing.T, c *remote.Client, name string) (all []byte) {
	t.Helper()
	for {
		var part []byte
		if err := c.Call(t.Context(), nil, "UpdatePart", []any{name, len(all)}, &part); err != nil {
			t.Fatal(name, err)
		}
		if len(part) == 0 {
			return all
		}
		all = append(all, part...)
	}
}

func offered(t *testing.T, c *remote.Client) (u team.Update, names []string) {
	t.Helper()
	if err := c.Call(t.Context(), nil, "UpdateOffer", nil, &u); err != nil {
		t.Fatal(err)
	}
	for _, f := range u.Files {
		names = append(names, f.Name)
	}
	return u, names
}

// stillOpen is how many times this process has a file open, where the system lists it.
func stillOpen(name string) (n int) {
	const list = "/proc/self/fd"
	fds, _ := os.ReadDir(list)
	for _, fd := range fds {
		if at, err := os.Readlink(filepath.Join(list, fd.Name())); err == nil && filepath.Base(at) == name {
			n++
		}
	}
	return n
}

// A server gives its windows the packages of the version it runs, and of no other, as they
// were signed.
func TestAWindowTakesItsUpdateFromTheServer(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}, "bob": {Role: reader}})
	bob := r.come("bob")
	if u, names := offered(t, bob.Client); u.Version != "v2.0.0" || len(names) != 0 {
		t.Errorf("nothing was given, and it offers %+v", u)
	}

	program := bytes.Repeat([]byte("installer "), 250_000) // more than two pieces
	gave(t, r.place, "v2.1.0", "v2.0.0", map[string][]byte{aPackage: []byte("of later")})
	if u, names := offered(t, bob.Client); u.Version != "v2.0.0" || len(names) != 0 {
		t.Errorf("it offers what it does not run: %+v", u)
	}
	gave(t, r.place, "v2.0.0", "v2.1.0", map[string][]byte{aPackage: program, "SnmpLens-linux-amd64-server.tar.gz": []byte("a server"), updater.NotesFile: []byte("new")})
	u, names := offered(t, bob.Client)
	if u.Version != "v2.0.0" || !slices.Equal(names, []string{updater.NotesFile, aPackage}) || u.Files[1].Size != int64(len(program)) {
		t.Errorf("it offers %+v", u)
	}
	if got := taken(t, bob.Client, aPackage); !bytes.Equal(got, program) {
		t.Errorf("%d bytes of %d", len(got), len(program))
	}
	if _, err := updater.ReadList(taken(t, bob.Client, updater.ListFile), taken(t, bob.Client, updater.SignatureFile)); err != nil {
		t.Errorf("its list: %v", err)
	}
	for _, name := range []string{"SnmpLens-linux-amd64-server.tar.gz", "../../" + SecretsKeyFile, "../v2.0.0/" + aPackage, SecretsKeyFile, ""} {
		if err := bob.ask("UpdatePart", []any{name, 0}); !errors.Is(err, team.NoPackage) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for range 5 {
		if err := bob.ask("UpdatePart", []any{aPackage, -1}); !errors.Is(err, team.NoPackage) {
			t.Errorf("before its beginning: %v", err)
		}
	}
	// Left open, a package can neither be replaced nor deleted on Windows.
	if held := stillOpen(aPackage); held != 0 {
		t.Errorf("the package is still open %d times", held)
	}
	var said []team.Done
	if err := r.come("alice").ask("Record", []any{team.RecordQuestion{}}, &said); err != nil {
		t.Fatal(err)
	}
	took := slices.DeleteFunc(said, func(d team.Done) bool { return d.What != didTakeUpdate })
	if len(took) != 1 || took[0].Who != "bob" || took[0].About != aPackage {
		t.Errorf("the record says %+v", took)
	}

	// Those of the version there was stay, and no others.
	gave(t, r.place, "v2.2.0", "v2.0.0", map[string][]byte{aPackage: []byte("x")})
	left, err := os.ReadDir(filepath.Join(r.place.Dir, UpdatesDir))
	if err != nil {
		t.Fatal(err)
	}
	var versions []string
	for _, v := range left {
		versions = append(versions, v.Name())
	}
	if !slices.Equal(versions, []string{"v2.0.0", "v2.2.0"}) {
		t.Errorf("%v is kept", versions)
	}
	// And those of one it does not run after all go.
	if err := errors.Join(r.place.ForgetPackages("v2.2.0"), r.place.ForgetPackages("../mibs")); err != nil {
		t.Error(err)
	}
	if left, err := os.ReadDir(filepath.Join(r.place.Dir, UpdatesDir)); err != nil || len(left) != 1 || left[0].Name() != "v2.0.0" {
		t.Errorf("%v is kept, %v", left, err)
	}
}

// gitHub answers for GitHub, and keeps what it was asked.
type gitHub struct {
	mu       sync.Mutex
	latest   string
	packages []string
	asked    []string
}

func (g *gitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, what, _ := strings.Cut(r.URL.Path, "/releases/")
	g.asked = append(g.asked, what)
	version := strings.TrimPrefix(what, "tags/")
	if what == "latest" {
		version = g.latest
	}
	rel := map[string]any{"tag_name": version, "html_url": "https://github.com/x/" + version}
	var assets []map[string]any
	for _, name := range g.packages {
		assets = append(assets, map[string]any{"name": name, "browser_download_url": "https://github.com/x/" + name})
	}
	rel["assets"] = assets
	raw, err := json.Marshal(rel)
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(bytes.NewReader(raw)), Request: r}, err
}

func (g *gitHub) was() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.asked
	g.asked = nil
	return out
}

// A window goes to the version of its server and never past it, by what the server gives, by
// GitHub when that may be asked, or by a file; and whoever administers the server hears of
// what comes after it.
func TestAWindowGoesToTheVersionOfItsServer(t *testing.T) {
	was := updater.Version
	t.Cleanup(func() { updater.Version = was })
	updater.Version = "v1.9.0"
	there := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = there })
	all := map[string][]byte{} // what any computer this test runs on installs
	for _, name := range []string{"SnmpLens-linux-amd64", "SnmpLens-windows-amd64.exe", "SnmpLens-macos-universal.dmg"} {
		all[name] = bytes.Repeat([]byte(name), 100_000)
	}
	web := &gitHub{latest: "v3.0.0", packages: slices.Collect(maps.Keys(all))}
	http.DefaultTransport = web

	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}, "bob": {Role: reader}})
	bob, alice := r.window("bob", nil), r.window("alice", nil)
	is := func(what string, got updater.UpdateInfo, want updater.UpdateInfo, asked ...string) {
		t.Helper()
		seen := updater.UpdateInfo{Available: got.Available, From: got.From, LatestVersion: got.LatestVersion, NoPackage: got.NoPackage, ServerFirst: got.ServerFirst, Error: got.Error}
		if seen != want {
			t.Errorf("%s: %+v, not %+v", what, seen, want)
		}
		if on := web.was(); !slices.Equal(on, asked) {
			t.Errorf("%s: GitHub was asked %q, not %q", what, on, asked)
		}
	}
	web.was()
	is("nobody gave it anything", bob.FindUpdate(false), updater.UpdateInfo{Available: true, NoPackage: true, From: updater.FromServer, LatestVersion: "2.0.0"})
	is("and GitHub has it", bob.FindUpdate(true), updater.UpdateInfo{Available: true, LatestVersion: "2.0.0"}, "tags/v2.0.0")

	gave(t, r.place, "v2.0.0", "", all)
	fromServer := updater.UpdateInfo{Available: true, From: updater.FromServer, LatestVersion: "2.0.0"}
	is("the server has it", bob.FindUpdate(true), fromServer)
	info := bob.FindUpdate(false)
	is("offline", info, fromServer)
	if runtime.GOOS != "darwin" { // where a disk image would be opened
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		info.CanSelfApply = false // the program of this test stays as it is
		by, err := bob.InstallUpdate(info)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(by.Path); err != nil || !bytes.Equal(got, all[info.AssetName]) || filepath.Dir(by.Path) != home || !strings.Contains(by.Path, "v2.0.0") {
			t.Errorf("%d bytes in %q, %v", len(got), by.Path, err)
		}
	}
	later := updatertest.Bundle(t, "v3.0.0", all)
	file, err := bob.FindUpdateIn(later)
	if err != nil {
		t.Fatal(err)
	}
	is("a file past the server", file, updater.UpdateInfo{Available: true, From: updater.FromFile, LatestVersion: "3.0.0", ServerFirst: true})
	if file, err = bob.FindUpdateIn(updatertest.Bundle(t, "v2.0.0", all)); err != nil {
		t.Fatal(err)
	}
	is("a file of the server's version", file, updater.UpdateInfo{Available: true, From: updater.FromFile, LatestVersion: "2.0.0"})
	if err := os.WriteFile(later, []byte("a photograph"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.FindUpdateIn(later); !errors.Is(err, updater.ErrNotBundle) {
		t.Errorf("a photograph: %v", err)
	}
	// What was found first is still what is installed when it is asked for.
	info.LatestVersion = "2.1.0"
	if _, err := bob.InstallUpdate(info); err == nil {
		t.Error("another version than the one that was shown is installed")
	}

	// A window that cannot come in has it as well, until the connection that was held ends.
	held := r.says(t, team.Login{Team: team.Number + 1, User: "bob", Password: password})
	other := &team.VersionError{Server: "v2.0.0", Window: "v1.9.0", Newer: true, Client: held}
	is("a window of another number", bob.FindUpdateOf(other, false), fromServer)
	bob.LetGo(other)
	gone := bob.FindUpdateOf(other, false)
	if gone.Error == "" {
		t.Error("the server went, and nothing is said")
	}
	gone.Error = ""
	is("let go of", gone, updater.UpdateInfo{Available: true, NoPackage: true, From: updater.FromServer, LatestVersion: "2.0.0"})

	updater.Version = "v2.0.0"
	is("at its version", bob.FindUpdate(true), updater.UpdateInfo{From: updater.FromServer, LatestVersion: "2.0.0"})
	is("at its version, for an administrator", alice.FindUpdate(true), updater.UpdateInfo{Available: true, ServerFirst: true, From: updater.FromServer, LatestVersion: "3.0.0"}, "latest")
	is("and when GitHub is not to be asked", alice.FindUpdate(false), updater.UpdateInfo{From: updater.FromServer, LatestVersion: "2.0.0"})
	updater.Version = "v2.5.0"
	is("past its server", bob.FindUpdate(true), updater.UpdateInfo{From: updater.FromServer, LatestVersion: "2.0.0"})
}

// testdata/frozen.txt has what a window of the first version says to come in and to be
// updated, "> ", with what it reads of the answers, "< ".
//
// It is the one thing that no change of team.Number may touch. A window that can talk to
// this server no longer would otherwise have to be installed by hand, on every computer.
// Nothing here is ever rewritten: one of the lines that is no longer understood is a server
// that has to go on understanding it.
func TestAWindowOfAnyVersionGetsItsUpdate(t *testing.T) {
	r := serve(t, map[string]accounts.Rights{"alice": {Role: reader}})
	gave(t, r.place, "v2.0.0", "", map[string][]byte{aPackage: []byte("an installer")})
	raw, err := os.ReadFile(filepath.Join("testdata", "frozen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	known := r.dial(t)
	defer known.Close()
	_ = known.SetDeadline(time.Now().Add(20 * time.Second))
	from := bufio.NewReader(known)
	for i, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n")), "\n") {
		switch {
		case strings.HasPrefix(line, "> "):
			if _, err := known.Write([]byte(line[2:] + "\n")); err != nil {
				t.Fatal(i+1, err)
			}
		case strings.HasPrefix(line, "< "):
			got := ""
			for got == "" || got == "{}\n" { // which says that it is there
				if got, err = from.ReadString('\n'); err != nil {
					t.Fatalf("line %d: %v", i+1, err)
				}
			}
			if !holds(t, line[2:], got) {
				t.Errorf("line %d: a window waits for %s\nand is told %s", i+1, line[2:], got)
			}
		}
	}
}

// holds says that all of want is in got.
func holds(t *testing.T, want, got string) bool {
	t.Helper()
	var w, g any
	if err := errors.Join(json.Unmarshal([]byte(want), &w), json.Unmarshal([]byte(got), &g)); err != nil {
		t.Fatal(err)
	}
	return in(w, g)
}

func in(w, g any) bool {
	switch w := w.(type) {
	case map[string]any:
		g, ok := g.(map[string]any)
		for k, v := range w {
			ok = ok && in(v, g[k])
		}
		return ok
	case []any:
		g, ok := g.([]any)
		if !ok || len(g) < len(w) {
			return false
		}
		for i := range w {
			if !in(w[i], g[i]) {
				return false
			}
		}
		return true
	}
	return w == g
}

// A window of another number is answered its update and nothing else, however it comes in,
// and is not kept for ever.
func TestAnotherNumberIsGivenItsUpdateAlone(t *testing.T) {
	was := keepsOther
	t.Cleanup(func() { keepsOther = was })
	keepsOther = time.Second
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}})
	gave(t, r.place, "v2.0.0", "", map[string][]byte{aPackage: []byte("an installer")})
	token := r.come("alice").Token
	for name, l := range map[string]team.Login{
		"by a password": {User: "alice", Password: password},
		"by a token":    {Token: token},
		"locked":        {Token: token, Locked: true},
	} {
		l.Team, l.Version = team.Number+1, "v9.0.0"
		c := r.says(t, l)
		if _, names := offered(t, c); len(names) == 0 {
			t.Errorf("%s: nothing is offered", name)
		}
		if got := taken(t, c, aPackage); string(got) != "an installer" {
			t.Errorf("%s: %q", name, got)
		}
		if err := c.Call(t.Context(), nil, "TeamDocuments", nil); !errors.Is(err, team.Earlier) {
			t.Errorf("%s: it is answered something else: %v", name, err)
		}
		select {
		case <-c.Done():
		case <-time.After(30 * time.Second):
			t.Errorf("%s: it is kept for ever", name)
		}
	}
	// No more of them than of any other.
	keepsOther = time.Minute
	l := team.Login{Team: team.Number + 1, User: "alice", Password: password}
	for range maxWindows {
		r.says(t, l)
	}
	if err := r.says(t, l).Call(t.Context(), nil, "UpdateOffer", nil); err == nil {
		t.Error("one more is held as well")
	}
}

// dial connects to the server, and says nothing yet.
func (r *served) dial(t *testing.T) net.Conn {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(r.computer)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	made := &x509.Certificate{SerialNumber: big.NewInt(1)}
	cert, err := x509.CreateCertificate(rand.Reader, made, made, key.(*ecdsa.PrivateKey).Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", r.Addr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"snmplens"},
		Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// says comes to the server and says exactly this.
func (r *served) says(t *testing.T, l team.Login) *remote.Client {
	t.Helper()
	c, err := remote.Join(r.dial(t), l, nil, func(code, text string, _ json.RawMessage) error { return &team.Refusal{Code: code, Text: text} }, team.Away)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// What the tables held is kept before a new version changes them, once and whole, whichever
// of its programs comes first; and the version before has it again when it cannot do without.
func TestWhatTheTablesHeldIsKeptBeforeTheyChange(t *testing.T) {
	was := parts
	t.Cleanup(func() { parts = was })
	dbtest.Each(t, func(t *testing.T, beside *database.DB) {
		parts = was
		p := Place{Dir: t.TempDir(), Database: beside.String(), Version: "v1.0.0"}
		if beside.Kind() == database.SQLite {
			p.Database = ""
		} else {
			p.Database = dbtest.Address(t)
		}
		before := filepath.Join(p.Dir, BeforeFile)
		start := func(p Place) error {
			db, err := p.Open(t.Context())
			if err != nil {
				return err
			}
			defer db.Close()
			return upToDate(db)
		}
		if err := start(p); err != nil {
			t.Fatal(err)
		}
		db, err := p.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		book, err := accounts.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		if err := book.Add("alice", password, accounts.Rights{Role: admin}); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if _, err := os.Stat(before); err == nil {
			t.Error("a new database is copied")
		}
		had, err := p.Steps(t.Context())
		if err != nil || had[accounts.Part.Name] == 0 {
			t.Fatal(had, err)
		}

		// One that adds.
		p.Version = "v2.0.0"
		more := func(name, change string, breaks bool) {
			parts = append(slices.Clone(parts[:1]), slices.Clone(parts[1:])...)
			parts[0].Steps = append(slices.Clone(parts[0].Steps), database.Step{Name: name, SQL: change, Breaks: breaks})
		}
		more("one more table", `CREATE TABLE one_more (id TEXT)`, false)
		more("and another", `CREATE TABLE another (id TEXT)`, false)
		if err := start(p); err != nil {
			t.Fatal(err)
		}
		kept, err := p.at(before).Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		steps, err := kept.Applied()
		if err != nil || len(steps) == 0 || slices.ContainsFunc(steps, func(a database.Applied) bool { return a.App != "v1.0.0" }) {
			t.Errorf("the copy is not of before: %v, %v", steps, err)
		}
		var n int
		if err := kept.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&n); err != nil || n != 1 {
			t.Errorf("%d accounts in it, %v", n, err)
		}
		kept.Close()
		if put, err := p.GoBack(t.Context(), had, false); err != nil || put {
			t.Errorf("what only adds: %v, %v", put, err)
		}

		// One that breaks something.
		p.Version = "v3.0.0"
		if had, err = p.Steps(t.Context()); err != nil {
			t.Fatal(err)
		}
		more("a table that goes", `DROP TABLE one_more`, true)
		if err := start(p); err != nil {
			t.Fatal(err)
		}
		if _, err := p.GoBack(t.Context(), had, false); !errors.Is(err, ErrCannotGoBack) {
			t.Errorf("%v", err)
		}
		put, err := p.GoBack(t.Context(), had, true)
		parts[0].Steps = parts[0].Steps[:len(parts[0].Steps)-1]
		p.Version = "v2.0.0"
		if beside.Kind() == database.Postgres {
			if put || !errors.Is(err, ErrByHand) || !strings.Contains(err.Error(), before) {
				t.Errorf("%v, %v", put, err)
			}
			// As it is told: emptied, and the copy restored.
			p.Database = dbtest.Address(t)
			f, err := os.Open(before)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := p.RestoreCopy(t.Context(), f, func(int64) {}); err != nil {
				t.Fatal(err)
			}
		} else if err != nil || !put {
			t.Fatal(put, err)
		}
		if err := start(p); err != nil {
			t.Errorf("the version before does not start on it: %v", err)
		}
		if db, err = p.Open(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if book, err = accounts.Open(db); err != nil {
			t.Fatal(err)
		}
		if _, err := book.Get("alice"); err != nil {
			t.Errorf("and does not know who was there: %v", err)
		}
	})
}

func TestTheCopyIsNotKeptForEver(t *testing.T) {
	p := Place{Dir: t.TempDir()}
	path := filepath.Join(p.Dir, BeforeFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p.forgetBefore(time.Now().Add(29 * 24 * time.Hour))
	if _, err := os.Stat(path); err != nil {
		t.Error("it goes too soon")
	}
	p.forgetBefore(time.Now().Add(31 * 24 * time.Hour))
	if _, err := os.Stat(path); err == nil {
		t.Error("it stays")
	}
}
