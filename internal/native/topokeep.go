package native

import (
	"cmp"
	"encoding/json"
	"image"
	"log"
	"maps"
	"reflect"
	"slices"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The maps are written as they are changed, and the line under the map says that
// they are: an arrangement is an hour's work, and one that was not kept is only
// found out at the next start.

const (
	// keepAgain is how long after a write that failed it is tried again, and
	// keepSlow how long one takes before it is said.
	keepAgain = 10 * time.Second
	keepSlow  = time.Second
)

// mapKeeping is what became of the last changes.
type mapKeeping struct {
	// writing is the write under way, nil when none is.
	writing *mapWrite
	// changed is when the first change that is not written was made, and failed why
	// it could not be.
	changed time.Time
	failed  string
	again   widget.Clickable
	tip     kit.Tip
}

// mapDocs are the documents of the maps as they are written: the maps, the plans, and what
// is said of the cables, each of its own because an earlier version writes one again from
// what it knows of it.
type mapDocs [3]string

const (
	docMaps = iota
	docPlans
	docCables
)

var mapDocKeys = [len(mapDocs{})]string{mapsKey, plansKey, app.CablesKey}

// mapWrite is one write of the documents: docs is what each is to be, "" for one that did
// not change, and err why one of them was not written, read once done is closed.
type mapWrite struct {
	done chan struct{}
	// arranged says that it is of the documents, and not of the sightings alone.
	arranged bool
	docs     mapDocs
	kept     [len(mapDocs{})]bool
	err      error
}

// newWrite is a write of what is arranged now. A document is in it when it changed: the
// plans are not whoever only looks at them's to write.
func (p *mapsState) newWrite() *mapWrite {
	w := &mapWrite{done: make(chan struct{}), arranged: true}
	w.docs, w.err = p.doc.texts()
	for i := range w.docs {
		if w.docs[i] == p.docsWas[i] {
			w.docs[i] = ""
		} else {
			w.docs[i] = cmp.Or(w.docs[i], "{}")
		}
	}
	return w
}

// save writes what a write holds, in the place of what was read or written last.
func (w *mapWrite) save(src mapDocuments, was mapDocs) {
	if w.err != nil {
		return
	}
	for i, text := range w.docs {
		if text == "" {
			continue
		}
		err := src.SaveDocument(mapDocKeys[i], was[i], text)
		if w.kept[i] = err == nil; w.err == nil {
			w.err = err
		}
	}
}

type mapDocuments interface {
	SaveDocument(key, was, is string) error
}

// kept takes what a write that is over has written.
func (p *mapsState) kept(w *mapWrite) {
	for i, text := range w.docs {
		if !w.kept[i] {
			continue
		}
		if p.docs[i], p.docsWas[i] = text, text; text == "{}" {
			p.docsWas[i] = ""
		}
	}
}

// touch has the maps written, once wait has passed without another change.
func (p *mapsState) touch(wait time.Duration) {
	now := time.Now()
	if p.dirtyAt = now.Add(wait); p.keeping.changed.IsZero() {
		p.keeping.changed = now
	}
}

// keepMaps writes the documents that changed, one write after the other.
func (u *ui) keepMaps(gtx C) {
	u.followMaps()
	p := &u.network.topo
	k := &p.keeping
	if k.again.Clicked(gtx) {
		p.touch(0)
	}
	if !p.adopted || k.writing != nil {
		return
	}
	var w *mapWrite
	if !p.dirtyAt.IsZero() {
		if gtx.Now.Before(p.dirtyAt) {
			gtx.Execute(op.InvalidateCmd{At: p.dirtyAt})
		} else {
			p.dirtyAt = time.Time{}
			w = p.newWrite() // marshalled here: the maps go on changing
		}
	}
	var sightings map[string]*mapSeen
	if p.seenDirty {
		if p.seenDirty = false; !u.team.now.Joined { // a server knows them
			sightings = maps.Clone(p.seen) // each sighting is replaced, never written to
		}
	}
	if w == nil && sightings == nil {
		return
	}
	if w == nil {
		w = &mapWrite{done: make(chan struct{})}
	}
	k.writing = w
	src, was := u.app, p.docs
	go func() {
		w.save(src, was)
		var err error
		if sightings != nil {
			var seen []byte
			if seen, err = json.Marshal(sightings); err == nil {
				err = src.StateSave(mapSeenKey, string(seen))
			}
		}
		close(w.done)
		if err != nil {
			u.failed(err)
		}
		u.m.post(func() { u.mapsKept(w) })
	}()
}

// mapsKept is a write that is over: one that failed is tried again, and is told of
// once.
func (u *ui) mapsKept(w *mapWrite) {
	p := &u.network.topo
	k := &p.keeping
	if k.writing != w {
		return
	}
	k.writing = nil
	p.kept(w)
	switch {
	case !w.arranged:
	case w.err != nil:
		if p.dirtyAt.IsZero() {
			p.dirtyAt = time.Now().Add(keepAgain)
		}
		if k.failed == "" {
			u.failed(w.err)
		}
		k.failed = u.reason(w.err)
	default:
		if k.failed = ""; p.dirtyAt.IsZero() {
			k.changed = time.Time{}
		}
	}
}

// followMaps takes what others of the team changed of the maps, once nothing is held
// here and what was changed here is written: it is written against what was read.
func (u *ui) followMaps() {
	p := &u.network.topo
	busy := func() bool {
		return !p.adopted || p.keeping.writing != nil || !p.dirtyAt.IsZero() || p.drag != nil || p.sway != nil
	}
	if !p.others || p.following || busy() {
		return
	}
	p.others, p.following = false, true
	src, was := u.app, p.docs
	go func() {
		var docs mapDocs
		var err error
		for i, key := range mapDocKeys {
			if err == nil {
				docs[i], err = src.Document(key)
			}
		}
		if err != nil {
			u.failed(err)
		}
		doc := readAllMaps(docs)
		// What is written here is told of as what others write is.
		same := err != nil || docs == was || reflect.DeepEqual(doc, readAllMaps(was))
		u.m.post(func() {
			p.following = false
			switch {
			case same:
			case busy() || p.docs != was:
				p.others = true
			default:
				p.adoptOthers(doc, docs)
			}
		})
	}()
}

// adoptOthers has the maps be as somebody else left them, and the page stay where it is.
// What others arrange is written by them, so nothing is here.
func (p *topoPage) adoptOthers(doc netMaps, docs mapDocs) {
	p.readFrom(doc, docs)
	shown, was := p.shown(), *p.shown()
	for i, m := range doc.Maps {
		o := p.mapByID(m.ID)
		if o == nil {
			continue
		}
		if o.Some != m.Some || !slices.Equal(o.Devices, m.Devices) || o.Depth != m.Depth {
			p.readAgain(m)
		}
		if !reflect.DeepEqual(o.Plan, m.Plan) || o.Plan != nil && !maps.Equal(o.Spots, m.Spots) {
			p.plan.forget(m.ID) // a step back would undo what they drew
		}
		*o = *m // the page holds some of them
		doc.Maps[i] = o
	}
	listed := !slices.EqualFunc(p.doc.Maps, doc.Maps, func(a, b *netMap) bool { return a == b })
	p.doc = doc
	if p.mapByID(shown.ID) == nil {
		p.showMap(p.shown())
		p.dirtyAt, p.keeping.changed = time.Time{}, time.Time{} // which one is shown is kept with the next change
		return
	}
	p.every.Selected = max(0, slices.Index(mapPeriods, time.Duration(doc.Every)*time.Second))
	is := *shown
	p.before = nil
	for _, m := range []*netMap{&was, &is} {
		m.W, m.H, m.Spots, m.Others, m.From, m.Followed = 0, 0, nil, nil, nil, nil
	}
	if listed || !reflect.DeepEqual(was, is) {
		p.loadSetup()
	}
	p.stale, p.fresh = true, true
	if p.planned() {
		p.chooseLeft()
	}
}

// keepMapsNow writes what is not written yet, before the window is gone: what was
// still moving, or a name typed the moment before.
func (u *ui) keepMapsNow() {
	p := &u.network.topo
	if !p.adopted {
		return
	}
	for range 2 { // a device, then its network
		p.rest()
	}
	if w := p.keeping.writing; w != nil {
		<-w.done // or the older one would be written over this one
		if p.keeping.writing = nil; w.err != nil {
			p.touch(0)
		} else {
			if p.dirtyAt.IsZero() {
				p.keeping.changed = time.Time{}
			}
		}
		p.kept(w)
	}
	if p.dirtyAt.IsZero() {
		return
	}
	w := p.newWrite()
	w.save(u.app, p.docs)
	p.kept(w)
	if w.err != nil {
		log.Printf("native: the network maps are not kept: %v", w.err)
		return
	}
	p.dirtyAt, p.keeping.changed, p.keeping.failed = time.Time{}, time.Time{}, ""
}

// keptMark says whether what was arranged is written. It is as wide whichever of the
// two usual words it says, so that nothing beside it moves.
func (u *ui) keptMark(gtx C) D {
	p := &u.network.topo
	k := &p.keeping
	th, tr := u.th, u.tr
	c := th.C
	if !p.adopted {
		return D{}
	}
	if !u.may(accounts.Operator) {
		return th.Tip(&k.tip, tr.T("native.map.keep.yoursHint")).Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "eye", 14, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(13, c.Muted, tr.T("native.map.keep.yours")).Layout))
		})
	}
	if k.failed != "" {
		return th.Tip(&k.tip, tr.T("native.map.keep.failedHint", "why", k.failed)).Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, c.Bad) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Label(13, c.Bad, tr.T("native.map.keep.failed")).Medium().Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&k.again, kit.Tertiary, tr.T("native.map.keep.again")).Smaller().Layout))
		})
	}
	glyph, word := "check", tr.T("native.map.keep.saved")
	if !k.changed.IsZero() {
		if due := k.changed.Add(keepSlow); gtx.Now.Before(due) {
			gtx.Execute(op.InvalidateCmd{At: due})
		} else {
			glyph, word = "loader-circle", tr.T("native.map.keep.saving")
		}
	}
	return th.Tip(&k.tip, tr.T("native.map.keep.hint")).Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 14, c.Muted) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				wide := 0
				for _, s := range []string{tr.T("native.map.keep.saved"), tr.T("native.map.keep.saving")} {
					m := op.Record(gtx.Ops)
					at := gtx
					at.Constraints.Min = image.Point{}
					wide = max(wide, th.Label(13, c.Muted, s).Layout(at).Size.X)
					m.Stop()
				}
				d := th.Label(13, c.Muted, word).Layout(gtx)
				d.Size.X = max(d.Size.X, wide)
				return d
			}))
	})
}
