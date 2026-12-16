package native

import (
	"errors"
	"log"
	"strings"
	"syscall/js"

	"SnmpLens/internal/app"
)

// In a browser (design/wasm-demo.md) the window is a canvas in a page: a link
// opens in a tab, an export is a download, and the files of the computer are
// not the window's to open.

// openURL opens a web address in a tab of its own. Only a web address, as on
// the desktop.
func openURL(url string) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		log.Printf("native: not opening %q: not a web address", url)
		return
	}
	js.Global().Call("open", url, "_blank", "noopener")
}

// errBrowserFiles is what a dialog answers in a browser.
var errBrowserFiles = errors.New("the browser demo cannot open the files of this computer")

func chooseFiles(choice) ([]string, error) { return nil, errBrowserFiles }

// Download hands the browser the export as a file of its type.
func (systemDialogs) Download(name string, filter app.FileFilter, data []byte) error {
	buf := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(buf, data)
	blob := js.Global().Get("Blob").New([]any{buf}, map[string]any{"type": mediaTypeOf(filter)})
	url := js.Global().Get("URL").Call("createObjectURL", blob)
	doc := js.Global().Get("document")
	a := doc.Call("createElement", "a")
	a.Set("href", url)
	a.Set("download", name)
	doc.Get("body").Call("appendChild", a)
	a.Call("click")
	a.Call("remove")
	// The download has taken its copy by the time the click returns; the
	// address is given back a little later all the same, as browsers ask.
	js.Global().Call("setTimeout", js.FuncOf(func(js.Value, []js.Value) any {
		js.Global().Get("URL").Call("revokeObjectURL", url)
		return nil
	}), 10000)
	return nil
}

// mediaTypeOf is the type a download is offered as, from its filter.
func mediaTypeOf(f app.FileFilter) string {
	switch {
	case strings.Contains(f.Pattern, "*.csv"):
		return "text/csv"
	case strings.Contains(f.Pattern, "*.json"):
		return "application/json"
	case strings.Contains(f.Pattern, "*.png"):
		return "image/png"
	case strings.Contains(f.Pattern, "*.svg"):
		return "image/svg+xml"
	case strings.Contains(f.Pattern, "*.html"), strings.Contains(f.Pattern, "*.htm"):
		return "text/html"
	case strings.Contains(f.Pattern, "*.txt"):
		return "text/plain"
	}
	return "application/octet-stream"
}
