package native

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/io/key"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// historySource is what the History tab asks of the history: the methods
// historyStore calls, by the same names, but that the list has the long entries
// without their results, each read when it is opened, compared or exported.
type historySource interface {
	RecentHistory(n int) ([]map[string]interface{}, error)
	HistoryEntry(id string) (map[string]interface{}, error)
	DeleteHistoryEntry(id string) error
	DeleteHistoryEntries(ids []string) error
	ClearHistory() error
}

const (
	// historyPageSize is HistoryPanel's PAGE_SIZE.
	historyPageSize = 20
	// flashFor is how long an entry opened from the recent list is marked.
	flashFor = 2400 * time.Millisecond
	// historyReads is how many entries are read whole at a time.
	historyReads = 6
)

// The history's operations, as its filter lists them.
var historyOps = []string{"GET", "SET", "GETNEXT", "GETBULK", "WALK"}

// The sort bar's fields, HistoryPanel's SORT_FIELDS, by the keys that name
// them.
var historySorts = []struct{ key, label string }{
	{"timestamp", "history.sortDate"},
	{"operation", "history.sortType"},
	{"target", "history.sortTarget"},
	{"duration", "history.sortDuration"},
	{"status", "history.sortStatus"},
}

// histEntry is an entry of the history as the tab reads it, with what its
// row keeps between frames.
type histEntry struct {
	raw map[string]any
	// cut says that raw has no results: they are read when they are wanted.
	cut                           bool
	id, op, oid, ts, version, err string
	by                            string // who ran it, on a server
	value, valueType              string
	targets                       []string
	duration                      int64
	success                       bool
	total                         int
	first                         any // a GET's, a SET's or a GETNEXT's value, nil for none
	// answer is what first is the value of.
	answer                                *snmp.Result
	open, reading                         bool
	head, del, copyOID, copyValue         widget.Clickable
	nameTip, badgeTip, delTip, targetsTip kit.Tip
	shown                                 *opShown
}

// readHistory reads the entries as the webview's store holds them: the
// results stay as they were written until an entry is opened.
func readHistory(entries []map[string]any) []*histEntry {
	out := make([]*histEntry, 0, len(entries))
	for _, e := range entries {
		h := &histEntry{raw: e, cut: e[storage.HistoryCut] == true, id: rawOr(e["id"]), op: rawOr(e["operation"]), oid: rawOr(e["oid"]),
			ts: rawOr(e["timestamp"]), version: rawOr(e["version"]), err: rawOr(e["error"]),
			value: rawOr(e["value"]), valueType: rawOr(e["valueType"]), success: e["success"] == true, by: rawOr(e["by"])}
		if ts, ok := e["targets"].([]any); ok {
			for _, t := range ts {
				h.targets = append(h.targets, rawOr(t))
			}
		}
		if d, ok := e["duration"].(float64); ok {
			h.duration = int64(d)
		}
		rs, _ := e["results"].([]any)
		counted := 0
		for _, r := range rs {
			res, _ := r.(map[string]any)
			if res == nil || rawOr(res["error"]) != "" {
				continue
			}
			result, _ := res["result"].(map[string]any)
			if result == nil {
				continue
			}
			if vs, ok := result["value"].([]any); ok {
				counted += len(vs)
			} else {
				counted++
			}
		}
		h.total = counted
		if n, ok := e["totalResults"].(float64); ok {
			h.total = int(n)
		}
		if h.op == "GET" || h.op == "SET" || h.op == "GETNEXT" {
			if len(rs) > 0 {
				if res, ok := rs[0].(map[string]any); ok {
					if result, ok := res["result"].(map[string]any); ok {
						if _, many := result["value"].([]any); !many {
							h.answer = resultOf(result)
							h.first = h.answer.Value
						}
					}
				}
			}
		}
		out = append(out, h)
	}
	return out
}

// withResults has then happen once these entries have what they answered, reading it
// for those that were listed without.
func (u *ui) withResults(entries []*histEntry, then func()) {
	cut := slices.DeleteFunc(slices.Clone(entries), func(e *histEntry) bool { return !e.cut })
	if len(cut) == 0 {
		then()
		return
	}
	src := u.app
	go func() {
		got, failed := make([]map[string]any, len(cut)), make([]error, len(cut))
		var wg sync.WaitGroup
		turn := make(chan struct{}, historyReads)
		for i, e := range cut {
			turn <- struct{}{}
			wg.Go(func() {
				defer func() { <-turn }()
				got[i], failed[i] = src.HistoryEntry(e.id)
			})
		}
		wg.Wait()
		u.m.post(func() {
			for i, e := range cut {
				if got[i] != nil {
					e.raw, e.cut = got[i], false
				}
			}
			if err := cmp.Or(failed...); err != nil {
				u.failed(err)
			}
			then()
		})
	}()
}

// resultsOf are what an entry kept of each target's answer, read back as
// the operation returned them: a walk's varbinds as results, and a number
// JSON wrote as the integer it was.
func resultsOf(entry map[string]any) []*snmp.BulkResult {
	var rs []*snmp.BulkResult
	raw, err := json.Marshal(entry["results"])
	if err == nil {
		err = json.Unmarshal(raw, &rs)
	}
	if err != nil {
		return nil
	}
	for _, r := range rs {
		if r == nil || r.Result == nil {
			continue
		}
		vbs, many := r.Result.Value.([]any)
		if !many {
			r.Result.Value = fromJSON(r.Result.Value)
			continue
		}
		out := make([]*snmp.Result, 0, len(vbs))
		for _, x := range vbs {
			if m, ok := x.(map[string]any); ok {
				out = append(out, resultOf(m))
			}
		}
		r.Result.Value = out
	}
	return rs
}

// resultOf is a varbind the history keeps.
func resultOf(m map[string]any) *snmp.Result {
	sent, _ := m["octets"].(string)
	return &snmp.Result{Oid: rawOr(m["oid"]), Type: rawOr(m["type"]), Value: fromJSON(m["value"]), Sent: sent}
}

// fromJSON is a value as the operation had it before JSON wrote it: a
// whole number an integer, which is how formatSnmpValue hands it over.
func fromJSON(v any) any {
	if f, ok := v.(float64); ok && f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return v
}

// diffable is isDiffEligible: only a walk or a GETBULK is compared.
func (h *histEntry) diffable() bool { return h.op == "WALK" || h.op == "GETBULK" }

// historyPage is HistoryPanel.svelte's state.
type historyPage struct {
	entries []*histEntry
	loading bool
	// shown is whether the tab was open last frame; gen tells an answer to
	// an older question.
	shown bool
	gen   int

	search           widget.Editor
	opSel, statusSel kit.Select
	sortKey          string
	sortAsc          bool
	sorts            [5]widget.Clickable
	page             int
	prev, next       widget.Clickable
	list             kit.Rows
	selectMode       bool
	diffMode         bool
	selectBtn        widget.Clickable
	diffBtn          widget.Clickable
	compareBtn       widget.Clickable
	clearBtn         widget.Clickable
	selected         map[string]bool
	selectAll        widget.Clickable
	selectNone       widget.Clickable
	deleteSel        widget.Clickable
	diffA, diffB     *histEntry
	diff             *historyDiff
	// export is the export dialog while it is open; exportBtn opens it on
	// every entry, exportSel on the selection.
	export               *historyExport
	exportBtn, exportSel widget.Clickable
	clearAsked           bool
	clearDlg             kit.Dialog
	clearYes, clearNo    widget.Clickable

	// reveal is the entry the recent list asked for, until it is found;
	// flash the one marked, until flashUntil.
	reveal     string
	flash      string
	flashUntil time.Time
}

// loadHistory reads the whole history again, as historyStore.init does.
func (u *ui) loadHistory() {
	p := &u.history
	p.gen++
	gen, src := p.gen, u.app
	p.loading = true
	go func() {
		entries, err := src.RecentHistory(-1)
		u.m.post(func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			if err != nil {
				u.failed(err)
				return
			}
			open := map[string]*histEntry{}
			for _, e := range p.entries {
				if e.open {
					open[e.id] = e
				}
			}
			p.entries = readHistory(entries)
			// What was open stays open, and keeps the cards it made.
			for i, e := range p.entries {
				if was := open[e.id]; was != nil {
					p.entries[i] = was
				}
			}
		})
	}()
}

// revealEntry asks the History tab to open on an entry. The webview's
// filters start empty each time its panel is mounted; these are kept, so
// they are emptied here, or an entry they hide would never be found.
func (u *ui) revealEntry(id string) {
	p := &u.history
	p.reveal = id
	p.search.SetText("")
	p.opSel.Selected, p.statusSel.Selected = 0, 0
}

// filtered is HistoryPanel's filteredHistory: the operation, the status,
// the search, then the sort.
func (p *historyPage) filtered() []*histEntry {
	op := ""
	if i := p.opSel.Selected; i > 0 && i <= len(historyOps) {
		op = historyOps[i-1]
	}
	term := strings.ToLower(strings.TrimSpace(p.search.Text()))
	var out []*histEntry
	for _, e := range p.entries {
		if op != "" && e.op != op {
			continue
		}
		if p.statusSel.Selected == 1 && !e.success || p.statusSel.Selected == 2 && e.success {
			continue
		}
		if term != "" && !e.matches(term) {
			continue
		}
		out = append(out, e)
	}
	key, asc := p.sortKey, p.sortAsc
	if key == "" {
		key = "timestamp"
	}
	sort.SliceStable(out, func(i, j int) bool {
		c := compareEntries(out[i], out[j], key)
		if asc {
			return c < 0
		}
		return c > 0
	})
	return out
}

// mayForget says that whoever is here may delete an entry: on a server, what they ran
// themselves, and anybody's for an administrator.
func (u *ui) mayForget(e *histEntry) bool {
	return u.may(accounts.Admin) || e.by != "" && e.by == u.team.now.Name
}

// mayForgetAll is the same of those selected.
func (u *ui) mayForgetAll() bool {
	p := &u.history
	return !slices.ContainsFunc(p.entries, func(e *histEntry) bool { return p.selected[e.id] && !u.mayForget(e) })
}

// matches is the search: the OID, a target, the operation, the error or who ran it.
func (e *histEntry) matches(term string) bool {
	if containsFold(e.oid, term) || containsFold(e.op, term) || containsFold(e.err, term) || containsFold(e.by, term) {
		return true
	}
	for _, t := range e.targets {
		if containsFold(t, term) {
			return true
		}
	}
	return false
}

// compareEntries is the panel's: by date as written, by text, by number,
// a failure before a success.
func compareEntries(a, b *histEntry, key string) int {
	switch key {
	case "operation":
		return strings.Compare(a.op, b.op)
	case "target":
		var ta, tb string
		if len(a.targets) > 0 {
			ta = a.targets[0]
		}
		if len(b.targets) > 0 {
			tb = b.targets[0]
		}
		return strings.Compare(ta, tb)
	case "duration":
		return int(a.duration - b.duration)
	case "status":
		switch {
		case a.success == b.success:
			return 0
		case a.success:
			return 1
		}
		return -1
	}
	return strings.Compare(a.ts, b.ts)
}

// pages is how many pages the filtered history makes, one at least.
func pages(n int) int { return max(1, (n+historyPageSize-1)/historyPageSize) }

// historyName is findMibNameByOid: the node the OID is, or the scalar its
// .0 is an instance of; the OID itself when nothing names it.
func (u *ui) historyName(oid string) (string, *mib.Node) {
	n := u.mib.byOID[oid]
	if n == nil {
		n = u.mib.byOID[strings.TrimSuffix(oid, ".0")]
	}
	if n == nil {
		return oid, nil
	}
	return n.Name, n
}

// valueBadge is getValueBadge: an error, the value read or how many came
// back, or nothing.
func (u *ui) valueBadge(e *histEntry) (string, kit.State, string) {
	tr := u.tr
	if !e.success {
		return tr.T("history.badgeError"), kit.StateBad, cmpOr(e.err, tr.T("history.badgeError"))
	}
	if e.first != nil {
		v := resultText(e.answer, u.app.ResolveOid(e.oid), tr.Locale())
		return v, kit.StateValue, v
	}
	if e.total > 0 {
		v := tr.T("history.resultCount", "count", e.total)
		return v, kit.StateValue, v
	}
	return tr.T("history.badgeNoResult"), kit.StateUnknown, ""
}

// durationText is formatDuration.
func durationText(ms int64) string {
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	return strconv.FormatFloat(float64(ms)/1000, 'f', 2, 64) + "s"
}

// openEntry opens an entry on its details, making its results' cards once,
// named by the loaded MIBs.
func (u *ui) openEntry(e *histEntry) {
	e.open = true
	if e.shown != nil || e.reading {
		return
	}
	e.reading = true
	u.withResults([]*histEntry{e}, func() {
		src, raw, kind := u.app, e.raw, kindOf(e.op)
		labels := targetLabels(u.app.Targets())
		locale := u.tr.Locale()
		go func() {
			rs := resultsOf(raw)
			shown := resultCards(kind, rs, src.ResolveOids(oidsOf(rs)), labels, locale)
			for _, c := range shown.cards {
				c.plain = true
			}
			u.m.post(func() { e.shown, e.reading = shown, false })
		}()
	})
}

// kindOf is the Operations tab's index of an operation, by its name.
func kindOf(op string) int {
	switch op {
	case "SET":
		return opSet
	case "GETNEXT":
		return opGetNext
	case "GETBULK":
		return opGetBulk
	case "WALK":
		return opWalk
	}
	return opGet
}

// pickForDiff is toggleDiffSelection: A first, then B; picked again, let go.
func (p *historyPage) pickForDiff(e *histEntry) {
	switch {
	case !e.diffable():
	case p.diffA == e:
		p.diffA = nil
	case p.diffB == e:
		p.diffB = nil
	case p.diffA == nil:
		p.diffA = e
	case p.diffB == nil:
		p.diffB = e
	}
}

// historyUpdate reads what was done on the tab since the last frame.
func (u *ui) historyUpdate(gtx C) {
	u.labelsFollow(gtx)
	p := &u.history
	if !p.shown {
		p.shown = true
		u.loadHistory()
	}
	shown := p.filtered()
	total := pages(len(shown))
	if p.reveal != "" && !p.loading {
		for i, e := range shown {
			if e.id == p.reveal {
				p.page = i / historyPageSize
				u.openEntry(e)
				p.flash, p.flashUntil = e.id, gtx.Now.Add(flashFor)
				p.list.Position.First = i % historyPageSize
				p.list.Position.Offset = 0
				p.reveal = ""
				break
			}
		}
	}
	if p.page >= total {
		p.page = total - 1
	}
	for i, s := range historySorts {
		if p.sorts[i].Clicked(gtx) {
			if p.sortKey == s.key || p.sortKey == "" && s.key == "timestamp" {
				p.sortAsc = !p.sortAsc
			} else {
				p.sortKey, p.sortAsc = s.key, s.key != "timestamp"
			}
		}
	}
	if p.prev.Clicked(gtx) && p.page > 0 {
		p.page--
		p.list.Position.First = 0
	}
	if p.next.Clicked(gtx) && p.page < total-1 {
		p.page++
		p.list.Position.First = 0
	}
	if p.exportBtn.Clicked(gtx) {
		u.openHistoryExport(scopeAll)
	}
	if p.exportSel.Clicked(gtx) && len(p.selected) > 0 {
		u.openHistoryExport(scopeSelected)
	}
	if p.export != nil {
		u.historyExportUpdate(gtx)
	}
	if p.selectBtn.Clicked(gtx) {
		p.selectMode, p.selected = !p.selectMode, nil
		if p.selectMode {
			p.diffMode, p.diffA, p.diffB = false, nil, nil
		}
	}
	if p.diffBtn.Clicked(gtx) {
		p.diffMode, p.diffA, p.diffB = !p.diffMode, nil, nil
		if p.diffMode {
			p.selectMode, p.selected = false, nil
		}
	}
	if p.compareBtn.Clicked(gtx) && p.diffA != nil && p.diffB != nil {
		a, b := p.diffA, p.diffB
		u.withResults([]*histEntry{a, b}, func() {
			if p.diffA == a && p.diffB == b {
				p.diff = newHistoryDiff(a, b, u.app.ResolveOids, u.tr.Locale())
			}
		})
	}
	if p.selectAll.Clicked(gtx) {
		p.selected = map[string]bool{}
		for _, e := range shown {
			p.selected[e.id] = true
		}
	}
	if p.selectNone.Clicked(gtx) {
		p.selected = nil
	}
	if p.deleteSel.Clicked(gtx) && len(p.selected) > 0 {
		var ids []string
		for id := range p.selected {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		u.forget(ids, message{key: "history.deletedCount", args: []any{"count", len(ids)}},
			func(s historySource) error { return s.DeleteHistoryEntries(ids) })
		p.selected = nil
	}
	if p.clearBtn.Clicked(gtx) {
		p.clearAsked = true
	}
	if p.clearAsked {
		if p.clearDlg.Dismissed(gtx) || p.clearNo.Clicked(gtx) {
			p.clearAsked = false
		}
		if p.clearYes.Clicked(gtx) {
			p.clearAsked = false
			var all []string
			for _, e := range p.entries {
				all = append(all, e.id)
			}
			u.forget(all, message{key: "history.cleared"}, historySource.ClearHistory)
		}
	}
	if p.diff != nil {
		u.diffUpdate(gtx)
	}
	from := p.page * historyPageSize
	for _, e := range shown[from:min(from+historyPageSize, len(shown))] {
		u.entryUpdate(gtx, e)
	}
}

// entryUpdate reads what was done on one entry's row and details.
func (u *ui) entryUpdate(gtx C, e *histEntry) {
	p := &u.history
	if e.head.Clicked(gtx) {
		switch {
		case p.selectMode:
			if p.selected == nil {
				p.selected = map[string]bool{}
			}
			if p.selected[e.id] {
				delete(p.selected, e.id)
			} else {
				p.selected[e.id] = true
			}
		case p.diffMode:
			p.pickForDiff(e)
		case e.open:
			e.open = false
		default:
			u.openEntry(e)
		}
	}
	if e.del.Clicked(gtx) {
		id := e.id
		u.forget([]string{id}, message{key: "history.entryRemoved"}, func(s historySource) error { return s.DeleteHistoryEntry(id) })
		return
	}
	if !e.open {
		return
	}
	if e.copyOID.Clicked(gtx) {
		u.copyAs(gtx, e.oid, u.tr.T("common.oid"))
	}
	if e.copyValue.Clicked(gtx) {
		u.copyAs(gtx, e.value, u.tr.T("common.value"))
	}
	if e.shown == nil {
		return
	}
	for _, c := range e.shown.cards {
		if c.ask.Clicked(gtx) {
			u.askAboutResult(c)
		}
		if c.copyOID.Clicked(gtx) && c.res.Result != nil {
			u.copyAs(gtx, c.res.Result.Oid, u.tr.T("common.oid"))
		}
		if c.copyValue.Clicked(gtx) && c.res.Result != nil {
			u.copyAs(gtx, rawText(c.res.Result.Value), u.tr.T("common.value"))
		}
		if !c.walk {
			continue
		}
		for _, ev := range c.table.Update(gtx) {
			switch {
			case ev.Kind == kit.TableDouble,
				ev.Kind == kit.TableKey && (ev.Name == key.NameReturn || ev.Name == key.NameEnter) && ev.Row >= 0:
				// A varbind kept is asked again from Operations.
				u.useOID(c.walked[ev.Row].oid)
				u.tab.Selected = indexOf(tabOperations)
			case ev.Kind == kit.TableKey && ev.Name == "C":
				u.copyAs(gtx, c.table.Copy(c.model(u)), u.tr.T("results.title"))
			}
		}
	}
}

// forget takes entries out of the history: out of the list at once, and in their place
// again when it is refused, by a server that is away for one. What was done is said once
// it is.
func (u *ui) forget(ids []string, done message, do func(historySource) error) {
	p := &u.history
	was := slices.Clone(p.entries)
	u.forgetEntries(ids)
	gen, src := p.gen, u.app
	go func() {
		if err := do(src); err != nil {
			u.failed(err)
			u.m.post(func() {
				if gen != p.gen {
					return // read again since
				}
				p.entries = slices.DeleteFunc(was, func(e *histEntry) bool {
					return !slices.Contains(ids, e.id) && !slices.Contains(p.entries, e)
				})
			})
		} else {
			u.m.tell(done, kit.StateGood)
		}
		u.loadRecent()
	}()
}

// forgetEntries takes entries out of the list at once, as removeMany does.
func (u *ui) forgetEntries(ids []string) {
	p := &u.history
	gone := map[string]bool{}
	for _, id := range ids {
		gone[id] = true
	}
	kept := p.entries[:0]
	for _, e := range p.entries {
		if !gone[e.id] {
			kept = append(kept, e)
		}
	}
	p.entries = kept
	if p.diffA != nil && gone[p.diffA.id] {
		p.diffA = nil
	}
	if p.diffB != nil && gone[p.diffB.id] {
		p.diffB = nil
	}
	for id := range gone {
		delete(p.selected, id)
	}
}
