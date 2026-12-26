package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/imagegate"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// The native window's Dashboard asks for what the renderer has no part of, so
// these are Lifecycle's and nothing binds them.

// SetBoard writes a dashboard into the session it is drawn from, which polls
// what it shows from then on. The preset's file is not touched.
func (l *Lifecycle) SetBoard(sessionID string, b engine.Board) (storage.Session, error) {
	if l.a.host == nil {
		return storage.Session{}, errNoSupervision
	}
	return l.a.host.MonitorSetBoard(sessionID, b)
}

var errNoSupervision = errors.New("nothing supervises this dashboard")

// CreateBoard starts polling a dashboard made in the window, on one device
// asked with its own identifiers.
func (l *Lifecycle) CreateBoard(target string, b engine.Board) (storage.Session, error) {
	if l.a.host == nil {
		return storage.Session{}, errNoSupervision
	}
	if target = strings.TrimSpace(target); target == "" {
		return storage.Session{}, errors.New("a dashboard is of a device; none was given")
	}
	d, err := b.Draft()
	if err != nil {
		return storage.Session{}, err
	}
	if d.SnmpVersion, d.Conn, err = l.a.targetConnection(target); err != nil {
		return storage.Session{}, err
	}
	d.Targets = []string{target}
	return l.a.host.MonitorCreatePresetSession(d)
}

// DraftPreset is a preset as it would be bound to a device, with nothing
// polled: what a dashboard is made from.
func (l *Lifecycle) DraftPreset(file, target string) (engine.Board, error) {
	version, conn, err := l.a.targetConnection(target)
	if err != nil {
		return engine.Board{}, err
	}
	p, err := l.a.presetOn(file, target, version, conn)
	if err != nil {
		return engine.Board{}, err
	}
	p, calcs := preset.Materialise(p)
	return engine.Board{Name: p.Name, IntervalMs: p.IntervalSec * 1000, Widgets: p.Widgets, Calcs: calcs}, nil
}

// maxWidgetRows bounds the rows of a table a widget is chosen from. A widget
// has room for fewer, but a person looks for theirs among them.
const maxWidgetRows = 1000

// WidgetRead is what a device answers, now, of what a widget is to show.
type WidgetRead struct {
	// Rows are its table's, as binding it would find them, and More says there
	// are others.
	Rows []preset.Instance
	More bool
	// Values are the readings by OID; one the device has no value for is
	// absent. A formula's are its objects'.
	Values map[string]WidgetValue
}

// WidgetValue is one of them: Number is nil for what is no number, which a
// session cannot read, and Text is what it says then.
type WidgetValue struct {
	Number *float64
	Type   string
	Text   string
}

// ReadWidget asks a device for what a widget would show on it. Nothing is kept.
func (l *Lifecycle) ReadWidget(ctx context.Context, target string, w preset.Widget) (WidgetRead, error) {
	out := WidgetRead{Values: map[string]WidgetValue{}}
	req, err := l.a.snmpRequest(targetIdentity(l.a.loadSettings(), target), []string{target})
	if err != nil {
		return out, err
	}
	put := func(oid string, r *snmp.Result) {
		oid = strings.TrimPrefix(oid, ".")
		got := engine.ToReading(target, oid, r, "", 0)
		if r == nil || got.Error != "" {
			return
		}
		v := WidgetValue{Number: got.Value, Type: r.Type}
		if v.Number == nil {
			v.Text = fmt.Sprint(r.Value)
		}
		out.Values[oid] = v
	}
	var columns, fixed []string
	if w.Discover != nil {
		columns = append(columns, strings.TrimPrefix(w.Discover.Walk, "."))
	}
	for _, oid := range preset.PolledBy(w) {
		oid = strings.TrimPrefix(oid, ".")
		column, isColumn := strings.CutSuffix(oid, "."+preset.InstancePlaceholder)
		switch {
		case isColumn && w.Discover != nil && !slices.Contains(columns, column):
			columns = append(columns, column)
		case !strings.Contains(oid, preset.InstancePlaceholder) && !slices.Contains(fixed, oid):
			fixed = append(fixed, oid)
		}
	}
	if len(columns) > 0 {
		rows, more, err := l.a.snmpClient.TableRows(ctx, req, columns, "", maxWidgetRows)
		if err != nil {
			return out, fmt.Errorf("%s: %w", target, err)
		}
		// A row the naming column does not have is one a binding would not
		// find.
		var named []string
		labels := map[string]string{}
		for _, row := range rows {
			for column, r := range row.Cells {
				put(column+"."+row.Instance, r)
			}
			if r := row.Cells[columns[0]]; r != nil {
				oid := columns[0] + "." + row.Instance
				named, labels[oid] = append(named, oid), rowLabel(r)
			}
		}
		out.Rows, out.More = preset.InstancesFrom(columns[0], named, func(oid string) string { return labels[oid] }), more
	}
	if len(fixed) > 0 {
		for _, m := range l.a.snmpClient.GetMany(ctx, req.Targets, fixed, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3) {
			for _, oid := range fixed {
				put(oid, m.Results[oid])
			}
			if len(m.Results) == 0 && len(m.Errors) > 0 {
				return out, fmt.Errorf("%s: %s", target, m.Errors[fixed[0]])
			}
		}
	}
	return out, ctx.Err()
}

// rowLabel is what a value calls its row.
func rowLabel(r *snmp.Result) string { return fmt.Sprintf("%v", r.Value) }

// FindObjects searches the loaded MIBs for what a widget can show, by name and
// then by description.
func (l *Lifecycle) FindObjects(text string, limit int) []mib.ObjectInfo {
	found, _ := l.a.mibService.SearchObjects(text, limit)
	return found
}

// TableOf is the table an object is a column of.
func (l *Lifecycle) TableOf(oid string) (*mib.TableInfo, error) { return l.a.mibService.Table(oid) }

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
	if errors.Is(err, fs.ErrNotExist) && l.a.teamFiles != nil {
		// Whoever is held to some groups has the pictures of what they see alone, and
		// beginning to see a map changes no file, which is when a copy looks.
		l.a.teamFiles.wake()
	}
	if err != nil {
		return nil, err
	}
	if _, err := imagegate.Inspect(data); err != nil {
		return nil, err
	}
	return data, nil
}
