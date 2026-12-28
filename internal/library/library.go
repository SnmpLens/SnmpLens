// Package library is the files a team shares through its server (design/server.md): its
// MIBs, the pictures under its maps and its dashboard presets. The server's database keeps
// each of them with the versions before it, and a window has a copy of them all (internal/app,
// teamfiles.go), so that nothing it shows waits for the network, nor needs the Internet.
package library

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/database"
)

// Kind is what a file is for.
type Kind string

const (
	MIBs     Kind = "mib"
	Pictures Kind = "picture"
	Presets  Kind = "preset"
)

// Kinds are all of them.
var Kinds = []Kind{MIBs, Pictures, Presets}

// File is one as it is now.
type File struct {
	Kind Kind   `json:"kind"`
	Name string `json:"name"`
	// Sum is the SHA-256 of what it holds, and Size how much that is.
	Sum  string `json:"sum"`
	Size int64  `json:"size"`
	// Module is the one a MIB declares.
	Module string `json:"module,omitempty"`
	// Off is a MIB that is kept and not loaded.
	Off bool `json:"off,omitempty"`
	// By is who wrote it, "" for what came with SnmpLens, and At when.
	By string    `json:"by,omitempty"`
	At time.Time `json:"at"`
}

// List is every file, and the number of the last change that was made to them.
type List struct {
	Revision int64  `json:"revision"`
	Files    []File `json:"files"`
}

// Version is what a file held from At on, until the version after it. One that is Gone was
// taken away then, and ID gives what it held last.
type Version struct {
	ID   int64     `json:"id"`
	Name string    `json:"name"`
	Sum  string    `json:"sum"`
	Size int64     `json:"size"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at"`
	Gone bool      `json:"gone,omitempty"`
}

// Content is what a file holds, compressed (Pack).
type Content struct {
	Sum  string `json:"sum"`
	Body []byte `json:"body"`
}

// Change is what becomes of one file.
type Change struct {
	Name string `json:"name"`
	// Was is the sum of what whoever changes it has under that name, "" for nothing: what
	// somebody else wrote there meanwhile is not written over.
	Was string `json:"was,omitempty"`
	// Body is what it holds from now on, compressed. With none it is renamed To, or taken
	// away.
	Body []byte `json:"body,omitempty"`
	To   string `json:"to,omitempty"`
	// Instead are other MIBs that go as it comes, which held the same module.
	Instead []string `json:"instead,omitempty"`
}

// Outcome is what became of a change, nothing when it was made.
type Outcome struct {
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

// Err is why it was not made.
func (o Outcome) Err() error {
	if o.Error == "" && o.Code == "" {
		return nil
	}
	return &refusal{o.Code, o.Error}
}

// refusal is an error a window has words for, by its code when it has one.
type refusal struct{ code, text string }

func (r *refusal) Error() string     { return r.text }
func (r *refusal) ErrorCode() string { return r.code }

// Is has one that crossed the network be the one it is here.
func (r *refusal) Is(target error) bool {
	var c interface{ ErrorCode() string }
	return r.code != "" && errors.As(target, &c) && c.ErrorCode() == r.code
}

var (
	// ErrStandard is a MIB that comes with SnmpLens, which nearly every other one needs.
	ErrStandard = &refusal{"standardMib", "this MIB comes with SnmpLens: it keeps its name, and is not taken away"}
	// ErrThere is a name another file has.
	ErrThere = &refusal{"fileThere", "another file has this name"}
	// ErrFull is more than a library keeps.
	ErrFull = &refusal{"libraryFull", "the server's library is full: take files away first"}
)

const (
	// keptVersions is how many versions of a file are kept, with what it holds now.
	keptVersions = 20
	// maxChanges is how many changes are made at once, and maxAtOnce how much they hold:
	// nobody else changes anything meanwhile.
	maxChanges = 2000
	maxAtOnce  = 256 << 20
)

// limit is how many files of a kind a library keeps, and how much they hold and held. Each
// kind has its own: pictures would otherwise have every MIB forget what it held before.
type limit struct{ files, kept int64 }

var limits = map[Kind]limit{MIBs: {20_000, 4 << 30}, Pictures: {2_000, 512 << 20}, Presets: {5_000, 64 << 20}}

// Fits says why these are more files than a library keeps. A window asks it of its server.
func Fits(files []File) error {
	is := map[Kind]limit{}
	for _, f := range files {
		k := is[f.Kind]
		is[f.Kind] = limit{k.files + 1, k.kept + max(0, f.Size)}
	}
	for kind, k := range is {
		if most := limits[kind]; k.files > most.files || k.kept > most.kept {
			return fmt.Errorf("%d files of %d MB are more than a library keeps", k.files, k.kept>>20)
		}
	}
	return nil
}

//go:embed tables.sql
var tables string

// Part is its tables.
var Part = database.Part{Name: "library", Steps: []database.Step{{Name: "the files a team shares", SQL: tables}}}

// Library is the files a database keeps. The command line changes them in the same database
// as the server that runs, which sees it by their revision.
type Library struct {
	db       *database.DB
	values   database.Values
	now      func() time.Time
	standard map[string][]byte
	// changing is held by whoever changes files, two at a time: what each brings is
	// looked at whole, and a MIB of 16 MB takes a hundred while it is.
	changing chan struct{}
}

// Open is the library of a database. standard are the MIBs that come with SnmpLens, by their
// names, none of which is ever taken away.
func Open(db *database.DB, standard map[string][]byte) (*Library, error) {
	values, err := db.Values()
	if err = errors.Join(err, Part.Migrate(db)); err != nil {
		return nil, err
	}
	return &Library{db: db, values: values, now: time.Now, standard: standard, changing: make(chan struct{}, 2)}, nil
}

// Supply puts in it what comes with this version of SnmpLens, as a server does when it
// starts: the standard MIBs it has not, or has as an earlier version brought them, and the
// presets it was never offered, since one that was taken away does not come back.
func (l *Library) Supply(examples map[string][]byte) error {
	return l.change(func(tx *database.Tx) (bool, error) {
		mibs, err := l.supply(tx)
		if err != nil {
			return false, err
		}
		presets, err := l.offer(tx, examples)
		return mibs || presets, err
	})
}

// The values it keeps beside its tables: the number of the last change, and the examples it
// was offered.
const (
	revisionValue = "library"
	offeredValue  = "library examples"
)

func revision(v database.Values) (int64, error) {
	text, err := v.Get(revisionValue)
	if err != nil || text == "" {
		return 0, err
	}
	return strconv.ParseInt(text, 10, 64)
}

// Revision is the number of the last change.
func (l *Library) Revision() (int64, error) { return revision(l.values) }

// change makes changes, alone among the programs that may, and numbers them when do says
// that there was one.
func (l *Library) change(do func(*database.Tx) (bool, error)) error {
	return l.db.In(func(tx *database.Tx) error {
		if err := tx.Alone("library"); err != nil {
			return err
		}
		if done, err := do(tx); err != nil || !done {
			return err
		}
		n, err := revision(tx.Values())
		if err != nil {
			return err
		}
		// The time, or one more: a server brought back to what it was would otherwise come
		// again to a number a window has seen, over other files.
		return tx.Values().Set(revisionValue, strconv.FormatInt(max(n+1, l.now().UnixMilli()), 10))
	})
}

func (l *Library) supply(tx *database.Tx) (done bool, err error) {
	for _, name := range slices.Sorted(maps.Keys(l.standard)) {
		is, there, err := find(tx, MIBs, name)
		if err != nil {
			return false, err
		}
		if there && (is.By != "" || is.Sum == Sum(l.standard[name])) {
			continue
		}
		if err := l.supplied(tx, MIBs, name, l.standard[name]); err != nil {
			return false, err
		}
		done = true
	}
	return done, nil
}

func (l *Library) offer(tx *database.Tx, examples map[string][]byte) (done bool, err error) {
	text, err := tx.Values().Get(offeredValue)
	if err != nil {
		return false, err
	}
	offered := strings.Fields(text)
	for _, name := range slices.Sorted(maps.Keys(examples)) {
		is, there, err := find(tx, Presets, name)
		if err != nil {
			return false, err
		}
		if slices.Contains(offered, name) {
			// Taken out, it stays out; changed by somebody, it is theirs. One nobody
			// touched is brought up to date.
			if !there || is.By != "" || is.Sum == Sum(examples[name]) {
				continue
			}
		} else {
			offered = append(offered, name)
		}
		done = true
		if !there || is.By == "" && is.Sum != Sum(examples[name]) {
			if err := l.supplied(tx, Presets, name, examples[name]); err != nil {
				return false, err
			}
		}
	}
	if !done {
		return false, nil
	}
	return true, tx.Values().Set(offeredValue, strings.Join(offered, " "))
}

// supplied puts in it a file that comes with SnmpLens.
func (l *Library) supplied(tx *database.Tx, kind Kind, name string, raw []byte) error {
	r, err := readied(kind, raw, nil)
	if err == nil {
		err = l.put(tx, kind, "", Change{Name: name}, r)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// find is a file by its name, whatever its capitals.
func find(in database.Querier, kind Kind, name string) (f File, ok bool, err error) {
	f.Kind = kind
	err = in.QueryRow(`SELECT name, sum, module, switched_off, author FROM library_files WHERE kind = ? AND folded = ?`, kind, folded(name)).
		Scan(&f.Name, &f.Sum, &f.Module, &f.Off, &f.By)
	if errors.Is(err, sql.ErrNoRows) {
		return File{}, false, nil
	}
	return f, err == nil, err
}

func folded(name string) string { return strings.ToLower(name) }

// List is what there is, by kind and by name.
func (l *Library) List() (list List, err error) {
	list.Files = []File{}
	err = l.db.Snapshot(context.Background(), func(tx *database.Tx) error {
		if list.Revision, err = revision(tx.Values()); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT f.kind, f.name, f.sum, c.size, f.module, f.switched_off, f.author, f.at
			FROM library_files f JOIN library_contents c ON c.sum = f.sum ORDER BY f.kind, f.name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f File
			if err := rows.Scan(&f.Kind, &f.Name, &f.Sum, &f.Size, &f.Module, &f.Off, &f.By, database.Time(&f.At)); err != nil {
				return err
			}
			list.Files = append(list.Files, f)
		}
		return rows.Err()
	})
	return list, err
}

// What is given at once of what files hold: how much, compressed, and of how many. Whoever
// wants more asks again.
const (
	maxGiven = 4 << 20
	maxAsked = 1000
)

// Contents gives what the first of these hold, one at least when there is one: those that
// are not in the answer are to be asked again, and one that is no longer kept is not given.
func (l *Library) Contents(sums []string) ([]Content, error) {
	out, size := []Content{}, 0
	for _, sum := range sums[:min(len(sums), maxAsked)] {
		c := Content{Sum: sum}
		err := l.db.QueryRow(`SELECT body FROM library_contents WHERE sum = ?`, sum).Scan(&c.Body)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if size += len(c.Body); size > maxGiven && len(out) > 0 {
			break
		}
		out = append(out, c)
	}
	return out, nil
}

// Versions are what a file held before what it holds now, the newest first.
func (l *Library) Versions(kind Kind, name string) ([]Version, error) {
	is, _, err := find(l.db, kind, name)
	if err != nil {
		return nil, err
	}
	list, err := l.versions(false, `SELECT v.version, v.name, v.sum, c.size, v.author, v.at FROM library_versions v JOIN library_contents c ON c.sum = v.sum
		WHERE v.kind = ? AND v.folded = ? ORDER BY v.version DESC`, kind, folded(name))
	for len(list) > 0 && list[0].Sum == is.Sum {
		list = list[1:]
	}
	return list, err
}

// maxGone is how many of the files that were taken away are listed.
const maxGone = 1000

// Gone are the files that were taken away and did not come back, the last first, each with
// who took it.
func (l *Library) Gone(kind Kind) ([]Version, error) {
	return l.versions(true, `SELECT held.version, v.name, held.sum, c.size, v.author, v.at FROM library_versions v
		JOIN library_versions held ON held.version = (SELECT MAX(version) FROM library_versions WHERE kind = v.kind AND folded = v.folded AND sum IS NOT NULL)
		JOIN library_contents c ON c.sum = held.sum
		WHERE v.kind = ? AND v.sum IS NULL AND v.version = (SELECT MAX(version) FROM library_versions WHERE kind = v.kind AND folded = v.folded)
		ORDER BY v.version DESC LIMIT ?`, kind, maxGone)
}

func (l *Library) versions(gone bool, query string, args ...any) ([]Version, error) {
	rows, err := l.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		v := Version{Gone: gone}
		if err := rows.Scan(&v.ID, &v.Name, &v.Sum, &v.Size, &v.By, database.Time(&v.At)); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Held is what a version held, and the name of the file it was of.
type Held struct {
	Name string `json:"name"`
	Content
}

// Held is a version, by its ID.
func (l *Library) Held(kind Kind, id int64) (h Held, err error) {
	err = l.db.QueryRow(`SELECT v.name, c.sum, c.body FROM library_versions v JOIN library_contents c ON c.sum = v.sum WHERE v.kind = ? AND v.version = ?`,
		kind, id).Scan(&h.Name, &h.Sum, &h.Body)
	if errors.Is(err, sql.ErrNoRows) {
		err = engine.ErrGone
	}
	return h, err
}

// ready is what a file is to hold, once it was looked at.
type ready struct {
	sum, module string
	size        int
	body        []byte
}

// readied looks at what a file is to hold: raw, and body when somebody compressed it.
func readied(kind Kind, raw, body []byte) (*ready, error) {
	module, err := gate(kind, raw)
	if err != nil {
		return nil, err
	}
	// One that somebody made to take more room than it has to is made again.
	if body == nil || len(body) > len(raw)+1024 {
		body = Pack(raw)
	}
	return &ready{Sum(raw), module, len(raw), body}, nil
}

// Change makes changes for somebody, each whole or not at all, and says what became of each.
func (l *Library) Change(kind Kind, by string, list []Change) ([]Outcome, error) {
	if !slices.Contains(Kinds, kind) {
		return nil, fmt.Errorf("%q is no kind of file", kind)
	}
	size := len(list)
	for _, c := range list {
		if size += len(c.Instead); kind != MIBs && len(c.Instead) > 0 {
			return nil, errors.New("only a MIB comes instead of others")
		}
	}
	if size > maxChanges {
		return nil, fmt.Errorf("%d changes are too many at once: %d at most", size, maxChanges)
	}
	l.changing <- struct{}{}
	defer func() { <-l.changing }()
	out, is := make([]Outcome, len(list)), make([]*ready, len(list))
	// Before anything waits for this.
	all := 0
	for i, c := range list {
		if c.Body == nil {
			continue
		}
		raw, err := unpack(c.Body, mostOf[kind])
		if all += len(raw); all > maxAtOnce {
			return nil, fmt.Errorf("that is too much at once: %d MB at most", maxAtOnce>>20)
		}
		if err == nil {
			is[i], err = readied(kind, raw, c.Body)
		}
		out[i] = outcomeOf(err)
	}
	most := limits[kind]
	return out, l.change(func(tx *database.Tx) (any bool, err error) {
		var files int64
		if err := tx.QueryRow(`SELECT COUNT(*) FROM library_files WHERE kind = ?`, kind).Scan(&files); err != nil {
			return false, err
		}
		kept, err := keptOf(tx, kind)
		if err != nil {
			return false, err
		}
		for i, c := range list {
			if out[i] != (Outcome{}) {
				continue
			}
			if r := is[i]; r != nil {
				if kept+int64(r.size) > most.kept {
					if kept, err = l.room(tx, kind, int64(r.size)); err != nil {
						return false, err
					}
				}
				if kept+int64(r.size) > most.kept || c.Was == "" && files >= most.files {
					out[i] = outcomeOf(ErrFull)
					continue
				}
			}
			done, why, err := l.one(tx, kind, by, c, is[i])
			if err != nil {
				return false, err
			}
			out[i], any = outcomeOf(why), any || done
			if done && is[i] != nil {
				kept += int64(is[i].size)
				if c.Was == "" {
					files++
				}
			}
		}
		return any, nil
	})
}

// keptOf is how much the files of a kind hold and held.
func keptOf(tx *database.Tx, kind Kind) (kept int64, err error) {
	err = tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM library_contents WHERE sum IN (SELECT sum FROM library_versions WHERE kind = ? AND sum IS NOT NULL)`, kind).Scan(&kept)
	return kept, err
}

// room forgets what files of a kind held, the oldest first, until there is room for more, and
// says how much is kept then.
func (l *Library) room(tx *database.Tx, kind Kind, more int64) (kept int64, err error) {
	for {
		if kept, err = keptOf(tx, kind); err != nil || kept+more <= limits[kind].kept {
			return kept, err
		}
		done, err := tx.Exec(`DELETE FROM library_versions WHERE version IN (SELECT v.version FROM library_versions v WHERE v.kind = ?
			AND NOT EXISTS (SELECT 1 FROM library_files f WHERE f.kind = v.kind AND f.folded = v.folded AND f.sum = v.sum) ORDER BY v.version LIMIT 100)`, kind)
		if err != nil {
			return kept, err
		}
		if n, err := done.RowsAffected(); err != nil || n == 0 {
			return kept, err
		}
		if _, err := tx.Exec(`DELETE FROM library_contents WHERE ` + heldByNone); err != nil {
			return kept, err
		}
	}
}

// heldByNone are the contents that no file holds nor held.
const heldByNone = `NOT EXISTS (SELECT 1 FROM library_files f WHERE f.sum = library_contents.sum) AND NOT EXISTS (SELECT 1 FROM library_versions v WHERE v.sum = library_contents.sum)`

func outcomeOf(err error) Outcome {
	if err == nil {
		return Outcome{}
	}
	return Outcome{Error: err.Error(), Code: engine.CodeOf(err)}
}

// one makes a change: why says why it was not made, and err that nothing can be.
func (l *Library) one(tx *database.Tx, kind Kind, by string, c Change, r *ready) (done bool, why, err error) {
	is, there, err := find(tx, kind, c.Name)
	if err != nil {
		return false, nil, err
	}
	switch {
	case r != nil && there && is.Sum == r.sum:
		// Somebody did it already.
		done, err := l.instead(tx, kind, by, is.Name, c.Instead)
		return done, nil, err
	case there && c.Was == "":
		return false, ErrThere, nil
	case !there && (r == nil || c.Was != ""):
		return false, engine.ErrGone, nil
	case there && c.Was != is.Sum:
		return false, engine.ErrOvertaken, nil
	case r != nil:
		if there {
			c.Name = is.Name
		} else if why := NameOf(kind, c.Name); why != nil {
			return false, why, nil
		}
		if raw, ok := l.standard[c.Name]; ok && kind == MIBs && Sum(raw) == r.sum {
			by = "" // as it came with SnmpLens, and following it from now on
		}
		return true, nil, l.put(tx, kind, by, c, r)
	case kind == MIBs && l.standard[is.Name] != nil:
		return false, ErrStandard, nil
	case c.To == "":
		return true, nil, l.take(tx, kind, by, is.Name)
	}
	if why := NameOf(kind, c.To); why != nil {
		return false, why, nil
	}
	if other, taken, err := find(tx, kind, c.To); err != nil || taken && other.Name != is.Name {
		return false, ErrThere, err
	}
	// What it held goes with it, and it is the last to have come by this name.
	if _, err := tx.Exec(`UPDATE library_files SET name = ?, folded = ? WHERE kind = ? AND name = ?`, c.To, folded(c.To), kind, is.Name); err != nil {
		return false, nil, err
	}
	if _, err := tx.Exec(`UPDATE library_versions SET name = ?, folded = ? WHERE kind = ? AND folded = ?`, c.To, folded(c.To), kind, folded(is.Name)); err != nil {
		return false, nil, err
	}
	return true, nil, l.version(tx, kind, c.To, is.Sum, by, database.Stamp(l.now()))
}

// instead takes away the files that name comes instead of.
func (l *Library) instead(tx *database.Tx, kind Kind, by, name string, others []string) (any bool, err error) {
	for _, other := range others {
		is, there, err := find(tx, kind, other)
		if err != nil {
			return false, err
		}
		if !there || is.Name == name || kind == MIBs && l.standard[is.Name] != nil {
			continue
		}
		if err := l.take(tx, kind, by, is.Name); err != nil {
			return false, err
		}
		any = true
	}
	return any, nil
}

// put writes a file, and takes away those it comes instead of.
func (l *Library) put(tx *database.Tx, kind Kind, by string, c Change, r *ready) error {
	if _, err := l.instead(tx, kind, by, c.Name, c.Instead); err != nil {
		return err
	}
	at := database.Stamp(l.now())
	if _, err := tx.Exec(`INSERT INTO library_contents (sum, size, body) VALUES (?, ?, ?) ON CONFLICT (sum) DO NOTHING`, r.sum, r.size, r.body); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO library_files (kind, name, folded, sum, module, switched_off, author, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, name) DO UPDATE SET sum = excluded.sum, module = excluded.module, author = excluded.author, at = excluded.at`,
		kind, c.Name, folded(c.Name), r.sum, r.module, false, by, at); err != nil {
		return err
	}
	return l.version(tx, kind, c.Name, r.sum, by, at)
}

// take takes a file away. What it held is kept as any version is.
func (l *Library) take(tx *database.Tx, kind Kind, by, name string) error {
	if _, err := tx.Exec(`DELETE FROM library_files WHERE kind = ? AND name = ?`, kind, name); err != nil {
		return err
	}
	return l.version(tx, kind, name, nil, by, database.Stamp(l.now()))
}

// version writes down what a file holds from now on, and forgets the oldest it held.
func (l *Library) version(tx *database.Tx, kind Kind, name string, sum any, by string, at any) error {
	if _, err := tx.Exec(`INSERT INTO library_versions (kind, name, folded, sum, author, at) VALUES (?, ?, ?, ?, ?, ?)`, kind, name, folded(name), sum, by, at); err != nil {
		return err
	}
	const old = `kind = ? AND folded = ? AND version <= COALESCE((SELECT version FROM library_versions WHERE kind = ? AND folded = ? ORDER BY version DESC LIMIT 1 OFFSET ?), 0)`
	args := []any{kind, folded(name), kind, folded(name), keptVersions}
	rows, err := tx.Query(`SELECT DISTINCT sum FROM library_versions WHERE sum IS NOT NULL AND `+old, args...)
	if err != nil {
		return err
	}
	var held []string
	for rows.Next() {
		var s string
		err = errors.Join(err, rows.Scan(&s))
		held = append(held, s)
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM library_versions WHERE `+old, args...); err != nil {
		return err
	}
	for _, s := range held {
		if _, err := tx.Exec(`DELETE FROM library_contents WHERE sum = ? AND `+heldByNone, s); err != nil {
			return err
		}
	}
	return nil
}

// Switch has MIBs loaded, or kept without being, and says how many that changed.
func (l *Library) Switch(names []string, off bool) (n int, err error) {
	if int64(len(names)) > limits[MIBs].files {
		return 0, ErrFull
	}
	err = l.change(func(tx *database.Tx) (bool, error) {
		turn, err := tx.Prepare(`UPDATE library_files SET switched_off = ? WHERE kind = ? AND name = ? AND switched_off <> ?`)
		if err != nil {
			return false, err
		}
		n = 0
		for _, name := range names {
			done, err := turn.Exec(off, MIBs, name, off)
			if err != nil {
				return false, err
			}
			changed, err := done.RowsAffected()
			if err != nil {
				return false, err
			}
			n += int(changed)
		}
		return n > 0, nil
	})
	return n, err
}
