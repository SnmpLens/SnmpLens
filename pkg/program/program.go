// Package program runs a program a person chose for their alerts, and bounds
// what it may cost: no shell, a time it may take, and as much of what it prints
// as a delivery log keeps.
//
// What it says is written by whoever wrote the program, and what it is told by
// whoever sent a trap: neither is read as anything else than text here.
package program

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"SnmpLens/pkg/flatpak"
)

// Prefix begins the name of every environment variable a program is given.
const Prefix = "SNMPLENS_"

const (
	// maxOutput is how much of what a program prints is kept: the end of it,
	// where a program that fails says why.
	maxOutput = 4 << 10
	// maxValue bounds one environment variable. All of it is on the standard
	// input, which has no such limit.
	maxValue = 2 << 10
	// waitDelay is how long what a program left behind may keep its output open
	// once it has ended.
	waitDelay = 2 * time.Second
)

// Supported reports whether a program can be run from here. A Flatpak sees none
// of the system's programs, and a page has none.
func Supported() bool { return runtime.GOOS != "js" && !flatpak.Sandboxed() }

// Command is a program to run, once.
type Command struct {
	// Path is the whole path of the program: a name alone would be looked for in
	// a PATH nobody sees, which is not the same for a window and for a service.
	Path string
	Args []string
	// Env is added to this process's environment, less what already begins with
	// Prefix there.
	Env []string
	// Stdin is what the program may read; one that does not is none the worse.
	Stdin   []byte
	Timeout time.Duration
}

// Result is what became of a program that ran.
type Result struct {
	// Output is the end of what it printed, on both its outputs as they came.
	Output string
	Took   time.Duration
}

// Cannot is a program that will not run until somebody changes something.
type Cannot struct{ why string }

func (e *Cannot) Error() string { return e.why }

// Permanent says that trying again would change nothing.
func (e *Cannot) Permanent() bool { return true }

func cannot(format string, args ...any) error { return &Cannot{fmt.Sprintf(format, args...)} }

// Exited is a program that ended saying it failed.
type Exited struct {
	Code int
	last string
}

func (e *Exited) Error() string {
	s := fmt.Sprintf("the program ended with code %d", e.Code)
	if e.last != "" {
		s += ": " + e.last
	}
	return s
}

// Permanent is false whatever the program printed: what it says of its failure
// is not for SnmpLens to interpret.
func (e *Exited) Permanent() bool { return false }

// TooLong is a program that was stopped. It is a net.Error, which is how a
// destination that does not answer is told from one that refused.
type TooLong struct{ after time.Duration }

func (e *TooLong) Error() string {
	return fmt.Sprintf("the program was stopped: it had not ended after %s", e.after)
}
func (e *TooLong) Permanent() bool { return false }
func (e *TooLong) Timeout() bool   { return true }
func (e *TooLong) Temporary() bool { return true }

// Check says why a program could not be run, before it is.
func Check(path string) error {
	if !Supported() {
		return cannot("programs cannot be run from here")
	}
	if strings.TrimSpace(path) == "" {
		return cannot("no program is given")
	}
	if !filepath.IsAbs(path) {
		return cannot("%s is not a whole path: give the program's from the root", path)
	}
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return cannot("there is no program at %s", path)
	case errors.Is(err, fs.ErrPermission):
		return cannot("SnmpLens is not allowed to read %s", path)
	case err != nil:
		return err
	case !fi.Mode().IsRegular():
		return cannot("%s is not a program", path)
	}
	return runnable(path)
}

// Run runs a program and waits for its end, or stops it with all it started
// once it has taken too long.
func Run(c Command) (Result, error) {
	if err := Check(c.Path); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	// Its own folder, which is where it expects what is beside it, and never
	// SnmpLens's.
	cmd.Dir = filepath.Dir(c.Path)
	cmd.Env = environment(os.Environ(), c.Env)
	cmd.Stdin = strings.NewReader(string(c.Stdin))
	said := &tail{max: maxOutput}
	cmd.Stdout, cmd.Stderr = said, said
	cmd.WaitDelay = waitDelay

	began := time.Now()
	err := runTree(cmd)
	res := Result{Output: said.text(), Took: time.Since(began)}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil && err != nil:
		return res, &TooLong{c.Timeout}
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// The program ended well. What it left running keeps its output open,
		// which is its own business.
		return res, nil
	case errors.As(err, &exit):
		return res, &Exited{exit.ExitCode(), lastLine(res.Output)}
	case errors.Is(err, fs.ErrNotExist):
		return res, cannot("%s cannot be run: %s", c.Path, missing(c.Path))
	case notOurs(err):
		return res, cannot("%s cannot be run: %v", c.Path, err)
	}
	return res, fmt.Errorf("the program could not be started: %w", err)
}

// missing says what the system did not find when it says that a program which is there is
// not: what reads a script, which its first line names, or a library.
func missing(path string) string {
	head := make([]byte, 256)
	if f, err := os.Open(path); err == nil {
		n, _ := io.ReadFull(f, head)
		f.Close()
		head = head[:n]
	}
	line, _, _ := strings.Cut(string(head), "\n")
	reader, script := strings.CutPrefix(line, "#!")
	switch words := strings.Fields(reader); {
	case !script || len(words) == 0:
		return "a library of the system that it needs is not here"
	case strings.HasSuffix(line, "\r"):
		return "its lines end as Windows ends them, and what its first one names is not found"
	default:
		return words[0] + ", which its first line names to read it, is not here"
	}
}

func environment(own, added []string) []string {
	env := make([]string, 0, len(own)+len(added))
	for _, v := range own {
		if !strings.HasPrefix(strings.ToUpper(v), Prefix) {
			env = append(env, v)
		}
	}
	return append(env, added...)
}

// Var is one environment variable, its value safe to be put in a script's
// command line as scripts do.
func Var(name, value string) string { return Prefix + name + "=" + clean(runtime.GOOS, value) }

// clean takes out of a value what would end the line it is written on: it comes
// from the network. On Windows a script's %VARIABLE% is replaced by its value
// BEFORE the line is read, so what means something on that line goes as well.
func clean(goos, value string) string {
	out := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), r == '\u2028', r == '\u2029', r == utf8.RuneError:
			return ' '
		case goos == "windows" && strings.ContainsRune("\"&|<>^%!()`", r):
			return ' '
		}
		return r
	}, value)
	return strings.TrimSpace(cut(out, maxValue))
}

// cut keeps the beginning of s, whole characters.
func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// tail keeps the end of what is written to it.
type tail struct {
	max  int
	kept []byte
	lost bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.kept = append(t.kept, p...)
	if over := len(t.kept) - t.max; over > 0 {
		t.kept, t.lost = append(t.kept[:0], t.kept[over:]...), true
	}
	return len(p), nil
}

// text is what was kept as it can be shown: its lines, and none of the
// sequences a terminal would act on.
func (t *tail) text() string {
	b := t.kept
	for t.lost && len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	s := escapes.ReplaceAllString(strings.ToValidUTF8(string(b), "\uFFFD"), "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if t.lost {
		s = "…" + s
	}
	return s
}

func lastLine(s string) string {
	s = s[strings.LastIndexByte(s, '\n')+1:]
	return cut(strings.TrimSpace(s), 300)
}
