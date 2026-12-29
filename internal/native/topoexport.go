package native

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// The map on a file (design/map-export.md): a picture of the size asked, with a
// background or none, a drawing to go on with in another program, or its devices
// and its links as tables. What the dialog shows is what is written: the preview
// and the picture are one function at two sizes.

// What the map is written as, in the dialog's order.
const (
	exportPNG = iota
	exportSVG
	exportDrawio
	exportCSV
)

// The dimensions offered, in the dialog's order.
const (
	exportScreen = iota
	exportTwice
	exportHD
	export4K
	exportA4
	exportA3
	exportNames
	exportOwn
)

const (
	// sheetSide and sheetArea bound a picture, in pixels: what takes a quarter of
	// a gigabyte to draw is opened by few programs.
	sheetSide = 16_384
	sheetArea = 64_000_000
	// printed is the pixels an inch of a picture made for paper.
	printed = 300
	// sheetPad is around the title and the legend, in dp.
	sheetPad = 16
)

var drawioFilter = app.FileFilter{DisplayName: "draw.io", Pattern: "*.drawio"}

// mapExport is the dialog, and what was chosen in it last.
type mapExport struct {
	toggle, save, cancel widget.Clickable
	open, known          bool
	dlg                  kit.Dialog
	form                 widget.List

	format, table       kit.Choice
	part, colours, size kit.Select
	// clear leaves the background out, under keeps the map's picture and titled
	// writes its name, the date and the legend.
	clear, under, titled widget.Bool
	wide, high           widget.Editor
	// looks are the devices' pictures at the preview's size, and tiles what is
	// under them: the canvas's are of another, and each would put the other's out.
	looks topoPictures
	tiles mapTiles
}

// mapSheet is what of the map goes on a picture, and how.
type mapSheet struct {
	size image.Point
	// k is the pixels a dp is worth, which is how large what does not grow with
	// the map is: a name's least size, a line's least width.
	k float32
	// seen is what the window shows, and not the whole map.
	seen         bool
	clear, under bool
	title, about string
}

func (u *ui) openExport() {
	p := &u.network.topo
	e := &p.out
	if p.pos == nil {
		return
	}
	if !e.known {
		e.known, e.under.Value, e.titled.Value = true, true, true
		e.form.Axis = layout.Vertical
	}
	e.open = true
}

func (e *mapExport) escape() { e.open = false }

// mapSpan is all that is drawn, in the drawing's units: the names of the devices
// and of the groups included.
func (u *ui) mapSpan(under bool) (low, high topoPoint) {
	p := &u.network.topo
	low, high = topoPoint{math.Inf(1), math.Inf(1)}, topoPoint{math.Inf(-1), math.Inf(-1)}
	add := func(x, y, wide, over, below float64) {
		low = topoPoint{min(low.X, x-wide), min(low.Y, y-over)}
		high = topoPoint{max(high.X, x+wide), max(high.Y, y+below)}
	}
	around := 0.0
	if len(p.drawnMachines()) > 0 {
		around = machineRing + 3*machineStep
	}
	for i := range p.graph.Nodes {
		n := &p.graph.Nodes[i]
		q := p.pos[n.ID]
		if q == nil {
			continue
		}
		half, r := p.labelW[n.ID], p.radiusOf(n.ID)+around
		if half == 0 {
			half = 3.4 * float64(utf8.RuneCountInString(p.nameOf(n, &u.anon)))
		}
		below := r + nameUnder + 8
		if d := p.shown().Plan.device(n.ID); d != nil {
			wide, more := u.planSpan(d)
			half, below = max(half, wide), below+more
		}
		add(q.X, q.Y, max(half, r), r+8, below)
	}
	still := *p
	still.motion = mapMotion{pos: p.pos}
	for _, a := range still.areas(p.flow.last) {
		for _, q := range a.corners {
			add(q.X, q.Y, a.pad, a.pad, a.pad)
		}
		x, y := a.top()
		if a.fold != nil {
			x, y = a.bottom()
		}
		name, own := u.groupWords(a.group.key)
		add(x, y, 4*float64(utf8.RuneCountInString(name+own)+2), 20, 20)
	}
	if under && u.mapPictureReady() {
		add(p.w/2, p.h/2, p.w/2, p.h/2, p.h/2)
	}
	if low.X > high.X {
		return topoPoint{}, topoPoint{p.w, p.h}
	}
	if p.planned() {
		low.Y -= stampRoom
	}
	const room = 20
	return topoPoint{low.X - room, low.Y - room}, topoPoint{high.X + room, high.Y + room}
}

func (u *ui) mapPictureReady() bool {
	pic := u.picture(u.network.topo.shown().Picture)
	return pic != nil && pic.ready
}

// drawSheet draws the map on a picture: still, with nothing chosen on it, and in
// the colours the theme has now.
func (u *ui) drawSheet(gtx C, s mapSheet) {
	p, th := &u.network.topo, u.th
	c := th.C
	low, high := u.mapSpan(s.under)
	was := *p
	defer func() {
		was.out.looks, was.out.tiles = p.looks, p.tiles
		*p = was
	}()
	p.motion, p.marks, p.looks, p.tiles = mapMotion{pos: p.pos}, mapMarks{}, p.out.looks, p.out.tiles
	p.choose(chosen{})
	p.doc.Still = true
	// What the canvas keeps of its last frame is not written over.
	p.labelW, p.bends, p.tags, p.hits = map[string]float64{}, nil, nil, nil
	p.flow.run, p.plugged.dots, p.plugged.over, p.drag = nil, nil, nil, nil
	p.dp = s.k

	g := C{Ops: gtx.Ops, Now: gtx.Now, Locale: gtx.Locale, Metric: unit.Metric{PxPerDp: s.k, PxPerSp: s.k}, Constraints: layout.Exact(s.size)}
	defer clip.Rect{Max: s.size}.Push(gtx.Ops).Pop()
	if !s.clear {
		paint.Fill(gtx.Ops, c.Bg)
	}
	room := image.Rectangle{Max: s.size}
	if s.title != "" {
		pad := g.Dp(sheetPad)
		strip := func(w layout.Widget) (op.CallOp, int) {
			m := op.Record(g.Ops)
			at := g
			at.Constraints = layout.Constraints{Max: image.Pt(max(s.size.X-2*pad, 0), s.size.Y/3)}
			dims := w(at)
			return m.Stop(), dims.Size.Y
		}
		put := func(call op.CallOp, y int) {
			defer op.Offset(image.Pt(pad, y)).Push(g.Ops).Pop()
			call.Add(g.Ops)
		}
		head, over := strip(func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Label(17, c.Text, s.title).Bold().Layout),
				layout.Rigid(layout.Spacer{Height: 3}.Layout),
				layout.Rigid(th.Label(12, c.Muted, s.about).Layout))
		})
		legend, below := strip(func(gtx C) D { return kit.Flow(gtx, 18, u.pictureLegend()...) })
		put(head, pad)
		put(legend, s.size.Y-pad-below)
		room.Min.Y, room.Max.Y = 2*pad+over, s.size.Y-2*pad-below
	}
	if room.Dx() <= 0 || room.Dy() <= 0 {
		return
	}
	defer op.Offset(room.Min).Push(g.Ops).Pop()
	defer clip.Rect{Max: room.Size()}.Push(g.Ops).Pop()
	wide, tall := float32(room.Dx()), float32(room.Dy())
	if s.seen {
		f := min(wide/float32(p.canvas.X), tall/float32(p.canvas.Y))
		p.fit *= f
		p.origin.X = p.origin.X*f + (wide-float32(p.canvas.X)*f)/2
		p.origin.Y = p.origin.Y*f + (tall-float32(p.canvas.Y)*f)/2
	} else {
		k := min(float64(wide)/(high.X-low.X), float64(tall)/(high.Y-low.Y))
		p.fit, p.origin.X, p.origin.Y = 1, 0, 0
		p.view = topoView{scale: k, x: float64(wide)/2 - (low.X+high.X)/2*k, y: float64(tall)/2 - (low.Y+high.Y)/2*k}
	}
	p.canvas = room.Size()
	g.Constraints = layout.Exact(room.Size())
	if s.under {
		u.topoPicture(g)
	}
	u.topoDraw(g)
	if p.planned() {
		u.planStamp(g)
	}
}

// exportColours has w drawn in the colours chosen for the file.
func (u *ui) exportColours(w func()) {
	dark := u.th.C.Dark
	defer u.th.SetDark(dark)
	switch u.network.topo.out.colours.Selected {
	case 1:
		u.th.SetDark(false)
	case 2:
		u.th.SetDark(true)
	}
	w()
}

// exportSheet is what the dialog asks for, and the dots an inch of a picture
// made for paper; size is zero when it is given none that can be drawn.
func (u *ui) exportSheet() (s mapSheet, dpi int) {
	p := &u.network.topo
	e := &p.out
	s = mapSheet{seen: e.part.Selected == 1, clear: e.clear.Value, under: e.under.Value}
	if e.titled.Value {
		s.title, s.about = u.exportTitle()
	}
	dp := max(p.dp, 0.1)
	canvas := layout.FPt(p.canvas)
	low, high := u.mapSpan(s.under)
	wide, tall := high.X-low.X, high.Y-low.Y
	if s.seen {
		wide, tall = float64(canvas.X), float64(canvas.Y)
	}
	paper := func(w, h int) image.Point {
		if tall > wide {
			return image.Pt(h, w)
		}
		return image.Pt(w, h)
	}
	switch e.size.Selected {
	case exportScreen:
		s.size = p.canvas
	case exportTwice:
		s.size = p.canvas.Mul(2)
	case exportHD:
		s.size = image.Pt(1920, 1080)
	case export4K:
		s.size = image.Pt(3840, 2160)
	case exportA4:
		s.size, dpi = paper(3508, 2480), printed
	case exportA3:
		s.size, dpi = paper(4961, 3508), printed
	case exportNames:
		// A pixel a unit, which is a name of twelve.
		if s.seen {
			k := float64(p.fit) * p.view.scale
			wide, tall = wide/k, tall/k
		}
		s.k = 1
		if s.title != "" {
			tall += 130
		}
		k := min(1, sheetSide/max(wide, tall), math.Sqrt(sheetArea/(wide*tall)))
		s.size = image.Pt(int(max(wide*k, 640)), int(max(tall*k, 400)))
	case exportOwn:
		side := func(ed *widget.Editor) int {
			n, err := strconv.Atoi(strings.TrimSpace(ed.Text()))
			if err != nil || n < 0 || n > sheetSide {
				return -1
			}
			return n
		}
		w, h := side(&e.wide), side(&e.high)
		if strings.TrimSpace(e.high.Text()) == "" && w > 0 {
			h = int(math.Round(float64(w) * tall / wide))
		}
		s.size = image.Pt(w, h)
	}
	if s.size.X < 16 || s.size.Y < 16 || s.size.X > sheetSide || s.size.Y > sheetSide || s.size.X*s.size.Y > sheetArea {
		s.size = image.Point{}
		return s, 0
	}
	if s.k == 0 {
		s.k = min(max(min(float32(s.size.X)/canvas.X, float32(s.size.Y)/canvas.Y)*dp, 0.25), 12)
	}
	return s, dpi
}

// exportTitle is what is written over the map: its name, then what of it is
// drawn and when it was read.
func (u *ui) exportTitle() (title, about string) {
	p, tr := &u.network.topo, u.tr
	m := p.shown()
	parts := []string{}
	if m.Plan != nil {
		now := time.Now() // which is all the time a plan has
		parts = append(parts, localDate(tr.Locale(), now))
	}
	if m.gathered() && (m.Plan == nil || len(p.groups) > 0) {
		parts = append(parts, tr.T("native.map.bar.group")+": "+u.gatherWords()[max(0, slices.Index(mapGatherings, m.Group))])
	}
	if m.Core {
		parts = append(parts, tr.T("native.map.core"))
	}
	if p.only != nil {
		parts = append(parts, u.aloneName())
	}
	if p.falls != "" {
		parts = append(parts, tr.T("native.map.fallNothing", "device", p.label(p.falls, &u.anon)))
		if n := len(p.cut); n > 0 {
			parts[len(parts)-1] = tr.T("native.map.fall", "device", p.label(p.falls, &u.anon), "count", n)
		}
	}
	if at := p.ended[m.ID]; !at.IsZero() {
		parts = append(parts, localDate(tr.Locale(), at.Local())+" "+at.Local().Format("15:04"))
	}
	return u.mapName(m), strings.Join(parts, " · ")
}

// exportName is the file proposed, without its extension.
func (u *ui) exportName() string {
	m := u.network.topo.shown()
	name := m.Name
	if m.Part != nil {
		name = u.mapName(m)
	}
	name = strings.Trim(notFileChars.ReplaceAllString(name, "-"), "-.")
	if m.Plan != nil {
		return planFile(name)
	}
	return cmp.Or(name, "network-map")
}

// exportMap writes the file asked for.
func (u *ui) exportMap(gtx C) {
	e := &u.network.topo.out
	name := u.exportName()
	switch e.format.Selected {
	case exportPNG:
		s, dpi := u.exportSheet()
		if s.size == (image.Point{}) {
			return
		}
		// Recorded here, on the window's goroutine, whose the shaper is; what it
		// records is only read, so the rest goes to one of its own.
		ops := new(op.Ops)
		m := op.Record(ops)
		u.exportColours(func() { u.drawSheet(C{Ops: ops, Now: gtx.Now, Locale: gtx.Locale}, s) })
		call := m.Stop()
		go func() {
			data, err := sheetPNG(call, s.size, dpi)
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
				return
			}
			u.saveExport(export{name: name + ".png", filter: pngFilter, data: data})
		}()
	case exportSVG:
		u.withPicture(e.under.Value, func(picture string) {
			u.exportColours(func() {
				u.saveExport(export{name: name + ".svg", filter: svgFilter, data: []byte(u.svgPaged(u.th.C, u.exportPage(picture)))})
			})
		})
	case exportDrawio:
		u.saveExport(export{name: name + ".drawio", filter: drawioFilter, data: []byte(u.drawioOf())})
	case exportCSV:
		rows, of := u.deviceTable(), "-devices"
		if e.table.Selected == 1 {
			rows, of = u.linkTable(), "-links"
		}
		var lines []string
		for _, r := range rows {
			lines = append(lines, csvRow(r...))
		}
		u.saveExport(export{name: name + of + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
	}
}

// exportPage is the SVG asked for.
func (u *ui) exportPage(picture string) svgPage {
	p := &u.network.topo
	e := &p.out
	page := svgPage{picture: picture, clear: e.clear.Value}
	if e.titled.Value {
		page.title, page.about = u.exportTitle()
	}
	if e.part.Selected == 1 {
		page.w, page.h, page.view = p.w, p.h, p.view
		return page
	}
	low, high := u.mapSpan(e.under.Value)
	page.w, page.h, page.view = high.X-low.X, high.Y-low.Y, topoView{x: -low.X, y: -low.Y, scale: 1}
	return page
}

// withPicture has done given the map's background as a data URI, "" when it has
// none or is not wanted.
func (u *ui) withPicture(wanted bool, done func(string)) {
	if !wanted || !u.mapPictureReady() {
		done("")
		return
	}
	src, file := u.app, u.network.topo.shown().Picture
	go func() {
		data, err := src.MapPicture(file)
		u.m.post(func() {
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
				return
			}
			done("data:" + http.DetectContentType(data[:min(len(data), 512)]) + ";base64," + base64.StdEncoding.EncodeToString(data))
		})
	}()
}

// sheetTile is the largest piece of a picture drawn at once: a graphics card has
// a largest one of its own, and the smallest of those is twice this.
const sheetTile = 2048

// sheetPNG draws what was recorded into a picture, a tile after the other.
func sheetPNG(call op.CallOp, size image.Point, dpi int) ([]byte, error) {
	img, err := drawTiles(call, size, sheetTile)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return withDensity(buf.Bytes(), dpi), nil
}

func drawTiles(call op.CallOp, size image.Point, side int) (*image.NRGBA, error) {
	tile := image.Pt(min(size.X, side), min(size.Y, side))
	win, err := headless.NewWindow(tile.X, tile.Y)
	if err != nil {
		return nil, err
	}
	defer win.Release()
	out, piece := image.NewNRGBA(image.Rectangle{Max: size}), image.NewRGBA(image.Rectangle{Max: tile})
	straight := straightOf()
	for y := 0; y < size.Y; y += tile.Y {
		for x := 0; x < size.X; x += tile.X {
			ops := new(op.Ops)
			op.Offset(image.Pt(-x, -y)).Add(ops)
			call.Add(ops)
			if err := win.Frame(ops); err != nil {
				return nil, err
			}
			if err := win.Screenshot(piece); err != nil {
				return nil, err
			}
			wide := min(tile.X, size.X-x)
			for row := range min(tile.Y, size.Y-y) {
				from, to := piece.Pix[row*piece.Stride:][:4*wide], out.Pix[out.PixOffset(x, y+row):][:4*wide]
				for i := 0; i < len(from); i += 4 {
					a := &straight[from[i+3]]
					to[i], to[i+1], to[i+2], to[i+3] = a[from[i]], a[from[i+1]], a[from[i+2]], from[i+3]
				}
			}
		}
	}
	return out, nil
}

// straightOf is a colour as a PNG has it, by its opacity and what is drawn of it:
// Gio multiplies a colour by its opacity in linear light, where image/png would
// divide what is encoded, and a half-transparent grey would come out black.
var straightOf = sync.OnceValue(func() *[256][256]uint8 {
	t := new([256][256]uint8)
	linear := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	encoded := func(v float64) float64 {
		if v <= 0.0031308 {
			return v * 12.92
		}
		return 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	for a := 1; a < 256; a++ {
		for v := range 256 {
			t[a][v] = uint8(math.Round(255 * min(encoded(min(linear(float64(v)/255)*255/float64(a), 1)), 1)))
		}
	}
	return t
})

// withDensity writes how many pixels an inch of a PNG is, after its header, or a
// page made for A4 is put in a document at three times its size.
func withDensity(data []byte, dpi int) []byte {
	const header = 8 + 25 // the signature, then IHDR
	if dpi == 0 || len(data) < header {
		return data
	}
	chunk := binary.BigEndian.AppendUint32(nil, 9)
	perMetre := uint32(math.Round(float64(dpi) / 0.0254))
	body := binary.BigEndian.AppendUint32([]byte("pHYs"), perMetre)
	body = append(binary.BigEndian.AppendUint32(body, perMetre), 1)
	chunk = binary.BigEndian.AppendUint32(append(chunk, body...), crc32.ChecksumIEEE(body))
	return slices.Concat(data[:header], chunk, data[header:])
}

// exportOverlay is the dialog.
func (u *ui) exportOverlay(gtx C) {
	p := &u.network.topo
	e := &p.out
	if !e.open {
		return
	}
	th, tr := u.th, u.tr
	e.format.Update(gtx)
	e.table.Update(gtx)
	if e.cancel.Clicked(gtx) || e.dlg.Dismissed(gtx) || p.pos == nil {
		e.open = false
		return
	}
	sheet, _ := u.exportSheet()
	ready := e.format.Selected != exportPNG || sheet.size != (image.Point{})
	if e.save.Clicked(gtx) && ready {
		u.exportMap(gtx)
		e.open = false
		return
	}
	th.Dialog(&e.dlg, tr.T("native.map.export.title")).WithIcon("download").Wide(1100).Layout(gtx,
		func(gtx C) D {
			if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 760 {
				return trialColumn(gtx, th, &e.form, u.exportForm(sheet))
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = gtx.Dp(400)
					gtx.Constraints.Min = gtx.Constraints.Max
					kit.Fill(gtx, th.C.Cell, image.Rectangle{Max: gtx.Constraints.Max}, 0)
					return trialColumn(gtx, th, &e.form, u.exportForm(sheet))
				}),
				layout.Flexed(1, func(gtx C) D {
					gtx.Constraints.Min = gtx.Constraints.Max
					return layout.UniformInset(18).Layout(gtx, func(gtx C) D { return u.exportPreview(gtx, sheet) })
				}),
			)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					if !u.anon.on {
						return D{Size: gtx.Constraints.Min}
					}
					return u.sub(tr.T("native.map.export.masked"))(gtx)
				}),
				layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&e.save, kit.Primary, tr.T("native.map.export.save")).WithIcon("download").Off(!ready).Layout),
			)
		})
}

func (u *ui) exportForm(sheet mapSheet) []layout.Widget {
	p := &u.network.topo
	e := &p.out
	th, tr := u.th, u.tr
	c := th.C
	said := func(text string) layout.Widget { return th.Label(12, c.Muted, text).Wrapped(6).Layout }
	field := func(label string, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Label(13, c.TextLight, label).Layout), layout.Rigid(layout.Spacer{Height: 5}.Layout), layout.Rigid(w))
		}
	}
	parts := []layout.Widget{field(tr.T("native.map.export.format"),
		th.Segmented(&e.format, "PNG", "SVG", "draw.io", "CSV").Stretched().Layout)}
	switch e.format.Selected {
	case exportPNG:
		parts = append(parts, said(tr.T("native.map.export.pngHint")))
	case exportSVG:
		parts = append(parts, said(tr.T("native.map.export.svgHint")))
	case exportDrawio:
		return append(parts, said(tr.T("native.map.export.drawioHint")))
	case exportCSV:
		return append(parts, th.Segmented(&e.table, tr.T("native.map.export.devices"), tr.T("native.map.export.links")).Stretched().Layout,
			said(tr.T("native.map.export.csvHint")))
	}
	parts = append(parts,
		field(tr.T("native.map.export.part"), th.Select(&e.part, tr.T("native.map.whole"), tr.T("native.map.export.seen")).Wide(360).Layout),
		field(tr.T("native.map.export.colours"), th.Select(&e.colours, tr.T("native.map.export.asShown"),
			tr.T("native.map.export.light"), tr.T("native.map.export.dark")).Wide(360).Layout))
	if e.format.Selected == exportPNG {
		of := func(w, h int) string { return " (" + strconv.Itoa(w) + " × " + strconv.Itoa(h) + ")" }
		parts = append(parts, field(tr.T("native.map.export.size"), th.Select(&e.size,
			tr.T("native.map.export.sizeScreen")+of(p.canvas.X, p.canvas.Y), tr.T("native.map.export.sizeTwice")+of(2*p.canvas.X, 2*p.canvas.Y),
			"Full HD"+of(1920, 1080), "4K"+of(3840, 2160), tr.T("native.map.export.paper", "name", "A4", "dpi", printed),
			tr.T("native.map.export.paper", "name", "A3", "dpi", printed), tr.T("native.map.export.sizeNames"), tr.T("native.map.export.sizeOwn")).Wide(360).Layout))
		if e.size.Selected == exportOwn {
			parts = append(parts, func(gtx C) D {
				return kit.Flow(gtx, 10,
					th.Field(&e.wide, tr.T("native.map.export.width")).Wide(120).Layout,
					func(gtx C) D { return layout.Inset{Top: 7}.Layout(gtx, th.Label(13, c.Muted, "×").Layout) },
					th.Field(&e.high, tr.T("native.map.export.height")).Wide(120).Layout,
					func(gtx C) D { return layout.Inset{Top: 7}.Layout(gtx, th.Label(13, c.Muted, "px").Layout) })
			})
		}
		switch {
		case sheet.size == (image.Point{}) && e.size.Selected == exportOwn && strings.TrimSpace(e.wide.Text()) == "":
			parts = append(parts, said(tr.T("native.map.export.ownHint", "most", sheetSide)))
		case sheet.size == (image.Point{}):
			parts = append(parts, th.Label(12, c.Bad, tr.T("native.map.export.tooLarge", "side", sheetSide, "area", sheetArea/1_000_000)).Wrapped(4).Layout)
		case e.size.Selected >= exportA4:
			parts = append(parts, th.Code(12, c.Muted, strconv.Itoa(sheet.size.X)+" × "+strconv.Itoa(sheet.size.Y)+" px").Layout)
		}
	}
	parts = append(parts, th.Checkbox(&e.clear, tr.T("native.map.export.clear")).Layout)
	if e.clear.Value {
		parts = append(parts, said(tr.T("native.map.export.clearHint")))
	}
	if u.mapPictureReady() {
		parts = append(parts, th.Checkbox(&e.under, tr.T("native.map.export.under")).Layout)
	}
	titled := tr.T("native.map.export.titled")
	if e.format.Selected == exportSVG {
		titled = tr.T("native.map.export.titledOnly")
	}
	return append(parts, th.Checkbox(&e.titled, titled).Layout)
}

// exportPreview is the file as it will be.
func (u *ui) exportPreview(gtx C, s mapSheet) D {
	e := &u.network.topo.out
	th := u.th
	room := gtx.Constraints.Max
	switch e.format.Selected {
	case exportCSV:
		rows := u.deviceTable()
		if e.table.Selected == 1 {
			rows = u.linkTable()
		}
		defer clip.Rect{Max: room}.Push(gtx.Ops).Pop()
		var lines []layout.FlexChild
		for i, r := range rows[:min(len(rows), room.Y/max(gtx.Dp(18), 1))] {
			col := th.C.Text
			if i == 0 {
				col = th.C.Muted
			}
			lines = append(lines, layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = 1 << 20
				return layout.Inset{Bottom: 3}.Layout(gtx, th.Code(11, col, csvRow(r...)).Layout)
			}))
		}
		layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
		return D{Size: room}
	case exportDrawio:
		s = mapSheet{size: room, k: gtx.Metric.PxPerDp}
	case exportSVG:
		page := u.exportPage("")
		s.size, s.k = image.Pt(int(page.w), int(page.h)), 1
		if s.title != "" {
			s.size.Y += 52
		}
	}
	if s.size.X <= 0 || s.size.Y <= 0 {
		return D{Size: room}
	}
	k := min(float32(room.X)/float32(s.size.X), float32(room.Y)/float32(s.size.Y))
	s.size, s.k = image.Pt(max(int(float32(s.size.X)*k), 1), max(int(float32(s.size.Y)*k), 1)), s.k*k
	at := room.Sub(s.size).Div(2)
	defer op.Offset(at).Push(gtx.Ops).Pop()
	box := image.Rectangle{Max: s.size}
	if s.clear {
		checkered(gtx, s.size)
	}
	draw := func() { u.drawSheet(gtx, s) }
	if e.format.Selected == exportDrawio {
		dark := th.C.Dark
		th.SetDark(false)
		draw()
		th.SetDark(dark)
	} else {
		u.exportColours(draw)
	}
	kit.Outline(gtx, th.C.Border, box, 0, gtx.Dp(1))
	return D{Size: room}
}

// checkered is what stands for no background.
func checkered(gtx C, size image.Point) {
	light, dark := color.NRGBA{R: 0xf4, G: 0xf4, B: 0xf4, A: 0xff}, color.NRGBA{R: 0xd6, G: 0xd6, B: 0xd6, A: 0xff}
	side := max(gtx.Dp(10), 1)
	img := image.NewNRGBA(image.Rect(0, 0, (size.X+side-1)/side, (size.Y+side-1)/side))
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			col := light
			if (x+y)%2 == 1 {
				col = dark
			}
			img.SetNRGBA(x, y, col)
		}
	}
	src := paint.NewImageOp(img)
	src.Filter = paint.FilterNearest
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(img.Rect.Dx()*side, img.Rect.Dy()*side))
	widget.Image{Src: src, Scale: float32(side) / gtx.Metric.PxPerDp, Position: layout.NW}.Layout(gtx)
}
