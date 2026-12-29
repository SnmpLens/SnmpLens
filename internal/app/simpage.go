package app

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/simulator"
)

// The page of a simulated device: what it is set to, at once and without a
// restart, and what it breaks down with. All of it is the model file's to say
// (pkg/simulator, controls.go), and the window's alone: none of it is bound.

// device is a device by its ID. s.mu is held.
func (s *simulatorService) device(id string) (int, error) {
	i := s.index(id)
	if i < 0 {
		return i, fmt.Errorf("there is no simulated device %q", id)
	}
	return i, nil
}

// SimulatedPage is what a simulated device can be adjusted by and where it is,
// running or not. What changed is named by the loaded MIBs where its model
// does not name it.
func (l *Lifecycle) SimulatedPage(id string) (simulator.DevicePage, error) {
	s := l.a.sim
	if s == nil {
		return simulator.DevicePage{}, errNoSimulator
	}
	s.mu.Lock()
	i, err := s.device(id)
	if err != nil {
		s.mu.Unlock()
		return simulator.DevicePage{}, err
	}
	d := s.devices[i]
	s.mu.Unlock()
	p, err := s.fleet.Page(d)
	if err != nil {
		return p, err
	}
	var rows []simulator.PreviewRow
	unnamed := func(c simulator.Change) bool {
		return c.Object == "" && (c.Kind == simulator.ChangeValue || c.Kind == simulator.ChangeGone || c.Kind == simulator.ChangeBack)
	}
	for _, c := range p.Changes {
		if unnamed(c) {
			rows = append(rows, simulator.PreviewRow{OID: c.OID})
		}
	}
	names := l.a.previewNames(rows)
	for k := range p.Changes {
		if c := &p.Changes[k]; unnamed(*c) {
			c.Object = names[c.OID].String()
		}
	}
	return p, nil
}

// SetSimulatedControl sets one control of a simulated device, at once when it
// runs. keep writes it with the device, for its next start: a slider being
// drawn along is not written at each step.
func (l *Lifecycle) SetSimulatedControl(id, key string, v float64, keep bool) error {
	return l.a.adjust(id, keep, func(d simulator.Device) (simulator.Device, error) {
		err := l.a.sim.fleet.SetControl(id, key, v)
		if errors.Is(err, simulator.ErrNotRunning) {
			return d.SetOf(key, v)
		}
		return d, err
	})
}

// ReleaseSimulatedControl gives a control a person holds back to what it follows, or to
// the autopilot.
func (l *Lifecycle) ReleaseSimulatedControl(id, key string) error {
	return l.a.adjust(id, true, func(d simulator.Device) (simulator.Device, error) {
		err := l.a.sim.fleet.Release(id, key)
		if errors.Is(err, simulator.ErrNotRunning) {
			return d.Released(key)
		}
		return d, err
	})
}

// PilotSimulated has a simulated device live by itself as p says, at once when it runs,
// and keeps it with the device.
func (l *Lifecycle) PilotSimulated(id string, p simulator.Pilot) error {
	return l.a.adjust(id, true, func(d simulator.Device) (simulator.Device, error) {
		err := l.a.sim.fleet.SetPilot(id, p)
		if errors.Is(err, simulator.ErrNotRunning) {
			return d.Piloted(p)
		}
		d.Pilot = p
		return d, err
	})
}

// RestoreSimulated puts a simulated device back as its model starts it: what a
// person set, and every breakdown under way.
func (l *Lifecycle) RestoreSimulated(id string) error {
	return l.a.adjust(id, true, func(d simulator.Device) (simulator.Device, error) {
		d.Controls = nil
		if err := l.a.sim.fleet.Restore(id); !errors.Is(err, simulator.ErrNotRunning) {
			return d, err
		}
		return d, nil
	})
}

// adjust changes what a device is set to, and writes it when asked: what the
// running device says it was set to, or what change gives for one that is not.
func (a *App) adjust(id string, keep bool, change func(simulator.Device) (simulator.Device, error)) error {
	s := a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.device(id)
	if err != nil {
		return err
	}
	d, err := change(s.devices[i])
	if err != nil {
		return err
	}
	if !keep {
		return nil
	}
	if set, err := s.fleet.Settings(id); err == nil {
		d.Controls = set
	}
	if maps.Equal(d.Controls, s.devices[i].Controls) && reflect.DeepEqual(d.Pilot, s.devices[i].Pilot) {
		return nil
	}
	next := slices.Clone(s.devices)
	next[i].Controls, next[i].Pilot = d.Controls, d.Pilot
	if err := s.write(next); err != nil {
		return fmt.Errorf("saving the simulated devices: %w", err)
	}
	s.devices = next
	if d.PortsFollow() {
		s.linksChanged()
	}
	a.emitSimulatorChanged()
	return nil
}

// BreakSimulated starts a breakdown of a running simulated device, about one row
// of what it is about, 0 for one that is about the whole of it; MendSimulated
// ends it.
func (l *Lifecycle) BreakSimulated(id, breakdown string, row int) error {
	return l.a.onFleet(func(f *simulator.Fleet) error { return f.BreakDown(id, breakdown, row) })
}

// MendSimulated ends a breakdown under way.
func (l *Lifecycle) MendSimulated(id, breakdown string, row int) error {
	return l.a.onFleet(func(f *simulator.Fleet) error { return f.Mend(id, breakdown, row) })
}

// TrySimulated has a running device break down as d says, which is kept nowhere.
func (l *Lifecycle) TrySimulated(id string, d simulator.BreakdownDraft, row int) error {
	return l.a.onFleet(func(f *simulator.Fleet) error { return f.Try(id, d, row) })
}

func (a *App) onFleet(do func(*simulator.Fleet) error) error {
	if a.sim == nil {
		return errNoSimulator
	}
	if err := do(a.sim.fleet); err != nil {
		return err
	}
	a.emitSimulatorChanged()
	return nil
}

// KeepSimulatedBreakdown writes a breakdown into the model of a device. One that
// comes with SnmpLens is never changed: the breakdown goes into the person's
// own copy of it, called name, which the device is then made from. It goes on
// running.
func (l *Lifecycle) KeepSimulatedBreakdown(id string, d simulator.BreakdownDraft, name string) error {
	a, s := l.a, l.a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.device(id)
	if err != nil {
		return err
	}
	slug, raw, err := s.ownModel(s.devices[i].Model, name)
	if err != nil {
		return err
	}
	with, err := simulator.AddBreakdown(raw, d)
	if err != nil {
		return err
	}
	if err := a.rewriteModelLocked(s, slug, with); err != nil {
		return err
	}
	if m := simulator.CustomModelPrefix + slug; s.devices[i].Model != m {
		next := slices.Clone(s.devices)
		next[i].Model = m
		if err := s.write(next); err != nil {
			return fmt.Errorf("saving the simulated devices: %w", err)
		}
		s.devices = next
		a.followModelLocked(s, i)
	}
	a.emitSimulatorModelsChanged()
	a.emitSimulatorChanged()
	return nil
}

// DropSimulatedBreakdown takes a breakdown out of a model a person has: one of
// those that come with SnmpLens keeps its own.
func (l *Lifecycle) DropSimulatedBreakdown(id, breakdown string) error {
	a, s := l.a, l.a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.device(id)
	if err != nil {
		return err
	}
	slug, ok := simulator.CustomModelSlug(s.devices[i].Model)
	if !ok {
		return fmt.Errorf("%q comes with SnmpLens, and is not changed", s.devices[i].Model)
	}
	raw, _, err := s.modelFile(slug)
	if err != nil {
		return err
	}
	without, err := simulator.RemoveBreakdown(raw, breakdown)
	if err != nil {
		return err
	}
	if err := a.rewriteModelLocked(s, slug, without); err != nil {
		return err
	}
	a.emitSimulatorModelsChanged()
	a.emitSimulatorChanged()
	return nil
}

// ownModel is the model file a breakdown of a device of a model goes into, and
// the id it is kept under: the model's own when a person has it, else their copy
// of it, which may be there already. s.mu is held.
func (s *simulatorService) ownModel(id, name string) (string, []byte, error) {
	if slug, ok := simulator.CustomModelSlug(id); ok {
		raw, _, err := s.modelFile(slug)
		return slug, raw, err
	}
	shipped, ok := simulator.ShippedModel(id)
	if !ok {
		return "", nil, fmt.Errorf("the model %q is no file, and takes no breakdown", id)
	}
	slug := id
	for n := 2; s.keptFormOf(slug) != ""; n++ {
		// A copy somebody changed otherwise is another device, which this one
		// does not become because a breakdown is added to it.
		if raw, _, err := s.modelFile(slug); err == nil && simulator.SameDevice(raw, shipped) {
			return slug, raw, nil
		}
		slug = fmt.Sprintf("%s-%d", id, n)
	}
	if s.countModelFiles() >= maxCustomModels {
		return "", nil, fmt.Errorf("SnmpLens keeps at most %d custom models", maxCustomModels)
	}
	raw, err := simulator.OwnCopy(shipped, slug, name)
	return slug, raw, err
}

// modelFile is the file a kept model is described in, and the other files of
// its package when it is one.
func (s *simulatorService) modelFile(slug string) ([]byte, []simulator.PackageFile, error) {
	if s.keptFormOf(slug) != keptPackage {
		raw, err := readAtMost(filepath.Join(s.modelDir, slug+keptFile), simulator.MaxCustomModelBytes)
		return bytes.TrimPrefix(raw, utf8BOM), nil, err
	}
	files, err := keptPackageFiles(filepath.Join(s.modelDir, slug+keptPackage))
	if err != nil {
		return nil, nil, err
	}
	i := modelOf(files)
	if i < 0 {
		return nil, nil, fmt.Errorf("the package has no %s", simulator.PackageModelFile)
	}
	return bytes.TrimPrefix(files[i].Data, utf8BOM), files, nil
}

// rewriteModelLocked keeps a model whose file is now raw, in the form it was
// kept in, and has its running devices follow. s.mu is held.
func (a *App) rewriteModelLocked(s *simulatorService, slug string, raw []byte) error {
	form, data := keptFile, raw
	if s.keptFormOf(slug) == keptPackage {
		_, files, err := s.modelFile(slug)
		if err != nil {
			return err
		}
		files[modelOf(files)].Data = raw
		if _, _, err := simulator.ParseCustomPackage(files); err != nil {
			return err
		}
		form = keptPackage
		if data, err = repack(files); err != nil {
			return err
		}
	} else if _, err := simulator.ParseCustomModel(raw); err != nil {
		return err
	}
	if err := os.MkdirAll(s.modelDir, 0o755); err != nil {
		return fmt.Errorf("could not create the model directory: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(s.modelDir, slug+form), data); err != nil {
		return fmt.Errorf("could not keep the model: %w", err)
	}
	s.loadModels()
	for i, d := range s.devices {
		if d.Model == simulator.CustomModelPrefix+slug {
			a.followModelLocked(s, i)
		}
	}
	return nil
}

// modelOf is which file of a package describes the model, -1 for none.
func modelOf(files []simulator.PackageFile) int {
	return slices.IndexFunc(files, func(f simulator.PackageFile) bool {
		return strings.EqualFold(f.Name, simulator.PackageModelFile)
	})
}

// followModelLocked has a running device take its model as it now is: its
// breakdowns at once, anything else by a restart.
func (a *App) followModelLocked(s *simulatorService, i int) {
	d := s.devices[i]
	if s.fleet.Adopt(d.ID, d.Model) || !s.fleet.Stop(d.ID) {
		return
	}
	if err := a.startSimulatedLocked(s, i); err != nil {
		logs.Warnf("simulator: %s did not start again: %v", d.Name, err)
	}
}
