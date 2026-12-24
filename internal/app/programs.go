package app

import (
	"errors"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/notify"
)

// A destination that runs a program is the native window's to make, change and
// try. These are Lifecycle's, so the renderer has no way to say what is run.

var errNoNotifications = errors.New("nothing is supervising, so there is no destination to keep")

// ProgramRules says where a program may be, for the supervision this window
// drives: anywhere, or one folder.
func (l *Lifecycle) ProgramRules() engine.ProgramRules {
	if l.a.host == nil {
		return engine.ProgramRules{}
	}
	return l.a.host.NotifyProgramRules()
}

// SaveProgram creates or updates a destination that runs a program.
func (l *Lifecycle) SaveProgram(cfg notify.SinkConfig) (notify.SinkConfig, error) {
	if l.a.host == nil {
		return notify.SinkConfig{}, errNoNotifications
	}
	return l.a.host.NotifySaveProgram(cfg)
}

// TestProgram runs one as an alert would, saved or not, and gives what it
// printed.
func (l *Lifecycle) TestProgram(cfg notify.SinkConfig) (engine.ProgramRun, error) {
	if l.a.host == nil {
		return engine.ProgramRun{}, errNoNotifications
	}
	return l.a.host.NotifyTestProgram(cfg)
}
