package app

import (
	"sync"
	"time"

	"SnmpLens/pkg/logs"
)

// The history of the operations is written behind them. Encoding and writing a walk of a hundred
// thousand objects takes two seconds, and nobody waits for that to read what it found. Each is
// written in its turn, and whatever reads the history or takes something out of it waits for
// those that came before, so that it finds what there would have been.

// historyWriter writes the entries one after the other.
type historyWriter struct {
	mu   sync.Mutex
	last *saving
}

// saving is an entry being written: done is closed once it is over, and lost says then that it
// could not be.
type saving struct {
	done chan struct{}
	lost bool
}

// do has write run once all that came before has.
func (h *historyWriter) do(write func() error) *saving {
	s := &saving{done: make(chan struct{})}
	h.mu.Lock()
	before := h.last
	h.last = s
	h.mu.Unlock()
	go func() {
		defer close(s.done)
		if before != nil {
			<-before.done
		}
		if err := write(); err != nil {
			logs.Warnf("history: %v", err)
			s.lost = true
		}
	}()
	return s
}

// written is closed once all that there is to write now has been.
func (h *historyWriter) written() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last == nil {
		none := make(chan struct{})
		close(none)
		return none
	}
	return h.last.done
}

// historyPatience is how long SnmpLens stays for its history when it is closed: the server of a
// team may be far away.
const historyPatience = 10 * time.Second

// settle waits for what is being written, for as long as that.
func (h *historyWriter) settle() {
	select {
	case <-h.written():
	case <-time.After(historyPatience):
		logs.Warnf("history: what was still being written is lost")
	}
}

// LoadHistory is the whole history, and the methods after it take something out of it.
func (a *App) LoadHistory() ([]map[string]interface{}, error) {
	<-a.history.written()
	return a.Backend.LoadHistory()
}

func (a *App) DeleteHistoryEntry(id string) error {
	<-a.history.written()
	return a.Backend.DeleteHistoryEntry(id)
}

func (a *App) DeleteHistoryEntries(ids []string) error {
	<-a.history.written()
	return a.Backend.DeleteHistoryEntries(ids)
}

func (a *App) ClearHistory() error {
	<-a.history.written()
	return a.Backend.ClearHistory()
}

// RecentHistory lists the newest n entries of the query history, all of them when n
// is negative, from the supervision this window drives: nothing when there is none.
// A long one comes without its results, which HistoryEntry reads.
func (l *Lifecycle) RecentHistory(n int) ([]map[string]any, error) {
	if l.a.host == nil {
		return nil, nil
	}
	<-l.a.history.written()
	return l.a.host.RecentHistory(n)
}

// HistoryEntry is one entry, whole.
func (l *Lifecycle) HistoryEntry(id string) (map[string]any, error) {
	if l.a.host == nil {
		return nil, nil
	}
	<-l.a.history.written()
	return l.a.host.HistoryEntry(id)
}
