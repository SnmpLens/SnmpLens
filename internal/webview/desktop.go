package webview

import (
	"context"

	"SnmpLens/internal/app"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// desktop is app.Desktop over the Wails runtime, which accepts only the
// context it issued: handed any other, it ends the process.
type desktop struct{ ctx context.Context }

var _ app.Desktop = desktop{}

func (d desktop) Emit(name string, data ...interface{}) {
	runtime.EventsEmit(d.ctx, name, data...)
}

func (d desktop) OpenFile(f app.FileDialog) (string, error) {
	return runtime.OpenFileDialog(d.ctx, openOptions(f))
}

func (d desktop) OpenFiles(f app.FileDialog) ([]string, error) {
	return runtime.OpenMultipleFilesDialog(d.ctx, openOptions(f))
}

func (d desktop) OpenDirectory(f app.FileDialog) (string, error) {
	return runtime.OpenDirectoryDialog(d.ctx, openOptions(f))
}

func (d desktop) SaveFile(f app.FileDialog) (string, error) {
	return runtime.SaveFileDialog(d.ctx, runtime.SaveDialogOptions{
		Title:           f.Title,
		DefaultFilename: f.DefaultFilename,
		Filters:         filters(f.Filters),
	})
}

func (d desktop) OpenURL(url string) { runtime.BrowserOpenURL(d.ctx, url) }

func (d desktop) Show() {
	runtime.WindowShow(d.ctx)
	runtime.WindowUnminimise(d.ctx)
}

func (d desktop) Hide() { runtime.WindowHide(d.ctx) }

func (d desktop) Quit() { runtime.Quit(d.ctx) }

// PreferDark gives GTK the dark variant of its theme, or not: WebKitGTK
// answers prefers-color-scheme from it, and it draws the title bar.
func (d desktop) PreferDark(dark bool) { setGTKPreferDark(dark) }

func openOptions(f app.FileDialog) runtime.OpenDialogOptions {
	return runtime.OpenDialogOptions{
		Title:           f.Title,
		DefaultFilename: f.DefaultFilename,
		Filters:         filters(f.Filters),
	}
}

func filters(fs []app.FileFilter) []runtime.FileFilter {
	out := make([]runtime.FileFilter, 0, len(fs))
	for _, f := range fs {
		out = append(out, runtime.FileFilter{DisplayName: f.DisplayName, Pattern: f.Pattern})
	}
	return out
}
