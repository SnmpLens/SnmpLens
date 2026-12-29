package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"

	"SnmpLens/internal/library"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/preset"
)

// The files a team shares, as the server gives them (internal/library). A window has a copy
// of all of them but one kind: whoever is held to some groups is given the pictures of what
// they see, and is not told that there are others.

// Supplies are what comes with SnmpLens for a library: the standard MIBs and the example
// presets, by name.
func Supplies(o Options) (mibs, presets map[string][]byte, err error) {
	read := func(fsys fs.FS, dir string) map[string][]byte {
		out := map[string][]byte{}
		entries, no := bundledDir(fsys, dir)
		if no != nil && !errors.Is(no, fs.ErrNotExist) {
			err = errors.Join(err, no)
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			raw, no := bundledFile(fsys, dir+"/"+e.Name())
			if err = errors.Join(err, no); no == nil {
				out[e.Name()] = raw
			}
		}
		return out
	}
	mibs = read(o.MIBs, folderOf[library.MIBs])
	return mibs, read(o.Presets, folderOf[library.Presets]), err
}

// Shares gives the server the files its team shares.
func (t *TeamServer) Shares(l *library.Library) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.library = l
	if n, err := l.Revision(); err == nil {
		t.revision = n
	}
}

// FilesChanged tells the windows that files are no longer the same, when they are not:
// a window changed some, or the command line did.
func (t *TeamServer) FilesChanged() {
	t.mu.Lock()
	l := t.library
	t.mu.Unlock()
	n, err := l.Revision()
	if err != nil {
		return // said by whatever cannot be read then
	}
	t.mu.Lock()
	news := n != t.revision
	t.revision = n
	t.mu.Unlock()
	if news {
		t.say(team.EventFiles, n)
	}
}

// TeamFiles are the files the team shares, nil when their last change is still the one
// numbered have. What somebody held to some groups is given of them is not a matter of what
// was changed last.
func (x *Answerer) TeamFiles(have int64) (library.List, error) {
	scoped := x.scope() != nil
	if !scoped && have != 0 {
		if n, err := x.t.library.Revision(); err != nil || n == have {
			return library.List{Revision: n}, err
		}
	}
	list, err := x.t.library.List()
	if err != nil || !scoped {
		return list, err
	}
	seen, err := x.pictures(list.Files)
	list.Files = slices.DeleteFunc(list.Files, func(f library.File) bool { return f.Kind == library.Pictures && !seen[f.Name] })
	return list, err
}

// pictures are those under the maps and the dashboards that somebody held to some groups sees,
// and those the presets have.
func (x *Answerer) pictures(files []library.File) (map[string]bool, error) {
	out := map[string]bool{}
	docs, err := x.TeamDocuments()
	if err != nil {
		return nil, err
	}
	var drawn struct {
		Maps []struct {
			Picture string `json:"picture"`
		} `json:"maps"`
	}
	if text := docs.Docs[mapsKey]; text != "" {
		if err := json.Unmarshal([]byte(text), &drawn); err != nil {
			return nil, err
		}
	}
	for _, m := range drawn.Maps {
		out[m.Picture] = true
	}
	var plans map[string]struct {
		Picture string `json:"picture"`
	}
	if text := docs.Docs[plansKey]; text != "" {
		if err := json.Unmarshal([]byte(text), &plans); err != nil {
			return nil, err
		}
	}
	for _, m := range plans {
		out[m.Picture] = true
	}
	sessions, err := x.MonitorLoadSessions()
	if err != nil {
		return nil, err
	}
	of := func(p preset.Preset) {
		for _, name := range preset.MapBackgrounds(p) {
			out[name] = true
		}
	}
	for _, s := range sessions {
		if s.Preset != nil {
			of(preset.Preset{Widgets: s.Preset.Widgets})
		}
	}
	var sums []string
	for _, f := range files {
		if f.Kind == library.Presets {
			sums = append(sums, f.Sum)
		}
	}
	for len(sums) > 0 {
		got, err := x.t.library.Contents(sums)
		if err != nil || len(got) == 0 {
			return out, err
		}
		for _, c := range got {
			if raw, err := c.Unpack(library.Presets); err == nil {
				p, _ := preset.Parse(raw)
				of(p)
			}
		}
		sums = slices.DeleteFunc(sums, func(s string) bool {
			return slices.ContainsFunc(got, func(c library.Content) bool { return c.Sum == s })
		})
	}
	return out, nil
}

// TeamFileContents are what some of them hold, or the first few. They are asked by their sums,
// which TeamFiles gives.
func (x *Answerer) TeamFileContents(sums []string) ([]library.Content, error) {
	return x.t.library.Contents(sums)
}

func (x *Answerer) changeFiles(kind library.Kind, list []library.Change) ([]library.Outcome, error) {
	out, err := x.t.library.Change(kind, x.who().Name, list)
	x.t.FilesChanged()
	return out, err
}

func (x *Answerer) TeamChangeMibs(list []library.Change) ([]library.Outcome, error) {
	return x.changeFiles(library.MIBs, list)
}

func (x *Answerer) TeamChangePresets(list []library.Change) ([]library.Outcome, error) {
	return x.changeFiles(library.Presets, list)
}

// TeamChangePictures is for whoever sees all of them: a name that is taken by one that somebody
// does not see would be refused without their knowing why.
func (x *Answerer) TeamChangePictures(list []library.Change) ([]library.Outcome, error) {
	if x.scope() != nil {
		return nil, team.NotYours
	}
	return x.changeFiles(library.Pictures, list)
}

// TeamMibsOn has MIBs loaded in every window, and TeamMibsOff in none.
func (x *Answerer) TeamMibsOn(names []string) error { return x.switchMibs(names, false) }

func (x *Answerer) TeamMibsOff(names []string) error { return x.switchMibs(names, true) }

func (x *Answerer) switchMibs(names []string, off bool) error {
	_, err := x.t.library.Switch(names, off)
	x.t.FilesChanged()
	return err
}

func (x *Answerer) TeamMibVersions(name string) ([]library.Version, error) {
	return x.t.library.Versions(library.MIBs, name)
}

func (x *Answerer) TeamMibsGone() ([]library.Version, error) {
	return x.t.library.Gone(library.MIBs)
}

func (x *Answerer) TeamMibVersion(id int64) (library.Held, error) {
	return x.t.library.Held(library.MIBs, id)
}

// --- The library itself, for a command of the server ---

// ownLibrary has a copy follow a library with no server between the two.
type ownLibrary struct {
	*library.Library
	by string
}

func (l ownLibrary) Files(_ context.Context, have int64) (library.List, error) {
	if n, err := l.Revision(); err != nil || n == have && have != 0 {
		return library.List{Revision: n}, err
	}
	return l.List()
}
func (l ownLibrary) Contents(_ context.Context, sums []string) ([]library.Content, error) {
	return l.Library.Contents(sums)
}
func (l ownLibrary) Change(_ context.Context, kind library.Kind, list []library.Change) ([]library.Outcome, error) {
	return l.Library.Change(kind, l.by, list)
}
func (l ownLibrary) Switch(_ context.Context, names []string, off bool) error {
	_, err := l.Library.Switch(names, off)
	return err
}
func (l ownLibrary) Versions(_ context.Context, name string) ([]library.Version, error) {
	return l.Library.Versions(library.MIBs, name)
}
func (l ownLibrary) Gone(context.Context) ([]library.Version, error) {
	return l.Library.Gone(library.MIBs)
}
func (l ownLibrary) Held(_ context.Context, id int64) (library.Held, error) {
	return l.Library.Held(library.MIBs, id)
}

// ReadMibs are MIBs a command was given for a server's library, read by whoever runs it: the
// server's own account, which writes them there, may not see the files of others.
type ReadMibs struct {
	a       *App
	results []MibImportResult
	found   []*importCandidate
}

// MibsIn reads MIB files, folders with all that is under them, and ZIP archives.
func MibsIn(o Options, paths []string) ReadMibs {
	a := NewApp(o.MIBs, o.Presets)
	results, found := a.readMibFiles(paths)
	return ReadMibs{a, results, found}
}

// Into puts them in a library as a window of the team would, by somebody. in is an empty
// directory, for the copy it works from.
func (r ReadMibs) Into(l *library.Library, by, in string) ([]MibImportResult, error) {
	r.a.dataDir = in
	r.a.teamFiles = newTeamFiles(in, ownLibrary{l, by}, func([]library.Kind) {})
	defer r.a.teamFiles.close()
	if err := r.a.teamFiles.follow(); err != nil {
		return nil, err
	}
	r.a.storeMibFiles(r.results, r.found)
	return r.results, nil
}
