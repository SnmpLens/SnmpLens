package notify

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/program"
	"SnmpLens/pkg/snmp"
)

// ProgramConfig is a program of the person's, run for each alert: a file and
// arguments, as they wrote them. Nothing of an alert is ever put in either.
type ProgramConfig struct {
	Path string   `json:"path"`
	Args []string `json:"args,omitempty"`
	// TimeoutSec is how long it may take, DefaultProgramTimeout when zero.
	TimeoutSec int `json:"timeoutSec,omitempty"`
}

// How long a program may take, in seconds. One runs at a time for a
// destination, so what is queued behind it waits that long.
const (
	DefaultProgramTimeout = 30
	MaxProgramTimeout     = 300
)

const (
	maxProgramArgs = 64
	maxProgramArg  = 4096
)

// Same reports whether two destinations run the same thing.
func (c ProgramConfig) Same(o ProgramConfig) bool {
	if c.Path != o.Path || c.timeout() != o.timeout() || len(c.Args) != len(o.Args) {
		return false
	}
	for i := range c.Args {
		if c.Args[i] != o.Args[i] {
			return false
		}
	}
	return true
}

func (c ProgramConfig) timeout() time.Duration {
	sec := c.TimeoutSec
	if sec <= 0 {
		sec = DefaultProgramTimeout
	}
	return time.Duration(min(sec, MaxProgramTimeout)) * time.Second
}

// ValidateProgram says what is wrong with a program destination as it is
// written, whether or not the file is there.
func ValidateProgram(c ProgramConfig) error {
	switch {
	case strings.TrimSpace(c.Path) == "":
		return errors.New("no program is given")
	case !filepath.IsAbs(c.Path):
		return fmt.Errorf("%s is not a whole path: give the program's from the root", c.Path)
	case c.TimeoutSec < 0 || c.TimeoutSec > MaxProgramTimeout:
		return fmt.Errorf("a program may take between 1 and %d seconds", MaxProgramTimeout)
	case len(c.Args) > maxProgramArgs:
		return fmt.Errorf("a program is given %d arguments at most", maxProgramArgs)
	}
	for _, a := range append([]string{c.Path}, c.Args...) {
		if len(a) > maxProgramArg || strings.ContainsAny(a, "\x00\r\n") {
			return errors.New("the program's path and each of its arguments are one line, of 4096 characters at most")
		}
	}
	return nil
}

// ProgramInput is what a program reads on its standard input, as JSON: the
// alert, what a notification carried, and the alerts of a message that gathers
// several. The names are a promise, like the webhook's.
type ProgramInput struct {
	Event    events.Event   `json:"event"`
	Subject  string         `json:"subject"`
	Body     string         `json:"body"`
	Varbinds []snmp.Varbind `json:"varbinds,omitempty"`
	// Alerts are the ones gathered, and More how many others there were.
	Alerts []events.Event `json:"alerts,omitempty"`
	More   int            `json:"more,omitempty"`
	// Test is there when nothing happened: somebody pressed a button.
	Test   bool   `json:"test,omitempty"`
	Sender string `json:"sender"`
}

// NewProgramInput is what a program is told of an event, with the text every
// other destination would be sent.
func NewProgramInput(e events.Event) ProgramInput {
	e.OID = bareOID(e.OID)
	in := ProgramInput{Event: e, Sender: "SnmpLens"}
	in.Subject, in.Body = RenderFor(SinkConfig{Kind: SinkProgram}, e)
	return in
}

// String is the input as it is written.
func (in ProgramInput) String() string {
	b, err := json.Marshal(in)
	if err != nil {
		return "{}" // every field of it can be written: an event came out of JSON
	}
	return string(b)
}

// programVariables are the template variables a program finds in its
// environment, by the name each has there. The list a message gathers is on the
// standard input: a variable is one line.
var programVariables = []struct{ env, name string }{
	{"SEVERITY", "severity"}, {"CATEGORY", "category"}, {"KIND", "kind"}, {"STATE", "state"},
	{"SOURCE", "source"}, {"OID", "oid"}, {"IF_INDEX", "params.ifIndex"}, {"VALUE", "value"},
	{"SUMMARY", "summary"}, {"TIME", "ts"},
	{"STARTED_AT", "startedAt"}, {"ENDED_AT", "endedAt"}, {"DURATION", "duration"}, {"COUNT", "count"},
	{"SESSION", "sessionName"}, {"ID", "id"}, {"INCIDENT", "corrId"}, {"DESTINATION", "sinkName"},
}

// ProgramVariables are the names a program finds in its environment.
func ProgramVariables() []string {
	names := make([]string, len(programVariables))
	for i, v := range programVariables {
		names[i] = program.Prefix + v.env
	}
	return names
}

// ProgramSink runs a program for each alert.
type ProgramSink struct {
	Name   string
	Config ProgramConfig
	// Allowed says why this path is not to be run here, nil when anything the
	// person chose may be: the system service has rules of its own.
	Allowed func(path string) error
	// Test tells the program that nothing happened.
	Test bool
}

func (p ProgramSink) Send(e events.Event, subject, body string) error {
	_, err := p.SendSaying(e, subject, body)
	return err
}

// SendSaying runs the program and gives what it printed.
func (p ProgramSink) SendSaying(e events.Event, _, body string) (string, error) {
	if p.Allowed != nil {
		if err := p.Allowed(p.Config.Path); err != nil {
			return "", notAllowed{err}
		}
	}
	res, err := program.Run(program.Command{
		Path: p.Config.Path, Args: p.Config.Args, Env: p.environment(e),
		Stdin: []byte(body), Timeout: p.Config.timeout(),
	})
	return res.Output, err
}

func (p ProgramSink) environment(e events.Event) []string {
	var env []string
	e.OID = bareOID(e.OID)
	for _, v := range programVariables {
		if value, _ := resolveVariable(e, p.Name, v.name); value != "" {
			env = append(env, program.Var(v.env, value))
		}
	}
	if p.Test {
		env = append(env, program.Var("TEST", "1"))
	}
	return env
}

func (p ProgramSink) Describe() string { return "program " + p.Config.Path }

// notAllowed is a program the supervision will not run whoever asks.
type notAllowed struct{ error }

func (e notAllowed) Unwrap() error { return e.error }
func (notAllowed) Permanent() bool { return true }
