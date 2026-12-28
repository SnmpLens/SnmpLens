package windowpref

import (
	"os"
	"sync"
	"testing"
)

func TestANewInstallationOpensTheNativeWindow(t *testing.T) {
	if got := Load(t.TempDir()); got != Defaults() || got.Window != Native || got.Welcomed {
		t.Fatalf("Load of nothing = %+v, want the native window, not yet introduced", got)
	}
}

func TestTheChoiceIsKept(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []Choice{{Window: WebView}, {Window: Native, Welcomed: true}, {Window: WebView, Welcomed: true}} {
		if err := Save(dir, c); err != nil {
			t.Fatal(err)
		}
		if got := Load(dir); got != c {
			t.Errorf("saved %+v, read %+v", c, got)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("the directory holds %d files after the saves, want the preference alone", len(entries))
	}
}

func TestABrokenPreferenceOpensTheNativeWindow(t *testing.T) {
	for _, raw := range []string{"", "{", `{"window":"electron","welcomed":true}`, `["webview"]`} {
		dir := t.TempDir()
		if err := os.WriteFile(Path(dir), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := Load(dir); got.Window != Native {
			t.Errorf("%q opens %q, want the native window", raw, got.Window)
		}
	}
	dir := t.TempDir()
	os.WriteFile(Path(dir), []byte(`{"window":"electron","welcomed":true}`), 0o644)
	if !Load(dir).Welcomed {
		t.Error("a window nobody knows forgot that the native one was introduced")
	}
}

func TestNoOtherWindowIsWritten(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, Choice{Window: "electron"}); err == nil {
		t.Fatal("a window nobody knows was saved")
	}
	if _, err := os.Stat(Path(dir)); !os.IsNotExist(err) {
		t.Error("a refused choice left a file")
	}
}

// Settling writes the default where nothing was ever written, and leaves a
// choice already made alone.
func TestSettlingKeepsAChoiceAndWritesTheDefaultWhereThereIsNone(t *testing.T) {
	dir := t.TempDir()
	if Saved(dir) {
		t.Fatal("an empty directory holds a choice")
	}
	if err := Settle(dir); err != nil {
		t.Fatal(err)
	}
	if !Saved(dir) || Load(dir) != Defaults() {
		t.Fatalf("settled: saved %v, %+v", Saved(dir), Load(dir))
	}
	chosen := Choice{Window: WebView, Welcomed: true}
	if err := Save(dir, chosen); err != nil {
		t.Fatal(err)
	}
	if err := Settle(dir); err != nil {
		t.Fatal(err)
	}
	if got := Load(dir); got != chosen {
		t.Fatalf("settling replaced %+v with %+v", chosen, got)
	}
}

// The welcome is recorded as seen while the classic window is being chosen in it: neither
// takes back what the other wrote.
func TestTwoChangesAtOnceAreBothKept(t *testing.T) {
	dir := t.TempDir()
	for i := range 50 {
		if err := Save(dir, Defaults()); err != nil {
			t.Fatal(err)
		}
		var both sync.WaitGroup
		for _, with := range []func(*Choice){
			func(c *Choice) { c.Welcomed = true },
			func(c *Choice) { c.Window = WebView },
		} {
			both.Go(func() {
				if err := Change(dir, with); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		if got := Load(dir); got.Window != WebView || !got.Welcomed {
			t.Fatalf("at the %d. time, the choice is %+v, want the classic window and the welcome seen", i+1, got)
		}
	}
}
