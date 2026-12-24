package native

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"sync"

	"SnmpLens/pkg/events"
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
	// bound are the sessions SetWidgets gives back changed.
	bound []storage.Session
}

func (f *fakeDash) SetWidgets(id string, widgets []preset.Widget) (storage.Session, error) {
	f.dashMu.Lock()
	defer f.dashMu.Unlock()
	if id == f.refuses {
		return storage.Session{}, errors.New("the database is locked")
	}
	if f.set == nil {
		f.set = map[string][]preset.Widget{}
	}
	f.set[id] = widgets
	i := slices.IndexFunc(f.bound, func(s storage.Session) bool { return s.ID == id })
	if i < 0 {
		return storage.Session{}, errors.New("no such session")
	}
	s := f.bound[i]
	p := *s.Preset
	p.Widgets = widgets
	s.Preset = &p
	return s, nil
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
