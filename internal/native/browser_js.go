package native

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"syscall/js"

	"SnmpLens/internal/app"
)

// In a browser (design/wasm-demo.md) the window is a canvas in a page: a link
// opens in a tab, an export is a download, a dialog that opens files is the
// browser's file picker, and one that saves answers a file the page hands to
// the browser as a download once it is written.

// openURL opens a web address in a tab of its own. Only a web address, as on
// the desktop.
func openURL(url string) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		log.Printf("native: not opening %q: not a web address", url)
		return
	}
	js.Global().Call("open", url, "_blank", "noopener")
}

// The places the page's files go (tools/nativedemo/memfs.js): what the picker
// gives is copied into picked, a folder into folders, which the page keeps
// between visits since the MIB settings load a folder from where it is; what
// is written into downloads reaches the browser as a download when it is
// closed.
const (
	picked    = "/tmp/Picked"
	folders   = "/home/demo/Folders"
	downloads = "/tmp/Downloads"
)

// dialogs numbers the dialogs, so that two never write into one directory.
var dialogs atomic.Int64

// chooseFiles is the browser's file picker, or for a dialog that saves the
// file the page downloads. The picker needs the person's click, which the
// browser counts for a few seconds after it: the window asks as the click is
// read, from a goroutine, well within them.
func chooseFiles(c choice) ([]string, error) {
	n := dialogs.Add(1)
	if c.save {
		name := path.Base(strings.ReplaceAll(c.name, "\\", "/"))
		if name == "" || name == "." || name == "/" {
			name = "SnmpLens-export"
		}
		dir := fmt.Sprintf("%s/%d", downloads, n)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		return []string{dir + "/" + name}, nil
	}
	files, err := pickFiles(c)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	var out []string
	if c.directory {
		// A folder comes as its files, each with its path under the folder
		// chosen; the folder is copied whole, in place of a copy before.
		top, _, _ := strings.Cut(files[0].Get("webkitRelativePath").String(), "/")
		top = path.Base("/" + top)
		if top == "/" || top == "." {
			return nil, nil
		}
		dir := folders + "/" + top
		if err := os.RemoveAll(dir); err != nil {
			return nil, err
		}
		for _, f := range files {
			rel := path.Clean("/" + f.Get("webkitRelativePath").String())
			if err := copyPicked(f, folders+rel); err != nil {
				return nil, err
			}
		}
		return []string{dir}, nil
	}
	dir := fmt.Sprintf("%s/%d", picked, n)
	for _, f := range files {
		p := dir + "/" + path.Base("/"+f.Get("name").String())
		if err := copyPicked(f, p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// pickFiles opens the browser's file picker and waits for what is chosen:
// nothing when the person dismisses it.
func pickFiles(c choice) ([]js.Value, error) {
	doc := js.Global().Get("document")
	input := doc.Call("createElement", "input")
	input.Set("type", "file")
	input.Get("style").Set("display", "none")
	if c.multiple {
		input.Set("multiple", true)
	}
	if c.directory {
		input.Set("webkitdirectory", true)
	} else if accept := acceptOf(c.filters); accept != "" {
		input.Set("accept", accept)
	}
	chosen := make(chan []js.Value, 1)
	answer := func(files []js.Value) {
		select {
		case chosen <- files:
		default:
		}
	}
	onChange := js.FuncOf(func(js.Value, []js.Value) any {
		list := input.Get("files")
		files := make([]js.Value, list.Get("length").Int())
		for i := range files {
			files[i] = list.Call("item", i)
		}
		answer(files)
		return nil
	})
	onCancel := js.FuncOf(func(js.Value, []js.Value) any {
		answer(nil)
		return nil
	})
	defer onChange.Release()
	defer onCancel.Release()
	input.Call("addEventListener", "change", onChange)
	input.Call("addEventListener", "cancel", onCancel)
	doc.Get("body").Call("appendChild", input)
	defer input.Call("remove")
	input.Call("click")
	return <-chosen, nil
}

// acceptOf is the picker's accept attribute from the dialog's filters: their
// extensions, or nothing when one of them takes any file.
func acceptOf(filters []app.FileFilter) string {
	var out []string
	for _, f := range filters {
		ext := extensionsOf(f)
		if len(ext) == 0 {
			return ""
		}
		for _, e := range ext {
			out = append(out, "."+e)
		}
	}
	return strings.Join(out, ",")
}

// copyPicked writes the bytes of a picked file at p.
func copyPicked(f js.Value, p string) error {
	buf, err := await(f.Call("arrayBuffer"))
	if err != nil {
		return fmt.Errorf("%s: %w", f.Get("name").String(), err)
	}
	src := js.Global().Get("Uint8Array").New(buf)
	data := make([]byte, src.Get("length").Int())
	js.CopyBytesToGo(data, src)
	if err := os.MkdirAll(path.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

// await waits for a promise.
func await(p js.Value) (js.Value, error) {
	ok := make(chan js.Value, 1)
	failed := make(chan error, 1)
	then := js.FuncOf(func(_ js.Value, args []js.Value) any {
		ok <- args[0]
		return nil
	})
	catch := js.FuncOf(func(_ js.Value, args []js.Value) any {
		failed <- errors.New(args[0].Call("toString").String())
		return nil
	})
	defer then.Release()
	defer catch.Release()
	p.Call("then", then, catch)
	select {
	case v := <-ok:
		return v, nil
	case err := <-failed:
		return js.Undefined(), err
	}
}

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
