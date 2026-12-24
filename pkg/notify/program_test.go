package notify

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/program"
)

// answeringSink is one whose destination says something back.
type answeringSink struct {
	fakeSink
	says []string
}

func (s *answeringSink) SendSaying(events.Event, string, string) (string, error) {
	said := s.says[0]
	s.says = s.says[1:]
	if said == "no" {
		return said, errors.New("no")
	}
	return said, nil
}

func TestWhatADestinationAnsweredIsKept(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(1, 0), queued(2, 0)}}
	sink := &answeringSink{says: []string{"no", "ticket 42"}}
	NewDispatcher(q, func(string) (Sink, bool) { return sink, true }, time.Hour).Drain()
	if q.outputs[1] != "no" || q.outputs[2] != "ticket 42" || len(q.failed) != 1 || !slices.Equal(q.sent, []int64{2}) {
		t.Errorf("%v, failed %v, sent %v", q.outputs, q.failed, q.sent)
	}
	if sink.sent != 0 {
		t.Error("it was sent twice")
	}
}

func TestAProgramIsCheckedAsItIsWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notify")
	good := []ProgramConfig{{Path: path}, {Path: path, Args: []string{"--a", "", "two words"}, TimeoutSec: MaxProgramTimeout}}
	bad := []ProgramConfig{{}, {Path: " "}, {Path: "notify"}, {Path: path, TimeoutSec: -1}, {Path: path, TimeoutSec: MaxProgramTimeout + 1},
		{Path: path, Args: []string{"a\x00b"}}, {Path: path, Args: []string{"a\nb"}}, {Path: path, Args: []string{strings.Repeat("a", maxProgramArg+1)}},
		{Path: path, Args: make([]string, maxProgramArgs+1)}}
	for _, c := range good {
		if err := ValidateProgram(c); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, c := range bad {
		if ValidateProgram(c) == nil {
			t.Errorf("%.200s was let through", fmt.Sprint(c))
		}
	}
	if !(ProgramConfig{Path: path}).Same(ProgramConfig{Path: path, TimeoutSec: DefaultProgramTimeout}) {
		t.Error("the time limit it has anyway makes it another")
	}
	if (ProgramConfig{Path: path, Args: []string{"a b"}}).Same(ProgramConfig{Path: path, Args: []string{"a", "b"}}) {
		t.Error("two arguments are not one")
	}
}

// Every name a program is promised is a variable there is, given once.
func TestAProgramsVariablesExist(t *testing.T) {
	names := ProgramVariables()
	for i, v := range programVariables {
		if _, known := resolveVariable(events.Event{}, "", v.name); !known {
			t.Errorf("%s is no variable", v.name)
		}
		if slices.Contains(names[:i], names[i]) || !strings.HasPrefix(names[i], program.Prefix) {
			t.Errorf("%s", names[i])
		}
	}
}

// What cannot run is given up at once, and never tried for half an hour.
func TestAProgramThatIsGoneIsNotRetried(t *testing.T) {
	sink := ProgramSink{Config: ProgramConfig{Path: filepath.Join(t.TempDir(), "gone.exe")}}
	if err := sink.Send(events.Event{ID: "1"}, "", "{}"); err == nil || !Permanent(err) {
		t.Errorf("%v", err)
	}
	if err := (&program.Exited{Code: 1}); Permanent(err) {
		t.Error("a program that failed once is given up")
	}
	if err := (&program.TooLong{}); Permanent(err) || !unreachable(err) {
		t.Error("one that takes too long is a destination that does not answer")
	}
	if exe, err := os.Executable(); err == nil {
		sink.Config.Path, sink.Allowed = exe, func(string) error { return errors.New("not here") }
		if err := sink.Send(events.Event{ID: "1"}, "", "{}"); err == nil || !Permanent(err) || err.Error() != "not here" {
			t.Errorf("%v", err)
		}
	}
}
