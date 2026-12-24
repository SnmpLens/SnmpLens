package engine

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/program"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// Programs is what a host lets a program destination run. Nothing given, it is
// whatever the person chose: the supervision of a window runs as them.
//
// The system service runs as an account of its own, which holds every
// credential, and an ordinary user may be allowed to drive it. A program of
// their choice would hand them that account, so it runs only what an
// administrator put in one folder.
type Programs struct {
	Folder string
	// Check says why a path is not to be run, each time it is about to be.
	Check func(path string) error
}

// ProgramRules is where a program may be, for the window that edits a
// destination.
type ProgramRules struct {
	Supported bool `json:"supported"`
	// Folder is the only one, "" when it may be anywhere.
	Folder string `json:"folder,omitempty"`
}

// ProgramRun is what a test came to.
type ProgramRun struct {
	Output string `json:"output"`
	// Error is why it is not a success, "" when it is one.
	Error  string `json:"error,omitempty"`
	TookMs int64  `json:"tookMs"`
}

// errProgramElsewhere is what the calls the renderer makes answer about a
// program. The renderer draws what devices and strangers' files hold, and is
// never what decides that something is run on this computer.
var errProgramElsewhere = errors.New("a destination that runs a program is set up in SnmpLens's native window")

// NotifyProgramRules says where a program may be.
func (eng *Engine) NotifyProgramRules() ProgramRules {
	return ProgramRules{Supported: program.Supported(), Folder: eng.programs.Folder}
}

// checkProgram says why a program would not run as things stand.
func (eng *Engine) checkProgram(path string) error {
	if eng.programs.Check != nil {
		if err := eng.programs.Check(path); err != nil {
			return err
		}
	}
	return program.Check(path)
}

// NotifySaveProgram creates or updates a destination that runs a program. One
// that is on must be one that can run; one that is off may wait for its file.
func (eng *Engine) NotifySaveProgram(cfg notify.SinkConfig) (notify.SinkConfig, error) {
	if cfg.Kind != notify.SinkProgram {
		return notify.SinkConfig{}, fmt.Errorf("%q is not a program destination", cfg.Kind)
	}
	if err := notify.ValidateProgram(cfg.Program); err != nil {
		return notify.SinkConfig{}, err
	}
	if cfg.Enabled {
		if err := eng.checkProgram(cfg.Program.Path); err != nil {
			return notify.SinkConfig{}, err
		}
	}
	// It is told what happened, not sent a message: there is none to write.
	cfg.Template, cfg.Redact, cfg.Secret = notify.MessageTemplate{}, false, ""
	return eng.saveSink(cfg)
}

// NotifyRestoreProgram puts back one a backup holds. A backup is a file
// somebody else may have written, so what it brings is off until the person has
// read it and switches it on — unless it is the very one that is here and on.
// It reports whether it was switched off.
func (eng *Engine) NotifyRestoreProgram(cfg notify.SinkConfig) (off bool, err error) {
	if cfg.Enabled {
		here, ok := eng.storedSink(cfg.ID)
		off = !ok || here.Kind != notify.SinkProgram || !here.Enabled || !here.Program.Same(cfg.Program)
		cfg.Enabled = !off
	}
	if err := notify.ValidateProgram(cfg.Program); err != nil {
		return false, err
	}
	cfg.Template, cfg.Redact, cfg.Secret = notify.MessageTemplate{}, false, ""
	_, err = eng.saveSink(cfg)
	return off, err
}

// NotifyTestProgram runs a program as an alert would, telling it that it is a
// test. The error is one of asking: what became of the program is in the
// answer, with what it printed.
func (eng *Engine) NotifyTestProgram(cfg notify.SinkConfig) (ProgramRun, error) {
	if cfg.Kind != notify.SinkProgram {
		return ProgramRun{}, fmt.Errorf("%q is not a program destination", cfg.Kind)
	}
	if err := notify.ValidateProgram(cfg.Program); err != nil {
		return ProgramRun{}, err
	}
	e, carried, err := testLinkDown()
	if err != nil {
		return ProgramRun{}, err
	}
	began := time.Now()
	output, err := eng.sendTest(cfg, "", e, carried)
	return ranTest(began, output, err), nil
}

// testLinkDown is a linkDown that did not happen, with what it carries: what a
// program is most often written for, with the port to read in it.
func testLinkDown() (events.Event, string, error) {
	e := notify.SampleEvent(events.CategoryTrap)
	e.SessionID, e.SessionName, e.CorrID = "", "", ""
	e.Summary = "SnmpLens test notification"
	const ifEntry = "1.3.6.1.2.1.2.2.1."
	carried, err := snmp.KeepTrap(e.OID, []gosnmp.SnmpPDU{
		{Name: ifEntry + "1.3", Type: gosnmp.Integer, Value: 3},
		{Name: ifEntry + "7.3", Type: gosnmp.Integer, Value: 1},
		{Name: ifEntry + "8.3", Type: gosnmp.Integer, Value: 2},
	})
	if err == nil {
		e, err = snmp.DescribeTrap(e, carried)
	}
	return e, carried, err
}

// testStoredProgram is what the renderer's test button does: it runs the
// destination that is kept under that ID, whatever the call said, and only one
// that is on.
func (eng *Engine) testStoredProgram(id string) error {
	stored, ok := eng.storedSink(id)
	if !ok || stored.Kind != notify.SinkProgram || !stored.Enabled {
		return errProgramElsewhere
	}
	run, err := eng.NotifyTestProgram(stored)
	if err == nil && run.Error != "" {
		err = errors.New(run.Error)
	}
	return err
}

// carried reads what the journal keeps of a notification, once however many
// destinations ask.
func (eng *Engine) carried(e events.Event) func() (string, error) {
	return sync.OnceValues(func() (string, error) {
		if e.Category != events.CategoryTrap {
			return "", nil
		}
		return eng.storage.EventPayload(e.ID)
	})
}

// programInput is what a program is given for one event. An error is a journal
// that could not be read, and the event is routed again.
func programInput(e events.Event, carried func() (string, error)) (string, error) {
	in := notify.NewProgramInput(e)
	payload, err := carried()
	if err != nil {
		return "", fmt.Errorf("could not read what the notification carried: %w", err)
	}
	if payload != "" {
		// One that cannot be read is an alert all the same.
		in.Varbinds, _ = snmp.Varbinds(payload)
	}
	return in.String(), nil
}

// gatheredInput is what a program is given for a message that gathers several.
func gatheredInput(message events.Event, w *storage.Window) string {
	in := notify.NewProgramInput(message)
	in.Alerts, in.More = slices.Clone(w.Events), w.Over
	return in.String()
}
