package app

import (
	"fmt"

	"SnmpLens/pkg/imagegate"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// The native window's Dashboard asks for three things the renderer has no part
// of, so they are Lifecycle's and nothing binds them.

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
