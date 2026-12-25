package native

import (
	"bytes"
	"fmt"
	"go/format"
	"os"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestGenerateSpy writes spy_test.go when SNMPLENS_SPY is set: a windowSource
// that says each call before and after it is made. The prototype's own tool.
func TestGenerateSpy(t *testing.T) {
	if os.Getenv("SNMPLENS_SPY") == "" {
		t.Skip("writes a file")
	}
	it := reflect.TypeOf((*windowSource)(nil)).Elem()
	imports := map[string]bool{}
	var walk func(reflect.Type)
	walk = func(x reflect.Type) {
		if x.Name() != "" {
			if p := x.PkgPath(); p != "" && p != "SnmpLens/internal/native" {
				imports[p] = true
			}
			return
		}
		switch x.Kind() {
		case reflect.Ptr, reflect.Slice, reflect.Array, reflect.Chan:
			walk(x.Elem())
		case reflect.Map:
			walk(x.Key())
			walk(x.Elem())
		case reflect.Func:
			for i := range x.NumIn() {
				walk(x.In(i))
			}
			for i := range x.NumOut() {
				walk(x.Out(i))
			}
		}
	}
	name := func(x reflect.Type) string { return strings.ReplaceAll(x.String(), "native.", "") }
	var body bytes.Buffer
	for i := range it.NumMethod() {
		m := it.Method(i)
		walk(m.Type)
		var in, args, out []string
		for j := range m.Type.NumIn() {
			ty, arg := name(m.Type.In(j)), fmt.Sprintf("p%d", j)
			if m.Type.IsVariadic() && j == m.Type.NumIn()-1 {
				ty, arg = "..."+strings.TrimPrefix(ty, "[]"), arg+"..."
			}
			in, args = append(in, fmt.Sprintf("p%d %s", j, ty)), append(args, arg)
		}
		for j := range m.Type.NumOut() {
			out = append(out, name(m.Type.Out(j)))
		}
		ret := ""
		if len(out) > 0 {
			ret = "return "
		}
		fmt.Fprintf(&body, "func (s spySource) %s(%s) (%s) {\ndefer s.spy.call(%q)()\n%ss.src.%s(%s)\n}\n\n",
			m.Name, strings.Join(in, ", "), strings.Join(out, ", "), m.Name, ret, m.Name, strings.Join(args, ", "))
	}
	var paths []string
	for p := range imports {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool { return path.Base(paths[i]) < path.Base(paths[j]) })
	var file bytes.Buffer
	file.WriteString("// Written by TestGenerateSpy. DO NOT EDIT.\n\npackage native\n\nimport (\n")
	for _, p := range paths {
		fmt.Fprintf(&file, "%q\n", p)
	}
	file.WriteString(")\n\ntype spySource struct {\nsrc windowSource\nspy *spy\n}\n\n")
	file.Write(body.Bytes())
	b, err := format.Source(file.Bytes())
	if err != nil {
		t.Fatalf("%v\n%s", err, file.String())
	}
	if err := os.WriteFile("spy_test.go", b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d methods", it.NumMethod())
}
