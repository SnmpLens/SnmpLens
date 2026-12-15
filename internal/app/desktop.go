package app

// Desktop is what the application asks of the window it is shown in: saying
// that something happened, the system's file dialogs, the browser, showing and
// hiding the window, quitting, and the light or dark title bar.
//
// The application knows no window. internal/webview implements Desktop over
// the Wails runtime, and an interface drawn without a webview implements it
// over its own (design/native-ui.md); a test runs with none at all, which is
// why every use below goes through a method that checks.
type Desktop interface {
	// Emit says something happened to whatever the window draws, by the event
	// names the renderer listens to.
	Emit(name string, data ...interface{})
	// OpenFile, OpenFiles, OpenDirectory and SaveFile ask the person for a
	// path; a dialog they dismiss is an empty answer and no error.
	OpenFile(FileDialog) (string, error)
	OpenFiles(FileDialog) ([]string, error)
	OpenDirectory(FileDialog) (string, error)
	SaveFile(FileDialog) (string, error)
	// OpenURL opens an address in the person's browser.
	OpenURL(url string)
	// Show brings the window back, from the tray or from behind others; Hide
	// puts it away without ending anything.
	Show()
	Hide()
	// Quit ends the application, whatever background mode would do with a
	// closed window.
	Quit()
	// PreferDark tells the window's toolkit the theme in use, for what the
	// application does not draw itself: GTK's title bar, a select's list.
	PreferDark(dark bool)
}

// FileDialog is what a file dialog shows.
type FileDialog struct {
	Title           string
	DefaultFilename string
	Filters         []FileFilter
}

// FileFilter is one choice of a dialog's file types: "MIB files" and
// "*.mib;*.txt;*.my".
type FileFilter struct {
	DisplayName string
	Pattern     string
}

// errNoWindow is what a call that needs the window answers without one.
type errNoWindow struct{}

func (errNoWindow) Error() string { return "no window" }

// emit says something happened, if a window is there to show it.
func (a *App) emit(name string, data ...interface{}) {
	if a.desk != nil {
		a.desk.Emit(name, data...)
	}
}
