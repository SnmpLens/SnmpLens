//go:build linux || (windows && amd64)

package a11y

import "sync"

// shown is what a window shows, and whether it is the one in front.
type shown struct {
	page  *Page
	front bool
}

// pending is what each window shows now and was not said yet, nil for one that is gone. A
// system that is slow to be told is told the last of it, and holds no window up.
type pending struct {
	mu   sync.Mutex
	next map[string]*shown
	wake chan struct{}
}

func newPending() *pending {
	return &pending{next: map[string]*shown{}, wake: make(chan struct{}, 1)}
}

func (p *pending) put(window string, w *shown) {
	p.mu.Lock()
	if was := p.next[window]; was != nil && w != nil {
		w.page.Told = append(was.page.Told, w.page.Told...)
	}
	p.next[window] = w
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// each gives what there is to say, as it comes, until done.
func (p *pending) each(done <-chan struct{}, say func(window string, w *shown)) {
	for {
		select {
		case <-done:
			return
		case <-p.wake:
		}
		p.mu.Lock()
		next := p.next
		p.next = map[string]*shown{}
		p.mu.Unlock()
		for window, w := range next {
			say(window, w)
		}
	}
}
