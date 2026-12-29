package preset

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"SnmpLens/pkg/calc"
)

// What a device follows a model by, once the model is changed. What it was found to have is
// in the widgets bound to it, so a limit moved or a title corrected asks it for nothing; what
// was never asked for is, and only then.

// Digest tells a widget from the others of a model, by what it reads and not by how it is
// drawn or what it is held to. One that was expanded for a device has that of the file.
func Digest(w Widget) string {
	if w.Variant != "" { // the several ways of reading one thing are one
		return digest(w.Variant)
	}
	w = w.written()
	type column struct{ OID, Formula string }
	of := struct {
		Kind     string
		Discover *Discover
		OIDs     []string
		Calcs    []string
		Columns  []column
	}{Kind: w.Kind, Discover: w.Discover, OIDs: w.OIDs}
	for _, c := range w.Calcs {
		of.Calcs = append(of.Calcs, c.Formula)
	}
	for _, c := range w.Columns {
		of.Columns = append(of.Columns, column{c.OID, c.Formula})
	}
	return digest(of)
}

func digest(of any) string {
	raw, _ := json.Marshal(of)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:4])
}

// Digests are those of the widgets of a preset.
func Digests(p Preset) (out []string) {
	for _, w := range p.Widgets {
		if d := Digest(w); !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// ways tells the several ways of a variant from what they were: what each of them reads.
func ways(p Preset, variant string) string {
	var of []Widget
	for _, w := range p.Widgets {
		if w.Variant == variant {
			of = append(of, Widget{Kind: w.Kind, Discover: w.Discover, OIDs: w.OIDs, Calcs: w.Calcs, Columns: w.Columns})
		}
	}
	return digest(of)
}

// Lacking are the variants of a preset a device answered in no way, with the ways it was
// asked: what bound is of it has none of them.
func Lacking(p Preset, bound []Widget) map[string]string {
	var out map[string]string
	for _, w := range p.Widgets {
		if w.Variant == "" || slices.ContainsFunc(bound, func(b Widget) bool { return b.Variant == w.Variant }) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[w.Variant] = ways(p, w.Variant)
	}
	return out
}

// Again binds a preset to a device it was bound to before, by what the device was found to
// have then: bound are its widgets, values those they compute, lacks what it answered in no
// way. ok is false when the preset asks something of it that was never asked.
func Again(p Preset, bound []Widget, values []calc.Value, lacks map[string]string) (out Preset, ok bool) {
	by := make(map[string]calc.Value, len(values))
	for _, v := range values {
		by[v.Key] = v
	}
	out = p
	out.Widgets = []Widget{}
	settled := map[string]bool{}
	for _, w := range p.Widgets {
		if w.Variant == "" {
			is, known := w.again(bound, by)
			if !known {
				return p, false
			}
			out.Widgets = append(out.Widgets, is)
			continue
		}
		if settled[w.Variant] {
			continue
		}
		if lacks[w.Variant] != "" && lacks[w.Variant] == ways(p, w.Variant) {
			settled[w.Variant] = true
			continue
		}
		for _, b := range bound {
			if b.Variant != w.Variant || !b.reads(w) {
				continue
			}
			if is, known := w.again([]Widget{b}, by); known {
				had := b.objects(by)
				out.Widgets = append(out.Widgets, is.only(func(oid string) bool { return had[normaliseOID(oid)] }))
				settled[w.Variant] = true
				break
			}
		}
	}
	for _, w := range p.Widgets {
		if w.Variant != "" && !settled[w.Variant] {
			return p, false
		}
	}
	return out, true
}

// again is a widget over the rows one of the widgets bound was written for.
func (w Widget) again(bound []Widget, values map[string]calc.Value) (Widget, bool) {
	if w.Discover == nil {
		return w, true
	}
	want := digest(w.Discover)
	for _, b := range bound {
		if b.From == nil || b.From.Chosen || digest(&b.From.Discover) != want {
			continue
		}
		was := b.written()
		rows := b.found(values)
		// Cut to what it had room for, the rows are not all those of the device.
		if room := discoverInstanceLimit(was); len(rows) >= room && discoverInstanceLimit(w) > room {
			continue
		}
		if was.unnamed() && !w.unnamed() {
			continue
		}
		return ExpandWidget(w, rows), true
	}
	return w, false
}

// written is a bound widget as its file had it.
func (w Widget) written() Widget {
	if w.From != nil {
		walk := w.From.Discover
		w.Discover, w.OIDs, w.Calcs = &walk, w.From.OIDs, w.From.Calcs
		w.From, w.Rows, w.OIDLabels = nil, nil, nil
	}
	return w
}

// unnamed says that the column its rows are found by is one it shows, whose values are
// nobody's name.
func (w Widget) unnamed() bool {
	column := normaliseOID(w.Discover.Walk) + "." + InstancePlaceholder
	return slices.ContainsFunc(w.polled(), func(oid string) bool { return normaliseOID(oid) == column })
}

// reads says whether a bound widget is this one of a file, as far as what it reads goes.
func (w Widget) reads(written Widget) bool {
	if w.Kind != written.Kind || (w.From != nil) != (written.Discover != nil) {
		return false
	}
	if w.From != nil {
		w.Variant, written.Variant = "", ""
		return Digest(w) == Digest(written)
	}
	// What the device had nothing for was taken out of it.
	has := map[string]bool{}
	for _, oid := range written.OIDs {
		has[normaliseOID(oid)] = true
	}
	for _, c := range written.Calcs {
		has[c.keyed()] = true
	}
	return len(w.OIDs) > 0 && !slices.ContainsFunc(w.OIDs, func(oid string) bool { return !has[normaliseOID(oid)] })
}

// found are the rows a bound widget was written for, as the device named them.
func (w Widget) found(values map[string]calc.Value) []Instance {
	if w.Kind == KindTable {
		return w.Rows
	}
	var out []Instance
	at := map[string]int{}
	add := func(suffix, label string) {
		i, ok := at[suffix]
		if !ok {
			i = len(out)
			at[suffix], out = i, append(out, Instance{Suffix: suffix})
		}
		if out[i].Label == "" {
			out[i].Label = label
		}
	}
	if w.From.Discover.Together {
		for _, c := range w.From.Calcs {
			v, ok := values[calc.Key(c.Formula, "")]
			template, bad := calc.ParseTemplate(c.Formula)
			is, wrong := calc.Parse(v.Formula)
			if !ok || bad != nil || wrong != nil {
				continue
			}
			for _, oid := range is.OIDs() {
				for _, t := range template.OIDs() {
					if column, ok := strings.CutSuffix(t, InstancePlaceholder); ok && strings.HasPrefix(oid, column) {
						add(strings.TrimPrefix(oid, column), "")
					}
				}
			}
		}
		return out
	}
	for _, oid := range w.OIDs {
		if calc.IsKey(oid) {
			for _, c := range w.From.Calcs {
				if suffix, ok := strings.CutPrefix(oid, calc.Key(c.Formula, "")+"."); ok && hasPlaceholder(c.Formula) {
					label := w.OIDLabels[oid]
					if c.Name != "" {
						label = strings.TrimSpace(strings.TrimSuffix(label, c.Name))
					}
					add(suffix, label)
				}
			}
			continue
		}
		for _, t := range w.From.OIDs {
			if column, ok := strings.CutSuffix(normaliseOID(t), InstancePlaceholder); ok && strings.HasPrefix(normaliseOID(oid), column) {
				add(strings.TrimPrefix(normaliseOID(oid), column), w.OIDLabels[oid])
			}
		}
	}
	return out
}

// objects are what a bound widget has the device asked for.
func (w Widget) objects(values map[string]calc.Value) map[string]bool {
	out := map[string]bool{}
	of := func(oid string) {
		if !calc.IsKey(oid) {
			out[normaliseOID(oid)] = true
		} else if f, err := calc.Parse(values[oid].Formula); err == nil {
			for _, o := range f.OIDs() {
				out[normaliseOID(o)] = true
			}
		}
	}
	for _, oid := range ReadBy(w) {
		of(oid)
	}
	return out
}

// Adopt brings a dashboard somebody arranged up to date with its model: what is read the same
// way takes the model's limits, what is read another way is read so, where it was put; what
// is new comes under the rest. given are the model's widgets bound to the device, digests
// theirs (Digest, before Materialise), and had those of the ones the model gave before: one
// that is not there any more was taken out by somebody and stays out. nil is all of them. own
// says which readings have a limit of this device's: a widget whose readings all have was
// given it there, and keeps it.
func Adopt(arranged, given []Widget, digests, had []string, own func(reading string) bool) []Widget {
	read := func(w Widget) map[string]bool {
		of := map[string]bool{}
		for _, r := range ReadBy(w) {
			of[normaliseOID(r)] = true
		}
		return of
	}
	reads := make([]map[string]bool, len(given))
	for k, g := range given {
		reads[k] = read(g)
	}
	alike := func(a, b Widget) bool { return a.Kind == b.Kind && a.Title == b.Title && a.Variant == b.Variant }

	// What each widget is of the model's: the one it was, or else one that reads the same.
	out := slices.Clone(arranged)
	of, taken := make([]int, len(out)), make([]bool, len(given))
	for i, w := range out {
		of[i] = -1
		for r := range read(w) {
			for k, g := range given {
				if reads[k][r] && (of[i] < 0 || alike(w, g) && !alike(w, given[of[i]]) || alike(w, g) == alike(w, given[of[i]]) && k < of[i]) {
					of[i] = k
				}
			}
		}
		if of[i] >= 0 {
			taken[of[i]] = true
			w.adoptLimits(given[of[i]], own)
			out[i] = w
		}
	}
	var fresh []Widget
	for k, g := range given {
		if taken[k] {
			continue
		}
		if i := slices.IndexFunc(out, func(w Widget) bool { return alike(w, g) }); i >= 0 && of[i] < 0 {
			of[i] = k
			w := g
			w.Layout, w.View, w.Part = out[i].Layout, out[i].View, out[i].Part
			out[i] = w
		} else if had != nil && !slices.Contains(had, digests[k]) {
			fresh = append(fresh, g)
		}
	}
	return append(out, under(out, fresh)...)
}

// adoptLimits takes the limits another widget holds the same readings to.
func (w *Widget) adoptLimits(of Widget, own func(reading string) bool) {
	theirs := func(readings []string) bool {
		return own != nil && len(readings) > 0 && !slices.ContainsFunc(readings, func(r string) bool { return !own(normaliseOID(r)) })
	}
	if w.Kind == KindTable && of.Kind == KindTable {
		w.Columns = slices.Clone(w.Columns)
		for i, c := range w.Columns {
			cells := make([]string, len(w.Rows))
			for k, r := range w.Rows {
				cells[k] = c.Reading(r.Suffix)
			}
			for _, o := range of.Columns {
				if o.template() == c.template() && !theirs(cells) {
					w.Columns[i].Threshold = o.Threshold
				}
			}
		}
		return
	}
	if w.Kind != KindTable && of.Kind != KindTable && !theirs(ReadBy(*w)) {
		w.Threshold = of.Threshold
	}
}

// under lays widgets below those there are, as they are among themselves.
func under(there, fresh []Widget) []Widget {
	bottom, laid := 0, false
	for _, w := range there {
		if w.Layout != nil {
			laid, bottom = true, max(bottom, w.Layout.Y+max(w.Layout.H, 1))
		}
	}
	top := -1
	for _, w := range fresh {
		if w.Layout != nil && (top < 0 || w.Layout.Y < top) {
			top = w.Layout.Y
		}
	}
	out := slices.Clone(fresh)
	for i := range out {
		if l := out[i].Layout; l != nil && laid {
			at := *l
			at.Y += bottom - top
			out[i].Layout = &at
		} else {
			out[i].Layout = nil
		}
	}
	return out
}

// Change is one thing a device is watched otherwise for: what its widget is called, and the
// column of a table, with what it was held to and what it is.
type Change struct {
	Title, Column string
	Was, Is       *Threshold
	What          ChangeOf
}

// ChangeOf is what changes.
type ChangeOf int

const (
	ChangedLimit ChangeOf = iota
	ChangedReading
	ChangedDrawing
	WidgetAdded
	WidgetGone
)

// Changes are those between the widgets of a device and what they would be, each once: a
// limit first, since it is what raises an alert.
func Changes(was, is []Widget) (out []Change) {
	left := slices.Clone(was)
	pair := func(w Widget) (Widget, bool) {
		i := slices.IndexFunc(left, func(b Widget) bool { return b.Kind == w.Kind && b.Title == w.Title && b.Variant == w.Variant })
		if i < 0 {
			reads := ReadBy(w)
			i = slices.IndexFunc(left, func(b Widget) bool {
				return slices.ContainsFunc(ReadBy(b), func(r string) bool { return slices.Contains(reads, r) })
			})
		}
		if i < 0 {
			return Widget{}, false
		}
		b := left[i]
		left = slices.Delete(left, i, i+1)
		return b, true
	}
	put := func(c Change) {
		if !slices.ContainsFunc(out, func(o Change) bool {
			return o.What == c.What && o.Title == c.Title && o.Column == c.Column && sameLimit(o.Was, c.Was) && sameLimit(o.Is, c.Is)
		}) {
			out = append(out, c)
		}
	}
	for _, w := range is {
		b, found := pair(w)
		if !found {
			put(Change{Title: w.Title, What: WidgetAdded})
			continue
		}
		limits := false
		if !sameLimit(b.Threshold, w.Threshold) {
			limits = true
			put(Change{Title: w.Title, Was: b.Threshold, Is: w.Threshold})
		}
		for _, c := range w.Columns {
			i := slices.IndexFunc(b.Columns, func(o Column) bool { return o.Name == c.Name })
			if i >= 0 && !sameLimit(b.Columns[i].Threshold, c.Threshold) {
				limits = true
				put(Change{Title: w.Title, Column: c.Name, Was: b.Columns[i].Threshold, Is: c.Threshold})
			}
		}
		if read, now := ReadBy(b), ReadBy(w); !slices.Equal(read, now) {
			put(Change{Title: w.Title, What: ChangedReading})
		} else if !limits && digest(b) != digest(w) {
			put(Change{Title: w.Title, What: ChangedDrawing})
		}
	}
	for _, b := range left {
		put(Change{Title: b.Title, What: WidgetGone})
	}
	slices.SortStableFunc(out, func(a, b Change) int { return int(a.What) - int(b.What) })
	return out
}

func sameLimit(a, b *Threshold) bool { return digest(a) == digest(b) }
