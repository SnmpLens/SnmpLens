package preset

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"SnmpLens/pkg/calc"
)

// What makes a preset a model of a kind of device: how it knows them, which rows of
// theirs it takes, and the several ways a figure may be given.
//
// Which devices it is for is advice (Match), and a version that knows less of it proposes
// the preset less well. What its widgets show is not: a version that took every row, or
// showed the processor three times, would raise alerts nobody asked for. So these need
// format 3, which older versions refuse.

// Kinds are what a device says it is, by the layers it serves (sysServices).
const (
	DeviceSwitch = "switch"
	DeviceRouter = "router"
	DeviceHost   = "host"
)

// maxAnswers bounds what a model asks a device to know it.
const maxAnswers = 16

// Device is what is known of one, to find the models that are for it.
type Device struct {
	SysObjectID string
	Kind        string
	// Answers says whether it has an object, or a column with a row.
	Answers func(oid string) bool
}

// Fit says whether a model is for a device, and how much it says of it: the more, the
// more it is the device's own. A model that says nothing is for no device in particular.
func Fit(m Match, d Device) (points int, fits bool) {
	if len(m.SysObjectIDPrefix) > 0 {
		depth := MatchDepth(m.SysObjectIDPrefix, d.SysObjectID)
		if depth == 0 {
			return 0, false
		}
		// The maker's number says as much as one object does, and each number after it
		// as much again: 1.3.6.1.4.1.9 is every Cisco.
		points += max(depth-6, 1)
	}
	if len(m.Kinds) > 0 {
		if !slices.Contains(m.Kinds, d.Kind) {
			return 0, false
		}
		points++
	}
	for _, oid := range m.Answers {
		if d.Answers == nil || !d.Answers(normaliseOID(oid)) {
			return 0, false
		}
		points++
	}
	return points, points > 0
}

// Nobody says that a model recognises no device, and is given by whoever chooses it.
func (m Match) Nobody() bool {
	return len(m.SysObjectIDPrefix) == 0 && len(m.Kinds) == 0 && len(m.Answers) == 0
}

func checkMatch(m Match) (errs []Error) {
	errs = append(errs, checkText("match.vendor", m.Vendor)...)
	for i, prefix := range m.SysObjectIDPrefix {
		errs = append(errs, checkOID(fmt.Sprintf("match.sysObjectIdPrefix[%d]", i), prefix)...)
	}
	for i, oid := range m.Answers {
		errs = append(errs, checkOID(fmt.Sprintf("match.answers[%d]", i), oid)...)
	}
	if n := len(m.Answers); n > maxAnswers {
		errs = append(errs, errf("match.answers", "tooMany", map[string]string{"found": fmt.Sprint(n), "max": fmt.Sprint(maxAnswers)}))
	}
	known := []string{DeviceSwitch, DeviceRouter, DeviceHost}
	for i, kind := range m.Kinds {
		if !slices.Contains(known, kind) {
			errs = append(errs, errf(fmt.Sprintf("match.kinds[%d]", i), "unknownDevice", map[string]string{"value": clip(kind), "known": strings.Join(known, ", ")}))
		}
	}
	return errs
}

// Where keeps the rows by another column of theirs: the ports of a switch by ifType, or
// the disks among what a server stores on.
type Where struct {
	Column string `json:"column"`
	// Is are the values that are kept, and Not those that are left out.
	Is  []string `json:"is,omitempty"`
	Not []string `json:"not,omitempty"`
}

// Rows are those of found the discovery takes. other gives what each has in the column
// Where names; a row that has nothing there is left out.
func (d Discover) Rows(found, other []Instance) []Instance {
	if d.Where == nil && len(d.Skip) == 0 {
		return found
	}
	of := make(map[string]string, len(other))
	for _, in := range other {
		of[in.Suffix] = normaliseOID(in.Label)
	}
	has := func(list []string, v string) bool {
		return slices.ContainsFunc(list, func(s string) bool { return normaliseOID(strings.TrimSpace(s)) == v })
	}
	var out []Instance
	for _, in := range found {
		if d.Where != nil {
			v, ok := of[in.Suffix]
			if !ok || len(d.Where.Is) > 0 && !has(d.Where.Is, v) || has(d.Where.Not, v) {
				continue
			}
		}
		if slices.ContainsFunc(d.Skip, func(name string) bool {
			begins, all := strings.CutSuffix(name, "*")
			return in.Label == name || all && strings.HasPrefix(in.Label, begins)
		}) {
			continue
		}
		out = append(out, in)
	}
	return out
}

// Found are the rows each widget takes, by the widget's place, from what a device has in
// the columns DiscoveryWalks names.
func Found(p Preset, columns map[string][]Instance) map[int][]Instance {
	out := map[int][]Instance{}
	for i, w := range p.Widgets {
		d := w.Discover
		if d == nil {
			continue
		}
		var other []Instance
		if d.Where != nil {
			other = columns[normaliseOID(d.Where.Column)]
		}
		out[i] = d.Rows(columns[normaliseOID(d.Walk)], other)
		if d.Named == NamedByInstance {
			out[i] = slices.Clone(out[i])
			for k := range out[i] {
				out[i][k].Label = fit(strings.ReplaceAll(out[i][k].Suffix, ".", "/"))
			}
		}
	}
	return out
}

// Sum tells a preset from another, or from what it was: by what it says and not by how
// the file is laid out.
func Sum(p Preset) string {
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// Choose settles the variants once the device was asked for what they read: a reading it
// has nothing for goes, then of the widgets of one variant the first with one left stays.
func Choose(p Preset, answered func(oid string) bool) Preset {
	taken := map[string]bool{}
	var out []Widget
	for _, w := range p.Widgets {
		if w.Variant == "" {
			out = append(out, w)
			continue
		}
		if taken[w.Variant] {
			continue
		}
		if w = w.only(answered); len(w.readings()) == 0 || w.Kind == KindTable && len(w.Rows) == 0 {
			continue
		}
		taken[w.Variant] = true
		out = append(out, w)
	}
	p.Widgets = out
	return p
}

// dearest are the widgets as they cost at the most: of one variant a device keeps one,
// and which is not known before it is asked.
func dearest(widgets []Widget) []Widget {
	at := map[string]int{}
	cost := func(w Widget) (n int) {
		for _, oid := range w.polled() {
			_, of, _ := counted(w, oid)
			n += of
		}
		return n
	}
	var out []Widget
	for _, w := range widgets {
		if w.Variant == "" {
			out = append(out, w)
		} else if i, ok := at[w.Variant]; !ok {
			at[w.Variant], out = len(out), append(out, w)
		} else if cost(w) > cost(out[i]) {
			out[i] = w
		}
	}
	return out
}

// only is a widget with what the device has a value for.
func (w Widget) only(answered func(oid string) bool) Widget {
	computed := func(formula string) bool {
		f, err := calc.Parse(formula)
		return err == nil && !slices.ContainsFunc(f.OIDs(), func(oid string) bool { return !answered(oid) })
	}
	w.OIDs = slices.DeleteFunc(slices.Clone(w.OIDs), func(oid string) bool { return !answered(normaliseOID(oid)) })
	w.Calcs = slices.DeleteFunc(slices.Clone(w.Calcs), func(c Calc) bool { return !computed(c.Formula) })
	w.Rows = slices.DeleteFunc(slices.Clone(w.Rows), func(in Instance) bool {
		return !slices.ContainsFunc(w.Columns, func(c Column) bool {
			if c.Formula != "" {
				return computed(strings.ReplaceAll(c.Formula, InstancePlaceholder, in.Suffix))
			}
			return answered(c.Reading(in.Suffix))
		})
	})
	return w
}

// checkCount holds a preset to how many widgets are drawn at once.
func checkCount(widgets []Widget) []Error {
	drawn, variants := 0, map[string]bool{}
	for _, w := range widgets {
		if w.Variant == "" || !variants[w.Variant] {
			drawn++
		}
		variants[w.Variant] = true
	}
	most := MaxWidgets
	if drawn <= most {
		drawn, most = len(widgets), maxWritten
	}
	if drawn <= most {
		return nil
	}
	return []Error{errf("widgets", "tooMany", map[string]string{"found": fmt.Sprint(drawn), "max": fmt.Sprint(most)})}
}

// VariantReadings are what the device is asked for to settle them.
func VariantReadings(p Preset) (oids []string) {
	for _, w := range p.Widgets {
		if w.Variant == "" {
			continue
		}
		for _, oid := range w.polled() {
			if oid = normaliseOID(oid); !hasPlaceholder(oid) && !slices.Contains(oids, oid) {
				oids = append(oids, oid)
			}
		}
	}
	return oids
}

// Needed is the oldest format that can say what a preset does, which is the one it is
// written in: a file that asks for more than it needs is refused by who could read it.
func Needed(p Preset) int {
	need := 1
	for _, w := range p.Widgets {
		if doc, _ := widgetDoc(w.Kind); doc.since > need {
			need = doc.since
		}
		if len(w.Calcs) > 0 {
			need = max(need, 2)
		}
		if w.newer() != "" {
			return 3
		}
	}
	return need
}

// newer names what of a widget came with format 3, "" for nothing.
func (w Widget) newer() string {
	if w.Variant != "" {
		return "variant"
	}
	if w.Threshold != nil && len(w.Threshold.Is) > 0 || slices.ContainsFunc(w.Columns, func(c Column) bool { return c.Threshold != nil && len(c.Threshold.Is) > 0 }) {
		return "is"
	}
	if d := w.Discover; d != nil {
		switch {
		case d.Where != nil:
			return "where"
		case len(d.Skip) > 0:
			return "skip"
		case d.Together:
			return "together"
		case d.Named != "":
			return "named"
		}
	}
	formulas := make([]string, 0, len(w.Calcs)+len(w.Columns))
	for _, c := range w.Calcs {
		formulas = append(formulas, c.Formula)
	}
	for _, c := range w.Columns {
		formulas = append(formulas, c.Formula)
	}
	for _, src := range formulas {
		if f, err := calc.ParseTemplate(src); err == nil {
			if name := f.Newer(); name != "" {
				return name
			}
		}
	}
	return ""
}

// checkFit validates the rows a widget takes and which variant it is.
func checkFit(at string, w Widget) (errs []Error) {
	errs = append(errs, checkText(at+".variant", w.Variant)...)
	d := w.Discover
	if d == nil {
		return errs
	}
	if d.Where != nil {
		errs = append(errs, checkOID(at+".discover.where.column", d.Where.Column)...)
		if len(d.Where.Is)+len(d.Where.Not) == 0 {
			errs = append(errs, errf(at+".discover.where", "whereWithoutValue", nil))
		}
		for _, v := range slices.Concat(d.Where.Is, d.Where.Not) {
			errs = append(errs, checkText(at+".discover.where", v)...)
		}
	}
	for i, name := range d.Skip {
		if strings.Trim(name, "* ") == "" {
			errs = append(errs, errf(fmt.Sprintf("%s.discover.skip[%d]", at, i), "missing", nil))
		}
		errs = append(errs, checkText(fmt.Sprintf("%s.discover.skip[%d]", at, i), name)...)
	}
	if d.Named != "" && d.Named != NamedByInstance {
		errs = append(errs, errf(at+".discover.named", "namedByWhat", map[string]string{"value": clip(d.Named), "instance": NamedByInstance}))
	}
	if d.Together {
		if w.Kind == KindTable {
			errs = append(errs, errf(at+".discover.together", "togetherNotForKind", map[string]string{"kind": w.Kind}))
		}
		apart := func(field string) Error {
			return errf(field, "togetherOutsideOfMean", map[string]string{"placeholder": InstancePlaceholder})
		}
		for i, oid := range w.OIDs {
			if hasPlaceholder(oid) {
				errs = append(errs, apart(fmt.Sprintf("%s.oids[%d]", at, i)))
			}
		}
		for i, c := range w.Calcs {
			if all, err := calc.Together(c.Formula, []string{"1"}); err == nil && hasPlaceholder(all) {
				errs = append(errs, apart(fmt.Sprintf("%s.calcs[%d].formula", at, i)))
			}
		}
	}
	return errs
}
