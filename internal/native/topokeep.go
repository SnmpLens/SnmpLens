package native

import (
	"encoding/json"
	"image"
	"log"
	"maps"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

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

// mapWrite is one write of the documents; err is that of the maps, read once done is
// closed.
type mapWrite struct {
	done chan struct{}
	err  error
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
	p := &u.network.topo
	k := &p.keeping
	if k.again.Clicked(gtx) {
		p.touch(0)
	}
	if !p.adopted || k.writing != nil {
		return
	}
	var arranged, seen json.RawMessage
	if !p.dirtyAt.IsZero() {
		if gtx.Now.Before(p.dirtyAt) {
			gtx.Execute(op.InvalidateCmd{At: p.dirtyAt})
		} else {
			p.dirtyAt = time.Time{}
			// Marshalled here: the maps go on changing.
			arranged, _ = json.Marshal(p.doc)
		}
	}
	var sightings map[string]*mapSeen
	if p.seenDirty {
		p.seenDirty = false
		sightings = maps.Clone(p.seen) // each sighting is replaced, never written to
	}
	if arranged == nil && sightings == nil {
		return
	}
	w := &mapWrite{done: make(chan struct{})}
	k.writing = w
	src := u.app
	go func() {
		if arranged != nil {
			w.err = src.StateSave(mapsKey, string(arranged))
		}
		var err error
		if sightings != nil {
			if seen, err = json.Marshal(sightings); err == nil {
				err = src.StateSave(mapSeenKey, string(seen))
			}
		}
		close(w.done)
		if err != nil {
			u.m.tell(message{text: err.Error()}, kit.StateBad)
		}
		u.m.post(func() { u.mapsKept(w, arranged != nil) })
	}()
}

// mapsKept is a write that is over: one that failed is tried again, and is told of
// once.
func (u *ui) mapsKept(w *mapWrite, arranged bool) {
	p := &u.network.topo
	k := &p.keeping
	if k.writing != w {
		return
	}
	k.writing = nil
	switch {
	case !arranged:
	case w.err != nil:
		if p.dirtyAt.IsZero() {
			p.dirtyAt = time.Now().Add(keepAgain)
		}
		if k.failed == "" {
			u.m.tell(message{text: w.err.Error()}, kit.StateBad)
		}
		k.failed = w.err.Error()
	default:
		if k.failed = ""; p.dirtyAt.IsZero() {
			k.changed = time.Time{}
		}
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
		} else if p.dirtyAt.IsZero() {
			p.keeping.changed = time.Time{}
		}
	}
	if p.dirtyAt.IsZero() {
		return
	}
	raw, err := json.Marshal(p.doc)
	if err == nil {
		err = u.app.StateSave(mapsKey, string(raw))
	}
	if err != nil {
		log.Printf("native: the network maps are not kept: %v", err)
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
