package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// The models, and the devices that follow them. A model that is changed changes nothing by
// itself: what a device would be watched by is worked out first, from what it was found to
// have when the model was given to it, and written once somebody asks for it.

// ModelFile is a model as its file has it.
type ModelFile struct {
	File   string
	Preset preset.Preset
	Errors []preset.Error
	Cost   PresetCost
	// Sum tells it from what a device was given (storage.Followed), and Read is what a
	// change to it is made from (ChangeModel).
	Sum, Read string
	// Provided says that it came with SnmpLens, and Changed that it was changed since.
	Provided, Changed bool
}

// ModelInfo is a model of the library as a list shows it.
type ModelInfo struct {
	preset.Info
	Provided, Changed bool
}

// Models are those of the library.
func (l *Lifecycle) Models() []ModelInfo {
	list := l.a.ListPresets()
	out := make([]ModelInfo, len(list))
	for i, p := range list {
		out[i].Info = p
		if was, err := l.ProvidedModel(p.File); err == nil {
			out[i].Provided, out[i].Changed = true, preset.Sum(was) != p.Sum
		}
	}
	return out
}

// ReadModel is a model of the library.
func (l *Lifecycle) ReadModel(file string) (ModelFile, error) {
	file = filepath.Base(file)
	raw, there, err := l.a.folderOf(library.Presets).read(file)
	if err != nil {
		return ModelFile{}, err
	}
	if !there {
		return ModelFile{}, engine.ErrGone
	}
	p, errs := preset.Parse(raw)
	out := ModelFile{File: file, Preset: p, Errors: errs, Cost: presetCost(p), Sum: preset.Sum(p), Read: library.Sum(raw)}
	if was, err := l.ProvidedModel(out.File); err == nil {
		out.Provided, out.Changed = true, preset.Sum(was) != out.Sum
	}
	return out, nil
}

// ProvidedModel is one as it came with SnmpLens.
func (l *Lifecycle) ProvidedModel(file string) (preset.Preset, error) {
	raw, err := bundledFile(l.a.presets, presetSubdir+"/"+filepath.Base(file))
	if err != nil {
		return preset.Preset{}, err
	}
	p, errs := preset.Parse(raw)
	if len(errs) > 0 {
		return p, errs[0]
	}
	return p, nil
}

// ChangeModel writes a model that was changed, over the file as it was read (ModelFile.Read):
// what somebody else wrote there meanwhile is not written over. The devices that follow it
// are told nothing.
func (l *Lifecycle) ChangeModel(file, read string, p preset.Preset) (ModelFile, error) {
	p.FormatVersion = max(p.FormatVersion, preset.Needed(p))
	if errs, _, err := checkPreset(p); err != nil {
		return ModelFile{}, err
	} else if len(errs) > 0 {
		return ModelFile{}, errs[0]
	}
	body, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return ModelFile{}, err
	}
	if err := l.a.file(library.Presets, &filed{name: filepath.Base(file), was: read, body: append(body, '\n')}); err != nil {
		return ModelFile{}, err
	}
	return l.ReadModel(file)
}

// followed is what a session keeps of the model it is given, bound being the model as it is
// for the device.
func followed(written, bound preset.Preset) *storage.Followed {
	return &storage.Followed{Sum: preset.Sum(written), Every: written.IntervalSec, Has: preset.Digests(written), Lacks: preset.Lacking(written, bound.Widgets)}
}

// boardOf is a model bound to a device, as a session is given it.
func boardOf(written, bound preset.Preset) engine.Board {
	is, calcs := preset.Materialise(bound)
	return engine.Board{Name: is.Name, IntervalMs: is.IntervalSec * 1000, Widgets: is.Widgets, Calcs: calcs, Model: followed(written, bound)}
}

// ErrNotAsked is of a model that reads something its device was never asked for.
var ErrNotAsked = errors.New("the device has to be asked")

// ModelUpdate is a device as its model would have it watched today.
type ModelUpdate struct {
	Session, Target string
	Board           engine.Board
	// Same says that nothing of what is watched would change.
	Same bool
}

// Asking is how a device's model is brought up to date.
type Asking int

const (
	AskNothing  Asking = iota // ErrNotAsked for one that has to be
	AskIfNeeded               // for what it was never asked
	AskAgain                  // for everything: it has other ports now
)

// DraftUpdate works out what the model of a session would have it read now. Nothing is
// written.
func (l *Lifecycle) DraftUpdate(ctx context.Context, s storage.Session, ask Asking) (ModelUpdate, error) {
	if !s.Follows() || len(s.Targets) != 1 {
		return ModelUpdate{}, errors.New("this session follows no model")
	}
	written, errs, err := l.a.presetToBind(s.Preset.File)
	if err != nil {
		return ModelUpdate{}, err
	}
	if len(errs) > 0 {
		return ModelUpdate{}, errs[0]
	}
	out := ModelUpdate{Session: s.ID, Target: s.Targets[0]}
	was := s.Preset.Model
	var bound preset.Preset
	known := false
	if ask != AskAgain {
		var lacks map[string]string
		if was != nil {
			lacks = was.Lacks
		}
		bound, known = preset.Again(written, s.Preset.Widgets, s.Calcs, lacks)
	}
	if !known {
		if ask == AskNothing {
			return out, ErrNotAsked
		}
		version, conn, err := l.a.targetConnection(out.Target)
		if err != nil {
			return out, err
		}
		if bound, err = l.a.presetOn(ctx, s.Preset.File, out.Target, version, conn); err != nil {
			return out, err
		}
	}
	b := boardOf(written, bound)
	if b.Rev = s.Preset.Rev; was == nil || s.IntervalMs != was.Every*1000 {
		b.IntervalMs = s.IntervalMs // given to this device
	}
	if s.Preset.Arranged() {
		var had []string
		if was != nil {
			had = append([]string{}, was.Has...)
		}
		digests := make([]string, len(bound.Widgets))
		for i, w := range bound.Widgets {
			digests[i] = preset.Digest(w)
		}
		b.Name = s.Name
		b.Widgets = preset.Adopt(s.Preset.Widgets, b.Widgets, digests, had, func(reading string) bool {
			limit := s.Thresholds[reading]
			return limit != nil && limit.Own
		})
		// Its own last: a mean over other rows is under the same key.
		b.Calcs = append(append([]calc.Value{}, s.Calcs...), b.Calcs...)
	}
	d, err := b.Draft()
	if err != nil {
		return out, err
	}
	b.Widgets, b.Calcs = d.Preset.Widgets, d.Calcs
	out.Board = b
	out.Same = b.Name == s.Name && b.IntervalMs == s.IntervalMs && alikeJSON(b.Widgets, s.Preset.Widgets) && alikeJSON(calcsByKey(b.Calcs), calcsByKey(s.Calcs))
	return out, nil
}

func calcsByKey(values []calc.Value) map[string]calc.Value {
	out := make(map[string]calc.Value, len(values))
	for _, v := range values {
		out[v.Key] = v
	}
	return out
}

func alikeJSON(a, b any) bool {
	x, badX := json.Marshal(a)
	y, badY := json.Marshal(b)
	return badX == nil && badY == nil && bytes.Equal(x, y)
}

// FollowModel has a session watched as its update says. Its history is kept, and so are the
// limits that are its device's own.
func (l *Lifecycle) FollowModel(u ModelUpdate) (storage.Session, error) {
	if l.a.host == nil {
		return storage.Session{}, errNoSupervision
	}
	return l.a.keepBoard(u.Session, u.Board)
}
