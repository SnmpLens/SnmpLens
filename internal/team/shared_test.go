package team

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// keeper is a server's documents, and the windows it speaks to.
type keeper struct {
	t  *testing.T
	mu sync.Mutex
	Documents
	windows []*window
	refuse  func(key string, edits []Edit) error
	mute    bool // it does not say what is changed
}

// window is one of them, what it is told coming in order on a goroutine of its
// own, some time after it is said.
type window struct {
	*Shared
	k       *keeper
	away    bool
	events  chan Edited
	refused chan error
	reads   int
}

func (k *keeper) open() *window {
	w := &window{k: k, events: make(chan Edited, 1000), refused: make(chan error, 100)}
	later := func() { time.Sleep(rand.N(300 * time.Microsecond)) }
	w.Shared = &Shared{
		Shapes: map[string]Shape{"doc": tried},
		Send: func(_ context.Context, key string, edits []Edit) (int, error) {
			later()
			defer later()
			return k.change(w, key, edits)
		},
		Read: func(context.Context) (Documents, error) {
			later()
			defer later()
			k.mu.Lock()
			defer k.mu.Unlock()
			w.reads++
			if w.away {
				return Documents{}, Away
			}
			return Documents{k.Version, maps.Clone(k.Docs)}, nil
		},
		Changed: func([]string) {},
		Refused: func(_ string, err error) { w.refused <- err },
	}
	k.mu.Lock()
	k.windows = append(k.windows, w)
	k.mu.Unlock()
	go func() {
		for e := range w.events {
			later()
			w.Edited(e)
		}
	}()
	return w
}

func (k *keeper) change(w *window, key string, edits []Edit) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if w.away {
		return 0, Away
	}
	if k.refuse != nil {
		if err := k.refuse(key, edits); err != nil {
			return 0, err
		}
	}
	is, err := tried.Apply(k.Docs[key], edits)
	if err != nil {
		return 0, err
	}
	k.Docs[key] = is
	k.Version++
	for _, x := range k.windows {
		if !x.away && !k.mute {
			x.events <- Edited{Version: k.Version, Key: key, Edits: edits}
		}
	}
	return k.Version, nil
}

func (k *keeper) doc() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.Docs["doc"]
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

// settled says a window shows what the server has, with nothing on its way.
func (w *window) settled() bool {
	doc, _ := w.Text("doc")
	var a, b any
	return w.Waiting() == 0 && w.k.doc() == doc || w.Waiting() == 0 && jsonOf(doc, &a) && jsonOf(w.k.doc(), &b) && equal(a, b)
}

// What several windows change at once, one of them away for a while, is what all
// of them show in the end, and what the server keeps; and each sees its own
// change as soon as it is made.
func TestWindowsOfOneServerShowTheSame(t *testing.T) {
	k := &keeper{t: t, Documents: Documents{Version: 7, Docs: map[string]string{"doc": start}}}
	var windows []*window
	for range 3 {
		w := k.open()
		if err := w.Arrive(t.Context()); err != nil {
			t.Fatal(err)
		}
		windows = append(windows, w)
	}
	var all sync.WaitGroup
	for i, w := range windows {
		all.Go(func() {
			for n := range 60 {
				if i == 2 && n%20 == 10 {
					k.mu.Lock()
					w.away = !w.away
					back := !w.away
					k.mu.Unlock()
					if back {
						_ = w.Arrive(t.Context())
					}
				}
				was, _ := w.Text("doc")
				mine := fmt.Sprintf("10.%d.0.%d", i, n)
				is := strings.Replace(was, `"targets":"`, `"targets":"`+mine+` # added\n`, 1)
				if n%5 == 4 {
					gone := fmt.Sprintf(`10.%d.0.%d # added`, i, n-2)
					less := strings.Replace(is, gone+`\n`, "", 1)
					if less == is { // it has become the last line
						less = strings.Replace(is, `\n`+gone, "", 1)
					}
					is = less
				}
				if err := w.Change("doc", was, is); err != nil {
					t.Error(err)
				}
				if doc, _ := w.Text("doc"); !strings.Contains(doc, mine+" #") {
					t.Errorf("window %d does not show what it changed", i)
				}
				time.Sleep(rand.N(time.Millisecond))
			}
		})
	}
	all.Wait()
	k.mu.Lock()
	windows[2].away = false
	k.mu.Unlock()
	_ = windows[2].Arrive(t.Context())
	for i, w := range windows {
		eventually(t, fmt.Sprintf("window %d never shows what the server has", i), w.settled)
		select {
		case err := <-w.refused:
			t.Error(err)
		default:
		}
	}
	for i := range windows {
		for n := range 60 {
			gone := n%5 == 2
			if at := fmt.Sprintf("10.%d.0.%d #", i, n); strings.Contains(k.doc(), at) == gone {
				t.Errorf("%s: it should be there: %v", at, !gone)
			}
		}
	}
	if n := windows[0].reads; n > 5 {
		t.Errorf("a window that heard everything read the documents %d times", n)
	}
}

// A connection that comes back while a change is still being told that it was lost does
// not leave it unsent.
func TestAChangeIsSentWhenTheServerIsBackAlready(t *testing.T) {
	k := &keeper{t: t, Documents: Documents{Docs: map[string]string{"doc": start}}}
	w := k.open()
	if err := w.Arrive(t.Context()); err != nil {
		t.Fatal(err)
	}
	send, asked, back := w.Send, make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	w.Send = func(ctx context.Context, key string, edits []Edit) (int, error) {
		if first.CompareAndSwap(false, true) {
			close(asked)
			<-back
			return 0, Away
		}
		return send(ctx, key, edits)
	}
	if err := w.Change("doc", start, strings.Replace(start, "161", "1161", 1)); err != nil {
		t.Fatal(err)
	}
	<-asked
	if err := w.Arrive(t.Context()); err != nil {
		t.Fatal(err)
	}
	close(back)
	eventually(t, "it is never sent", w.settled)
	if !strings.Contains(k.doc(), "1161") {
		t.Errorf("the server has %s", k.doc())
	}
}

// What the server refuses is said, and goes; what it does not say it made is
// read.
func TestWhatIsRefusedIsTakenBack(t *testing.T) {
	k := &keeper{t: t, Documents: Documents{Docs: map[string]string{"doc": start}}}
	k.refuse = func(string, []Edit) error { return NotYours }
	w := k.open()
	if err := w.Arrive(t.Context()); err != nil {
		t.Fatal(err)
	}
	port := func() string {
		doc, _ := w.Text("doc")
		_, after, _ := strings.Cut(doc, `"port":`)
		return after[:strings.IndexAny(after, ",}")]
	}
	if err := w.Change("doc", start, strings.Replace(start, "161", "1161", 1)); err != nil || port() != "1161" {
		t.Fatalf("it shows port %s, %v", port(), err)
	}
	if err := <-w.refused; !errors.Is(err, NotYours) {
		t.Error(err)
	}
	eventually(t, "what was refused is still shown", func() bool { return port() == "161" && w.Waiting() == 0 })

	k.mu.Lock()
	k.refuse, k.mute = nil, true
	k.mu.Unlock()
	if err := w.Change("doc", start, strings.Replace(start, "161", "2161", 1)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "what the server made and did not say is not read", func() bool { return w.Waiting() == 0 })
	if port() != "2161" || w.reads != 2 {
		t.Errorf("port %s after %d readings", port(), w.reads)
	}
}
