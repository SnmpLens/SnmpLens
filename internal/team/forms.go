package team

import (
	"cmp"
	"encoding/json"
	"maps"
	"reflect"
	"strings"
)

// A form is saved as a document is. It holds what there was when it was opened, and
// saved whole it would undo what somebody else has saved since: what crosses is what
// was changed of it (Changes), and it is made to what there is by then (With).

// Changes are what was done to was to give is, two values of one type. whole are the
// fields that are one thing, and change whole: a command line half one person's and half
// another's is nobody's.
func Changes[T any](was, is T, whole ...string) ([]Edit, error) {
	a, err := spelled(reflect.ValueOf(was))
	if err != nil {
		return nil, err
	}
	b, err := spelled(reflect.ValueOf(is))
	if err != nil {
		return nil, err
	}
	d := differ{}
	for _, f := range whole {
		d.shape.Records = append(d.shape.Records, []string{f})
	}
	d.object(nil, a.(map[string]any), b.(map[string]any))
	return d.edits, d.err
}

// With is v with the changes made to it.
func With[T any](v T, changes []Edit) (is T, err error) {
	all, err := spelled(reflect.ValueOf(v))
	if err != nil {
		return is, err
	}
	raw, err := Encode(all)
	if err != nil {
		return is, err
	}
	doc, err := Shape{}.Apply(string(raw), changes)
	if err != nil {
		return is, err
	}
	return is, json.Unmarshal([]byte(doc), &is)
}

// spelled is a value as Read gives it, with every field of a struct, those included
// that JSON leaves out when they hold nothing: one that is missing would be one that
// was taken away.
func spelled(v reflect.Value) (any, error) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			return spelled(v.Elem())
		}
		return nil, nil
	case reflect.Struct:
		out := map[string]any{}
		for i := range v.NumField() {
			f := v.Type().Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" {
				continue
			}
			is, err := spelled(v.Field(i))
			if err != nil {
				return nil, err
			}
			if in, ok := is.(map[string]any); ok && f.Anonymous && name == "" {
				maps.Copy(out, in) // as JSON has them
				continue
			}
			out[cmp.Or(name, f.Name)] = is
		}
		return out, nil
	case reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		out := make([]any, v.Len())
		for i := range out {
			is, err := spelled(v.Index(i))
			if err != nil {
				return nil, err
			}
			out[i] = is
		}
		return out, nil
	}
	raw, err := Encode(v.Interface())
	if err != nil {
		return nil, err
	}
	return Decode(raw)
}
