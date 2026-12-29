package native

import (
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// exportAs saves the map through its dialog, and gives the name proposed and what
// was written.
func (s *shell) exportAs(p *topoPage, format int, set func(e *mapExport)) (string, []byte) {
	s.t.Helper()
	fd := &fakeDialogs{path: filepath.Join(s.t.TempDir(), "map")}
	s.u.files = fd
	s.fromPanel(p, panelMore, &p.out.toggle)
	s.frame()
	s.push(p.out.format.Option(format))
	if set != nil {
		set(&p.out)
	}
	s.frame()
	s.push(&p.out.save)
	// A page of paper is nine million pixels, which the race detector makes long to write.
	s.settleIn(time.Minute, "the export", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	b, err := os.ReadFile(fd.path)
	if err != nil || p.out.open {
		s.t.Fatalf("exported: %v, still open: %v", err, p.out.open)
	}
	return fd.asked[0].DefaultFilename, b
}

// A picture has the size asked for, a background or none, and leaves the window as
// it was.
func TestThePictureIsWhatWasAskedFor(t *testing.T) {
	offScreen(t)
	s, p := openLarge(t)
	p.choose(chosen{node: p.graph.Nodes[0].ID})
	s.frame()
	view, fit, dark, tags := p.view, p.fit, s.u.th.C.Dark, slices.Clone(p.tags)
	wide := map[string]float64{}
	for id, w := range p.labelW {
		wide[id] = w
	}
	name, data := s.exportAs(p, exportPNG, func(e *mapExport) {
		e.size.Selected, e.clear.Value, e.titled.Value, e.colours.Selected = exportHD, true, false, 1
	})
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || name != "network-map.png" || img.Bounds().Size() != image.Pt(1920, 1080) {
		t.Fatalf("%q: %v, %v", name, err, img.Bounds())
	}
	if _, _, _, a := img.At(3, 3).RGBA(); a != 0 {
		t.Errorf("the corner of a picture without background has %v", img.At(3, 3))
	}
	drawn, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("a picture without background is a %T", img)
	}
	seen := 0
	for i := 3; i < len(drawn.Pix); i += 4 {
		if drawn.Pix[i] == 0xff {
			seen++
		}
	}
	if seen < 5000 {
		t.Errorf("%d pixels drawn", seen)
	}
	s.frame()
	if p.view != view || p.fit != fit || s.u.th.C.Dark != dark || p.selected == "" || len(p.tags) != len(tags) || (len(tags) > 0 && p.tags[0] != tags[0]) {
		t.Errorf("the window changed: %+v %v dark %v, %q", p.view, p.fit, s.u.th.C.Dark, p.selected)
	}
	for id, w := range wide {
		if p.labelW[id] != w {
			t.Fatalf("the name of %s was %v wide and is %v", id, w, p.labelW[id])
		}
	}

	// With one, no pixel lets anything through; on paper it says how fine it is.
	_, data = s.exportAs(p, exportPNG, func(e *mapExport) { e.size.Selected, e.clear.Value, e.titled.Value = exportA4, false, true })
	img, err = png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if size := img.Bounds().Size(); size != image.Pt(3508, 2480) && size != image.Pt(2480, 3508) {
		t.Errorf("A4 is %v", size)
	}
	if o, ok := img.(interface{ Opaque() bool }); !ok || !o.Opaque() || !bytes.Contains(data[:80], []byte("pHYs\x00\x00\x2e\x23\x00\x00\x2e\x23\x01")) {
		t.Errorf("opaque %v, % x", ok, data[:80])
	}
}

// A picture drawn in pieces is the one drawn at once, and a colour drawn half
// transparent is that colour.
func TestAPictureInTiles(t *testing.T) {
	offScreen(t)
	size := image.Pt(300, 200)
	ops := new(op.Ops)
	m := op.Record(ops)
	for i := range 12 {
		at := image.Pt(i*25, i*16)
		paint.FillShape(ops, color.NRGBA{R: 200, G: 100, B: 50, A: uint8(20 * (i + 1))}, clip.Ellipse{Min: at, Max: at.Add(image.Pt(60, 40))}.Op(ops))
	}
	paint.FillShape(ops, color.NRGBA{R: 200, G: 100, B: 50, A: 128}, clip.Rect{Min: image.Pt(0, 150), Max: image.Pt(40, 200)}.Op())
	call := m.Stop()
	whole, err := drawTiles(call, size, 512)
	if err != nil {
		t.Fatal(err)
	}
	pieces, err := drawTiles(call, size, 64)
	if err != nil {
		t.Fatal(err)
	}
	for i := range whole.Pix {
		// One step of what a card writes is several of a colour that is nearly
		// transparent, and two cards do not round alike.
		most := 2 * math.Pow(255/max(float64(whole.Pix[i|3]), 1), 1/2.4)
		if d := int(whole.Pix[i]) - int(pieces.Pix[i]); math.Abs(float64(d)) > most && whole.Pix[i|3] > 8 {
			t.Fatalf("at %d,%d: %v whole, %v in tiles", i%whole.Stride/4, i/whole.Stride, whole.NRGBAAt(i%whole.Stride/4, i/whole.Stride), pieces.NRGBAAt(i%whole.Stride/4, i/whole.Stride))
		}
	}
	got := whole.NRGBAAt(10, 180)
	for _, d := range []int{int(got.R) - 200, int(got.G) - 100, int(got.B) - 50, int(got.A) - 128} {
		if d < -2 || d > 2 {
			t.Fatalf("half a colour is %v", got)
		}
	}
}

// The dimensions given are those drawn, and what cannot be is not offered to be
// saved.
func TestTheDimensionsOfAPicture(t *testing.T) {
	s, p := openLarge(t)
	s.fromPanel(p, panelMore, &p.out.toggle)
	e := &p.out
	low, high := s.u.mapSpan(true)
	ratio := (high.X - low.X) / (high.Y - low.Y)
	for _, c := range []struct {
		size       int
		wide, high string
		want       image.Point
	}{
		{exportScreen, "", "", p.canvas}, {exportTwice, "", "", p.canvas.Mul(2)}, {export4K, "", "", image.Pt(3840, 2160)},
		{exportOwn, "800", "600", image.Pt(800, 600)}, {exportOwn, " 1000 ", "", image.Pt(1000, int(math.Round(1000/ratio)))},
		{exportOwn, "", "", image.Point{}}, {exportOwn, "20000", "10", image.Point{}}, {exportOwn, "16000", "16000", image.Point{}}, {exportOwn, "-5", "x", image.Point{}},
	} {
		e.size.Selected = c.size
		e.wide.SetText(c.wide)
		e.high.SetText(c.high)
		if sheet, _ := s.u.exportSheet(); sheet.size != c.want {
			t.Errorf("%d %q %q: %v, not %v", c.size, c.wide, c.high, sheet.size, c.want)
		}
	}
	e.size.Selected = exportNames
	e.titled.Value = false
	if sheet, _ := s.u.exportSheet(); math.Abs(float64(sheet.size.X)-max(high.X-low.X, 640)) > 1 || sheet.k != 1 {
		t.Errorf("every name: %v at %v, of %v", sheet.size, sheet.k, high.X-low.X)
	}
	e.size.Selected = exportOwn
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "map")}
	s.u.files = fd
	s.push(&e.save)
	if fd.calls() != 0 || !e.open {
		t.Error("a picture of no size was saved")
	}
	s.press("⎋", 0)
	if e.open {
		t.Error("Escape left the dialog open")
	}
}

// The whole map is on the page, whatever the window shows of it.
func TestTheWholeMapIsOnThePage(t *testing.T) {
	s, p := openLarge(t)
	s.u.openExport()
	p.view.scale, p.view.x = 3, -900
	page := s.u.exportPage("")
	for id, q := range p.pos {
		if x, y := page.view.x+q.X, page.view.y+q.Y; x < 20 || y < 20 || x > page.w-20 || y > page.h-20 {
			t.Fatalf("%s is at %v,%v of a page of %v by %v", id, x, y, page.w, page.h)
		}
	}
	p.out.part.Selected = 1
	if page = s.u.exportPage(""); page.view != p.view || page.w != p.w {
		t.Errorf("what the window shows is %+v", page.view)
	}
	p.out.clear.Value = true
	if svg := s.u.svgPaged(s.u.th.C, s.u.exportPage("")); strings.Contains(svg, `<rect width="100%"`) {
		t.Error("a transparent page has a background")
	}
}

// draw.io is given shapes joined to each other, and no text as HTML.
func TestTheMapForDrawio(t *testing.T) {
	s, p := openMap(t)
	hostile := `<img src=x onerror="alert(1)">`
	s.app.netMu.Lock()
	s.app.seen[1].Neighbours[1].Name = hostile
	s.app.netMu.Unlock()
	s.push(&p.refresh)
	s.settle("read", func() bool { return p.reading == nil && !p.stale && strings.Contains(s.drawn(), "onerror") })
	name, data := s.exportAs(p, exportDrawio, nil)
	if name != "network-map.drawio" {
		t.Errorf("proposed %q", name)
	}
	type cell struct {
		ID     string `xml:"id,attr"`
		Value  string `xml:"value,attr"`
		Style  string `xml:"style,attr"`
		Edge   string `xml:"edge,attr"`
		Source string `xml:"source,attr"`
		Target string `xml:"target,attr"`
	}
	var f struct {
		Diagram struct {
			Model struct {
				Root struct {
					Cells   []cell `xml:"mxCell"`
					Objects []struct {
						ID      string `xml:"id,attr"`
						Label   string `xml:"label,attr"`
						Address string `xml:"address,attr"`
						Cell    cell   `xml:"mxCell"`
					} `xml:"object"`
				} `xml:"root"`
			} `xml:"mxGraphModel"`
		} `xml:"diagram"`
	}
	if err := xml.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	root := f.Diagram.Model.Root
	there := map[string]bool{}
	labels := []string{}
	for _, o := range root.Objects {
		there[o.ID] = true
		labels = append(labels, o.Label)
		if !strings.Contains(o.Cell.Style, "image=data:image/svg+xml,") || strings.Contains(o.Cell.Style, "base64") {
			t.Errorf("%s is drawn as %.200s", o.Label, o.Cell.Style)
		}
	}
	if len(there) != len(p.graph.Nodes) || !slices.Contains(labels, hostile) {
		t.Errorf("%d devices of %d: %q", len(there), len(p.graph.Nodes), labels)
	}
	edges := 0
	for _, c := range root.Cells {
		if strings.Contains(c.Style, "html=1") {
			t.Errorf("%q is given as HTML", c.Value)
		}
		if c.Edge == "1" {
			edges++
			if !there[c.Source] || !there[c.Target] {
				t.Errorf("a link from %q to %q", c.Source, c.Target)
			}
		}
	}
	if edges != len(p.graph.Links) {
		t.Errorf("%d links of %d", edges, len(p.graph.Links))
	}
	s.u.anon.on = true
	if said := s.u.drawioOf(); strings.Contains(said, "10.0.0.1") || strings.Contains(said, "access-01") {
		t.Error("Anonymous Mode names a device")
	}
}

// The tables have everything on the map, and nothing a spreadsheet would run.
func TestTheMapAsTables(t *testing.T) {
	s, p := openMap(t)
	s.app.netMu.Lock()
	s.app.seen[1].Neighbours[1].Name = `=cmd|'/c calc'!A1`
	s.app.netMu.Unlock()
	s.push(&p.refresh)
	s.settle("read", func() bool { return p.reading == nil && !p.stale && strings.Contains(s.drawn(), "cmd|") })
	read := func(b []byte) [][]string {
		t.Helper()
		rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	s.u.network.book.SetAsset("10.0.0.1", "INV-0042")
	p.find.SetText("inv-00")
	if _, found := s.u.lookedFor(); len(found) != 1 || !slices.Contains(p.asked[found[0]], "10.0.0.1") {
		t.Errorf("by its asset ID: %v", found)
	}
	p.find.SetText("")
	name, data := s.exportAs(p, exportCSV, nil)
	rows := read(data)
	if at := slices.Index(rows[0], "asset"); at < 0 || !slices.ContainsFunc(rows[1:], func(r []string) bool { return r[at] == "INV-0042" && r[1] == "10.0.0.1" }) {
		t.Errorf("no asset ID in %v", rows)
	}
	if name != "network-map-devices.csv" || len(rows) != 1+len(p.all.Nodes) {
		t.Fatalf("%q: %d lines for %d devices", name, len(rows), len(p.all.Nodes))
	}
	if !strings.Contains(string(data), `'=cmd|`) || strings.Contains(string(data), "\n=cmd") {
		t.Errorf("a formula was written:\n%s", data)
	}
	name, data = s.exportAs(p, exportCSV, func(e *mapExport) { e.table.Selected = 1 })
	rows = read(data)
	if name != "network-map-links.csv" || len(rows) != 1+len(p.all.Links) {
		t.Fatalf("%q: %d lines for %d links", name, len(rows), len(p.all.Links))
	}
	if at := slices.Index(rows[0], "state"); !slices.ContainsFunc(rows[1:], func(r []string) bool { return r[at] == "both-ends" && r[1] != "" }) {
		t.Errorf("links %v", rows)
	}
}
