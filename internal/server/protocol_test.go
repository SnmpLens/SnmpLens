package server

import (
	"cmp"
	"context"
	"encoding"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/timewatch"
)

var updateProtocol = flag.Bool("update-protocol", false, "rewrite testdata/protocol.txt from what a window and a server say to each other")

// A window and a server of two versions work together when their numbers are the same
// (team.Number), so the number has to change when what one says can no longer be read
// by the other: a call that is gone, a parameter more, a field with another name.
// Nothing else would tell, since both sides of this repository change together.
//
// Everything that crosses is a line of testdata/protocol.txt. Something new is added to
// it with -update-protocol: a version from before leaves it out, and does without. A
// line that goes or changes takes another number first, and the list is not rewritten
// before it has one.
func TestWhatCrossesIsListed(t *testing.T) {
	is := crossing()
	path := filepath.Join("testdata", "protocol.txt")
	raw, err := os.ReadFile(path)
	if err != nil && !*updateProtocol {
		t.Fatal(err)
	}
	// A Windows checkout may have turned the line ends into CRLF.
	was := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n")), "\n")
	if was[0] == is[0] {
		for _, l := range was {
			if !slices.Contains(is, l) {
				t.Errorf("%q is no longer said: a window or a server from before would not be understood. Raise team.Number, then -update-protocol", l)
			}
		}
	}
	if t.Failed() {
		return
	}
	if *updateProtocol {
		if err := os.WriteFile(path, []byte(strings.Join(is, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, l := range is {
		if !slices.Contains(was, l) {
			t.Errorf("%q is new: -update-protocol, if a version from before does without it", l)
		}
	}
}

// crossing is every line of it: the number, what is said on coming in, the calls, the
// events that say more than that something changed, and each field of what they hold.
func crossing() []string {
	x := &crossed{types: map[reflect.Type]bool{}}
	x.say("in", "Login", team.Login{})
	x.say("in", "Welcome", team.Welcome{})
	x.say("event", team.EventEdited, team.Edited{})
	x.say("event", "event:new", events.Event{})
	x.say("event", "monitor:overrun", monitor.Overrun{})
	x.say("event", "monitor:time", timewatch.State{})
	of := reflect.TypeOf(&guest{})
	for i := range of.NumMethod() {
		m := of.Method(i)
		if _, ok := rights[m.Name]; ok {
			x.lines = append(x.lines, "call "+m.Name+x.signature(m.Type))
		}
	}
	slices.Sort(x.lines)
	return append([]string{fmt.Sprintf("number %d", team.Number)}, slices.Compact(x.lines)...)
}

type crossed struct {
	lines []string
	types map[reflect.Type]bool
}

func (x *crossed) say(what, name string, v any) {
	x.lines = append(x.lines, what+" "+name+" "+x.shape(reflect.TypeOf(v)))
}

var (
	contextType = reflect.TypeFor[context.Context]()
	errorType   = reflect.TypeFor[error]()
)

// signature is a call without its receiver, without what the server gives of its own —
// the context — and without the error, which any of them may answer.
func (x *crossed) signature(f reflect.Type) string {
	var in, out []string
	for i := 1; i < f.NumIn(); i++ {
		switch p := f.In(i); {
		case p == contextType:
		case p.Kind() == reflect.Func:
			// What is found is said as it is.
			out = append(out, "each "+x.shape(p.In(0)))
		default:
			in = append(in, x.shape(p))
		}
	}
	for i := range f.NumOut() {
		if f.Out(i) != errorType {
			out = append(out, x.shape(f.Out(i)))
		}
	}
	return strings.TrimSpace("(" + strings.Join(in, ", ") + ") " + strings.Join(out, ", "))
}

// shape is a type as JSON has it, and adds the fields of the structs it is made of.
func (x *crossed) shape(t reflect.Type) string {
	if own(t) {
		return t.String()
	}
	switch t.Kind() {
	case reflect.Pointer:
		return x.shape(t.Elem())
	case reflect.Interface:
		return "any"
	case reflect.Map:
		return "{" + x.shape(t.Elem()) + "}"
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return "bytes"
		}
		return "[" + x.shape(t.Elem()) + "]"
	case reflect.Struct:
		if !x.types[t] {
			x.types[t] = true
			x.fields(t.String(), t)
		}
		return t.String()
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Bool, reflect.String:
		return t.Kind().String()
	}
	return "int"
}

// own says that a type writes itself: a time is one text and not three fields.
func own(t reflect.Type) bool {
	for _, by := range []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()} {
		if t.Kind() != reflect.Interface && (t.Implements(by) || reflect.PointerTo(t).Implements(by)) {
			return true
		}
	}
	return false
}

func (x *crossed) fields(of string, t reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && tag == "" && f.Type.Kind() == reflect.Struct {
			x.fields(of, f.Type)
			continue
		}
		if f.IsExported() && tag != "-" {
			x.lines = append(x.lines, "field "+of+"."+cmp.Or(tag, f.Name)+" "+x.shape(f.Type))
		} else {
			// Said, so that a field whoever is at the other end needs is not left out
			// without anybody seeing it.
			x.lines = append(x.lines, "field "+of+"."+f.Name+" is not sent")
		}
	}
}
