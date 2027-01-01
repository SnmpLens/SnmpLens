package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
)

// Every table of a server is copied when it moves, each with its columns: one that comes to
// be added is, or this says so.
func TestWhatAServerKeepsIsTheSameInBothDatabases(t *testing.T) {
	laidOut := map[database.Kind]map[string][]string{}
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		if err := upToDate(db); err != nil {
			t.Fatal(err)
		}
		laidOut[db.Kind()] = tablesOf(t, db)
	})
	file, server := laidOut[database.SQLite], laidOut[database.Postgres]
	if server == nil {
		t.Skip("there is one database here")
	}
	for name := range server {
		if !slices.Equal(server[name], file[name]) {
			t.Errorf("%s has %v in PostgreSQL and %v in SQLite", name, server[name], file[name])
		}
	}
	if len(server) != len(file) || len(file) < 15 {
		t.Errorf("%d tables in PostgreSQL, %d in SQLite", len(server), len(file))
	}
}

// lived is a server that was worked with, and says what it kept: stopped.
func lived(t *testing.T, p Place) map[string]string {
	t.Helper()
	r := serveIn(t, p, map[string]accounts.Rights{"alice": {Role: admin, Writes: true}, "bob": {Role: reader, Groups: []string{"g1"}}})
	dev := simtest.Start(t, simulator.Device{Name: "core", Community: "the community"})
	r.targets("the community", dev.Target()+" # Core")
	alice := r.come("alice")
	must := func(method string, params []any, out ...any) {
		t.Helper()
		if err := alice.ask(method, params, out...); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	var id string
	must("MonitorCreate", []any{engine.SessionDraft{Name: "uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{dev.Target()}, IntervalMs: 1000}}, &id)
	must("MonitorStart", []any{id})
	refusedWrite(t, r, dev.Target())
	var page events.Page
	must("EventsQuery", []any{events.Filter{Categories: []string{events.CategoryOperation}, Limit: 10}}, &page)
	var opened incidents.Incident
	must("IncidentOpen", []any{incidents.Draft{Title: "é", Events: []string{page.Items[0].ID}, Follows: true, Note: "a note"}, ""}, &opened)
	must("TeamChangeSink", []any{"", []team.Edit{
		{Path: []team.Step{{Field: "name"}}, Value: json.RawMessage(`"Pager"`)},
		{Path: []team.Step{{Field: "kind"}}, Value: json.RawMessage(`"webhook"`)},
		{Path: []team.Step{{Field: "webhook"}}, Value: json.RawMessage(`{"url":"https://example.com/{{secret}}"}`)},
	}, "the token"})
	must("SaveHistoryEntry", []any{map[string]any{"id": "one", "timestamp": "2026-12-26T09:00:00Z", "operation": "GET", "success": true, "results": []string{"é"}}})
	eventually(t, "readings are written", func() bool {
		var n int
		if err := r.Server.db.QueryRow(`SELECT COUNT(*) FROM data_points`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n >= 3
	})
	must("MonitorStop", []any{id})
	r.stop()
	r.beside.Close()
	is := keeps(t, p)
	if !strings.Contains(is["reach"], dev.Target()) {
		t.Errorf("when the device answered is not kept: %q", is["reach"])
	}
	return is
}

// keeps is all that a server that does not run keeps, table by table.
func keeps(t *testing.T, p Place) map[string]string {
	t.Helper()
	db := opened(t, p)
	defer db.Close()
	if _, err := p.Secrets(db); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for name, columns := range tablesOf(t, db) {
		if name == "schema_migrations" {
			continue
		}
		rows, err := db.Query(`SELECT ` + strings.Join(columns, ", ") + ` FROM ` + name)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for rows.Next() {
			read, at := make([]any, len(columns)), make([]any, len(columns))
			for i := range read {
				at[i] = &read[i]
			}
			if err := rows.Scan(at...); err != nil {
				t.Fatal(err)
			}
			var line strings.Builder
			for i, v := range read {
				fmt.Fprintf(&line, "%s=%s ", columns[i], plain(v))
			}
			lines = append(lines, line.String())
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		slices.Sort(lines)
		// What a command did is written where it did it.
		out[name] = strings.Join(slices.DeleteFunc(lines, func(line string) bool {
			return name == "record" && strings.Contains(line, "what=server.")
		}), "\n")
	}
	kept, err := storage.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer kept.Close()
	sessions, err := kept.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		points, err := kept.QueryDataPoints(s.ID, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range points {
			at, _ := time.Parse(time.RFC3339, p.Timestamp)
			out["readings"] += fmt.Sprintln(p.Target, p.OID, p.SnmpType, at.Truncate(time.Microsecond), *p.Value, p.ResponseTimeMs)
		}
	}
	return out
}

// commandsOn is what the record says that commands did, in order.
func commandsOn(t *testing.T, db *database.DB) string {
	t.Helper()
	r, err := OpenRecord(db)
	if err != nil {
		t.Fatal(err)
	}
	list, err := r.Newest(team.RecordQuestion{})
	if err != nil {
		t.Fatal(err)
	}
	var did []string
	for _, d := range slices.Backward(list) {
		if strings.HasPrefix(d.What, "server.") {
			did = append(did, d.Who+" "+d.What+": "+d.About)
		}
		if (d.From == team.CommandLine) != (d.Who == "carol") {
			t.Errorf("%+v is from nowhere", d)
		}
	}
	return strings.Join(did, "\n")
}

// tablesOf are the columns of the tables of a server's database, but for the readings'.
func tablesOf(t *testing.T, db *database.DB) map[string][]string {
	t.Helper()
	tables := map[string][]string{}
	rows, err := db.Query(db.Pick(
		`SELECT m.name, c.name FROM sqlite_master m, pragma_table_info(m.name) c WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite%'`,
		`SELECT table_name::text, column_name::text FROM information_schema.columns WHERE table_schema = current_schema()`))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, column string
		if err := rows.Scan(&name, &column); err != nil {
			t.Fatal(err)
		}
		// The order of the history is that of the rows themselves in SQLite.
		if !slices.Contains(storage.Readings, name) && !strings.HasPrefix(name, "points_") && (name != "query_history" || column != "seq") {
			tables[name] = append(tables[name], column)
		}
	}
	for _, columns := range tables {
		slices.Sort(columns)
	}
	return tables
}

// plain is a value as both databases mean it.
func plain(v any) string {
	switch x := v.(type) {
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case []byte:
		if !json.Valid(x) {
			return fmt.Sprintf("%x", x)
		}
		return plain(string(x))
	case string:
		if at, err := time.Parse(time.RFC3339, x); err == nil {
			return plain(at)
		}
		var doc any
		if json.Unmarshal([]byte(x), &doc) == nil {
			raw, _ := json.Marshal(doc)
			return string(raw)
		}
	}
	return fmt.Sprint(v)
}

func TestAServerMovesToAnotherDatabase(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	address := dbtest.Postgres(t)
	p := Place{Dir: t.TempDir(), By: "carol"}
	was := lived(t, p)
	_, m, err := p.Use(t.Context(), address, false, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if m.Readings < 3 || m.Rows < 10 {
		t.Errorf("%+v was copied", m)
	}
	same := func() {
		t.Helper()
		for name, is := range keeps(t, p) {
			if was[name] != is {
				t.Errorf("%s was %v\nand is %v", name, was[name], is)
			}
		}
	}
	same()
	db := opened(t, p)
	if db.Kind() != database.Postgres {
		t.Errorf("it works from %s", db)
	}
	kept, err := storage.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := kept.OpenIncident(incidents.Draft{Title: "the next"}, nil, "alice"); err != nil || n.Number != 2 {
		t.Errorf("the next incident is number %d, %v", n.Number, err)
	} else if err := kept.DeleteIncident(n.Number); err != nil {
		t.Fatal(err)
	}
	kept.Close()
	if did := commandsOn(t, db); did != "carol server.database: "+db.String() {
		t.Errorf("the record says %q", did)
	}
	db.Close()
	left, _ := filepath.Glob(filepath.Join(p.Dir, DatabaseFile+"*"))
	if len(left) != 1 || !strings.Contains(left[0], ".before-") {
		t.Errorf("the file it worked from: %v", left)
	}

	// The same again changes nothing, but for the password in it.
	if _, m, err := p.Use(t.Context(), address, false, func(int64) {}); err != nil || m != (Moved{}) {
		t.Errorf("again: %+v, %v", m, err)
	}
	// Back in a file, which holds what the server does.
	if at, _, err := p.Use(t.Context(), InFile, false, func(int64) {}); err != nil || at != filepath.Join(p.Dir, DatabaseFile) {
		t.Fatal(at, err)
	}
	same()
	if db := opened(t, p); db.Kind() != database.SQLite {
		t.Errorf("it works from %s", db)
	}
	// Neither takes the place of the other without a word.
	if _, _, err := p.Use(t.Context(), address, false, func(int64) {}); !errors.Is(err, ErrBoth) {
		t.Errorf("both hold a server: %v", err)
	}
	if _, _, err := p.Use(t.Context(), address, true, func(int64) {}); err != nil {
		t.Errorf("as it is: %v", err)
	}
	same()
}

// A copy that was stopped is begun again, and nobody works from the half there is.
func TestACopyThatWasStoppedIsBegunAgain(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	address := dbtest.Postgres(t)
	p := Place{Dir: t.TempDir()}
	was := lived(t, p)
	to, from := opened(t, Place{Dir: p.Dir, Database: address}), opened(t, p)
	stopped := errors.New("stopped")
	func() {
		defer func() {
			if recover() != stopped {
				t.Error("it was not stopped")
			}
		}()
		_, _ = fill(t.Context(), to, from, func(int64) { panic(stopped) })
	}()
	from.Close()
	if _, err := Start(Options{Place: Place{Dir: p.Dir, Database: address}, Listen: "127.0.0.1:0"}); !errors.Is(err, errHalf) {
		t.Errorf("a server starts from half of one: %v", err)
	}
	to.Close()
	if _, _, err := p.Use(t.Context(), address, false, func(int64) {}); err != nil {
		t.Fatal(err)
	}
	for name, is := range keeps(t, p) {
		if was[name] != is {
			t.Errorf("%s was %v\nand is %v", name, was[name], is)
		}
	}
}

// Whoever asked for a copy stops it, and the server is where it was.
func TestACopyIsStopped(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	address := dbtest.Postgres(t)
	p := Place{Dir: t.TempDir()}
	lived(t, p)
	const more = 60_000
	db := opened(t, p)
	if _, err := db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO data_points (session_id, target, timestamp, value, oid) SELECT s.id, '10.0.0.1', '2026-12-26T09:00:00Z', i, '1.3' FROM n, sessions s`, more); err != nil {
		t.Fatal(err)
	}
	db.Close()
	ctx, stop := context.WithCancel(t.Context())
	var copied int64
	_, _, err := p.Use(ctx, address, false, func(readings int64) { copied = readings; stop() })
	if !errors.Is(err, context.Canceled) || copied > more/2 {
		t.Errorf("%d are copied: %v", copied, err)
	}
	if db := opened(t, p); db.Kind() != database.SQLite {
		t.Errorf("it works from %s", db)
	}
	if _, m, err := p.Use(t.Context(), address, false, func(int64) {}); err != nil || m.Readings < more {
		t.Errorf("begun again: %+v, %v", m, err)
	}
}

// A server that is given its database apart is moved out of it as any other.
func TestAServerLeavesADatabaseItIsGiven(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	p := Place{Dir: t.TempDir(), Database: dbtest.Postgres(t), Key: file(t, "key", string(NewKeyFile()))}
	was := lived(t, p)
	bare := Place{Dir: p.Dir}
	begins := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), filepath.Join(p.Dir, GivenFile)) {
			t.Errorf("%s, it begins again beside all it keeps: %v", what, err)
		}
	}
	_, err := bare.Open(t.Context())
	begins("not told where that is", err)
	_, _, err = bare.Use(t.Context(), InFile, false, func(int64) {})
	begins("moved from there", err)
	_, _, err = bare.Use(t.Context(), dbtest.Postgres(t), false, func(int64) {})
	begins("moved from there to another", err)
	// Told again where it is, in its directory this time.
	again := Place{Dir: p.Dir, Key: p.Key}
	if _, m, err := again.Use(t.Context(), p.Database, false, func(int64) {}); err != nil || m.Rows > 0 {
		t.Errorf("%+v, %v", m, err)
	}
	if db := opened(t, again); db.Kind() != database.Postgres {
		t.Errorf("it works from %s", db)
	}
	if err := os.Remove(filepath.Join(p.Dir, AddressFile)); err != nil {
		t.Fatal(err)
	}

	if _, m, err := p.Use(t.Context(), InFile, false, func(int64) {}); err != nil || m.Rows < 10 {
		t.Fatalf("%+v, %v", m, err)
	}
	bare.Key = p.Key
	for name, is := range keeps(t, bare) {
		if was[name] != is {
			t.Errorf("%s was %v\nand is %v", name, was[name], is)
		}
	}
	// Its key is found where the server had it, and named when it is there no more.
	bare.Key = ""
	if n, err := bare.Forget(t.Context(), false); err == nil || !strings.Contains(err.Error(), "the one in "+p.Key+" opens") {
		t.Errorf("%d are forgotten: %v", n, err)
	}
	if err := os.Rename(p.Key, p.Key+".gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := bare.Secrets(opened(t, bare)); err == nil || !strings.Contains(err.Error(), "it was in "+p.Key) {
		t.Errorf("a key that is not given any more: %v", err)
	}
	if err := os.Rename(p.Key+".gone", p.Key); err != nil {
		t.Fatal(err)
	}
	bare.Key = p.Key
	serveIn(t, bare, nil).stop()
	if was := bare.givenLast(); was != (givenApart{Key: p.Key}) {
		t.Errorf("it was given %+v", was)
	}
}

// Steps that only add let a server of the version before go on, which knows nothing of what
// they added: a copy it made would be without that.
func TestALaterDatabaseIsNotCopied(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	for _, part := range []string{"server", "a part to come"} {
		p := Place{Dir: t.TempDir()}
		lived(t, p)
		db := opened(t, p)
		if _, err := db.Exec(`INSERT INTO schema_migrations (part, version, name, applied_at, app, breaks) VALUES (?, 99, 'later', '2027-01-01T00:00:00Z', 'v3.0.0', 0)`, part); err != nil {
			t.Fatal(err)
		}
		db.Close()
		serveIn(t, p, nil).stop()
		if _, _, err := p.Use(t.Context(), dbtest.Postgres(t), false, func(int64) {}); err == nil || !strings.Contains(err.Error(), "by a later version") {
			t.Errorf("%s: %v", part, err)
		}
	}
}

// What cannot be read is not lost: identifiers that are forgotten do not come back.
func TestAKeyThatCannotBeReadIsNotLost(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	p := Place{Dir: t.TempDir(), Database: dbtest.Address(t)}
	lived(t, p)
	made := backupOf(t, p, false)
	key, _, err := KeyOf(bytes.NewReader(made[:len(made)-100]), phrase)
	if err != nil {
		t.Fatalf("the key of a backup that is damaged further on: %v", err)
	}
	own := filepath.Join(p.Dir, SecretsKeyFile)
	refused := func(what, why string) {
		t.Helper()
		if n, err := p.Forget(t.Context(), false); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %d are forgotten, %v", what, n, err)
		}
		if n, err := p.TakeKey(t.Context(), key, false); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %d are opened again, %v", what, n, err)
		}
	}
	refused("a key that is there", "is not lost")
	p.Key = own + ".elsewhere"
	refused("one that is given, and is not there", p.Key)
	p.Key = ""
	gone := own + ".gone"
	if err := errors.Join(os.Rename(own, gone), os.Mkdir(own, 0o700)); err != nil {
		t.Fatal(err)
	}
	refused("one that cannot be read", own)
	if err := errors.Join(os.Remove(own), os.Rename(gone, own+oldKey)); err != nil {
		t.Fatal(err)
	}
	refused("the one before", "is not lost")
	if err := os.Remove(own + oldKey); err != nil {
		t.Fatal(err)
	}

	if n, err := p.TakeKey(t.Context(), NewKeyFile(), false); !errors.Is(err, errOtherBackup) {
		t.Errorf("another key: %d, %v", n, err)
	}
	// What is damaged is no key.
	if err := os.WriteFile(own, []byte("half a k"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, try := range []func(context.Context, bool) (int, error){
		p.Forget, func(ctx context.Context, try bool) (int, error) { return p.TakeKey(ctx, key, try) },
	} {
		if n, err := try(t.Context(), true); err != nil || n < 3 {
			t.Errorf("only tried: %d, %v", n, err)
		}
	}
	if raw, err := os.ReadFile(own); err != nil || string(raw) != "half a k" {
		t.Errorf("what is only tried leaves %q, %v", raw, err)
	}
	n, err := p.TakeKey(t.Context(), key, false)
	if err != nil || n < 3 {
		t.Fatalf("%d, %v", n, err)
	}
	reads := func(p Place) {
		t.Helper()
		db := opened(t, p)
		defer db.Close()
		if _, err := p.Secrets(db); err != nil {
			t.Error(err)
		}
	}
	reads(p)
	if raw, err := os.ReadFile(own); err != nil || !bytes.Equal(raw, key) {
		t.Errorf("the key is %q, %v", raw, err)
	}
	// A server that is given its key goes on with the one it is given.
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	p.Key = file(t, "key", string(NewKeyFile()))
	if n, err := p.TakeKey(t.Context(), key, false); err != nil || n < 3 {
		t.Errorf("%d, %v", n, err)
	}
	reads(p)
	if _, err := os.Stat(own); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a key is in its directory: %v", err)
	}
}

// Another key in the place of one, or given apart from now on, takes over what the one before
// it sealed, wherever a change was stopped.
func TestTheKeyIsChangedOrForgotten(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	p := Place{Dir: t.TempDir(), Database: dbtest.Address(t), By: "carol"}
	was := lived(t, p)
	_, ref, _ := strings.Cut(was["secrets"], "ref=sink/")
	ref = "sink/" + strings.Fields(ref)[0]
	own := filepath.Join(p.Dir, SecretsKeyFile)
	held := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(raw)
	}
	opened := func(p Place) error {
		t.Helper()
		db := opened(t, p)
		defer db.Close()
		s, err := p.Secrets(db)
		if err != nil {
			return err
		}
		if v, err := s.Get(ref); v != "the token" || err != nil {
			t.Errorf("%q, %v", v, err)
		}
		return nil
	}
	opens := func(p Place) {
		t.Helper()
		if err := opened(p); err != nil {
			t.Fatal(err)
		}
	}

	first := held(own)
	is, before, err := p.ChangeKey(t.Context())
	if err != nil || is != own || before != own+oldKey {
		t.Fatalf("%s, %s, %v", is, before, err)
	}
	opens(p)
	second := held(own)
	if second == first || held(before) != first {
		t.Error("the key is the same, or the one before is not kept")
	}
	// Stopped before anything was sealed with the new one.
	if err := errors.Join(os.WriteFile(own+oldKey, []byte(second), 0o600), writeKey(own, secrets.NewKey())); err != nil {
		t.Fatal(err)
	}
	opens(p)

	// Given apart from now on, in a file and then by systemd, and changed there.
	apart := p
	apart.Key = filepath.Join(t.TempDir(), "the key")
	if err := opened(apart); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a key that is not there: %v", err)
	}
	third, fourth := asFile(secrets.NewKey()), asFile(secrets.NewKey())
	if err := os.WriteFile(apart.Key, third, 0o600); err != nil {
		t.Fatal(err)
	}
	opens(apart)
	opens(apart)
	if held(own) != "" || held(own+oldKey) == "" {
		t.Error("a key that opens nothing any more is still the directory's")
	}
	if err := opened(p); err == nil || !strings.Contains(err.Error(), "put "+own+" back") {
		t.Errorf("without the one it is given: %v", err)
	}
	var given *GivenKey
	if _, _, err := apart.ChangeKey(t.Context()); !errors.As(err, &given) || given.In != apart.Key || given.Credential {
		t.Errorf("one that is not ours to change: %v", err)
	}
	service := p
	service.Given = map[string][]byte{KeyCredential: fourth}
	if err := opened(service); !errors.Is(err, secrets.ErrOtherKey) {
		t.Errorf("another key without the one before: %v", err)
	}
	service.Given[KeyCredential+oldKey] = third
	opens(service)
	delete(service.Given, KeyCredential+oldKey)
	opens(service)
	if _, _, err := service.ChangeKey(t.Context()); !errors.As(err, &given) || !given.Credential {
		t.Errorf("a credential: %v", err)
	}
	dir := t.TempDir()
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	if err := os.WriteFile(filepath.Join(dir, KeyCredential), fourth, 0o600); err != nil {
		t.Fatal(err)
	}
	opens(p)

	if _, err := p.Forget(t.Context(), false); err == nil {
		t.Error("identifiers that can be read are forgotten")
	}
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	n, err := p.Forget(t.Context(), false)
	if n < 3 || err != nil {
		t.Fatalf("%d, %v", n, err)
	}
	db, err := p.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, in := range []string{own, own, apart.Key, "the credential " + KeyCredential} {
		want = append(want, "carol server.key: "+in)
	}
	if did := commandsOn(t, db); did != strings.Join(append(want, "carol server.forget: "+strconv.Itoa(n)), "\n") {
		t.Errorf("the record says %q", did)
	}
	db.Close()
	left := keeps(t, p)
	if left := left["secrets"] + left["document_fields"] + left["targets"]; strings.Contains(left, "enc:") || strings.Contains(left, "sealed") || !strings.Contains(left, "Core") {
		t.Errorf("what is left is %s", left)
	}
	// What was forgotten can be typed again.
	r := serveIn(t, p, nil)
	r.targets("another", "10.0.0.1 # Edge")
}
