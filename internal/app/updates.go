package app

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/updater"
)

// Where a window finds its update (design/updates.md): GitHub for one that works on its own,
// its server for one of a team, whose version is that server's, and a file that was carried to
// where neither has it.

// FindUpdate looks for a version after this one. online allows it to ask GitHub, as somebody
// who asked or set it does: a server is asked whatever that says, since the window works on it.
func (l *Lifecycle) FindUpdate(online bool) updater.UpdateInfo {
	t := l.a.team
	if t == nil || t.agent {
		if !online {
			return updater.UpdateInfo{CurrentVersion: updater.Version}
		}
		return l.a.CheckForUpdate()
	}
	runs := t.runs()
	info := l.updateFrom(t.link.Updates, runs, online)
	if info.Available || !online || t.person().Role != accounts.Admin || runs == "" || !updater.Released() {
		return info
	}
	// An administrator is told of what comes after the server's, to give it to the server: a
	// window that went there first might not be able to talk to it.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	latest, err := l.a.updater.Published("").Latest(ctx)
	if err != nil {
		logs.Warnf("Update check failed: %v", err)
		info.Error = err.Error()
	} else if updater.Newer(latest.Version, runs) {
		info.Available, info.ServerFirst, info.Error = true, true, ""
		info.LatestVersion, info.ReleaseNotes, info.ReleaseURL = strings.TrimPrefix(latest.Version, "v"), latest.Notes, latest.URL
	}
	return info
}

// FindUpdateOf is FindUpdate for a window that a server it came to for the first time cannot
// talk to.
func (l *Lifecycle) FindUpdateOf(other *team.VersionError, online bool) updater.UpdateInfo {
	return l.updateFrom(func(context.Context) (*remote.Client, error) {
		if other.Client == nil {
			return nil, team.Away
		}
		return other.Client, nil
	}, other.Server, online)
}

// LetGo ends the connection that was held for FindUpdateOf.
func (l *Lifecycle) LetGo(other *team.VersionError) {
	if other != nil && other.Client != nil {
		other.Client.Close()
	}
}

// ServerPackages are those the server has for its windows.
func (l *Lifecycle) ServerPackages(ctx context.Context) (u team.Update, err error) {
	t := l.a.team
	if t == nil {
		return u, team.Away
	}
	err = t.Call(ctx, nil, "UpdateOffer", nil, &u)
	return u, err
}

// updateFrom is what a server that runs a version gives this window: nothing when that is not
// after its own, and from GitHub what the server has not, when that may be asked.
func (l *Lifecycle) updateFrom(ask func(context.Context) (*remote.Client, error), runs string, online bool) updater.UpdateInfo {
	info, err := l.a.updater.Check(updater.FromServer, &serverSource{ask: ask})
	if err != nil && !updater.Newer(runs, updater.Version) {
		return withCheckError(info, err)
	}
	if err == nil {
		return info
	}
	// The server is ahead, whether or not it could say what it has.
	if !errors.Is(err, updater.ErrNoPackage) {
		logs.Warnf("server: the update it has cannot be read: %v", err)
		info.Error = err.Error()
	}
	if online {
		there, err := l.a.updater.Check("", l.a.updater.Published(runs))
		if err == nil && there.Available {
			return there
		}
		logs.Warnf("the update of this window to %s is not to be had from GitHub either: %v", runs, err)
	}
	info.Available, info.NoPackage, info.From, info.LatestVersion = true, true, updater.FromServer, strings.TrimPrefix(runs, "v")
	return info
}

// FindUpdateIn is what the file of a release that has everything in it holds for this window.
func (l *Lifecycle) FindUpdateIn(path string) (updater.UpdateInfo, error) {
	info, err := l.a.updater.Check(updater.FromFile, updater.Carried(path))
	if t := l.a.team; err == nil && info.Available && t != nil {
		if runs := t.runs(); runs != "" && updater.Newer(info.LatestVersion, runs) {
			info.ServerFirst = true
		}
	}
	return info, err
}

// InstallUpdate installs the update that was found last. What takes somebody's rights is put
// where they look for what they downloaded, and by says with which command: where it is none,
// this window closes and starts again by itself.
func (l *Lifecycle) InstallUpdate(info updater.UpdateInfo) (by updater.ByHand, err error) {
	if err := l.a.updater.Take(info); err != nil {
		return by, err
	}
	if info.CanSelfApply {
		return by, l.a.updater.DownloadAndApply()
	}
	return l.a.updater.Fetch(updater.Downloads())
}

// runs is the version of the server, "" when this window has not heard of it.
func (t *teamWindow) runs() string {
	s := t.link.State()
	var other *team.VersionError
	if errors.As(s.Err, &other) {
		return other.Server
	}
	return s.Version
}

// serverSource is the release a server gives its windows.
type serverSource struct {
	ask   func(context.Context) (*remote.Client, error)
	files []team.UpdateFile
}

func (s *serverSource) call(ctx context.Context, method string, params []any, into any) error {
	c, err := s.ask(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return c.Call(ctx, nil, method, params, into)
}

func (s *serverSource) Latest(ctx context.Context) (updater.Release, error) {
	var u team.Update
	if err := s.call(ctx, "UpdateOffer", nil, &u); err != nil {
		return updater.Release{}, err
	}
	s.files = u.Files
	if len(u.Files) == 0 {
		return updater.Release{Version: u.Version}, nil
	}
	var names []string
	for _, f := range u.Files {
		names = append(names, f.Name)
	}
	return updater.Describe(ctx, s, names)
}

func (s *serverSource) Open(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	size := int64(-1)
	if i := slices.IndexFunc(s.files, func(f team.UpdateFile) bool { return f.Name == name }); i >= 0 {
		size = s.files[i].Size
	}
	return io.NopCloser(&pieces{ctx: ctx, from: s, name: name}), size, nil
}

// pieces reads a file of a server, a piece after the other.
type pieces struct {
	ctx  context.Context
	from *serverSource
	name string
	at   int64
	left []byte
}

func (p *pieces) Read(b []byte) (int, error) {
	if len(p.left) == 0 {
		if err := p.from.call(p.ctx, "UpdatePart", []any{p.name, p.at}, &p.left); err != nil {
			return 0, err
		}
		if len(p.left) == 0 {
			return 0, io.EOF
		}
		p.at += int64(len(p.left))
	}
	n := copy(b, p.left)
	p.left = p.left[n:]
	return n, nil
}
