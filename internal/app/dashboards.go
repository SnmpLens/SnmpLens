package app

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/imagegate"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// The native window's Dashboard asks for what the renderer has no part of, so
// these are Lifecycle's and nothing binds them.

// SetWidgets writes how a dashboard is drawn into the session it is drawn
// from: what is polled does not move, and the preset's file is not touched.
func (l *Lifecycle) SetWidgets(sessionID string, widgets []preset.Widget) (storage.Session, error) {
	if l.a.host == nil {
		return storage.Session{}, fmt.Errorf("nothing supervises this dashboard")
	}
	return l.a.host.MonitorSetWidgets(sessionID, widgets)
}

// LoadSeries is some of a session's series over a time, in steps of stepSec.
func (l *Lifecycle) LoadSeries(sessionID string, oids []string, from, to string, stepSec int) ([]storage.Bucket, error) {
	if l.a.host == nil {
		return nil, nil
	}
	return l.a.host.MonitorLoadSeries(sessionID, oids, from, to, stepSec)
}

// LoadStates counts what some of a session's series were over a time, in steps
// of stepSec, or without states only whether the device answered.
func (l *Lifecycle) LoadStates(sessionID string, oids []string, from, to string, stepSec int, states bool) ([]storage.StateBucket, error) {
	if l.a.host == nil {
		return nil, nil
	}
	return l.a.host.MonitorLoadStates(sessionID, oids, from, to, stepSec, states)
}

// DeviceEvents is the newest page of the journal about some targets: what
// happened to them, and the traps from their addresses, since a trap names its
// sender by address alone and a target may be written as a name. Two targets
// at one address share its traps: nothing in a trap tells them apart.
func (l *Lifecycle) DeviceEvents(targets []string, f events.Filter) (events.Page, error) {
	// An empty list of sources would be no condition at all.
	if len(targets) == 0 {
		return events.Page{Items: []events.Event{}}, nil
	}
	// Together: a name that does not resolve is waited for.
	addresses := make([][]string, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() { addresses[i] = l.a.names.of(context.Background(), t) })
	}
	wg.Wait()
	f.Sources = slices.Clone(targets)
	f.TrapSources = slices.Compact(slices.Sorted(slices.Values(slices.Concat(addresses...))))
	return l.a.EventsQuery(f)
}

// MapPicture is the bytes of a map's background, by the name a preset gives:
// a file of the backgrounds folder and of nowhere else, and one the gate still
// reads as a picture, since it can be put there by hand.
func (l *Lifecycle) MapPicture(name string) ([]byte, error) {
	path, err := l.a.resolveAssetPath(name)
	if err != nil {
		return nil, err
	}
	data, err := readBounded(path)
	if err != nil {
		return nil, err
	}
	if _, err := imagegate.Inspect(data); err != nil {
		return nil, err
	}
	return data, nil
}
