package app

import (
	"cmp"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
)

// tabled are a server's documents, in its database: what they have many of, a target, a
// group, a profile, a map, a place on one, is a row, and so is each field of the rest. They
// are read once, and asked for whole as this computer's are; what is written of one is the
// rows that changed, and it is written when save returns.
type tabled struct {
	db *database.DB
	// writing is held by whoever writes, and mu while what is held is read or replaced.
	writing sync.Mutex
	mu      sync.Mutex
	held    map[string]heldRows
}

type heldRows struct {
	text string
	rows rows
}

//go:embed teamtables.sql
var teamTablesSQL string

// TeamPart is where the documents a team shares are kept.
var TeamPart = database.Part{Name: "documents", Steps: []database.Step{{Name: "the documents a team shares", SQL: teamTablesSQL}}}

// teamTables are the tables, but for map_seen, which is no document's.
var teamTables = []database.Table{
	{Name: "document_fields", Keys: []string{"document", "field"}, Columns: []string{"value"}},
	{Name: "targets", Keys: []string{"address"}, Columns: []string{"place", "label", "group_id", "override", "location"}},
	{Name: "target_groups", Keys: []string{"id"}, Columns: []string{"place", "name", "fields"}},
	{Name: "credential_profiles", Keys: []string{"id"}, Columns: []string{"place", "name", "fields"}},
	{Name: "maps", Keys: []string{"id"}, Columns: []string{"place", "name", "fields"}},
	{Name: "map_places", Keys: []string{"map", "view", "device"}, Columns: []string{"spot"}},
}

// The columns of targets.
const (
	targetLine = iota
	targetLabel
	targetGroup
	targetOverride
	targetLocation
	targetColumns
)

// rowKey is what a row is known by, "" where its table has fewer keys, and rows are those of
// a document by their table: the other columns of each, a text, a number, or nil.
type (
	rowKey [3]string
	rows   map[string]map[rowKey][]any
)

func (r rows) put(table string, k rowKey, columns ...any) {
	if r[table] == nil {
		r[table] = map[rowKey][]any{}
	}
	r[table][k] = columns
}

func (r rows) has(table string, k rowKey) bool { _, ok := r[table][k]; return ok }

// jsonColumn is a value as a column has it.
func jsonColumn(v any) (string, error) {
	raw, err := team.Encode(v)
	return database.JSON(raw), err
}

// rowsOf takes a document apart. What has no place in a table, a group without an identity,
// stays in its field.
func rowsOf(key string, doc map[string]any) (rows, error) {
	r := rows{}
	var bad error
	column := func(v any) string {
		text, err := jsonColumn(v)
		bad = cmp.Or(bad, err)
		return text
	}
	// listed puts the elements of a list in a table, and gives what is left of it.
	listed := func(table string, v any, inside func(id string, m map[string]any)) any {
		list, ok := v.([]any)
		if !ok {
			return v
		}
		left := []any{}
		for i, x := range list {
			m, _ := x.(map[string]any)
			id, _ := m["id"].(string)
			if id = database.Text(id); id == "" || r.has(table, rowKey{id}) {
				left = append(left, x)
				continue
			}
			fields := maps.Clone(m)
			delete(fields, "id")
			var name any
			if text, ok := fields["name"].(string); ok {
				name = database.Text(text)
				delete(fields, "name")
			}
			if inside != nil {
				inside(id, fields)
			}
			r.put(table, rowKey{id}, i, name, column(fields))
		}
		return left
	}
	target := func(address string) []any {
		k := rowKey{database.Text(address)}
		if !r.has("targets", k) {
			r.put("targets", k, make([]any, targetColumns)...)
		}
		return r["targets"][k]
	}
	// ofTargets puts what a field says of each target in a column.
	ofTargets := func(v any, at int, as func(any) (any, bool)) any {
		m, ok := v.(map[string]any)
		if !ok {
			return v
		}
		left := map[string]any{}
		for address, x := range m {
			if c, ok := as(x); ok && address != "" {
				target(address)[at] = c
			} else {
				left[address] = x
			}
		}
		return left
	}
	document := func(x any) (any, bool) { return column(x), true }
	for field, v := range doc {
		switch key + "/" + field {
		case settingsKey + "/targets":
			if text, ok := v.(string); ok {
				for i, t := range parseTargets(text) {
					if at := target(t.Address); t.Address != "" && at[targetLine] == nil {
						at[targetLine], at[targetLabel] = i, database.Text(t.Label)
					}
				}
				delete(r["targets"], rowKey{})
				v = ""
			}
		case settingsKey + "/targetGroupAssignments":
			v = ofTargets(v, targetGroup, func(x any) (any, bool) {
				id, ok := x.(string)
				return database.Text(id), ok
			})
		case settingsKey + "/targetOverrides":
			v = ofTargets(v, targetOverride, document)
		case settingsKey + "/targetLocations":
			v = ofTargets(v, targetLocation, document)
		case settingsKey + "/targetGroups":
			v = listed("target_groups", v, nil)
		case settingsKey + "/credentialProfiles":
			v = listed("credential_profiles", v, nil)
		case mapsKey + "/maps":
			v = listed("maps", v, func(id string, m map[string]any) {
				others, ok := m["others"].(map[string]any)
				if !ok {
					return
				}
				views := map[string]any{}
				for view, x := range others {
					views[view] = x
					o, _ := x.(map[string]any)
					spots, ok := o["spots"].(map[string]any)
					if !ok {
						continue
					}
					o = maps.Clone(o)
					o["spots"] = map[string]any{}
					views[view] = o
					for device, spot := range spots {
						r.put("map_places", rowKey{id, database.Text(view), database.Text(device)}, column(spot))
					}
				}
				m["others"] = views
			})
		}
		r.put("document_fields", rowKey{key, database.Text(field)}, column(v))
	}
	return r, bad
}

// document puts it together again.
func (r rows) document(key string) (map[string]any, error) {
	doc := map[string]any{}
	var bad error
	value := func(column any) any {
		text, _ := column.(string)
		v, err := team.Decode([]byte(text))
		bad = cmp.Or(bad, err)
		return v
	}
	for k, c := range r["document_fields"] {
		doc[k[1]] = value(c[0])
	}
	listed := func(field, table string, inside func(id string, m map[string]any)) {
		left, _ := doc[field].([]any)
		list := []any{}
		for _, k := range inPlace(r[table], 0) {
			c := r[table][k]
			m, _ := value(c[2]).(map[string]any)
			if m == nil {
				m = map[string]any{}
			}
			m["id"] = k[0]
			if c[1] != nil {
				m["name"] = c[1]
			}
			if inside != nil {
				inside(k[0], m)
			}
			list = append(list, m)
		}
		if len(list) > 0 {
			doc[field] = append(list, left...)
		}
	}
	switch key {
	case settingsKey:
		var list []Target
		for _, k := range inPlace(r["targets"], targetLine) {
			label, _ := r["targets"][k][targetLabel].(string)
			list = append(list, Target{Address: k[0], Label: label, Enabled: true})
		}
		if len(list) > 0 {
			doc["targets"] = serializeTargets(list)
		}
		for k, c := range r["targets"] {
			if c[targetGroup] != nil {
				putIn(doc, []string{"targetGroupAssignments", k[0]}, c[targetGroup])
			}
			if c[targetOverride] != nil {
				putIn(doc, []string{"targetOverrides", k[0]}, value(c[targetOverride]))
			}
			if c[targetLocation] != nil {
				putIn(doc, []string{"targetLocations", k[0]}, value(c[targetLocation]))
			}
		}
		listed("targetGroups", "target_groups", nil)
		listed("credentialProfiles", "credential_profiles", nil)
	case mapsKey:
		on := map[string][]rowKey{}
		for k := range r["map_places"] {
			on[k[0]] = append(on[k[0]], k)
		}
		listed("maps", "maps", func(id string, m map[string]any) {
			for _, k := range on[id] {
				putIn(m, []string{"others", k[1], "spots", k[2]}, value(r["map_places"][k][0]))
			}
		})
	}
	return doc, bad
}

// inPlace are the rows that have a place in the list they are of, the number at column, in
// their order.
func inPlace(of map[rowKey][]any, column int) []rowKey {
	var out []rowKey
	for k, c := range of {
		if c[column] != nil {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b rowKey) int {
		pa, _ := of[a][column].(int)
		pb, _ := of[b][column].(int)
		return cmp.Or(cmp.Compare(pa, pb), cmp.Compare(a[0], b[0]))
	})
	return out
}

// write writes what makes is of was, all of it or nothing.
func (was rows) write(db *database.DB, is rows) error {
	return db.In(func(tx *database.Tx) error {
		for _, t := range teamTables {
			put, gone := was.changes(t, is)
			if err := t.Take(tx, gone); err != nil {
				return err
			}
			if err := t.Put(tx, put); err != nil {
				return err
			}
		}
		return nil
	})
}

// changes are the rows of a table that are to be written and the keys of those that are to
// go.
func (was rows) changes(t database.Table, is rows) (put, gone [][]any) {
	keysOf := func(k rowKey) []any {
		out := make([]any, len(t.Keys))
		for i := range out {
			out[i] = k[i]
		}
		return out
	}
	for k, c := range is[t.Name] {
		if before, ok := was[t.Name][k]; !ok || !slices.Equal(before, c) {
			put = append(put, append(keysOf(k), c...))
		}
	}
	for k := range was[t.Name] {
		if !is.has(t.Name, k) {
			gone = append(gone, keysOf(k))
		}
	}
	return put, gone
}

// readRows reads the rows of every document.
func readRows(db *database.DB) (map[string]rows, error) {
	out := map[string]rows{settingsKey: {}, mapsKey: {}}
	for _, t := range teamTables {
		if err := readTable(db, t, func(k rowKey, columns []any) {
			key := settingsKey
			switch t.Name {
			case "document_fields":
				if key = k[0]; out[key] == nil {
					out[key] = rows{}
				}
			case "maps", "map_places":
				key = mapsKey
			}
			out[key].put(t.Name, k, columns...)
		}); err != nil {
			return nil, fmt.Errorf("%s: %w", t.Name, err)
		}
	}
	return out, nil
}

func readTable(db *database.DB, t database.Table, each func(k rowKey, columns []any)) error {
	names := slices.Concat(t.Keys, t.Columns)
	found, err := db.Query("SELECT " + strings.Join(names, ", ") + " FROM " + t.Name)
	if err != nil {
		return err
	}
	defer found.Close()
	for found.Next() {
		var k rowKey
		texts, numbers := make([]sql.NullString, len(names)), make([]sql.NullInt64, len(names))
		to := make([]any, len(names))
		for i, name := range names {
			if to[i] = &texts[i]; name == "place" {
				to[i] = &numbers[i]
			}
		}
		if err := found.Scan(to...); err != nil {
			return err
		}
		var columns []any
		for i := range names {
			var v any
			if texts[i].Valid {
				v = texts[i].String
			} else if numbers[i].Valid {
				v = int(numbers[i].Int64)
			}
			if i < len(t.Keys) {
				k[i], _ = v.(string)
			} else {
				columns = append(columns, v)
			}
		}
		each(k, columns)
	}
	return found.Err()
}

// load reads the documents, once.
func (t *tabled) load() (map[string]heldRows, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held != nil {
		return t.held, nil
	}
	if err := TeamPart.Migrate(t.db); err != nil {
		return nil, err
	}
	read, err := readRows(t.db)
	if err != nil {
		return nil, err
	}
	held := map[string]heldRows{}
	for key, r := range read {
		if len(r) == 0 {
			continue
		}
		// A database writes a document its own way: the rows are held as this does.
		doc, err := r.document(key)
		if err == nil {
			r, err = rowsOf(key, doc)
		}
		if err == nil {
			held[key], err = holding(key, r)
		}
		if err != nil {
			return nil, fmt.Errorf("the document %q cannot be read: %w", key, err)
		}
	}
	t.held = held
	return held, nil
}

// holding is a document as its rows make it: what is held is what a start would read.
func holding(key string, r rows) (heldRows, error) {
	doc, err := r.document(key)
	if err != nil {
		return heldRows{}, err
	}
	text, err := team.Write(doc)
	return heldRows{text, r}, err
}

func (t *tabled) get(key string) (string, bool, error) {
	held, err := t.load()
	if err != nil {
		return "", false, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := held[key]
	return h.text, ok, nil
}

func (t *tabled) save(key, _, is string) error {
	doc, err := team.Read(is)
	if err != nil {
		return err
	}
	r, err := rowsOf(key, doc)
	if err != nil {
		return err
	}
	return t.write(key, r)
}

func (t *tabled) remove(key string) error { return t.write(key, rows{}) }

// settle has nothing to wait for.
func (*tabled) settle(string) error { return nil }

func (t *tabled) write(key string, r rows) error {
	t.writing.Lock()
	defer t.writing.Unlock()
	held, err := t.load()
	if err != nil {
		return err
	}
	is, err := holding(key, r)
	if err != nil {
		return err
	}
	// Only whoever writes changes it.
	if err := held[key].rows.write(t.db, is.rows); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(is.rows) == 0 {
		delete(t.held, key)
	} else {
		t.held[key] = is
	}
	return nil
}

var mapSeenTable = database.Table{Name: "map_seen", Keys: []string{"address"}, Columns: []string{"at", "said"}}

// seen is what each device of the maps said last.
func (t *tabled) seen() (map[string]MapSeen, error) {
	if _, err := t.load(); err != nil {
		return nil, err
	}
	found, err := t.db.Query(`SELECT address, said FROM map_seen`)
	if err != nil {
		return nil, err
	}
	defer found.Close()
	out := map[string]MapSeen{}
	for found.Next() {
		var address, said string
		var s MapSeen
		if err := found.Scan(&address, &said); err != nil {
			return nil, err
		}
		// One this version cannot read is asked again.
		if json.Unmarshal([]byte(said), &s) == nil {
			out[address] = s
		}
	}
	return out, found.Err()
}

func (t *tabled) keepSeen(said map[string]MapSeen, gone []string) error {
	var put, take [][]any
	for address, s := range said {
		raw, err := json.Marshal(s)
		if err != nil {
			return err
		}
		put = append(put, []any{database.Text(address), database.Stamp(s.At), database.JSON(raw)})
	}
	for _, address := range gone {
		take = append(take, []any{database.Text(address)})
	}
	return t.db.In(func(tx *database.Tx) error {
		if err := mapSeenTable.Take(tx, take); err != nil {
			return err
		}
		return mapSeenTable.Put(tx, put)
	})
}

// ForgetCredentials takes out of the documents of a database the credentials that were sealed
// with a key that is lost.
func ForgetCredentials(db *database.DB) error {
	docs := &tabled{db: db}
	was, ok, err := docs.get("settings")
	if err != nil || !ok {
		return err
	}
	settings, err := team.Read(was)
	if err != nil {
		return err
	}
	for _, slot := range credentialSlots(settings) {
		if v, _ := slot.get().(string); strings.HasPrefix(v, settingsPrefix) {
			slot.set("")
		}
	}
	is, err := team.Write(settings)
	if err != nil {
		return err
	}
	return docs.save("settings", was, is)
}
