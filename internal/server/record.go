package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Record is who did what: who came in, what was changed, what was written to a device,
// and who was not let in. Never a value: a record is read by more people than what it
// is about. One JSON object a line, the newest last.
//
// Those who were not let in are apart: whoever guesses passwords could otherwise have
// all the rest leave the record.
type Record struct {
	dir string
	mu  sync.Mutex
	f   [2]*os.File
}

// The two parts of a record, by their files.
var recordFiles = [2]string{done: "record.jsonl", turnedAway: "turned-away.jsonl"}

const (
	done = iota
	turnedAway
)

// Done is one thing somebody did, or was refused.
type Done struct {
	At time.Time `json:"at"`
	// Who is the account, as it was typed when nobody has it, and From where they
	// were.
	Who  string `json:"who,omitempty"`
	From string `json:"from,omitempty"`
	// What is what they did, by the name a window has words for ("session.stop"),
	// and About what it was done to.
	What  string `json:"what"`
	About string `json:"about,omitempty"`
	// Error is why it was not done.
	Error string `json:"error,omitempty"`
}

// maxRecord is the size past which another file is begun, and keptRecords how many of
// those before it stay.
var maxRecord int64 = 8 << 20

const (
	keptRecords = 4
	// maxAbout bounds one line.
	maxAbout = 500
)

// OpenRecord is the record kept in dir.
func OpenRecord(dir string) *Record { return &Record{dir: dir} }

func (r *Record) path(part, old int) string {
	p := filepath.Join(r.dir, recordFiles[part])
	if old > 0 {
		p += "." + strconv.Itoa(old)
	}
	return p
}

// Add writes one down. What cannot be written is in the log at least.
func (r *Record) Add(d Done) { r.add(done, d) }

// TurnedAway writes down that somebody was not let in.
func (r *Record) TurnedAway(d Done) { r.add(turnedAway, d) }

func (r *Record) add(part int, d Done) {
	if d.At.IsZero() {
		d.At = time.Now()
	}
	d.At = d.At.UTC().Truncate(time.Millisecond)
	d.About = shortened(d.About, maxAbout)
	line, err := json.Marshal(d)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.write(part, append(line, '\n')); err != nil {
		log.Printf("server: the record cannot be written: %v: %s", err, line)
	}
}

func shortened(s string, most int) string {
	if rs := []rune(s); len(rs) > most {
		return string(rs[:most-1]) + "…"
	}
	return s
}

func (r *Record) write(part int, line []byte) error {
	if f := r.f[part]; f != nil {
		if info, err := f.Stat(); err != nil || info.Size() > maxRecord {
			f.Close()
			r.f[part] = nil
			for i := keptRecords; i > 0; i-- {
				if err := os.Rename(r.path(part, i-1), r.path(part, i)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
	}
	if r.f[part] == nil {
		f, err := os.OpenFile(r.path(part, 0), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		r.f[part] = f
	}
	_, err := r.f[part].Write(line)
	return err
}

// Close lets go of the files.
func (r *Record) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, f := range r.f {
		if f != nil {
			f.Close()
			r.f[i] = nil
		}
	}
}

// Newest are the n last that keep says yes to, the newest first.
func (r *Record) Newest(n int, keep func(Done) bool) ([]Done, error) {
	out := []Done{}
	var failed error
	for part := range recordFiles {
		found := 0
		for old := 0; old <= keptRecords && found < n; old++ {
			list, err := r.read(part, old)
			failed = errors.Join(failed, err)
			for _, d := range slices.Backward(list) {
				if found < n && keep(d) {
					out = append(out, d)
					found++
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Done) int { return b.At.Compare(a.At) })
	return out[:min(n, len(out))], failed
}

func (r *Record) read(part, old int) ([]Done, error) {
	f, err := os.Open(r.path(part, old))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Done
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var d Done
		if json.Unmarshal(lines.Bytes(), &d) == nil && d.What != "" {
			out = append(out, d)
		}
	}
	return out, lines.Err()
}
