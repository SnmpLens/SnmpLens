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

func (f *fakePresetLibrary) ReadPreset(name string) (app.PresetDetail, error) {
	f.noteLib("read " + name)
	return app.PresetDetail{File: name,
		Preset: preset.Preset{Name: "Switch", Description: "Ports and uplinks", IntervalSec: 60, Widgets: []preset.Widget{
			{Kind: "grid", Title: "Ports", OIDs: []string{"1.3.6.1.2.1.2.2.1.8.1", "1.3.6.1.2.1.2.2.1.8.2"}},
			{Kind: "chart", OIDs: []string{"1.3.6.1.2.1.1.3.0"}},
		}},
		Errors: []preset.Error{{Field: "widgets[1].title", Message: "preset.err.tooNew", Args: map[string]string{"found": "3", "supported": "1"}}},
		Cost: app.PresetCost{Cost: preset.Cost{OIDs: 3, IntervalSec: 60, VarbindsPerDay: 4320, Watched: 2, Alerting: 2, Discovered: 2},
			RequestsPerDay: 1440, VarbindsPerRequest: 60},
	}, nil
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

// The library is listed, a preset opened on its cost, its problems in the
// window's words and its widgets, files imported with one line each, and a
// preset and a background deleted.
func TestThePresetLibraryIsRead(t *testing.T) {
	s := newShell(t, 1400)
	s.app.presets = []preset.Info{{File: "switch.json", Name: "Switch", Vendor: "Cisco", IntervalSec: 60, Widgets: 2, OIDs: 3, Problems: 1}}
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = 2
	s.frame()
	f := &st.presets
	s.settle("the library", func() bool { return len(f.presets) == 1 && len(f.backgrounds) == 2 })
	s.push(&f.rows["switch.json"].head)
	s.settle("the preset", func() bool { return f.detail != nil })
	s.frame()
	if got := s.u.tr.T(f.detail.Errors[0].Message, presetArgs(f.detail.Errors[0].Args)...); got == f.detail.Errors[0].Message {
		t.Errorf("a problem is shown as its key: %q", got)
	}
	if got := s.u.tr.T(presetKey("preset.widget.", "grid")); got == "preset.widget.grid" {
		t.Errorf("a widget's kind is shown as its key")
	}

	fd := &fakeDialogs{picked: []string{"/tmp/a.json", "/tmp/b.txt"}}
	s.u.files = fd
	s.push(&f.add)
	said := s.settle("the import", func() bool { return len(s.said) >= 3 })
	if !slices.Contains(said, "bad.txt: not a preset") || len(fd.asked) != 1 || fd.asked[0].Title != "Add dashboard presets" {
		t.Errorf("the import said %q, asked %+v", said, fd.asked)
	}
	s.push(&f.rows["switch.json"].remove)
	s.push(&f.rows["bg:rack.png"].remove)
	s.settle("deleted", func() bool { return len(s.app.libCalls()) == 4 })
	want := []string{"read switch.json", "import /tmp/a.json,/tmp/b.txt", "delete switch.json", "forget rack.png"}
	if got := s.app.libCalls(); !slices.Equal(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	if f.open != "" {
		t.Error("the preset deleted stays open")
	}
}
