package native

import (
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/snmp"

	"gioui.org/widget"
)

// opExports are the results' exports, ResultsDisplay.svelte's: the results as
// CSV and as text, and with the table view the table as CSV and as a table
// for Word.
type opExports struct {
	csv, text, tableCSV, word, comparedCSV widget.Clickable
}

// multi says the operation answers several varbinds a target, whatever is
// asked; a GET does when it asks for several OIDs (severalIn).
func multi(k int) bool { return k == opWalk || k == opGetBulk }

// resultsCSV is exportAsCSV: one line a varbind for a walk or a GETBULK, one
// a target otherwise, a value as the bridge carried it.
func resultsCSV(k int, results []*snmp.BulkResult) string {
	var lines []string
	if severalIn(k, results) {
		lines = append(lines, "Target,OID,Type,Value")
		for _, r := range results {
			if r.Error != "" {
				lines = append(lines, csvRow(r.Target, "", "", "Error: "+r.Error))
				continue
			}
			vbs, _ := varbindsOf(r.Result)
			for _, vb := range vbs {
				lines = append(lines, csvRow(r.Target, vb.Oid, vb.Type, exportText(vb.Value)))
			}
			if r.Partial != "" {
				lines = append(lines, csvRow(r.Target, "", "", "Incomplete: "+r.Partial))
			}
		}
		return strings.Join(lines, "\n")
	}
	lines = append(lines, "Target,OID,Type,Value,Error")
	for _, r := range results {
		switch {
		case r.Error != "":
			lines = append(lines, csvRow(r.Target, "", "", "", r.Error))
		case r.Result != nil:
			lines = append(lines, csvRow(r.Target, r.Result.Oid, r.Result.Type, exportText(r.Result.Value), ""))
		}
	}
	return strings.Join(lines, "\n")
}

// resultsText is exportAsText: each target under its name, a varbind a line.
func resultsText(k int, results []*snmp.BulkResult) string {
	var lines []string
	for _, r := range results {
		lines = append(lines, "--- Target: "+r.Target+" ---")
		vbs, isList := varbindsOf(r.Result)
		switch {
		case r.Error != "":
			lines = append(lines, "  Error: "+r.Error)
		case isList:
			for _, vb := range vbs {
				lines = append(lines, "  "+vb.Oid+" = "+vb.Type+": "+exportText(vb.Value))
			}
			lines = append(lines, "  ("+strconv.Itoa(len(vbs))+" results)")
			if r.Partial != "" {
				lines = append(lines, "  Incomplete: "+r.Partial)
			}
		case r.Result != nil:
			lines = append(lines, "  "+r.Result.Oid+" = "+r.Result.Type+": "+exportText(r.Result.Value))
		}
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// tableCard is the card whose table the table's exports write: the one on screen, when it
// is shown as a table or an instance of one.
func (s *opShown) tableCard() *resultCard {
	c := s.card()
	if c == nil || s.across != acrossOne || s.table == nil || s.view == viewRaw || s.alone || !c.walk || c.res.Error != "" {
		return nil
	}
	return c
}

// tableCSV is exportTableAsCSV: the table as the screen shows it — its rows,
// its order, its way round — each value as it was read and the index, when
// it is not decoded, headed Index.
func (u *ui) tableCSV(c *resultCard, t *opTable) string {
	if u.ops.shown.view == viewInstance {
		return csvOf(c.inst.grid(u, c, true))
	}
	m := u.conceptModel(c, t)
	ni := len(t.indexTitles(""))
	if !t.usable {
		m.Columns[0].Title = "Index"
	}
	shown := m.Text
	m.Text = func(r, col int) string {
		if col < ni {
			return shown(r, col)
		}
		cell, ok := c.rows[r].cells[t.info.Columns[col-ni].Oid]
		if !ok {
			return ""
		}
		return cell.raw
	}
	return csvOf(c.ctable.Grid(m, nil))
}

// csvOf is a grid as CSV.
func csvOf(grid [][]string) string {
	lines := make([]string, len(grid))
	for i, row := range grid {
		lines[i] = csvRow(row...)
	}
	return strings.Join(lines, "\n")
}

// opExportsUpdate reads the export buttons.
func (u *ui) opExportsUpdate(gtx C) {
	o := &u.ops
	x := &o.exports
	s := o.shown
	if s == nil || len(s.cards) == 0 {
		return
	}
	results := make([]*snmp.BulkResult, len(s.cards))
	for i, c := range s.cards {
		results[i] = c.res
	}
	name := "snmp-" + strings.ToLower(opKinds[s.kind]) + "-" + fileStamp(time.Now())
	if o.bar.done(gtx, &x.csv) {
		u.saveExport(export{name: name + ".csv", filter: csvFilter, data: []byte(resultsCSV(s.kind, results)),
			saved: message{key: "results.exportedCsv"}})
	}
	if o.bar.done(gtx, &x.text) {
		u.saveExport(export{name: name + ".txt", filter: textFilter, data: []byte(resultsText(s.kind, results)),
			saved: message{key: "results.exportedTxt"}})
	}
	if o.bar.done(gtx, &x.comparedCSV) && s.across == acrossPicked {
		u.saveExport(export{name: "snmp-comparison-" + fileStamp(time.Now()) + ".csv", filter: csvFilter,
			data: []byte(csvOf(o.compared.grid(u, s))), saved: message{key: "results.exportedComparison"}})
	}
	c := s.tableCard()
	if o.bar.done(gtx, &x.tableCSV) && c != nil {
		u.saveExport(export{name: "snmp-table-" + fileStamp(time.Now()) + ".csv", filter: csvFilter,
			data: []byte(u.tableCSV(c, s.table)), saved: message{key: "results.exportedTable"}})
	}
	if o.bar.done(gtx, &x.word) && c != nil {
		if s.view == viewInstance {
			grid := c.inst.grid(u, c, false)
			u.copyRich(gtx, htmlTable(grid, false), tsv(grid), u.tr.T("native.results.byInstance"))
			return
		}
		grid := c.ctable.Grid(u.conceptModel(c, s.table), nil)
		u.copyRich(gtx, htmlTable(grid, o.transposed), tsv(grid), u.tr.T("results.tableView"))
	}
}
