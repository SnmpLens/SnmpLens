package engine

import (
	"os"
	"path/filepath"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/vitals"
)

// Work is what a supervision does and what it keeps, for who asks whether SnmpLens is what
// loads a computer (the Diagnostic of the settings).
type Work struct {
	monitor.Load
	// Traps is how many were received in the last hour, and at most MostTraps.
	Traps     int  `json:"traps"`
	Listening bool `json:"listening"`
	// Owed is how many alerts are to be sent and were not yet, and Held how many a rule's
	// pace holds for now.
	Owed int `json:"owed"`
	Held int `json:"held"`
	// Kept is the size of the database, and Free the room left on its disk. Nil when it
	// cannot be known.
	Kept *uint64 `json:"kept,omitempty"`
	Free *uint64 `json:"free,omitempty"`
	// Dir is where the supervision keeps what it keeps.
	Dir string `json:"dir"`
}

// MostTraps is where the traps of the last hour stop being counted.
const MostTraps = 10_000

// SupervisionVitals is the process the supervision runs in, as it reads itself: a window is
// not allowed to read the service's, which is another account's.
func (eng *Engine) SupervisionVitals() (vitals.Process, error) { return vitals.Self(), nil }

// SupervisionWork is what it does and what it keeps.
func (eng *Engine) SupervisionWork() (Work, error) {
	w := Work{Listening: eng.TrapListenerRunning(), Dir: eng.dataDir}
	if eng.scheduler != nil {
		w.Load = eng.scheduler.Load()
	}
	if size, ok := databaseSize(eng.dataDir); ok {
		w.Kept = &size
	}
	if free, ok := vitals.Free(eng.dataDir); ok {
		w.Free = &free
	}
	if eng.storage == nil {
		return w, nil
	}
	var err error
	if w.Traps, err = eng.storage.CountSince(events.CategoryTrap, time.Now().Add(-time.Hour), MostTraps); err != nil {
		return w, err
	}
	w.Owed, w.Held, err = eng.storage.Owed()
	return w, err
}

// DatabaseFiles are those the database is made of: SQLite writes in the second what it moves
// to the first now and then.
var DatabaseFiles = []string{"monitoring.db", "monitoring.db-wal", "monitoring.db-shm"}

func databaseSize(dir string) (size uint64, known bool) {
	for _, name := range DatabaseFiles {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
			size, known = size+uint64(info.Size()), true
		}
	}
	return size, known
}
