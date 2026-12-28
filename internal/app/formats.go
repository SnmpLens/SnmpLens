package app

import (
	"slices"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// A window and its server may be of two versions, and what one of them does not know of a
// dashboard it leaves out without a word: a port watched for being down would be watched for
// nothing. So each says which format it keeps whole (preset.FormatVersion), and what needs a
// later one is refused and left as it is.

// formatBefore is the format of the versions that did not say it: v1.17.0, the first with a server.
const formatBefore = 2

// keeps says that the supervision keeps all there is in widgets.
func (a *App) keeps(widgets []preset.Widget) error {
	t := a.team
	if t == nil {
		return nil
	}
	t.mu.Lock()
	format := t.format
	t.mu.Unlock()
	if format != 0 && format < preset.Needed(preset.Preset{Widgets: widgets}) {
		return team.Earlier
	}
	return nil
}

func (a *App) keepBoard(session string, b engine.Board) (storage.Session, error) {
	if err := a.keeps(b.Widgets); err != nil {
		return storage.Session{}, err
	}
	b.Format = preset.FormatVersion
	return a.host.MonitorSetBoard(session, b)
}

func (a *App) startBoard(d engine.SessionDraft) (storage.Session, error) {
	if d.Preset != nil {
		if err := a.keeps(d.Preset.Widgets); err != nil {
			return storage.Session{}, err
		}
	}
	return a.host.MonitorCreatePresetSession(d)
}

// wholeFrom refuses a dashboard from a window that did not read all there is in the one
// that is kept.
func (x *Answerer) wholeFrom(session string, format int) error {
	list, err := x.Host.MonitorLoadSessions()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(s storage.Session) bool { return s.ID == session })
	if i >= 0 && list[i].Preset != nil && max(format, formatBefore) < preset.Needed(preset.Preset{Widgets: list[i].Preset.Widgets}) {
		return team.Later
	}
	return nil
}
