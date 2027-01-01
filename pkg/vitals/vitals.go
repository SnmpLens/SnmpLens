// Package vitals is what SnmpLens costs the computer it runs on: the processor and the memory
// of each of its processes, those of the whole computer beside them, and the room its files
// take. It reads what the system says, keeps nothing, and a figure the system does not give is
// absent rather than zero.
package vitals

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a process of SnmpLens was started for, as its command line says.
const (
	Window   = "window"
	Headless = "headless"
	Service  = "service"
	Agent    = "mcp"
	Server   = "server"
	Command  = "command"
)

// Process is one process, at one moment. What the system would not say is nil.
type Process struct {
	PID  int    `json:"pid"`
	Mode string `json:"mode"`
	// Started is when it began, and CPU how long it has had a processor since, every
	// core together.
	Started *int64         `json:"started,omitempty"` // in milliseconds since 1970
	CPU     *time.Duration `json:"cpu,omitempty"`
	// Memory is what it holds of the computer's memory: neither what it has reserved nor
	// what Go counts as its own.
	Memory *uint64 `json:"memory,omitempty"`
}

// Machine is the whole computer, at one moment.
type Machine struct {
	Cores int `json:"cores"`
	// Busy and Total are the time its cores worked, and the time there was, since it was
	// started: what is between two readings says how busy it is.
	Busy  *time.Duration `json:"busy,omitempty"`
	Total *time.Duration `json:"total,omitempty"`
	// Used is what is not available to a program that would ask for it.
	Memory *uint64 `json:"memory,omitempty"`
	Used   *uint64 `json:"used,omitempty"`
}

// Reading is all of it, at one moment.
type Reading struct {
	At        time.Time `json:"at"`
	Machine   Machine   `json:"machine"`
	Processes []Process `json:"processes"`
}

// ModeOf is what a process started with these arguments is for, its own name left out.
func ModeOf(args []string) string {
	for i, a := range args {
		switch a {
		case "--headless", "-headless":
			return Headless
		case "ui", "webview":
			return Window
		case "mcp":
			return Agent
		case "server":
			// Any other word is an errand: a backup, an account.
			for j := i + 1; j < len(args); j++ {
				if word(args, j) {
					return Command
				}
			}
			return Server
		case "service":
			if i+1 < len(args) && args[i+1] == "run" {
				return Service
			}
			return Command
		}
		if word(args, i) {
			return Command
		}
	}
	return Window
}

// word reports whether an argument is one of its own, neither a flag nor what a flag is given.
func word(args []string, i int) bool {
	return !strings.HasPrefix(args[i], "-") && (i == 0 || !strings.HasPrefix(args[i-1], "--") || strings.Contains(args[i-1], "="))
}

// ours reports whether a program of this name is a copy of SnmpLens: this one, or another
// that is kept beside it under a longer name.
func ours(path string) bool {
	// Linux says so of a copy that was replaced while it runs, as an update does.
	path = strings.TrimSuffix(path, " (deleted)")
	return strings.HasPrefix(strings.ToLower(filepath.Base(strings.ReplaceAll(path, `\`, "/"))), "snmplens")
}

// argumentsIn reads a command line as macOS keeps it: how many arguments there are, the path
// of the program, then each of them, the program's name among them.
func argumentsIn(b []byte) []string {
	if len(b) < 4 {
		return nil
	}
	n := int(binary.LittleEndian.Uint32(b))
	_, rest, _ := bytes.Cut(b[4:], []byte{0})
	rest = bytes.TrimLeft(rest, "\x00")
	var out []string
	for ; n > 0 && len(rest) > 0; n-- {
		var a []byte
		a, rest, _ = bytes.Cut(rest, []byte{0})
		out = append(out, string(a))
	}
	return out
}

// Reader reads the processes again and again. Looking for them goes through every process of
// the computer, so it is done now and then, and those found are read each time.
type Reader struct {
	found  []Process
	looked time.Time
}

// lookEvery is how often the processes are looked for.
const lookEvery = 10 * time.Second

// Read reads this account's processes of SnmpLens, this one among them whatever it is called,
// and the computer.
func (r *Reader) Read() Reading {
	now := time.Now()
	if r.looked.IsZero() || now.Sub(r.looked) >= lookEvery {
		r.found, r.looked = find(), now
		if me := os.Getpid(); !slices.ContainsFunc(r.found, func(p Process) bool { return p.PID == me }) {
			r.found = append(r.found, Process{PID: me})
		}
	}
	out := Reading{At: now, Machine: machine()}
	for _, p := range r.found {
		if p.PID == os.Getpid() {
			out.Processes = append(out.Processes, Self())
			continue
		}
		is, there := read(p.PID)
		if !there || is.Started != nil && !same(is.Started, p.Started) {
			continue // it is gone, and its number may be another's
		}
		is.Mode = p.Mode
		out.Processes = append(out.Processes, is)
	}
	return out
}

// Self is this process.
func Self() Process {
	p, _ := read(os.Getpid())
	p.PID, p.Mode = os.Getpid(), ModeOf(os.Args[1:])
	return p
}

// Size writes a number of bytes as it is read: 212 MiB, 1.8 GiB.
func Size(n uint64) string {
	v, units := float64(n), []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for ; v >= 1024 && i < len(units)-1; i++ {
		v /= 1024
	}
	// A tenth of a gibibyte is a hundred mebibytes, and that of a mebibyte nothing.
	digits := 0
	if i > 2 && v < 100 {
		digits = 1
	}
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', digits, 64), ".0") + " " + units[i]
}

func known[T any](v T) *T { return &v }
