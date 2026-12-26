package logs

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Format is how a line is written.
type Format string

const (
	// Text is for whoever reads it: the time, the level, what is said, and name=value.
	Text Format = "text"
	// JSON has each line be an object.
	JSON Format = "json"
	// Journald has each begin with its priority, which journald reads and takes out, and
	// leaves the date to it.
	Journald Format = "journald"
)

// Options is how the log of a service is written.
type Options struct {
	Out io.Writer
	// Level is the least that is said.
	Level slog.Level
	// Format is Text for "".
	Format Format
	// Keep is how many of the newest are kept (Newest).
	Keep int
}

// Line is one thing that was said.
type Line struct {
	// Seq numbers the lines since the service started.
	Seq   int64      `json:"seq"`
	At    time.Time  `json:"at"`
	Level slog.Level `json:"level"`
	Text  string     `json:"text"`
	// With is what it was said of, as name=value.
	With string `json:"with,omitempty"`
}

// Log is the log of a service. It is a slog.Handler: what is said by slog, and by the log
// package once slog.SetDefault was given it, is written by it.
type Log struct {
	o Options
	// object is what writes a line that is an object, nil for the other formats.
	object slog.Handler
	// with is what a logger made of this one says of each line.
	with string
	*kept
}

// kept is what a log and those made of it share.
type kept struct {
	mu    sync.Mutex
	seq   int64
	lines []Line // the oldest at next once it is full
	next  int
	also  func(Line)
}

// New makes a log.
func New(o Options) *Log {
	l := &Log{o: o, kept: &kept{lines: make([]Line, 0, o.Keep)}}
	if o.Format == JSON {
		l.object = slog.NewJSONHandler(o.Out, &slog.HandlerOptions{Level: o.Level})
	}
	return l
}

// Level is the least that is said, and Kept how many lines are kept.
func (l *Log) Level() slog.Level { return l.o.Level }
func (l *Log) Kept() int         { return l.o.Keep }

// Also has each line be given to do as well, which must not wait nor say anything itself.
func (l *Log) Also(do func(Line)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.also = do
}

func (l *Log) Enabled(_ context.Context, level slog.Level) bool { return level >= l.o.Level }

func (l *Log) Handle(ctx context.Context, r slog.Record) error {
	var with strings.Builder
	with.WriteString(l.with)
	r.Attrs(func(a slog.Attr) bool {
		about(&with, a)
		return true
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	line := Line{Seq: l.seq, At: r.Time, Level: r.Level, Text: r.Message, With: with.String()}
	if len(l.lines) < l.o.Keep {
		l.lines = append(l.lines, line)
	} else if l.o.Keep > 0 {
		l.lines[l.next] = line
		l.next = (l.next + 1) % l.o.Keep
	}
	if l.also != nil {
		l.also(line)
	}
	if l.object != nil {
		return l.object.Handle(ctx, r)
	}
	_, err := io.WriteString(l.o.Out, line.written(l.o.Format))
	return err
}

// broken are the line breaks of what is said, which would begin a line of their own.
var broken = strings.NewReplacer("\n", `\n`, "\r", `\r`)

func (l Line) String() string { return strings.TrimSpace(broken.Replace(l.Text) + " " + l.With) }

func (l Line) written(as Format) string {
	if as == Journald {
		return fmt.Sprintf("<%d>%s\n", Severity(l.Level), l)
	}
	return fmt.Sprintf("%s %-5s %s\n", l.At.Format("2006-01-02T15:04:05.000Z07:00"), l.Level, l)
}

func (l *Log) WithAttrs(attrs []slog.Attr) slog.Handler {
	var with strings.Builder
	with.WriteString(l.with)
	for _, a := range attrs {
		about(&with, a)
	}
	made := &Log{o: l.o, object: l.object, with: with.String(), kept: l.kept}
	if made.object != nil {
		made.object = made.object.WithAttrs(attrs)
	}
	return made
}

// WithGroup is not used by SnmpLens: what is said in a group is said as without one, but where
// a line is an object.
func (l *Log) WithGroup(name string) slog.Handler {
	made := &Log{o: l.o, object: l.object, with: l.with, kept: l.kept}
	if made.object != nil {
		made.object = made.object.WithGroup(name)
	}
	return made
}

// about writes one name=value, as slog.TextHandler does.
func about(to *strings.Builder, a slog.Attr) {
	if a.Equal(slog.Attr{}) {
		return
	}
	if to.Len() > 0 {
		to.WriteByte(' ')
	}
	v := a.Value.Resolve().String()
	if v == "" || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r == '=' || r == '"' || r == 0x7f }) {
		v = fmt.Sprintf("%q", v)
	}
	to.WriteString(a.Key + "=" + v)
}

// Question is what somebody wants of the lines that are kept.
type Question struct {
	// Before is the number of a line, for those that come before it, 0 for the newest.
	Before int64 `json:"before,omitempty"`
	// Level is the least they are.
	Level slog.Level `json:"level"`
	// Text is what they hold.
	Text string `json:"text,omitempty"`
	Most int    `json:"most,omitempty"`
}

// Newest is what answers a question, the newest first.
func (l *Log) Newest(q Question) (list []Line) {
	want := strings.ToLower(strings.TrimSpace(q.Text))
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.lines {
		n := (l.next - 1 - i + 2*len(l.lines)) % len(l.lines)
		line := l.lines[n]
		if line.Level < q.Level || q.Before > 0 && line.Seq >= q.Before || want != "" && !strings.Contains(strings.ToLower(line.Text+" "+line.With), want) {
			continue
		}
		if list = append(list, line); q.Most > 0 && len(list) == q.Most {
			break
		}
	}
	return list
}

// Severity is what syslog and journald call a level (RFC 5424, 6.2.1).
func Severity(l slog.Level) int {
	switch {
	case l >= slog.LevelError:
		return 3
	case l >= slog.LevelWarn:
		return 4
	case l >= slog.LevelInfo:
		return 6
	}
	return 7
}
