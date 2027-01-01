package native

import (
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/textual"
)

// What writes a value without typing it: a calendar for a date, the front of the switch for a set
// of ports, a box a name for bits, days and hours for a length of time. Whatever is pressed there
// writes the text of the field, and whatever the text says is what is drawn: neither is kept apart
// from the other.

// valueHelp is the state of one.
type valueHelp struct {
	btn, back, now, prev, next, more widget.Clickable

	tip kit.Tip
	// pop is the panel where it drops over the page, and inside what opens it under the field
	// instead, in what is a panel already.
	pop    kit.Popover
	inside bool
	open   bool

	cells kit.Cells
	boxes []widget.Bool
	// parts are the hour, the minutes and the seconds, or the days before them, and typing the
	// one that has the keyboard.
	parts  [4]widget.Editor
	typing [4]bool
	zone   kit.Choice
	// month is the one shown while the date is the one it was turned from.
	month     time.Time
	monthFrom string
	// shown is how many ports are, past those the set is known to have.
	shown int
	// reading is the OID that is being read for the panel, and unread why one could not be.
	reading, unread string
}

func (h *valueHelp) isOpen() bool { return h.pop.IsOpen() || h.open }

func (h *valueHelp) close() { h.pop.Close(); h.open = false }

// helpOf is the picture and the name of the button for an object's values, "" for one that is
// helped with by its field alone.
func helpOf(o mib.ObjectInfo) (glyph string, name message) {
	switch o.Form() {
	case mib.FormDate:
		return "calendar", message{key: "native.set.help.date"}
	case mib.FormPorts:
		return "ethernet-port", message{key: "native.set.help.ports"}
	case mib.FormBits:
		return "check-square", message{key: "native.set.help.bits"}
	case mib.FormSpan:
		return "timer", message{key: "native.set.help.span"}
	}
	return "", message{}
}

// helpUpdate reads the button and what the panel has.
func (u *ui) helpUpdate(gtx C, f *valueField, o mib.ObjectInfo) {
	h := &f.help
	h.pop.Update(gtx)
	glyph, _ := helpOf(o)
	if glyph == "" {
		h.close()
		return
	}
	if h.btn.Clicked(gtx) {
		switch {
		case h.isOpen():
			h.close()
		case h.inside:
			h.open = true
		default:
			h.reading, h.unread = "", "" // what the device has may be another by now
			h.pop.Open()
		}
	}
	if !h.isOpen() {
		return
	}
	if h.back.Clicked(gtx) && f.was != nil {
		u.putIn(f, f.was.text)
	}
	switch o.Form() {
	case mib.FormDate:
		u.dateUpdate(gtx, f, o)
	case mib.FormPorts:
		u.portSetUpdate(gtx, f, o)
	case mib.FormBits:
		u.bitSetUpdate(gtx, f, o)
	case mib.FormSpan:
		u.spanUpdate(gtx, f)
	}
}

// helpRows is what the panel has.
func (u *ui) helpRows(gtx C, f *valueField, o mib.ObjectInfo) []layout.Widget {
	switch o.Form() {
	case mib.FormDate:
		return u.dateRows(gtx, f, o)
	case mib.FormPorts:
		return u.portSetRows(f, o)
	case mib.FormBits:
		return u.bitSetRows(f, o)
	case mib.FormSpan:
		return u.spanRows(gtx, f)
	}
	return nil
}

// helpWide is how wide the panel is.
func helpWide(o mib.ObjectInfo) unit.Dp {
	switch o.Form() {
	case mib.FormPorts:
		return 520
	case mib.FormBits:
		return 400
	}
	return 350
}

// helpUnder drops the panel under the field, which line is the line of and ends at end, with so
// much room below it.
func (u *ui) helpUnder(gtx C, f *valueField, o mib.ObjectInfo, line image.Point, end, room int) {
	h := &f.help
	if !h.pop.IsOpen() {
		return
	}
	wide, under := helpWide(o), line.Y+gtx.Dp(4)
	gtx.Constraints.Min = image.Point{}
	u.th.Popover(&h.pop, wide).Under(image.Rectangle{Max: line}).High(max(room-under, gtx.Dp(200))).
		Layout(gtx, image.Pt(end-gtx.Dp(wide), under), kit.PanelPart(u.helpIn(f, o)))
}

// helpIn is the panel where it is part of another.
func (u *ui) helpIn(f *valueField, o mib.ObjectInfo) layout.Widget {
	const gap = 10
	return func(gtx C) D {
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			dims := u.rows(gtx, gap, u.helpRows(gtx, f, o)...)
			dims.Size.Y = max(0, dims.Size.Y-gtx.Dp(gap)) // the one under the last
			return dims
		})
	}
}

// putIn is a press of the panel written in the field.
func (u *ui) putIn(f *valueField, text string) {
	f.SetText(text)
	f.SetCaret(len([]rune(text)), len([]rune(text)))
	f.tried = false
	if f.was != nil && f.was.text != text && f.as.Selected == 1 {
		f.as.Selected = 0
	}
}

// Dates.

// monthName is that of the month a day is in.
func (u *ui) monthName(t time.Time) string {
	names := strings.Fields(u.tr.T("native.set.months"))
	return names[min(int(t.Month()), len(names))-1]
}

// dateOf is the date of the field, or the one the panel starts from when it has none: today, at
// midnight.
func (u *ui) dateOf(gtx C, f *valueField, o mib.ObjectInfo) (d textual.Date, is bool) {
	if b, ok := textual.ParseDate(f.Text()); ok {
		d, is = textual.ReadDate(b)
		return d, is
	}
	d = dateAt(gtx.Now)
	d.Hour, d.Minute, d.Second = 0, 0, 0
	return zoneHere(d, o), false
}

func dateAt(t time.Time) textual.Date {
	t = t.Local()
	return textual.Date{Year: t.Year(), Month: int(t.Month()), Day: t.Day(), Hour: t.Hour(), Minute: t.Minute(), Second: t.Second()}
}

// zoneHere gives a date this computer's zone as it is on that day, when the object takes one.
func zoneHere(d textual.Date, o mib.ObjectInfo) textual.Date {
	d.Zoned, d.East = false, 0
	if with, _ := o.Zoned(); with {
		d.Zoned, d.East = true, eastHere(d)
	}
	return d
}

// eastHere is how many minutes East of UTC this computer is at that date.
func eastHere(d textual.Date) int {
	d.Zoned = false
	_, seconds := d.In(time.Local).Zone()
	return seconds / 60
}

// dateZone is a zone the panel offers.
type dateZone struct {
	name  string
	zoned bool
	here  bool
	east  int
}

func zoneName(east int) string {
	s := textual.Date{Zoned: true, East: east}.String()
	return s[strings.LastIndex(s, " ")+1:]
}

// zonesOf are those of a date: none, this computer's, UTC, and the one it has when it is another.
func (u *ui) zonesOf(d textual.Date, o mib.ObjectInfo) (zones []dateZone, at int) {
	with, without := o.Zoned()
	if without {
		zones = append(zones, dateZone{name: u.tr.T("native.set.noZone")})
	}
	if with {
		here := eastHere(d)
		zones = append(zones, dateZone{name: u.tr.T("native.set.zoneHere", "zone", zoneName(here)), zoned: true, here: true, east: here})
		if here != 0 {
			zones = append(zones, dateZone{name: "UTC", zoned: true})
		}
		if d.Zoned && d.East != here && d.East != 0 {
			zones = append(zones, dateZone{name: zoneName(d.East), zoned: true, east: d.East})
		}
	}
	return zones, slices.IndexFunc(zones, func(z dateZone) bool { return z.zoned == d.Zoned && (!z.zoned || z.east == d.East) })
}

// monthShown is the first day of the month the calendar is on.
func (h *valueHelp) monthShown(text string, d textual.Date) time.Time {
	if !h.month.IsZero() && h.monthFrom == text {
		return h.month
	}
	return time.Date(d.Year, time.Month(d.Month), 1, 0, 0, 0, 0, time.UTC)
}

// daysShown are the days of the weeks a month is in, from a Monday.
func daysShown(month time.Time) []time.Time {
	at := month.AddDate(0, 0, -(int(month.Weekday())+6)%7)
	var out []time.Time
	for at.Before(month.AddDate(0, 1, 0)) {
		for range 7 {
			out = append(out, at)
			at = at.AddDate(0, 0, 1)
		}
	}
	return out
}

func (u *ui) dateUpdate(gtx C, f *valueField, o mib.ObjectInfo) {
	h := &f.help
	d, _ := u.dateOf(gtx, f, o)
	month := h.monthShown(f.Text(), d)
	zones, at := u.zonesOf(d, o)
	here := at >= 0 && zones[at].here
	put := func(d textual.Date) {
		if here {
			d = zoneHere(d, o) // which changes with the season
		}
		u.putIn(f, d.String())
		h.month = time.Time{}
	}
	if h.prev.Clicked(gtx) {
		h.month, h.monthFrom = month.AddDate(0, -1, 0), f.Text()
	}
	if h.next.Clicked(gtx) {
		h.month, h.monthFrom = month.AddDate(0, 1, 0), f.Text()
	}
	if i, ok := h.cells.Update(gtx); ok {
		if days := daysShown(month); i < len(days) {
			d.Year, d.Month, d.Day = days[i].Year(), int(days[i].Month()), days[i].Day()
			put(d)
		}
	}
	if h.now.Clicked(gtx) {
		now := dateAt(gtx.Now)
		if now.Zoned, now.East = d.Zoned, d.East; now.Zoned && !here {
			now = dateIn(gtx.Now, d.East)
		}
		put(now)
	}
	if h.partsUpdate(gtx, clockParts) {
		if s := h.part(2); s != d.Second {
			d.Second, d.Tenths = s, 0
		}
		d.Hour, d.Minute = h.part(0), h.part(1)
		put(d)
	}
	if h.zone.Update(gtx) {
		if i := h.zone.Selected; i >= 0 && i < len(zones) {
			d.Zoned, d.East, here = zones[i].zoned, zones[i].east, false
			put(d)
		}
	}
}

// dateIn is a moment as a clock so far East of UTC has it.
func dateIn(t time.Time, east int) textual.Date {
	t = t.UTC().Add(time.Duration(east) * time.Minute)
	return textual.Date{Year: t.Year(), Month: int(t.Month()), Day: t.Day(), Hour: t.Hour(), Minute: t.Minute(), Second: t.Second(), Zoned: true, East: east}
}

// clockParts and spanParts are the most each of the fields may be: past it nothing is written,
// or a date would be none for a figure too many, and an hour counted twice.
var (
	clockParts = []int{23, 59, 60} // 60 is a leap second
	spanParts  = []int{497, 23, 59, 59}
)

// partsUpdate says that one of the fields was typed in, and that each is one it can be.
func (h *valueHelp) partsUpdate(gtx C, most []int) (changed bool) {
	for i := range most {
		for {
			ev, ok := h.parts[i].Update(gtx)
			if !ok {
				break
			}
			if _, typed := ev.(widget.ChangeEvent); typed {
				changed = true
			}
		}
	}
	for i, n := range most {
		changed = changed && h.part(i) <= n
	}
	return changed
}

func (h *valueHelp) part(i int) int {
	n, _ := strconv.Atoi(h.parts[i].Text()) // nothing is none of them
	return n
}

// partIs has a field say what the value does, unless it is the one being typed in: gone to, all
// of it is chosen, so that what is typed takes its place.
func (h *valueHelp) partIs(gtx C, i int, said string) {
	ed, was := &h.parts[i], h.typing[i]
	ed.SingleLine, ed.Filter, ed.MaxLen = true, "0123456789", 3
	h.typing[i] = gtx.Focused(ed)
	switch {
	case !h.typing[i] && ed.Text() != said:
		ed.SetText(said)
	case h.typing[i] && !was:
		ed.SetCaret(ed.Len(), 0)
	}
}

// partField is one of those fields.
func (u *ui) partField(h *valueHelp, i int, most []int, hint, name string) kit.FieldStyle {
	return u.th.Field(&h.parts[i], hint).Called(u.tr.T(name)).Code().Wrong(h.part(i) > most[i])
}

func (u *ui) dateRows(gtx C, f *valueField, o mib.ObjectInfo) []layout.Widget {
	h, th, tr := &f.help, u.th, u.tr
	d, is := u.dateOf(gtx, f, o)
	month := h.monthShown(f.Text(), d)
	for i, n := range []int{d.Hour, d.Minute, d.Second} {
		if said := two(n); is {
			h.partIs(gtx, i, said)
		} else {
			h.partIs(gtx, i, "")
		}
	}
	zones, at := u.zonesOf(d, o)
	h.zone.Selected = at
	days, today := daysShown(month), gtx.Now.Local()
	cells := make([]kit.Cell, len(days))
	for i, day := range days {
		cells[i] = kit.Cell{
			Label:  strconv.Itoa(day.Day()),
			Name:   tr.T("native.set.day", "day", day.Day(), "month", u.monthName(day), "year", strconv.Itoa(day.Year())),
			On:     is && day.Year() == d.Year && int(day.Month()) == d.Month && day.Day() == d.Day,
			Ringed: day.Year() == today.Year() && day.YearDay() == today.YearDay(),
			Faint:  day.Month() != month.Month(),
		}
	}
	rows := []layout.Widget{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return th.Named(gtx, tr.T("native.set.monthBefore"), th.IconButton(&h.prev, "chevron-left").Smaller().Layout)
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Center.Layout(gtx, th.Label(14, th.C.Text, tr.T("native.set.month", "month", u.monthName(month), "year", strconv.Itoa(month.Year()))).Bold().Layout)
				}),
				layout.Rigid(func(gtx C) D {
					return th.Named(gtx, tr.T("native.set.monthAfter"), th.IconButton(&h.next, "chevron-right").Smaller().Layout)
				}))
		},
		func(gtx C) D {
			return u.rows(gtx, 2, u.weekNames, th.Cells(&h.cells, 7, cells).Called(tr.T("native.set.help.date")).Layout)
		},
		func(gtx C) D {
			colon := layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 5, Right: 5}.Layout(gtx, th.Code(14, th.C.Muted, ":").Layout)
			})
			box := func(i int, name string) layout.FlexChild {
				return layout.Rigid(u.partField(h, i, clockParts, "00", name).Wide(42).Layout)
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				box(0, "native.set.hours"), colon, box(1, "native.set.minutes"), colon, box(2, "native.set.seconds"),
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&h.now, kit.Secondary, tr.T("native.maint.now")).WithIcon("timer").Smaller().Layout))
		},
	}
	if len(zones) > 1 {
		names := make([]string, len(zones))
		for i, z := range zones {
			names[i] = z.name
		}
		rows = append(rows, th.Segmented(&h.zone, names...).Called(tr.T("native.set.zone")).Stretched().Layout)
	}
	return rows
}

func two(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// weekNames are over the days, which say their own to a screen reader.
func (u *ui) weekNames(gtx C) D {
	kids := make([]layout.FlexChild, 0, 7)
	for _, name := range strings.Fields(u.tr.T("native.simpilot.weekdays")) {
		kids = append(kids, layout.Flexed(1, func(gtx C) D {
			return layout.Center.Layout(gtx, u.th.Label(12, u.th.C.Muted, name).Layout)
		}))
	}
	return layout.Flex{}.Layout(gtx, kids...)
}

// Lengths of time.

func (u *ui) spanUpdate(gtx C, f *valueField) {
	if h := &f.help; h.partsUpdate(gtx, spanParts) {
		total := uint64(h.part(0))*86400 + uint64(h.part(1))*3600 + uint64(h.part(2))*60 + uint64(h.part(3))
		ticks, _ := spanOf(f.Text())
		if total = total*100 + uint64(ticks%100); total <= math.MaxUint32 {
			u.putIn(f, textual.SpanText(uint32(total)))
		}
	}
}

// spanOf is the length of time of a text, or of a number of hundredths.
func spanOf(text string) (ticks uint32, ok bool) {
	if n, err := strconv.ParseUint(strings.TrimSpace(text), 10, 32); err == nil {
		return uint32(n), true
	}
	return textual.ParseSpan(text)
}

func (u *ui) spanRows(gtx C, f *valueField) []layout.Widget {
	h, th, tr := &f.help, u.th, u.tr
	ticks, is := spanOf(f.Text())
	s := int(ticks / 100)
	for i, n := range []int{s / 86400, s / 3600 % 24, s / 60 % 60, s % 60} {
		if said := strconv.Itoa(n); is {
			h.partIs(gtx, i, said)
		} else {
			h.partIs(gtx, i, "")
		}
	}
	return []layout.Widget{func(gtx C) D {
		kids := make([]layout.FlexChild, 0, 4)
		for i, key := range []string{"native.set.days", "native.set.hours", "native.set.minutes", "native.set.seconds"} {
			kids = append(kids, layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
					return u.rows(gtx, 4, u.partField(h, i, spanParts, "0", key).Layout, th.Label(12, th.C.Muted, tr.T(key)).Layout)
				})
			}))
		}
		return layout.Flex{}.Layout(gtx, kids...)
	}}
}

// Sets of bits, and of ports.

// octetsOf are those the field says, none for what it does not.
func (u *ui) octetsOf(f *valueField, o mib.ObjectInfo) []byte {
	v := u.typedIn(f, o)
	switch {
	case v.err != nil || v.typed == "":
		return nil
	case v.sent.Octets != nil:
		return v.sent.Octets
	}
	return []byte(v.sent.Value)
}

// octetsWritten writes octets as the MIB of their object says to, "" when it does not.
func (u *ui) octetsWritten(o mib.ObjectInfo, b []byte) string {
	text, _ := mib.OidInfo{Writing: o.Writing, EnumValues: o.EnumValues}.Octets(b, separatorOf(u.tr.Locale()).none)
	return text
}

// bitsOf are the names of a BITS in the order of their places.
func bitsOf(o mib.ObjectInfo) []enumOption {
	names := enumsOf(&mib.Node{EnumValues: o.EnumValues})
	slices.SortFunc(names, func(a, b enumOption) int { return int(a.value - b.value) })
	return names
}

func (u *ui) bitSetUpdate(gtx C, f *valueField, o mib.ObjectInfo) {
	h, names := &f.help, bitsOf(o)
	b := slices.Clone(u.octetsOf(f, o))
	for i := range min(len(h.boxes), len(names)) {
		if !h.boxes[i].Update(gtx) {
			continue
		}
		at := int(names[i].value)
		if more := at/8 + 1 - len(b); more > 0 {
			b = append(b, make([]byte, more)...)
		}
		if b[at/8] &^= 0x80 >> (at % 8); h.boxes[i].Value {
			b[at/8] |= 0x80 >> (at % 8)
		}
		u.putIn(f, u.octetsWritten(o, b))
	}
}

func (u *ui) bitSetRows(f *valueField, o mib.ObjectInfo) []layout.Widget {
	h, th, names := &f.help, u.th, bitsOf(o)
	if len(h.boxes) != len(names) {
		h.boxes = make([]widget.Bool, len(names))
	}
	b := u.octetsOf(f, o)
	rows := make([]layout.Widget, 0, len(names)+1)
	for i, name := range names {
		at := int(name.value)
		h.boxes[i].Value = at/8 < len(b) && b[at/8]&(0x80>>(at%8)) != 0
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Checkbox(&h.boxes[i], name.name).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Code(12, th.C.Muted, strconv.Itoa(at)).Layout))
		})
	}
	return append(rows, u.wasRow(f, func(w *wasValue) string { return w.text }))
}

// wasRow is what was read, and the way back to it.
func (u *ui) wasRow(f *valueField, said func(*wasValue) string) layout.Widget {
	h, w, th, tr := &f.help, f.was, u.th, u.tr
	return func(gtx C) D {
		if h.unread != "" {
			return th.Label(12, th.C.Muted, h.unread).Wrapped(3).Layout(gtx)
		}
		if w == nil || w.octets == nil {
			return D{}
		}
		text := tr.T("native.set.was", "value", said(w))
		if w.from != "" {
			text = tr.T("native.set.wasOn", "value", said(w), "device", w.from)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Label(12, th.C.Muted, text).Wrapped(3).Layout),
			only(f.Text() != w.text, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 8}.Layout(gtx, th.Button(&h.back, kit.Ghost, tr.T("native.set.back")).Smaller().Layout)
			})))
	}
}

const (
	// portsAcross is how many ports are on a line of the drawing, which has two: odd above, even
	// below, as they are on the front of a switch.
	portsAcross = 12
	portsBlock  = 2 * portsAcross
	// portsUsual is how many are drawn when nothing says how many there are.
	portsUsual = 2 * portsBlock
	// portsMost is how many there may be when its MIB does not say either.
	portsMost = 4096
)

// portsShown is how many ports are drawn of a set, and how many there may be.
func (f *valueField) portsShown(o mib.ObjectInfo, set []int) (n, most int) {
	most = portsMost
	if l := o.Longest(); l > 0 {
		most = min(most, 8*l)
	}
	n, last := min(portsUsual, most), 0
	if w := f.was; w != nil && len(w.octets) > 0 {
		n = min(n, 8*len(w.octets))
		for _, p := range mib.PortsIn(w.octets) {
			last = max(last, p)
		}
	}
	for _, p := range set {
		last = max(last, p)
	}
	if last > n {
		n = (last + portsBlock - 1) / portsBlock * portsBlock
	}
	return min(n+f.help.shown, most), most
}

// portAt is the port of a cell of the drawing, 0 for a hole at the end of it.
func portAt(i, n int) int {
	block, in := i/portsBlock, i%portsBlock
	if p := block*portsBlock + in%portsAcross*2 + in/portsAcross + 1; p <= n {
		return p
	}
	return 0
}

func (u *ui) portSetUpdate(gtx C, f *valueField, o mib.ObjectInfo) {
	h := &f.help
	set := mib.PortsIn(u.octetsOf(f, o))
	n, _ := f.portsShown(o, set)
	if h.more.Clicked(gtx) {
		h.shown += portsUsual
	}
	i, ok := h.cells.Update(gtx)
	p := portAt(i, n)
	if !ok || p == 0 {
		return
	}
	if at := slices.Index(set, p); at >= 0 {
		set = slices.Delete(set, at, at+1)
	} else {
		set = append(set, p)
	}
	least := len(u.octetsOf(f, o))
	if f.was != nil {
		least = max(least, len(f.was.octets))
	}
	if len(o.Sizes) > 0 {
		least = max(least, o.Sizes[0].Min)
	}
	u.putIn(f, textual.Hex(mib.PortOctets(set, least)))
}

func (u *ui) portSetRows(f *valueField, o mib.ObjectInfo) []layout.Widget {
	h, th, tr := &f.help, u.th, u.tr
	set := mib.PortsIn(u.octetsOf(f, o))
	var was []int
	known := f.was != nil && f.was.octets != nil
	if known {
		was = mib.PortsIn(f.was.octets)
	}
	n, most := f.portsShown(o, set)
	cells := make([]kit.Cell, (n+portsBlock-1)/portsBlock*portsBlock)
	var added, gone []int
	for i := range cells {
		p := portAt(i, n)
		if p == 0 {
			continue
		}
		on, before := slices.Contains(set, p), slices.Contains(was, p)
		if cells[i] = (kit.Cell{Label: strconv.Itoa(p), Name: tr.T("native.set.port", "port", p), On: on, Marked: known && on != before}); !known {
			continue
		}
		if on && !before {
			added = append(added, p)
		} else if before && !on {
			gone = append(gone, p)
		}
	}
	slices.Sort(added)
	slices.Sort(gone)
	var changed []string
	if len(added) > 0 {
		changed = append(changed, tr.T("native.set.added", "ports", mib.PortsText(added)))
	}
	if len(gone) > 0 {
		changed = append(changed, tr.T("native.set.removed", "ports", mib.PortsText(gone)))
	}
	rows := []layout.Widget{th.Cells(&h.cells, portsAcross, cells).Ticked().Called(tr.T("native.set.help.ports")).Layout}
	if n < most {
		rows = append(rows, func(gtx C) D {
			return layout.W.Layout(gtx, th.Button(&h.more, kit.Ghost, tr.T("native.set.morePorts")).WithIcon("chevron-down").Smaller().Layout)
		})
	}
	if len(changed) > 0 {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := gtx.Dp(12)
					kit.Outline(gtx, th.C.Warn, image.Rect(0, 0, d, d), gtx.Dp(3), gtx.Dp(2))
					return D{Size: image.Pt(d+gtx.Dp(6), d)}
				}),
				layout.Flexed(1, th.Label(12, th.C.TextLight, strings.Join(changed, "  ·  ")).Wrapped(3).Layout))
		})
	}
	return append(rows, u.wasRow(f, func(w *wasValue) string { return u.portsSaid(mib.PortsIn(w.octets)) }))
}

// readHelped reads what the first of the devices asked has there, for a set to be drawn as it is:
// nobody gives a whole set of ports without seeing those there are.
func (u *ui) readHelped(f *valueField, o mib.ObjectInfo, oid string) {
	h := &f.help
	if form := o.Form(); !h.isOpen() || form != mib.FormPorts && form != mib.FormBits || h.reading == oid {
		return
	}
	h.reading, h.unread = oid, ""
	targets := u.setTargets()
	if o.Instance == "" || len(targets) == 0 {
		return
	}
	src, target := u.app, targets[0]
	device := u.shownName(target)
	go func() {
		ran, err := src.RunOperation(app.Operation{Kind: app.OpGet, Targets: []string{target}, OID: oid, Quiet: true}, app.NewOpRun())
		u.m.post(func() {
			if h.reading != oid {
				return
			}
			why := u.tr.T("common.noResults")
			var octets []byte
			is := false
			if err != nil {
				why = u.reason(err)
			} else if len(ran.Results) > 0 && ran.Results[0] != nil {
				if r := ran.Results[0]; r.Error != "" {
					why = u.whyNot(r.Error)
				} else {
					octets, is = r.Result.Octets()
				}
			}
			if !is {
				h.unread = u.tr.T("native.set.unread", "device", device, "error", why)
				return
			}
			written := cmpOr(u.octetsWritten(o, octets), textual.Hex(octets))
			empty := f.Text() == "" || f.was != nil && f.was.text == f.Text() // nothing of the person's
			f.was = &wasValue{oid: oid, from: device, text: written, raw: written, octets: octets}
			if empty {
				u.putIn(f, written)
			}
		})
	}()
}
