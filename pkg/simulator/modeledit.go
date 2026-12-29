package simulator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A breakdown made on a device's page goes into its model's file, which may be
// one a person writes by hand: the text around it is left as it is, byte for
// byte, and what comes out is read as any model file is before it is kept.

// BreakdownDraft is a breakdown as the page's form has it.
type BreakdownDraft struct {
	Name, Note string
	// Choose is the parameter whose row is chosen when it is started, or empty.
	Choose string
	Steps  []BreakdownStep
	// For is how long it lasts, 0 until it is stopped, and Every how long after
	// it began it begins again, 0 for never.
	For, Every time.Duration
	// EndOver is how long its levels take to come back.
	EndOver           time.Duration
	Notify, EndNotify string
}

// BreakdownStep sets controls: Set is by key, one without a row being the row
// chosen, or all of them where none is.
type BreakdownStep struct {
	After, Over time.Duration
	Set         map[string]BreakdownValue
}

// BreakdownValue is a number, or the state it is when State is not empty.
type BreakdownValue struct {
	Number float64
	State  string
}

func span(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	// 5m, and not 5m0s, which is what a person would write.
	s := d.Round(time.Millisecond).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// file is the draft as a model file has it.
func (d BreakdownDraft) file(id string) customBreakdown {
	out := customBreakdown{ID: id, Name: strings.TrimSpace(d.Name), Note: strings.TrimSpace(d.Note), Choose: d.Choose, For: span(d.For), Every: span(d.Every)}
	if d.Notify != "" {
		out.Steps = append(out.Steps, customStep{Notify: d.Notify})
	}
	for _, s := range d.Steps {
		step := customStep{After: span(s.After), Over: span(s.Over), Set: map[string]json.RawMessage{}}
		for key, v := range s.Set {
			var x any = v.Number
			if v.State != "" {
				x = v.State
			}
			step.Set[key], _ = json.Marshal(x)
		}
		out.Steps = append(out.Steps, step)
	}
	if d.EndOver > 0 || d.EndNotify != "" {
		out.End = &customBreakdEnd{Over: span(d.EndOver), Notify: d.EndNotify}
	}
	return out
}

// AddBreakdown is a model file with the breakdown a draft describes in it.
func AddBreakdown(raw []byte, d BreakdownDraft) ([]byte, error) {
	f, err := decodeModel(raw)
	if err != nil {
		return nil, err
	}
	b := d.file(freeID(d.Name, f.Breakdowns))
	m, _, err := f.compileLive(packageParts{})
	if err == nil {
		// What is wrong with it is said of it alone, and not of a place in a file.
		_, err = m.compileBreakdown(b)
	}
	if err != nil {
		return nil, err
	}
	text, err := oneLine(b)
	if err != nil {
		return nil, err
	}
	at, err := topLevel(raw)
	if err != nil {
		return nil, err
	}
	list, has := at["breakdowns"]
	if !has {
		v := at["formatVersion"]
		return splice(raw, v.end, v.end, ",\n  \"breakdowns\": [\n    "+text+"\n  ]"), nil
	}
	end := list.end - 1 // its closing bracket
	last := end
	for last > list.start && strings.IndexByte(" \t\r\n", raw[last-1]) >= 0 {
		last--
	}
	if raw[last-1] == '[' {
		return splice(raw, last, end, "\n    "+text+"\n  "), nil
	}
	return splice(raw, last, last, ",\n    "+text), nil
}

// RemoveBreakdown is a model file without the breakdown of that id.
func RemoveBreakdown(raw []byte, id string) ([]byte, error) {
	at, err := topLevel(raw)
	if err != nil {
		return nil, err
	}
	list, has := at["breakdowns"]
	if !has {
		return nil, errNoBreakdown
	}
	items, err := elements(raw, list)
	if err != nil {
		return nil, err
	}
	for i, it := range items {
		var b struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw[it.start:it.end], &b); err != nil || b.ID != id {
			continue
		}
		switch {
		case i > 0:
			return splice(raw, items[i-1].end, it.end, ""), nil
		case len(items) > 1:
			return splice(raw, it.start, items[1].start, ""), nil
		}
		return splice(raw, list.start, list.end, "[]"), nil
	}
	return nil, errNoBreakdown
}

// OwnCopy is a model file under another id and another name: a person's own copy
// of a model that comes with SnmpLens.
func OwnCopy(raw []byte, id, name string) ([]byte, error) {
	if !customIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%q is no model's id", id)
	}
	for _, field := range []struct{ key, to string }{{"id", id}, {"name", name}} {
		at, err := topLevel(raw)
		if err != nil {
			return nil, err
		}
		v, ok := at[field.key]
		if !ok {
			return nil, fmt.Errorf("the model has no %q", field.key)
		}
		text, err := oneLine(field.to)
		if err != nil {
			return nil, err
		}
		raw = splice(raw, v.start, v.end, text)
	}
	return raw, nil
}

// SameDevice reports whether two model files are of one device, whatever their
// ids, their names and their breakdowns: a device running one goes on with the
// other.
func SameDevice(a, b []byte) bool {
	x, errA := decodeModel(a)
	y, errB := decodeModel(b)
	if errA != nil || errB != nil {
		return false
	}
	for _, f := range []*customFile{&x, &y} {
		f.ID, f.Name, f.Breakdowns = "", "", nil
	}
	return reflect.DeepEqual(x, y)
}

// freeID makes an id of a name, that none of list has.
func freeID(name string, list []customBreakdown) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case r < utf8.RuneSelf && b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
		if b.Len() >= 40 {
			break
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "breakdown"
	}
	id := base
	for n := 2; id == tried || slices.ContainsFunc(list, func(o customBreakdown) bool { return o.ID == id }); n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	return id
}

// oneLine is v as JSON on one line, spaced as a person writes it.
func oneLine(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	src := bytes.TrimSpace(buf.Bytes())
	var out strings.Builder
	quoted := false
	for i, c := range src {
		if c == '"' && (i == 0 || !escaped(src, i)) {
			quoted = !quoted
		}
		switch {
		case quoted || c != ':' && c != ',' && c != '{' && c != '}':
			out.WriteByte(c)
		case c == '}' && src[i-1] != '{':
			out.WriteString(" }")
		case c == '{' && src[i+1] != '}' || c == ':' || c == ',':
			out.WriteByte(c)
			out.WriteByte(' ')
		default:
			out.WriteByte(c)
		}
	}
	return out.String(), nil
}

// escaped reports whether the byte at i is behind an odd number of backslashes.
func escaped(b []byte, i int) bool {
	n := 0
	for i--; i >= 0 && b[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func splice(raw []byte, from, to int, text string) []byte {
	return slices.Concat(raw[:from], []byte(text), raw[to:])
}

// stretch is where a value is in a text.
type stretch struct{ start, end int }

// topLevel is where the value of each field of a JSON object is.
func topLevel(raw []byte) (map[string]stretch, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("this is no JSON object")
	}
	out := map[string]stretch{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		v, err := nextValue(dec)
		if err != nil {
			return nil, err
		}
		out[key.(string)] = v
	}
	return out, nil
}

// elements is where each value of the array at list is.
func elements(raw []byte, list stretch) ([]stretch, error) {
	dec := json.NewDecoder(bytes.NewReader(raw[list.start:list.end]))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil, errors.New("this is no JSON array")
	}
	var out []stretch
	for dec.More() {
		v, err := nextValue(dec)
		if err != nil {
			return nil, err
		}
		out = append(out, stretch{list.start + v.start, list.start + v.end})
	}
	return out, nil
}

func nextValue(dec *json.Decoder) (stretch, error) {
	var v json.RawMessage
	if err := dec.Decode(&v); err != nil {
		return stretch{}, err
	}
	end := int(dec.InputOffset())
	return stretch{end - len(v), end}, nil
}
