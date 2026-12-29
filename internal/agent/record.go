package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"SnmpLens/pkg/datadir"
)

// LogName is the record's name in the SnmpLens configuration directory, one
// JSON object a line, the oldest first; the calls before the last rotation are
// in LogName + ".1".
const LogName = "agent-log.jsonl"

// maxLog is the size past which the record starts a new file, so that it
// never holds more than twice that.
const maxLog = 2 << 20

// The outcomes of a call.
const (
	Answered = "ok"
	// Failed is a call that was allowed and got no answer.
	Failed = "error"
	// Refused is a call for what the person did not allow.
	Refused = "refused"
)

// Call is one call an agent made: what it asked, of what, and what became of
// it — never the values that came back.
type Call struct {
	Time time.Time `json:"time"`
	// Client is the program that called, as it names itself.
	Client string `json:"client,omitempty"`
	Tool   string `json:"tool"`
	// Target is the device asked, empty for a question about the MIBs.
	Target string `json:"target,omitempty"`
	// Asked is what was asked: the OIDs, or the words searched for.
	Asked   string `json:"asked,omitempty"`
	Outcome string `json:"outcome"`
	// Error is why, when it was not answered.
	Error  string `json:"error,omitempty"`
	Millis int64  `json:"ms"`
}

// Record adds a call to the record. Several agents may run at once, each a
// process of its own: a line is written in one append.
func Record(dir string, c Call) error {
	line, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, LogName)
	if info, err := os.Stat(path); err == nil && info.Size() > maxLog {
		// Two processes may both decide to: the second finds a short file, or
		// none, and at worst moves a few lines over the older calls.
		if err := datadir.Replace(path, path+".1"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Recent is the newest n calls, the newest first. A line that does not parse
// is passed over.
func Recent(dir string, n int) ([]Call, error) {
	var calls []Call
	for _, name := range []string{LogName, LogName + ".1"} {
		read, err := readCalls(filepath.Join(dir, name))
		if err != nil {
			return calls, err
		}
		slices.Reverse(read)
		calls = append(calls, read...)
		if len(calls) >= n {
			return calls[:n], nil
		}
	}
	return calls, nil
}

func readCalls(path string) ([]Call, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Call
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var c Call
		if json.Unmarshal(lines.Bytes(), &c) == nil && c.Tool != "" {
			out = append(out, c)
		}
	}
	return out, lines.Err()
}
