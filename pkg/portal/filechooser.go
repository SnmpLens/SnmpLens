package portal

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// FileChoice is what the FileChooser portal is asked to show.
type FileChoice struct {
	Title string
	// Name is the file name a save dialog proposes.
	Name string
	// Filters are the choices of file types, each a name and its globs; the
	// first is the one chosen.
	Filters   []FileFilter
	Multiple  bool
	Directory bool
	Save      bool
}

// FileFilter is a choice of file types: "CSV" and "*.csv".
type FileFilter struct {
	Name     string
	Patterns []string
}

// chooserWait bounds the wait for a file chosen: a person may take their time,
// and a portal that answers nothing at all must still let the caller go.
const chooserWait = time.Hour

// ChooseFiles asks the desktop's FileChooser portal for files, a folder or a
// file to save to, and answers their paths; a dialog the person dismissed is
// no path and no error. The portal is the desktop's own dialog, GNOME's or
// KDE's, and the only one a Flatpak sandbox may show; what it answers inside
// one is a path the document portal made readable.
func ChooseFiles(c FileChoice) ([]string, error) {
	method := "org.freedesktop.portal.FileChooser.OpenFile"
	if c.Save {
		method = "org.freedesktop.portal.FileChooser.SaveFile"
	}
	code, results, err := request(method, chooserWait, []interface{}{"", c.Title}, chooserOptions(c))
	if err != nil {
		return nil, err
	}
	if err := answered(code); err != nil {
		if errors.Is(err, ErrDismissed) {
			return nil, nil
		}
		return nil, err
	}
	var uris []string
	if v, ok := results["uris"]; ok {
		uris, _ = v.Value().([]string)
	}
	return pathsOf(uris), nil
}

// filterSpec is a filter as the portal reads it: a name and its patterns, each
// a glob (0) or a MIME type (1).
type filterSpec struct {
	Name     string
	Patterns []filterPattern
}

type filterPattern struct {
	Kind    uint32
	Pattern string
}

func chooserOptions(c FileChoice) map[string]dbus.Variant {
	opts := map[string]dbus.Variant{"modal": dbus.MakeVariant(true)}
	if c.Multiple && !c.Save {
		opts["multiple"] = dbus.MakeVariant(true)
	}
	if c.Directory && !c.Save {
		opts["directory"] = dbus.MakeVariant(true)
	}
	if c.Save && c.Name != "" {
		opts["current_name"] = dbus.MakeVariant(c.Name)
	}
	var filters []filterSpec
	for _, f := range c.Filters {
		spec := filterSpec{Name: f.Name}
		for _, p := range f.Patterns {
			if p = strings.TrimSpace(p); p != "" {
				spec.Patterns = append(spec.Patterns, filterPattern{0, p})
			}
		}
		if len(spec.Patterns) > 0 {
			filters = append(filters, spec)
		}
	}
	if len(filters) > 0 && !c.Directory {
		opts["filters"] = dbus.MakeVariant(filters)
		opts["current_filter"] = dbus.MakeVariant(filters[0])
	}
	return opts
}

// pathsOf reads the portal's file:// URIs as paths; anything else is not a
// file this application can open.
func pathsOf(uris []string) []string {
	var out []string
	for _, u := range uris {
		parsed, err := url.Parse(u)
		if err != nil || parsed.Scheme != "file" || parsed.Path == "" {
			continue
		}
		out = append(out, parsed.Path)
	}
	return out
}
