package native

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/preset"
)

// fakePresetLibrary is the preset library and the map backgrounds, as the
// Presets section asks them, behind its own lock.
type fakePresetLibrary struct {
	libMu    sync.Mutex
	libAsked []string
}

func (f *fakePresetLibrary) noteLib(s string) {
	f.libMu.Lock()
	defer f.libMu.Unlock()
	f.libAsked = append(f.libAsked, s)
}

func (f *fakePresetLibrary) libCalls() []string {
	f.libMu.Lock()
	defer f.libMu.Unlock()
	return slices.Clone(f.libAsked)
}

func (f *fakePresetLibrary) ImportPresetFiles(paths []string) []app.PresetImportResult {
	f.noteLib("import " + strings.Join(paths, ","))
	return []app.PresetImportResult{
		{FileName: "good.json", Success: true},
		{FileName: "odd.json", Success: true, Problems: 2},
		{FileName: "bad.txt", Error: "not a preset"},
	}
}

func (f *fakePresetLibrary) DeletePreset(name string) error { f.noteLib("delete " + name); return nil }

func (f *fakePresetLibrary) ListMapAssets() []app.AssetInfo {
	return []app.AssetInfo{{Name: "rack.png", Bytes: 300 * 1024, Width: 800, Height: 100}, {Name: "broken.png", Error: "not an image"}}
}

func (f *fakePresetLibrary) ImportMapAssets(paths []string) []app.AssetImportResult {
	f.noteLib("background " + strings.Join(paths, ","))
	return []app.AssetImportResult{{FileName: "site.jpg", Success: true}}
}

func (f *fakePresetLibrary) DeleteMapAsset(name string) error {
	f.noteLib("forget " + name)
	return nil
}

// The section has the pictures of the maps, and leads to the models, which are on a page of
// the Monitor.
func TestTheSettingsLeadToTheModels(t *testing.T) {
	s := newShell(t, 1400)
	s.press(",", key.ModShortcut)
	s.u.openSection("presets")
	s.frame()
	f := &s.u.settings.presets
	s.settle("the pictures", func() bool { return len(f.backgrounds) == 2 })
	s.frame()
	s.wants("rack.png", "not an image")
	s.u.files = &fakeDialogs{picked: []string{"/tmp/site.jpg"}}
	s.push(&f.addBg)
	s.settle("one added", func() bool { return slices.Contains(s.app.libCalls(), "background /tmp/site.jpg") })
	s.push(&f.rows["bg:rack.png"].remove)
	s.settle("one deleted", func() bool { return slices.Contains(s.app.libCalls(), "forget rack.png") })
	s.push(&f.models)
	if s.u.settings.open || s.u.watching.library == nil || s.u.tab.Selected != indexOf(tabMonitor) {
		t.Error("the button does not lead to the models")
	}
}

// Files are added with a line for each, one that is wrong says where, and gives nothing to
// anybody.
func TestModelsAreAddedFromFiles(t *testing.T) {
	s := newShell(t, 1400)
	s.app.library = map[string]preset.Preset{"odd.json": {Name: "Odd", IntervalSec: 60}}
	s.app.faulty = map[string][]preset.Error{"odd.json": {{Field: "widgets[1].title", Message: "preset.err.tooNew", Args: map[string]string{"found": "9", "supported": "3"}}}}
	s.u.tab.Selected = indexOf(tabMonitor)
	s.u.openModels("")
	p := s.u.watching.library
	s.settle("the models", func() bool { return p.read })
	fd := &fakeDialogs{picked: []string{"/tmp/a.json", "/tmp/b.txt"}}
	s.u.files = fd
	s.push(&p.add)
	said := s.settle("the import", func() bool { return len(s.said) >= 3 })
	if !slices.Contains(said, "bad.txt: not a preset") || len(fd.asked) != 1 || fd.asked[0].Title != "Add models" {
		t.Errorf("the import said %q, asked %+v", said, fd.asked)
	}
	s.wants("1 problem")
	s.u.openModel("odd.json")
	s.settle("the one that is wrong", func() bool { return p.pane.ready })
	s.frame()
	s.wants("widgets[1].title", s.u.tr.T("preset.err.tooNew", "found", "9", "supported", "3"))
	if s.shows(&p.pane.addValue) || s.shows(&p.pane.apply) {
		t.Error("one that is wrong can be changed or given")
	}
	s.push(&p.pane.remove)
	s.push(&p.removing.yes)
	s.settle("deleted", func() bool { return slices.Contains(s.app.libCalls(), "delete odd.json") })
}
