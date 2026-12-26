package native

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strconv"
	"strings"
	"sync"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// fakeDash is what the Dashboard asks: it keeps what was set and every reading
// of the database, and answers those with steps.
type fakeDash struct {
	dashMu  sync.Mutex
	set     map[string][]preset.Widget
	refuses string // the session that does not take its widgets
	reads   []string
	steps   func(oid, from, to string, stepSec int) []storage.Bucket
	states  func(oid, from, to string, stepSec int) []storage.StateBucket
	journal []events.Event
	readErr error
	picture string
	boards  map[string]engine.Board // as they were set
	created []engine.Board
	of      []string // the devices they were created on
	from    engine.Board
	// rowsOf is how many rows every table has, and down the devices that do not
	// answer.
	rowsOf int
	down   map[string]bool
	asks   []preset.Widget
	// bound are the sessions SetBoard gives back changed.
	bound []storage.Session
}

func (f *fakeDash) SetBoard(id string, b engine.Board) (storage.Session, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	if id == f.refuses {
		return storage.Session{}, errors.New("the database is locked")
	}
	if f.set == nil {
		f.set, f.boards = map[string][]preset.Widget{}, map[string]engine.Board{}
	}
	i := slices.IndexFunc(f.bound, func(s storage.Session) bool { return s.ID == id })
	if i < 0 {
		f.set[id], f.boards[id] = b.Widgets, b
		return storage.Session{}, engine.ErrGone
	}
	s := f.bound[i]
	p := *s.Preset
	if b.Rev != p.Rev {
		return storage.Session{}, engine.ErrOvertaken
	}
	f.set[id], f.boards[id] = b.Widgets, b
	p.Name, p.Widgets, p.Board, p.Rev, p.By = b.Name, b.Widgets, b.Shared, b.Rev+1, ""
	s.Preset, s.Name, s.IntervalMs, s.Calcs = &p, b.Name, b.IntervalMs, b.Calcs
	f.bound[i] = s
	return s, nil
}

func (f *fakeDash) CreateBoard(target string, b engine.Board) (storage.Session, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	if f.down[target] {
		return storage.Session{}, errors.New("the database is locked")
	}
	f.created, f.of = append(f.created, b), append(f.of, target)
	id := "made"
	if n := len(f.created); n > 1 {
		id += strconv.Itoa(n)
	}
	made := storage.Session{ID: id, Name: b.Name, Targets: []string{target}, IntervalMs: b.IntervalMs, Calcs: b.Calcs,
		Preset: &storage.SessionPreset{Name: b.Name, Widgets: b.Widgets, Board: b.Shared}}
	f.bound = append(f.bound, made)
	return made, nil
}

func (f *fakeDash) DraftPreset(file, target string) (engine.Board, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	if f.down[target] {
		return engine.Board{}, errors.New("request timeout")
	}
	return f.from, nil
}

// ReadWidget answers the number of the row for each row of a table, and 7 for
// what has none. ifAlias is a text.
func (f *fakeDash) ReadWidget(_ context.Context, target string, w preset.Widget) (app.WidgetRead, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	f.asks = append(f.asks, w)
	out := app.WidgetRead{Values: map[string]app.WidgetValue{}}
	if f.down[target] {
		return out, errors.New(target + ": request timeout")
	}
	for _, oid := range preset.PolledBy(w) {
		column, isColumn := strings.CutSuffix(oid, ".{#}")
		if !isColumn {
			if !strings.Contains(oid, "99.99") {
				out.Values[oid] = app.WidgetValue{Number: ptr(7), Type: "Gauge32"}
			}
			continue
		}
		for n := 1; n <= f.rowsOf; n++ {
			v := app.WidgetValue{Number: ptr(float64(n)), Type: "Integer"}
			if column == "1.3.6.1.2.1.31.1.1.1.18" {
				v = app.WidgetValue{Type: "OctetString", Text: "to the core"}
			}
			out.Values[column+"."+strconv.Itoa(n)] = v
		}
	}
	if w.Discover != nil {
		for n := 1; n <= f.rowsOf; n++ {
			out.Rows = append(out.Rows, preset.Instance{Suffix: strconv.Itoa(n), Label: "Gi0/" + strconv.Itoa(n)})
		}
	}
	return out, nil
}

func (f *fakeDash) FindObjects(text string, limit int) []mib.ObjectInfo {
	var out []mib.ObjectInfo
	for _, o := range fakeObjects {
		if strings.Contains(strings.ToLower(o.Name+" "+o.Description), strings.ToLower(text)) {
			out = append(out, o)
		}
	}
	return out[:min(limit, len(out))]
}

// TableOf knows the ports' two tables, indexed alike, and the disks'.
func (f *fakeDash) TableOf(oid string) (*mib.TableInfo, error) {
	index := map[string]string{"1.3.6.1.2.1.2.2": "ifIndex", "1.3.6.1.2.1.31.1.1": "ifIndex", "1.3.6.1.2.1.25.2.3": "hrStorageIndex"}
	for table, by := range index {
		if oid != table && !strings.HasPrefix(oid, table+".") {
			continue
		}
		t := &mib.TableInfo{Oid: table, Name: by + "Table", Index: []mib.IndexPart{{Name: by}}}
		for _, o := range fakeObjects {
			if strings.HasPrefix(o.Oid, table+".") && o.Kind == "Column" {
				t.Columns = append(t.Columns, mib.TableColumn{Name: o.Name, Oid: o.Oid, WireType: o.WireType, Access: o.Access})
			}
		}
		return t, nil
	}
	return nil, errors.New("not in a table")
}

func (f *fakeDash) board(id string) engine.Board {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	return f.boards[id]
}

func (f *fakeDash) written(id string) []preset.Widget {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	return f.set[id]
}

func (f *fakeDash) LoadSeries(id string, oids []string, from, to string, stepSec int) ([]storage.Bucket, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	f.reads = append(f.reads, fmt.Sprintf("%s %v %ds", id, oids, stepSec))
	if f.readErr != nil {
		return nil, f.readErr
	}
	var out []storage.Bucket
	if f.steps != nil {
		for _, oid := range oids {
			out = append(out, f.steps(oid, from, to, stepSec)...)
		}
	}
	return out, nil
}

func (f *fakeDash) LoadStates(id string, oids []string, from, to string, stepSec int, states bool) ([]storage.StateBucket, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	f.reads = append(f.reads, fmt.Sprintf("%s %v %ds states %v", id, oids, stepSec, states))
	if f.readErr != nil {
		return nil, f.readErr
	}
	var out []storage.StateBucket
	if f.states != nil {
		for _, oid := range oids {
			out = append(out, f.states(oid, from, to, stepSec)...)
		}
	}
	return out, nil
}

func (f *fakeDash) DeviceEvents(targets []string, filter events.Filter) (events.Page, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	f.reads = append(f.reads, fmt.Sprintf("events of %v %v at most %d", targets, filter.Categories, filter.Limit))
	return events.Page{Items: f.journal}, f.readErr
}

func (f *fakeDash) readings() []string {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	return slices.Clone(f.reads)
}

func (f *fakeDash) MapPicture(name string) ([]byte, error) {
	if name != f.picture {
		return nil, errors.New("no such file")
	}
	img := image.NewNRGBA(image.Rect(0, 0, 80, 40))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	img.Set(0, 0, color.NRGBA{A: 255})
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}
