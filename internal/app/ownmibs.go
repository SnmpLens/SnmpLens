package app

import (
	"path/filepath"

	"SnmpLens/internal/library"
	"SnmpLens/pkg/mib"
)

// What a window that works on a server says of the files its team shares (teamfiles.go).

// SharedFiles is how this computer's copy of them is doing.
func (l *Lifecycle) SharedFiles() FilesState {
	if l.a.teamFiles == nil {
		return FilesState{}
	}
	return l.a.teamFiles.stateNow()
}

// FollowSharedFiles has the copy brought to what the server has, once more.
func (l *Lifecycle) FollowSharedFiles() {
	if l.a.teamFiles != nil {
		l.a.teamFiles.wake()
	}
}

// SharedFile is one of them, with who wrote it last.
func (l *Lifecycle) SharedFile(kind library.Kind, name string) (library.File, bool) {
	if l.a.teamFiles == nil {
		return library.File{}, false
	}
	return l.a.teamFiles.file(kind, name)
}

// MibsOfThisComputer are the paths of the MIBs it loads when SnmpLens works alone, one a
// module, which the team has not: they stay here until somebody gives them to it.
func (l *Lifecycle) MibsOfThisComputer() ([]string, error) { return l.a.mibsOfThisComputer() }

func (a *App) mibsOfThisComputer() ([]string, error) {
	if a.teamFiles == nil {
		return nil, nil
	}
	p, err := a.ownMibPaths()
	if err != nil {
		return nil, err
	}
	own := filepath.Join(a.dataDir, folderOf[library.MIBs])
	had := a.teamFiles.modules()
	var out []string
	for _, dir := range append([]string{own}, p.CustomPaths...) {
		var files []string
		if dir == own {
			files = listFolder(own)
		} else {
			held, _, _ := mib.ReadFolder(dir, own, p.CustomPaths)
			for _, f := range held {
				files = append(files, f.Name)
			}
		}
		for _, name := range files {
			if on, said := p.EnabledMibs[dir][name]; said && on == false {
				continue
			}
			path := filepath.Join(dir, filepath.FromSlash(name))
			module := mib.DeclaredModule(path)
			if _, standard := a.bundledContent(module); module == "" || standard || had[module] {
				continue
			}
			had[module] = true
			out = append(out, path)
		}
	}
	return out, nil
}
