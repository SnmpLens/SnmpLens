package a11y

import (
	"image"
	"reflect"
	"slices"
	"strconv"
	"unsafe"

	"gioui.org/io/event"
	"gioui.org/io/input"
)

// Gio gives its window's router to nobody, and what is asked of it here is: the tree of
// what was drawn, and the tag of each part of it. They are read where they are, by their
// names. Anything else there than what is expected is no tree, and a window nobody reads
// is what there was before; router_test.go fails on a Gio that moved them, which is when
// to look.

// Router is the router behind a frame's source, nil when it is not where it was.
func Router(src input.Source) *input.Router {
	f := reflect.ValueOf(&src).Elem().FieldByName("r")
	if !f.IsValid() || f.Type() != reflect.TypeFor[*input.Router]() || f.IsNil() {
		return nil
	}
	return (*input.Router)(f.UnsafePointer())
}

// tags are the tags of the areas of a router's last frame, by the area.
type tags struct {
	areas reflect.Value
	at    func(area int) (event.Tag, bool)
}

func tagsOf(r *input.Router) tags {
	none := tags{at: func(int) (event.Tag, bool) { return nil, false }}
	areas := field(reflect.ValueOf(r).Elem(), "pointer", "queue", "areas")
	if !areas.IsValid() || areas.Kind() != reflect.Slice {
		return none
	}
	anyTag := reflect.TypeFor[event.Tag]()
	if t := field(reflect.New(areas.Type().Elem()).Elem(), "semantic", "content", "tag"); !t.IsValid() || t.Type() != anyTag {
		return none
	}
	return tags{areas: areas, at: func(area int) (event.Tag, bool) {
		if area < 0 || area >= areas.Len() {
			return nil, false
		}
		t := field(areas.Index(area), "semantic", "content", "tag")
		tag := *(*event.Tag)(unsafe.Pointer(t.UnsafeAddr()))
		return tag, tag != nil
	}}
}

func (t tags) len() int {
	if !t.areas.IsValid() {
		return 0
	}
	return t.areas.Len()
}

// of is the tag a node was given its area by.
func (t tags) of(n *input.SemanticNode) (event.Tag, bool) {
	a := reflect.ValueOf(n).Elem().FieldByName("areaIdx")
	if !a.IsValid() || a.Kind() != reflect.Int {
		return nil, false
	}
	return t.at(int(a.Int()))
}

func field(v reflect.Value, names ...string) reflect.Value {
	for _, n := range names {
		if v.Kind() != reflect.Struct {
			return reflect.Value{}
		}
		if v = v.FieldByName(n); !v.IsValid() {
			return v
		}
	}
	return v
}

// What a component says travels as the description of its area, which is all Gio lets an
// area carry: the number of what was said in this frame, after a character nobody
// describes anything with.
const mark = "\x00"

// Mark is the description of the area of what was said as number i.
func Mark(i int) string { return mark + strconv.Itoa(i) }

func marked(desc string) (int, bool) {
	if len(desc) < 2 || desc[:1] != mark {
		return 0, false
	}
	i, err := strconv.Atoi(desc[1:])
	return i, err == nil
}

// box is where a component is, from where its area is.
func box(area image.Rectangle) image.Rectangle { return area.Inset(Margin) }

// Order is what the keyboard goes through in the last frame, in the order it does. over
// is a handler of its own: known says that it was there, and only what is drawn in it or
// over it is given. Without one, everything is.
func Order(src input.Source, over event.Tag) (order []event.Tag, known bool) {
	r := Router(src)
	if r == nil {
		return nil, false
	}
	queue := field(reflect.ValueOf(r).Elem(), "key", "queue")
	all, places := field(queue, "order"), field(queue, "dirOrder")
	if !all.IsValid() || all.Type() != reflect.TypeFor[[]event.Tag]() || !places.IsValid() || places.Kind() != reflect.Slice {
		return nil, false
	}
	tags := *(*[]event.Tag)(unsafe.Pointer(all.UnsafeAddr()))
	if over == nil {
		return slices.Clone(tags), true
	}
	from := areaOf(r, over)
	if from < 0 {
		return nil, false
	}
	in, ok := placed(places, func(area int) bool { return area > from })
	if !ok {
		return nil, false
	}
	for _, t := range tags {
		if in[t] && t != over {
			order = append(order, t)
		}
	}
	return order, true
}

// Between is what the keyboard can go to that was drawn after from and before to, each a
// handler of its own.
func Between(src input.Source, from, to event.Tag) map[event.Tag]bool {
	r := Router(src)
	if r == nil {
		return nil
	}
	places := field(reflect.ValueOf(r).Elem(), "key", "queue", "dirOrder")
	first, last := areaOf(r, from), areaOf(r, to)
	if !places.IsValid() || places.Kind() != reflect.Slice || first < 0 || last < 0 {
		return nil
	}
	in, _ := placed(places, func(area int) bool { return area > first && area < last })
	return in
}

// areaOf is the number of the area of a handler, in the order they are drawn.
func areaOf(r *input.Router, of event.Tag) int {
	for i, t := 0, tagsOf(r); i < t.len(); i++ {
		if tag, ok := t.at(i); ok && tag == of {
			return i
		}
	}
	return -1
}

// placed is what the keyboard can go to whose area is one of those.
func placed(places reflect.Value, of func(area int) bool) (map[event.Tag]bool, bool) {
	in := map[event.Tag]bool{}
	for i := range places.Len() {
		tag, area := field(places.Index(i), "tag"), field(places.Index(i), "area")
		if !tag.IsValid() || tag.Type() != reflect.TypeFor[event.Tag]() || !area.IsValid() || area.Kind() != reflect.Int {
			return nil, false
		}
		if of(int(area.Int())) {
			in[*(*event.Tag)(unsafe.Pointer(tag.UnsafeAddr()))] = true
		}
	}
	return in, true
}

// Where is what takes the keyboard in the window, in the last frame.
func Where(src input.Source, tag event.Tag) (image.Rectangle, bool) {
	r := Router(src)
	if r == nil {
		return image.Rectangle{}, false
	}
	places := field(reflect.ValueOf(r).Elem(), "key", "queue", "dirOrder")
	if !places.IsValid() || places.Kind() != reflect.Slice {
		return image.Rectangle{}, false
	}
	for i := range places.Len() {
		t, at := field(places.Index(i), "tag"), field(places.Index(i), "bounds")
		if !t.IsValid() || t.Type() != reflect.TypeFor[event.Tag]() || !at.IsValid() || at.Type() != reflect.TypeFor[image.Rectangle]() {
			break
		}
		if *(*event.Tag)(unsafe.Pointer(t.UnsafeAddr())) == tag {
			return *(*image.Rectangle)(unsafe.Pointer(at.UnsafeAddr())), true
		}
	}
	return image.Rectangle{}, false
}
