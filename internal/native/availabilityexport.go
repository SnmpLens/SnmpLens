package native

import (
	"image"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/availability"
)

// What the list over a period is written as: a line a device, a line a device and a day, the
// page as a picture, or the same table to paste in a document.

// availPictured is how many lines the picture has at most: past it, it is a table that is
// wanted.
const availPictured = 300

func (u *ui) availExportsUpdate(gtx C) {
	a := &u.watching.avail
	was := a.exportPop.IsOpen()
	if was {
		a.exportPop.Update(gtx)
	}
	if a.export.Clicked(gtx) {
		if was {
			a.exportPop.Close()
		} else {
			a.goalPop.Close()
			a.exportPop.Open()
		}
	}
	name := "snmp-availability-" + fileStamp(gtx.Now)
	switch {
	case !a.all.known:
	case a.sheet.Clicked(gtx):
		a.exportPop.Close()
		go u.saveExport(export{name: name + ".csv", filter: csvFilter, data: []byte(csvOf(u.availSheet(false)))})
	case a.detail.Clicked(gtx):
		a.exportPop.Close()
		go u.saveExport(export{name: name + "-detail.csv", filter: csvFilter, data: []byte(csvOf(u.availSheet(true)))})
	case a.paper.Clicked(gtx):
		a.exportPop.Close()
		grid := u.availPaper()
		lines := make([]string, len(grid))
		for i, row := range grid {
			lines[i] = strings.Join(row, "\t")
		}
		u.copyRich(gtx, htmlTable(grid, false), strings.Join(lines, "\n"), u.tr.T("native.avail.title"))
	case a.png.Clicked(gtx):
		a.exportPop.Close()
		u.availPicture(gtx, name+".png")
	}
}

func (u *ui) exportRows() []layout.Widget {
	a := &u.watching.avail
	th, tr := u.th, u.tr
	each := "native.avail.export.days"
	if availSpans[a.span] <= 24*time.Hour {
		each = "native.avail.export.hours"
	}
	return []layout.Widget{
		th.Entry(&a.sheet, "table", tr.T("native.avail.export.devices")).Layout,
		th.Entry(&a.detail, "calendar", tr.T(each)).Layout,
		th.Entry(&a.png, "image", tr.T("native.avail.export.picture")).Layout,
		th.Entry(&a.paper, "copy", tr.T("results.copyForWord")).Layout,
	}
}

// listed are the devices the list is of, folded groups and all, in its order.
func (a *availPage) listed() (out []*watchedDevice) {
	told := map[*watchedDevice]bool{}
	for _, r := range a.rows {
		if r.group == nil {
			continue
		}
		for _, d := range r.group.devices {
			if !told[d] {
				told[d] = true
				out = append(out, d)
			}
		}
	}
	return out
}

// verdicts are what the goal makes of a device, in a file, whose words do not change with the
// language of who wrote it.
var verdicts = [...]string{availability.Below: "below", availability.Met: "met", availability.Little: "not enough measured"}

// availSheet is a line a device or, in detail, a line a device and a bar. The lengths are in
// seconds, and the first three of them make up what the last says counts.
func (u *ui) availSheet(detail bool) [][]string {
	a := &u.watching.avail
	r := &a.all
	seconds := func(ms int64) string { return strconv.FormatFloat(float64(ms)/1000, 'f', -1, 64) }
	moment := func(ms int64) string { return time.UnixMilli(ms).Local().Format(time.RFC3339) }
	figures := func(from, to int64, s availability.Sums) []string {
		share, measured := "", ""
		if v, known := s.Share(); known {
			share = strconv.FormatFloat(v, 'f', 4, 64)
			if share == "100.0000" && s.Down > 0 {
				share = "99.9999"
			}
		}
		if s.Up+s.Down+s.Unknown > 0 {
			measured = strconv.FormatFloat(s.Measured(), 'f', 4, 64)
		}
		return []string{moment(from), moment(to), share, measured, seconds(s.Up), seconds(s.Down), seconds(s.Unknown), seconds(s.Up + s.Down + s.Unknown),
			seconds(s.Maintenance), strconv.Itoa(s.Outages)}
	}
	head := []string{"Device", "Address", "Site", "Group", "From", "To", "Available (%)", "Measured (%)", "Answered (s)", "Did not answer (s)", "Not measured (s)",
		"Counted (s)", "Maintenance (s)", "Outages"}
	if !detail {
		head = append(head, "Longest outage (s)", "Goal (%)", "Against the goal")
	}
	grid := [][]string{head}
	for _, d := range a.listed() {
		of, where := r.device(d.address), u.watching.where[d.address]
		who := []string{u.deviceName(d.address), u.anon.shownAddr(d.address), u.anon.shownText(where.site), u.anon.shownText(where.group)}
		if !detail {
			line := append(who, figures(r.edges[0], r.end(), of.Sums)...)
			grid = append(grid, append(line, seconds(of.Longest), percentTyped(a.goal.Share), verdicts[a.goal.Judge(of.Sums)]))
			continue
		}
		for _, b := range barsOf(of, r) {
			grid = append(grid, append(who[:len(who):len(who)], figures(b.from, min(b.to, r.end()), b.Sums)...))
		}
	}
	return grid
}

// availPaper is the table as the page has it, without its bars.
func (u *ui) availPaper() [][]string {
	a := &u.watching.avail
	tr := u.tr
	grid := [][]string{{tr.T("native.watch.col.device"), tr.T("native.avail.share"), tr.T("native.avail.cut"), tr.T("native.avail.measured"), tr.T("native.avail.maintenance")}}
	for _, d := range a.listed() {
		s := a.all.device(d.address).Sums
		works := "—"
		if s.Maintenance > 0 {
			works = u.lengthText(s.Maintenance)
		}
		grid = append(grid, []string{u.deviceName(d.address), u.shareOf(s), u.cutText(s), measuredOf(s), works})
	}
	return grid
}

// availPicture is the page drawn again as a picture, every row of it and not those on screen
// alone, with its title. A folded group stays so.
func (u *ui) availPicture(gtx C, name string) {
	ops := new(op.Ops)
	// Twice as fine as it is wide: it is for a document, whatever the screen.
	gtx.Metric = unit.Metric{PxPerDp: 2, PxPerSp: 2}
	g := layout.Context{Ops: ops, Now: gtx.Now, Metric: gtx.Metric, Locale: gtx.Locale,
		Constraints: layout.Constraints{Min: image.Pt(gtx.Dp(1120), 0), Max: image.Pt(gtx.Dp(1120), 1<<20)}}
	m := op.Record(ops)
	size := u.availPage(g).Size
	page := m.Stop()
	m = op.Record(ops)
	paint.FillShape(ops, u.th.C.Bg, clip.Rect{Max: size}.Op())
	page.Add(ops)
	call, dpi := m.Stop(), int(96*gtx.Metric.PxPerDp+0.5)
	go func() {
		data, err := sheetPNG(call, size, dpi)
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
			return
		}
		u.saveExport(export{name: name, filter: pngFilter, data: data})
	}()
}

// availPage is what the picture is of, as high as it takes.
func (u *ui) availPage(gtx C) D {
	a := &u.watching.avail
	th, tr := u.th, u.tr
	c := th.C
	r := &a.all
	cols := []struct {
		title string
		wide  int
		col   int
		end   bool
	}{
		{tr.T("native.watch.col.device"), 200, availName, false}, {tr.T("native.avail.share"), 90, availShare, true},
		{u.periodTitle(availSpans[a.span]), 420, availBars, false}, {tr.T("native.avail.cut"), 190, availDown, false},
		{tr.T("native.avail.measured"), 80, availSeen, true},
	}
	table := u.availModel(nil, false)
	line := func(cell func(i int) layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
				var kids []layout.FlexChild
				for i, col := range cols {
					if i > 0 {
						kids = append(kids, layout.Rigid(layout.Spacer{Width: 20}.Layout))
					}
					kids = append(kids, column(gtx.Dp(unit.Dp(col.wide)), func(gtx C) D {
						if !col.end {
							return cell(i)(gtx)
						}
						return layout.E.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min = image.Point{}
							return cell(i)(gtx)
						})
					}))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
			})
		}
	}
	from, to := time.UnixMilli(r.edges[0]).Local(), time.UnixMilli(r.end()).Local()
	about := from.Format("02/01/2006 15:04") + " – " + to.Format("02/01/2006 15:04") + " · " + tr.T("native.avail.goal", "share", percentText(a.goal.Share))
	rows := []layout.Widget{
		th.Label(17, c.Text, tr.T("native.avail.title")).Bold().Layout,
		func(gtx C) D {
			return layout.Inset{Top: 4, Bottom: 12}.Layout(gtx, th.Label(12, c.Muted, about).Layout)
		},
		line(func(i int) layout.Widget { return th.Label(12, c.TextLight, cols[i].title).Bold().Layout }),
	}
	shown := a.rows[:min(len(a.rows), availPictured)]
	for i, row := range shown {
		rows = append(rows, th.Rule)
		if row.group != nil {
			rows = append(rows, func(gtx C) D { return u.availHeading(gtx, row.group) })
			continue
		}
		rows = append(rows, line(func(col int) layout.Widget {
			return func(gtx C) D { return table.Cell(gtx, i, cols[col].col) }
		}))
	}
	if more := len(a.rows) - len(shown); more > 0 {
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, th.Label(12, c.Muted, tr.T("native.avail.notPictured", "count", more)).Layout)
		})
	}
	return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
		kids := make([]layout.FlexChild, len(rows))
		for i, w := range rows {
			kids[i] = layout.Rigid(w)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}
