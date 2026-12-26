package team

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// What changed in a document is what is sent, never the document: two people who
// change two targets at once each send their own, and neither writes over the
// other's. A change is worked out from what its author had read (Diff) and made
// to what the document has become since (Apply).

// Edit is one change: what is at Path is now Value, or gone without one; or, for
// a list, the order its elements now have.
type Edit struct {
	Path  []Step          `json:"path"`
	Value json.RawMessage `json:"value,omitempty"`
	Order []string        `json:"order,omitempty"`
}

// Step is one step of a path: a field of an object, or the element of a list
// that has this identity (identityOf).
type Step struct{ Field, Element string }

func (s Step) MarshalJSON() ([]byte, error) {
	if s.Element != "" {
		return json.Marshal(map[string]string{"is": s.Element})
	}
	return json.Marshal(s.Field)
}

func (s *Step) UnmarshalJSON(raw []byte) error {
	*s = Step{}
	if len(raw) > 0 && raw[0] == '"' {
		return json.Unmarshal(raw, &s.Field)
	}
	var e struct {
		Is string `json:"is"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return err
	}
	if e.Is == "" {
		return errors.New("a step says neither a field nor an element")
	}
	s.Element = e.Is
	return nil
}

func (s Step) String() string {
	if s.Element != "" {
		return "[" + s.Element + "]"
	}
	return s.Field
}

// at is the way to what e changes, without what it becomes: that may be a password.
func (e Edit) at() string {
	parts := make([]string, min(len(e.Path), maxPath))
	for i := range parts {
		parts[i] = e.Path[i].String()
	}
	return strings.Join(parts, "/")
}

func (e Edit) String() string {
	switch {
	case e.Order != nil:
		return e.at() + " in the order " + strings.Join(e.Order, ", ")
	case e.Value == nil:
		return e.at() + " gone"
	}
	return e.at() + " = " + string(e.Value)
}

// Shape is what a document holds that its JSON does not say.
type Shape struct {
	// Lines are the fields that are a text of one element a line, and what gives
	// the identity of a line.
	Lines map[string]func(line string) string
	// Records are the objects that are one thing, and change whole, by their
	// path, "*" standing for any step: the x of a place without its y is
	// nobody's place.
	Records [][]string
}

func (s Shape) record(path []Step) bool {
	return slices.ContainsFunc(s.Records, func(r []string) bool {
		if len(r) != len(path) {
			return false
		}
		for i, want := range r {
			if want != "*" && want != path[i].Field {
				return false
			}
		}
		return true
	})
}

// Read is a document as its fields, its numbers as they are written.
func Read(raw string) (map[string]any, error) {
	out := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber() // or a large one would come back another
	if err := d.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// Decode is any value as Read gives one.
func Decode(raw []byte) (v any, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err = d.Decode(&v)
	return v, err
}

// Encode is a value as Write writes one.
// Encode is a value as Write writes one.
func Encode(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n"), err
}

// identityOf is what an element of a list is known by: a text by itself, an
// object by its id or else its name.
func identityOf(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case map[string]any:
		for _, k := range []string{"id", "name"} { // byID says which
			if s, ok := v[k].(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func byID(v any) bool {
	m, _ := v.(map[string]any)
	id, _ := m["id"].(string)
	return id != ""
}

// identified are the identities of a list's elements, in their order, when each
// has one of its own.
func identified(list []any) ([]string, bool) {
	ids := make([]string, len(list))
	seen := make(map[string]bool, len(list))
	for i, v := range list {
		id := identityOf(v)
		if id == "" || seen[id] {
			return nil, false
		}
		ids[i], seen[id] = id, true
	}
	return ids, true
}

// lines makes a list of a text of one element a line, and text makes it again.
func (s Shape) lines(field string, v any) ([]any, bool) {
	if s.Lines[field] == nil {
		return nil, false
	}
	text, _ := v.(string)
	var out []any
	seen := map[string]bool{}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		id := s.Lines[field](line)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, line)
	}
	return out, true
}

func text(list []any) string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		if line, ok := v.(string); ok {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// Diff is what was done to was to give is.
func (s Shape) Diff(was, is string) ([]Edit, error) {
	a, err := Read(was)
	if err != nil {
		return nil, err
	}
	b, err := Read(is)
	if err != nil {
		return nil, err
	}
	d := differ{shape: s}
	d.object(nil, a, b)
	return d.edits, d.err
}

type differ struct {
	shape Shape
	edits []Edit
	err   error
}

func (d *differ) set(path []Step, v any) {
	raw, err := Encode(v)
	d.err = errors.Join(d.err, err)
	d.edits = append(d.edits, Edit{Path: path, Value: raw})
}

func (d *differ) take(path []Step) { d.edits = append(d.edits, Edit{Path: path}) }

func deeper(path []Step, s Step) []Step { return append(slices.Clone(path), s) }

func (d *differ) object(path []Step, was, is map[string]any) {
	keys := slices.Collect(maps.Keys(was))
	for k := range is {
		if _, ok := was[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		at := deeper(path, Step{Field: k})
		a, had := was[k]
		b, has := is[k]
		if len(path) == 0 {
			if la, ok := d.shape.lines(k, a); ok {
				lb, _ := d.shape.lines(k, b)
				d.list(at, la, lb, d.shape.Lines[k])
				continue
			}
			// A field that is written only when it holds something: what others
			// put in it meanwhile stays.
			if !had {
				a = emptyLike(b)
			}
			if !has {
				b = emptyLike(a)
			}
			if a != nil && b != nil {
				d.value(at, a, b)
				continue
			}
		}
		switch {
		case !has:
			d.take(at)
		case !had && !d.shape.record(at):
			if !empty(b) {
				d.value(at, nil, b)
			}
		case !had:
			d.set(at, b)
		default:
			d.value(at, a, b)
		}
	}
}

func emptyLike(v any) any {
	switch v := v.(type) {
	case map[string]any:
		return map[string]any{}
	case []any:
		if _, ok := identified(v); ok {
			return []any{}
		}
	}
	return nil
}

// empty says a field written for the first time says no more than its absence
// did: every writing of the targets writes their overrides, none of them
// included.
func empty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	}
	return false
}

func (d *differ) value(path []Step, was, is any) {
	if reflect.DeepEqual(was, is) {
		return
	}
	// A list or a map that is not there yet, or that Go writes as a null, is an empty
	// one: what two people put in it at once is in it together.
	switch b := is.(type) {
	case map[string]any:
		if a, ok := was.(map[string]any); (ok || was == nil && len(b) > 0) && !d.shape.record(path) {
			said := len(d.edits)
			d.object(path, a, b)
			if !ok && len(d.edits) == said {
				d.set(path, is) // there is one, though it holds nothing
			}
			return
		}
	case []any:
		if a, ok := was.([]any); ok || was == nil && len(b) > 0 {
			_, ok1 := identified(a)
			_, ok2 := identified(b)
			if ok1 && ok2 {
				d.list(path, a, b, nil)
				return
			}
		}
	}
	d.set(path, is)
}

func (d *differ) list(path []Step, was, is []any, id func(string) string) {
	of := func(v any) string {
		if id != nil {
			line, _ := v.(string)
			return id(line)
		}
		return identityOf(v)
	}
	before, after := map[string]any{}, map[string]bool{}
	for _, v := range was {
		before[of(v)] = v
	}
	var order []string
	for _, v := range is {
		after[of(v)] = true
		order = append(order, of(v))
	}
	// The order they have once the changes are made without one being said.
	var plain []string
	for _, v := range was {
		if k := of(v); after[k] {
			plain = append(plain, k)
		} else {
			d.take(deeper(path, Step{Element: k}))
		}
	}
	for _, v := range is {
		k := of(v)
		a, had := before[k]
		at := deeper(path, Step{Element: k})
		if !had {
			plain = append(plain, k)
		}
		if !had || byID(a) != byID(v) { // known by another field, it would be lost half way
			d.set(at, v)
		} else {
			d.value(at, a, v)
		}
	}
	if !slices.Equal(order, plain) {
		d.edits = append(d.edits, Edit{Path: path, Order: order})
	}
}

// Apply is doc with the edits made to it. One about an element that is gone is
// dropped: whoever took it away did so after what it was changed from.
func (s Shape) Apply(doc string, edits []Edit) (string, error) {
	root, err := Read(doc)
	if err != nil {
		return "", err
	}
	texts := map[string]*lined{}
	for _, e := range edits {
		if err := s.apply(root, texts, e); err != nil {
			return "", fmt.Errorf("%s: %w", e.at(), err)
		}
	}
	for field, l := range texts {
		root[field] = text(l.list)
	}
	return Write(root)
}

// lined is a text of one element a line while it is changed, read once whatever is
// changed in it: thousands of targets are added, or named again, at once. An element
// that is gone leaves a nil.
type lined struct {
	id   func(line string) string
	list []any
	at   map[string]int
}

func (l *lined) index() {
	l.list = slices.DeleteFunc(l.list, func(v any) bool { return v == nil })
	l.at = make(map[string]int, len(l.list))
	for i, v := range l.list {
		l.at[l.id(v.(string))] = i
	}
}

func (l *lined) apply(e Edit, v any) error {
	if e.Order != nil && len(e.Path) == 1 {
		l.index()
		l.list = ordered(l.list, e.Order, func(v any) string { return l.id(v.(string)) })
		l.index()
		return nil
	}
	if len(e.Path) != 2 || e.Path[1].Element == "" {
		return errOddEdit
	}
	id := e.Path[1].Element
	i, there := l.at[id]
	if e.Value == nil {
		if there {
			l.list[i] = nil
			delete(l.at, id)
		}
		return nil
	}
	line, isText := v.(string)
	switch {
	case !isText || strings.Contains(line, "\n") || l.id(line) != id:
		return errors.New("this line is not that element's")
	case there:
		l.list[i] = v
	default:
		l.at[id] = len(l.list)
		l.list = append(l.list, v)
	}
	return nil
}

var errOddEdit = errors.New("the document has no such place")

// maxPath is how many steps the way to anything has at most. A document made as deep
// as somebody likes is one that nobody can read again.
const maxPath = 16

func (s Shape) apply(root map[string]any, texts map[string]*lined, e Edit) error {
	if len(e.Path) == 0 || len(e.Path) > maxPath || e.Path[0].Element != "" {
		return errOddEdit
	}
	var v any
	if e.Value != nil {
		var err error
		if v, err = Decode(e.Value); err != nil {
			return err
		}
	}
	field := e.Path[0].Field
	if id := s.Lines[field]; id != nil {
		l := texts[field]
		if l == nil {
			list, _ := s.lines(field, root[field])
			l = &lined{id: id, list: list}
			l.index()
			texts[field] = l
		}
		return l.apply(e, v)
	}
	_, err := s.into(root, e.Path, e, v)
	return err
}

// Write is Read the other way.
func Write(doc map[string]any) (string, error) {
	raw, err := Encode(doc)
	return string(raw), err
}

// into makes the edit below node, along path, and gives what node becomes: a
// list that grows is another one.
func (s Shape) into(node any, path []Step, e Edit, v any) (any, error) {
	step, last := path[0], len(path) == 1
	if step.Element == "" {
		m, ok := node.(map[string]any)
		if !ok {
			return nil, errOddEdit
		}
		switch {
		case last && e.Order != nil:
			list, ok := m[step.Field].([]any)
			if !ok {
				return m, nil
			}
			m[step.Field] = ordered(list, e.Order, identityOf)
			return m, nil
		case last && e.Value == nil:
			delete(m, step.Field)
			return m, nil
		case last:
			m[step.Field] = v
			return m, nil
		}
		next, ok := m[step.Field]
		if !ok || next == nil {
			if e.Value == nil {
				return m, nil // nothing to take away
			}
			if next = any(map[string]any{}); path[1].Element != "" {
				next = []any{}
			}
		}
		is, err := s.into(next, path[1:], e, v)
		if err != nil {
			return nil, err
		}
		m[step.Field] = is
		return m, nil
	}
	list, ok := node.([]any)
	if !ok {
		return nil, errOddEdit
	}
	if last {
		if e.Order != nil {
			return nil, errOddEdit
		}
		if e.Value != nil && identityOf(v) != step.Element {
			return nil, errors.New("this is not that element")
		}
		return put(list, step.Element, v, e.Value == nil), nil
	}
	i := slices.IndexFunc(list, func(x any) bool { return identityOf(x) == step.Element })
	if i < 0 {
		return list, nil
	}
	is, err := s.into(list[i], path[1:], e, v)
	if err != nil {
		return nil, err
	}
	list[i] = is
	return list, nil
}

func put(list []any, id string, v any, gone bool) []any {
	i := slices.IndexFunc(list, func(x any) bool { return identityOf(x) == id })
	switch {
	case gone && i >= 0:
		return slices.Delete(list, i, i+1)
	case gone:
		return list
	case i >= 0:
		list[i] = v
		return list
	}
	return append(list, v)
}

// ordered puts the elements in order, those it does not name staying after the
// one they were after.
func ordered(list []any, order []string, of func(any) string) []any {
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	type placed struct {
		v     any
		after int
	}
	out := make([]placed, len(list))
	last := -1
	for i, v := range list {
		if r, ok := rank[of(v)]; ok {
			last = r
		}
		out[i] = placed{v, last}
	}
	slices.SortStableFunc(out, func(a, b placed) int { return a.after - b.after })
	for i, p := range out {
		list[i] = p.v
	}
	return list
}
