package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
)

// A model is a preset that says which devices it is for: what to watch on a kind of
// device, given to many at once. The devices are asked what they are, the models that are
// for each are found, and what each would have watched is worked out on the device itself
// before anything is polled: how much it is, is counted and not estimated.

// AvailabilityModel is the one proposed for a device that no other knows.
const AvailabilityModel = "availability.json"

// Recognised is what a device says it is, and the models that are for it.
type Recognised struct {
	Target string
	// Vendor is its maker's name, Kind one of preset's (DeviceSwitch, ...), or "".
	Vendor, Kind   string
	Name, Describe string
	// Models are those for it, the one that says the most of it first, and those that go
	// beside it last.
	Models []ModelFor
	Err    error
}

// ModelFor is a model that is for a device.
type ModelFor struct {
	File string
	// Addition says that it goes beside the device's own.
	Addition bool
}

// Own is the model a device is proposed.
func (r Recognised) Own() string {
	if len(r.Models) > 0 && !r.Models[0].Addition {
		return r.Models[0].File
	}
	return AvailabilityModel
}

// recognisedAtOnce is how many devices are asked at a time.
const recognisedAtOnce = 16

// Recognise asks devices what they are, and says it of each as it is known.
func (l *Lifecycle) Recognise(ctx context.Context, targets []string, each func(Recognised)) {
	models := slices.DeleteFunc(l.a.ListPresets(), func(in preset.Info) bool { return in.Problems > 0 })
	var ask []string
	for _, in := range models {
		for _, oid := range in.Match.Answers {
			if oid = strings.TrimPrefix(oid, "."); !slices.Contains(ask, oid) {
				ask = append(ask, oid)
			}
		}
	}
	settings := l.a.loadSettings()
	var wg sync.WaitGroup
	slots := make(chan struct{}, recognisedAtOnce)
	for _, target := range targets {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case slots <- struct{}{}:
		}
		wg.Go(func() {
			defer func() { <-slots }()
			req, err := l.a.snmpRequest(targetIdentity(settings, target), []string{target})
			r := Recognised{Target: target, Err: err}
			if err == nil {
				r = l.a.recognise(ctx, req, models, ask)
			}
			if ctx.Err() == nil {
				each(r)
			}
		})
	}
	wg.Wait()
}

func (a *App) recognise(ctx context.Context, req snmp.SnmpRequest, models []preset.Info, ask []string) Recognised {
	const (
		sysDescr, sysObjectID = "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.2.0"
		sysName, sysServices  = "1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.1.7.0"
		bridgePorts           = "1.3.6.1.2.1.17.1.2.0"
	)
	out := Recognised{Target: req.Targets[0]}
	var said *snmp.MultiResult
	for _, m := range a.snmpClient.GetMany(ctx, req.Targets, []string{sysDescr, sysObjectID, sysName, sysServices, bridgePorts}, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3) {
		said = m
	}
	if said == nil || len(said.Results) == 0 {
		out.Err = errors.New("no answer")
		if said != nil && said.Errors[sysObjectID] != "" {
			out.Err = errors.New(said.Errors[sysObjectID])
		}
		return out
	}
	text := func(oid string) string {
		if r := said.Results[oid]; r != nil && engine.ToReading(out.Target, oid, r, said.Errors[oid], 0).Error == "" {
			return strings.TrimSpace(fmt.Sprint(r.Value))
		}
		return ""
	}
	objectID := text(sysObjectID)
	out.Vendor, out.Name, out.Describe = enterprise.Vendor(objectID), text(sysName), text(sysDescr)
	services, _ := strconv.Atoi(text(sysServices))
	if out.Kind = topology.ServesAs(services); out.Kind == "" {
		// Many switches say nothing of the layers they serve, and all of them bridge.
		if ports, _ := strconv.Atoi(text(bridgePorts)); ports > 0 {
			out.Kind = preset.DeviceSwitch
		}
	}

	// What follows an object, or a column, says whether the device has it.
	after := make([]string, len(ask))
	for i, oid := range ask {
		after[i] = strings.TrimSuffix(oid, ".0")
	}
	has := map[string]bool{}
	if len(ask) > 0 {
		next, err := a.snmpClient.NextOf(ctx, req, after)
		if err != nil {
			out.Err = err
			return out
		}
		for i, r := range next {
			if r != nil {
				oid := strings.TrimPrefix(r.Oid, ".")
				has[ask[i]] = oid == ask[i] || strings.HasPrefix(oid, ask[i]+".")
			}
		}
	}
	device := preset.Device{SysObjectID: objectID, Kind: out.Kind, Answers: func(oid string) bool { return has[oid] }}
	points := map[string]int{}
	for _, in := range models {
		if n, fits := preset.Fit(in.Match, device); fits {
			out.Models, points[in.File] = append(out.Models, ModelFor{in.File, in.Match.Addition}), n
		}
	}
	slices.SortStableFunc(out.Models, func(x, y ModelFor) int {
		if x.Addition != y.Addition {
			if x.Addition {
				return 1
			}
			return -1
		}
		return points[y.File] - points[x.File]
	})
	return out
}

// ModelDraft is what a model watches on one device, with nothing polled yet.
type ModelDraft struct {
	Target, File string
	Board        engine.Board
	// Reads is how many objects a round asks for, and Requests in how many requests.
	Reads, Requests int
}

// DraftModel works out what a model watches on a device, asking the device for its rows.
func (l *Lifecycle) DraftModel(ctx context.Context, file, target string) (ModelDraft, error) {
	version, conn, err := l.a.targetConnection(target)
	if err != nil {
		return ModelDraft{}, err
	}
	written, _, err := l.a.presetToBind(file)
	if err != nil {
		return ModelDraft{}, err
	}
	p, err := l.a.presetOn(ctx, file, target, version, conn)
	if err != nil {
		return ModelDraft{}, err
	}
	cost := presetCost(p)
	out := ModelDraft{Target: target, File: filepath.Base(file), Reads: cost.OIDs, Requests: (cost.OIDs + snmp.MaxVarbindsPerGet - 1) / snmp.MaxVarbindsPerGet}
	out.Board = boardOf(written, p)
	return out, nil
}

// StartModel has a device watched as a draft says. quiet keeps the limits and raises no
// alert of them.
func (l *Lifecycle) StartModel(draft ModelDraft, quiet bool) (storage.Session, error) {
	if l.a.host == nil {
		return storage.Session{}, errNoSupervision
	}
	d, err := draft.Board.Draft()
	if err != nil {
		return storage.Session{}, err
	}
	if d.SnmpVersion, d.Conn, err = l.a.targetConnection(draft.Target); err != nil {
		return storage.Session{}, err
	}
	d.Targets = []string{draft.Target}
	d.Preset.File = draft.File
	if quiet {
		for _, limit := range d.Thresholds {
			limit.AlertEnabled, limit.Own = false, true
		}
	}
	return l.a.startBoard(d)
}
