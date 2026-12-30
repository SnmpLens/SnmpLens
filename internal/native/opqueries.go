package native

import (
	"encoding/json"
	"image/color"
	"log"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
)

// The saved queries are the webview's (operations/SavedQueries.svelte,
// stores/queriesStore.js): an operation, its OID and what else it was
// sent with, under a name, kept in the webview's document so the two windows
// keep one list.

// queriesKey is the webview's document of saved queries.
const queriesKey = "snmplens_saved_queries"

// maxQueries is queriesStore's MAX_QUERIES: the oldest are let go.
const maxQueries = 100

// savedQuery is one query as queriesStore writes it. Its id is a number
// with a fraction, Date.now() + Math.random(), and is kept as it was read.
type savedQuery struct {
	ID         any            `json:"id"`
	CreatedAt  string         `json:"createdAt,omitempty"`
	LastUsedAt string         `json:"lastUsedAt,omitempty"`
	Name       string         `json:"name"`
	Operation  string         `json:"operation"`
	OID        string         `json:"oid"`
	Params     map[string]any `json:"params"`
}

// queryBar is the bar above the form: the list shown or not, a name being
// typed for the query to save.
type queryBar struct {
	list   []savedQuery
	rows   []queryRow
	open   bool
	naming bool
	name   widget.Editor
	toggle widget.Clickable
	add    widget.Clickable
	save   widget.Clickable
	cancel widget.Clickable
	scroll widget.List
}

// queryRow is a query's buttons in the list.
type queryRow struct {
	load, del widget.Clickable
	tip       kit.Tip
}

// readQueries reads the document; one that does not parse is no query, as
// queriesStore.load answers it.
func readQueries(doc string) []savedQuery {
	if doc == "" {
		return nil
	}
	var qs []savedQuery
	if err := json.Unmarshal([]byte(doc), &qs); err != nil {
		log.Printf("native: reading the saved queries: %v", err)
		return nil
	}
	return qs
}

// isoNow is the time as toISOString writes it.
func isoNow() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

// setQueries keeps list and writes it into the document.
func (u *ui) setQueries(list []savedQuery) {
	q := &u.ops.queries
	q.list = list
	if len(q.rows) < len(list) {
		q.rows = append(q.rows, make([]queryRow, len(list)-len(q.rows))...)
	}
	doc, err := json.Marshal(list)
	if err == nil {
		err = u.app.StateSave(queriesKey, string(doc))
	}
	if err != nil {
		u.failed(err)
	}
}

// saveQuery saves what the operation shown would send, under the name
// typed or, without one, the operation and its OID.
func (u *ui) saveQuery() {
	o := &u.ops
	q := &o.queries
	k := o.tab.Selected
	oid := o.oid[k].Text()
	name := strings.TrimSpace(q.name.Text())
	if name == "" {
		name = opKinds[k] + " " + oid
	}
	params := map[string]any{}
	switch k {
	case opSet:
		params["value"], params["type"] = o.set.value.Text(), o.set.typ
	case opGetBulk:
		maxRep, _ := number(&o.maxRep, maxRepLimit)
		nonRep, _ := number(&o.nonRep, nonRepLimit)
		params["maxRepetitions"], params["nonRepeaters"] = maxRep, nonRep
		if o.toEnd.Value {
			params["toEnd"] = true
		}
	case opWalk:
		if n := valueOf(&o.walkRep); n > 0 {
			params["maxRepetitions"] = n
		}
	}
	now := isoNow()
	saved := savedQuery{
		ID:        float64(time.Now().UnixMilli()) + rand.Float64(),
		CreatedAt: now, LastUsedAt: now,
		Name: name, Operation: opKinds[k], OID: oid, Params: params,
	}
	list := append([]savedQuery{saved}, q.list...)
	if len(list) > maxQueries {
		list = list[:maxQueries]
	}
	q.rows = append([]queryRow{{}}, q.rows...)
	u.setQueries(list)
	q.name.SetText("")
	q.naming = false
	u.m.tell(message{key: "savedQueries.saved", args: []any{"name", name}}, kit.StateGood)
}

// loadQuery puts a query into its operation's fields, as handleLoadQuery
// does, and shows that operation. What it fills is the tree's to change
// again, as a field the person did not type in is.
func (u *ui) loadQuery(i int) {
	o := &u.ops
	q := &o.queries
	saved := q.list[i]
	k := -1
	for j, name := range opKinds {
		if name == saved.Operation {
			k = j
		}
	}
	if k < 0 {
		return
	}
	o.tab.Selected = k
	o.oid[k].SetText(saved.OID)
	o.filled[k] = saved.OID
	param := func(name string) (any, bool) {
		v, ok := saved.Params[name]
		return v, ok && v != nil
	}
	switch k {
	case opSet:
		if v, ok := param("value"); ok && rawText(v) != "" {
			o.set.value.SetText(rawText(v))
		}
		if v, ok := param("type"); ok && rawText(v) != "" {
			o.set.typ = rawText(v)
		}
	case opGetBulk:
		if v, ok := param("maxRepetitions"); ok && jsText(v) != "0" && jsText(v) != "" {
			o.maxRep.SetText(jsText(v))
		}
		if v, ok := param("nonRepeaters"); ok {
			o.nonRep.SetText(jsText(v))
		}
		v, _ := param("toEnd")
		o.toEnd.Value = v == true
	case opWalk:
		o.walkRep.SetText("")
		if v, ok := param("maxRepetitions"); ok {
			o.walkRep.SetText(jsText(v))
		}
	}
	list := append([]savedQuery(nil), q.list...)
	list[i].LastUsedAt = isoNow()
	u.setQueries(list)
	q.open = false
	u.m.tell(message{key: "savedQueries.loaded", args: []any{"name", saved.Name}}, kit.StateValue)
}

// deleteQuery lets a query go.
func (u *ui) deleteQuery(i int) {
	q := &u.ops.queries
	list := append(append([]savedQuery(nil), q.list[:i]...), q.list[i+1:]...)
	q.rows = append(q.rows[:i:i], q.rows[i+1:]...)
	u.setQueries(list)
}

// jsText is a value read back from JSON as String(value) writes it: a
// number without an exponent or a trailing zero.
func jsText(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return rawText(v)
}

// queriesUpdate reads the bar.
func (u *ui) queriesUpdate(gtx C) {
	q := &u.ops.queries
	if q.toggle.Clicked(gtx) {
		q.open = !q.open
	}
	if q.add.Clicked(gtx) {
		q.naming = true
		q.name.SingleLine, q.name.Submit = true, true
		gtx.Execute(key.FocusCmd{Tag: &q.name})
	}
	if q.cancel.Clicked(gtx) {
		q.naming = false
		q.name.SetText("")
	}
	for {
		ev, ok := q.name.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok && q.naming {
			u.saveQuery()
		}
	}
	if q.save.Clicked(gtx) && q.naming {
		u.saveQuery()
	}
	for i := 0; i < len(q.list) && i < len(q.rows); i++ {
		if q.rows[i].load.Clicked(gtx) {
			u.loadQuery(i)
			return
		}
		if q.rows[i].del.Clicked(gtx) {
			u.deleteQuery(i)
			return
		}
	}
}

// queriesView is .saved-queries-bar, with what a GET does by itself, and the list under it when it is
// shown and holds something.
func (u *ui) queriesView(gtx C) D {
	q := &u.ops.queries
	th, tr := u.th, u.tr
	title := tr.T("savedQueries.title")
	if q.open {
		title = tr.T("savedQueries.hide")
	}
	bar := func(gtx C) D {
		parts := []func(C) D{
			th.Button(&q.toggle, kit.Secondary, title+" ("+strconv.Itoa(len(q.list))+")").Smaller().On(q.open).Layout,
		}
		if !q.naming {
			parts = append(parts, th.Button(&q.add, kit.Ghost, tr.T("savedQueries.save")).Smaller().Layout)
		} else {
			parts = append(parts,
				func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(200)
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return th.Field(&q.name, tr.T("savedQueries.namePlaceholder")).Layout(gtx)
				},
				th.Button(&q.save, kit.Primary, tr.T("common.save")).Smaller().Layout,
				th.Button(&q.cancel, kit.Secondary, tr.T("common.cancel")).Smaller().Layout,
			)
		}
		return kit.Flow(gtx, 12, append(parts, u.getChoices()...)...)
	}
	if !q.open || len(q.list) == 0 {
		return bar(gtx)
	}
	return u.rows(gtx, 10, bar, func(gtx C) D {
		return th.Card(gtx, 8, func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(200))
			q.scroll.Axis = layout.Vertical
			return material.List(th.Material(), &q.scroll).Layout(gtx, len(q.list), func(gtx C, i int) D {
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D { return u.queryRowView(gtx, i) })
			})
		})
	})
}

// queryRowView is .saved-query-item: the operation, the name and the OID
// on one button that loads it, then the one that deletes it.
func (u *ui) queryRowView(gtx C, i int) D {
	q := &u.ops.queries
	th, tr := u.th, u.tr
	saved, r := q.list[i], &q.rows[i]
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return u.pressable(gtx, &r.load, th.C.Bg, color.NRGBA{}, func(gtx C) D {
				return layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return u.opBadge(gtx, saved.Operation, th.C.Bg) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Label(13, th.C.Text, saved.Name).Medium().Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, th.Code(unit.Sp(12), th.C.Muted, saved.OID).Layout),
					)
				})
			})
		}),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(func(gtx C) D {
			return th.Tip(&r.tip, tr.T("savedQueries.deleteQuery")).Layout(gtx, th.IconButton(&r.del, "x").Smaller().Layout)
		}),
	)
}
