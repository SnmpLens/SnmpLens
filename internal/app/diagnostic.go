package app

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/flatpak"
	"SnmpLens/pkg/updater"
	"SnmpLens/pkg/vitals"
)

// What SnmpLens costs the computer it runs on, what it does for it and what it keeps there: the
// Diagnostic of the settings, and the agent's (design/diagnostic.md). It is read while it is
// looked at, kept nowhere, and always of this computer, a server's included for nothing.

// vitalsReader reads the processes, for whoever asks one after the other.
type vitalsReader struct {
	mu sync.Mutex
	vitals.Reader
}

// Diagnosis is what is read now and then, the processes being read more often.
type Diagnosis struct {
	// Work is what the supervision does, nil when there is none to say: Elsewhere says that
	// it is a server's, and Why what went wrong otherwise.
	Work      *engine.Work `json:"work,omitempty"`
	Elsewhere bool         `json:"elsewhere,omitempty"`
	Why       string       `json:"why,omitempty"`
	Kept      Kept         `json:"kept"`
}

// Kept is the room SnmpLens takes on the disk.
type Kept struct {
	// Dir is this account's directory, which is where everything is unless a service
	// supervises: its database is then in a directory of its own, and counted all the same.
	Dir   string `json:"dir"`
	Bytes uint64 `json:"bytes"`
	// Measures is the database, MIBs the files and the index, and Backups what was put
	// aside: of the configuration, of the MIBs, of a database.
	Measures vitals.Part `json:"measures"`
	MIBs     vitals.Part `json:"mibs"`
	Backups  vitals.Part `json:"backups"`
	Other    vitals.Part `json:"other"`
	// Modules is how many files the MIB folder has.
	Modules int `json:"modules"`
	// Partial is true when there is more than was counted in the time it was given.
	Partial bool `json:"partial,omitempty"`
	Files   int  `json:"files"`
	// Free is the room left where the measures are written, nil when it cannot be known.
	Free *uint64 `json:"free,omitempty"`
	// Days is how long the readings are kept, 0 for ever.
	Days int `json:"days"`
	// Unread is true when the directory could not be read at all.
	Unread bool `json:"unread,omitempty"`
}

// The parts of the directory, by what the first element of a path is.
const (
	partMeasures = "measures"
	partMibs     = "mibs"
	partIndex    = "index"
	partBackups  = "backups"
	partOther    = "other"
)

func partOf(path string) string {
	first, _, _ := strings.Cut(path, "/")
	switch {
	case slices.Contains(engine.DatabaseFiles, first):
		return partMeasures
	case first == "mibs":
		return partMibs
	case first == "mib-index":
		return partIndex
	case first == backupSubdir, first == mibBackupDirName, strings.HasPrefix(first, "monitoring.db."):
		return partBackups
	}
	return partOther
}

// keptIn weighs a directory.
func keptIn(dir string) Kept {
	k := Kept{Dir: dir}
	w, err := vitals.Weigh(dir, partOf)
	if err != nil {
		k.Unread = true
		return k
	}
	k.Bytes, k.Files, k.Partial = w.Bytes, w.Files, w.Partial
	k.Measures, k.MIBs, k.Backups, k.Other = w.Parts[partMeasures], w.Parts[partMibs], w.Parts[partBackups], w.Parts[partOther]
	k.Modules = k.MIBs.Files
	index := w.Parts[partIndex]
	k.MIBs.Bytes, k.MIBs.Files, k.MIBs.Unread = k.MIBs.Bytes+index.Bytes, k.MIBs.Files+index.Files, k.MIBs.Unread || index.Unread
	if free, ok := vitals.Free(dir); ok {
		k.Free = &free
	}
	return k
}

// with adds what a supervision elsewhere on this computer keeps in a directory of its own.
func (k Kept) with(w *engine.Work) Kept {
	if w == nil {
		return k
	}
	if w.Free != nil {
		k.Free = w.Free
	}
	if w.Kept != nil && filepath.Clean(w.Dir) != filepath.Clean(k.Dir) {
		k.Bytes += *w.Kept
		k.Measures.Bytes += *w.Kept
	}
	return k
}

// Vitals reads the processes of SnmpLens on this computer, and the computer.
func (l *Lifecycle) Vitals() vitals.Reading {
	a := l.a
	a.vitals.mu.Lock()
	r := a.vitals.Read()
	a.vitals.mu.Unlock()
	if a.team != nil {
		return r // the supervision is another computer's
	}
	a.svc.mu.Lock()
	drives, reason := a.svc.client != nil, a.svc.reason
	a.svc.mu.Unlock()
	switch {
	case drives:
		p, err := a.host.SupervisionVitals()
		if err != nil {
			p = vitals.Process{}
		}
		p.Mode = vitals.Service
		r.Processes = append(r.Processes, p)
	case !ownsSupervision(reason):
		// It runs, and this window may not ask it: it is not left out.
		r.Processes = append(r.Processes, vitals.Process{Mode: vitals.Service})
	}
	return r
}

// Diagnosis reads what the supervision does, and weighs what is kept. It takes up to three
// seconds over a directory somebody filled.
func (l *Lifecycle) Diagnosis() Diagnosis {
	a := l.a
	d := Diagnosis{Kept: keptIn(a.dataDir), Elsewhere: a.team != nil}
	d.Kept.Days = a.generalSettings().RetentionDays
	if d.Elsewhere {
		return d
	}
	w, err := a.host.SupervisionWork()
	if err != nil {
		d.Why = err.Error()
		return d
	}
	d.Work, d.Kept = &w, d.Kept.with(&w)
	return d
}

// --- The text that is copied ---

// Report writes all of it for whoever helps: in English, whatever the window speaks, and with
// no address, no name and no identifier of anything, since it holds none.
func (d Diagnosis) Report(c vitals.Costs) string {
	var b strings.Builder
	line := func(head, format string, args ...any) {
		fmt.Fprintf(&b, "%-17s%s\n", head, fmt.Sprintf(format, args...))
	}

	system := runtime.GOOS + "/" + runtime.GOARCH
	if name := vitals.System(); name != "" {
		system += " (" + name + ")"
	}
	if flatpak.Sandboxed() {
		system += ", in a Flatpak"
	}
	fmt.Fprintf(&b, "SnmpLens %s, %s\n", updater.Version, system)
	if !c.At.IsZero() {
		fmt.Fprintf(&b, "Measured for %s, until %s\n", upFor(c.At.Sub(c.Since)), c.At.UTC().Format("2006-01-02 15:04 UTC"))
	}
	b.WriteString("\n")
	share := func(v *float64) string {
		if v == nil {
			return "unknown"
		}
		return fmt.Sprintf("%.1f %%", *v)
	}
	size := func(v *uint64) string {
		if v == nil {
			return "unknown"
		}
		return vitals.Size(*v)
	}
	row := func(name string, r vitals.Row) {
		up := "unknown"
		if r.Started != nil {
			up = upFor(c.At.Sub(time.UnixMilli(*r.Started)))
		}
		if n := len(r.PIDs); n > 1 && r.Mode != "" {
			name = fmt.Sprintf("%s, %d", name, n)
		}
		fmt.Fprintf(&b, "  %-15s%-9s%-9s%-9s%-9s%-10s%s\n", name, up, share(r.Share), share(r.Peak), share(r.Average), size(r.Memory), size(r.PeakMemory))
	}
	if len(c.Rows) > 0 {
		fmt.Fprintf(&b, "%-17s%-9s%-9s%-9s%-9s%-10s%s\n", "Processes", "up", "cpu", "peak", "average", "memory", "peak")
		for _, r := range c.Rows {
			row(r.Mode, r)
		}
		if t := c.Total; t != nil {
			fmt.Fprintf(&b, "  %-15s%-9s%-9s%-9s%-9s%-10s%s\n", "all", "", share(t.Share), share(t.Peak), share(t.Average), size(t.Memory), size(t.PeakMemory))
		}
	}
	memory := "memory unknown"
	if c.Machine.Used != nil && c.Machine.Memory != nil {
		memory = "memory " + vitals.Size(*c.Machine.Used) + " of " + vitals.Size(*c.Machine.Memory)
	}
	busy := "cpu unknown"
	if c.Busy != nil {
		busy = "cpu " + share(c.Busy)
	}
	line("Computer", "%d cores (100 %% is all of them)", c.Machine.Cores)
	line("", "%s, %s", busy, memory)
	b.WriteString("\n")

	switch w := d.Work; {
	case d.Elsewhere:
		line("Supervision", "a server's")
	case w == nil:
		line("Supervision", "unknown")
	default:
		line("Supervision", "%d devices, %.0f values a minute, %d of %d sessions late", w.Devices, w.PerMinute, w.Late, w.Sessions)
		traps := "not listening for traps"
		if w.Listening || w.Traps > 0 {
			traps = fmt.Sprintf("%d traps in the last hour", w.Traps)
			if w.Traps >= engine.MostTraps {
				traps = "more than " + traps
			}
		}
		line("", "%s, %d alerts to send, %d held by their rule", traps, w.Owed, w.Held)
	}
	k := d.Kept
	if k.Unread {
		line("Kept", "unknown, in %s", without(k.Dir))
		return b.String()
	}
	total, free := vitals.Size(k.Bytes), "free room unknown"
	if k.Partial {
		total = "more than " + total
	}
	if k.Free != nil {
		free = vitals.Size(*k.Free) + " free"
	}
	line("Kept", "%s in %s, %s", total, without(k.Dir), free)
	part := func(name string, p vitals.Part) string {
		if p.Unread {
			return name + " unknown"
		}
		return name + " " + vitals.Size(p.Bytes)
	}
	line("", "%s, %s (%d files)", part("database", k.Measures), part("MIBs", k.MIBs), k.Modules)
	line("", "%s, %s", part("backups", k.Backups), part("other", k.Other))
	if k.Days > 0 {
		line("", "readings are kept %d days", k.Days)
	} else {
		line("", "readings are kept for ever")
	}
	return b.String()
}

// upFor is a length as it is read in a table: 2h14m, 12d3h.
func upFor(d time.Duration) string {
	d = max(d, 0)
	days, hours, minutes := int(d/(24*time.Hour)), int(d/time.Hour)%24, int(d/time.Minute)%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm%ds", minutes, int(d/time.Second)%60)
	}
	return fmt.Sprintf("%ds", int(d/time.Second))
}

// without is a path with nobody's name in it: the home directory is ~, and the account's name
// elsewhere, in a directory somebody chose, is left out.
func without(path string) string {
	path = filepath.Clean(path)
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != string(filepath.Separator) {
		if below, err := filepath.Rel(home, path); err == nil && below != ".." && !strings.HasPrefix(below, ".."+string(filepath.Separator)) {
			path = filepath.Join("~", below)
		}
	}
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username[strings.LastIndex(u.Username, `\`)+1:]
	}
	parts := strings.Split(path, string(filepath.Separator))
	for i, p := range parts {
		if name != "" && strings.EqualFold(p, name) {
			parts[i] = "…"
		}
	}
	return strings.Join(parts, string(filepath.Separator))
}
