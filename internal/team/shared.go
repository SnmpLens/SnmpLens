package team

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// Shared is the team's documents as a window has them: a copy of the server's,
// with what was changed here made to it at once, so that nothing shown waits for
// the network, and taken back when the server will not have it. A change made
// while the server cannot be reached is sent once it can.
type Shared struct {
	// Send makes a change at the server, and gives the writing it made of the
	// documents.
	Send func(ctx context.Context, key string, edits []Edit) (int, error)
	// Read gives them as the server has them.
	Read func(ctx context.Context) (Documents, error)
	// Changed is told of the documents that are no longer what they were, and
	// Refused of a change that was not made.
	Changed func(keys []string)
	Refused func(key string, err error)
	// Shapes are the documents' whose JSON does not say all.
	Shapes map[string]Shape

	arriving sync.Mutex // one reading of them at a time

	mu   sync.Mutex
	docs map[string]string
	// shown are docs with what is on its way made to them, worked out when it is
	// asked for.
	shown   map[string]string
	version int
	// moved is closed when version changes.
	moved chan struct{}
	// reading says that they are being read, and heard the last writing the
	// server spoke of meanwhile.
	reading bool
	heard   int
	// sending are the changes the server has not answered for yet, busy that
	// somebody sends them, again that they are to try once more before they give
	// up, and behind that the copy has to be read again.
	sending             []*change
	busy, again, behind bool
}

type change struct {
	key   string
	edits []Edit
	// made says that the server has made it, and that the copy does not have it
	// yet: the next reading does.
	made bool
}

// Text is a document as it is shown.
func (s *Shared) Text(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text(key)
}

func (s *Shared) text(key string) (string, bool) {
	if doc, ok := s.shown[key]; ok {
		return doc, true
	}
	doc, ok := s.docs[key]
	for _, c := range s.sending {
		if c.key != key {
			continue
		}
		// One that can no longer be made is the server's to refuse.
		if is, err := s.Shapes[key].Apply(doc, c.edits); err == nil {
			doc, ok = is, true
		}
	}
	if ok {
		if s.shown == nil {
			s.shown = map[string]string{}
		}
		s.shown[key] = doc
	}
	return doc, ok
}

// Change has a document that was read as was become is. It is shown at once.
func (s *Shared) Change(key, was, is string) error {
	edits, err := s.Shapes[key].Diff(was, is)
	if err != nil || len(edits) == 0 {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, _ := s.text(key)
	now, err := s.Shapes[key].Apply(doc, edits)
	if err != nil {
		return err
	}
	if s.shown == nil {
		s.shown = map[string]string{}
	}
	s.shown[key] = now
	s.sending = append(s.sending, &change{key: key, edits: edits})
	s.start()
	return nil
}

// Waiting says how many changes the server has not answered for.
func (s *Shared) Waiting() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sending)
}

// Settle waits until the server has answered for every change, or for ctx, and says how
// many it has not.
func (s *Shared) Settle(ctx context.Context) int {
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	for {
		left := s.Waiting()
		if left == 0 {
			return 0
		}
		select {
		case <-ctx.Done():
			return left
		case <-t.C:
		}
	}
}

// start sends what there is to send, one change after another: the order they
// were made in is the order they mean something in.
func (s *Shared) start() {
	switch {
	case len(s.sending) == 0 && !s.behind:
	case s.busy:
		s.again = true
	default:
		s.busy = true
		go s.work()
	}
}

// echo is how long what the server says of a change is waited for once it has
// answered: it says it first, but the two are not heard by the same goroutine.
const echo = 2 * time.Second

func (s *Shared) work() {
	for s.step() {
	}
}

// step does one thing there is to do, and says whether there may be another.
func (s *Shared) step() bool {
	s.mu.Lock()
	if s.behind {
		s.mu.Unlock()
		if err := s.Arrive(context.Background()); err != nil {
			s.rest()
			return false // it is read when the server is back
		}
		return true
	}
	if len(s.sending) == 0 {
		s.busy = false
		s.mu.Unlock()
		return false
	}
	c := s.sending[0]
	s.again = false
	s.mu.Unlock()

	version, err := s.Send(context.Background(), c.key, c.edits)
	if errors.Is(err, Away) {
		// Kept, and sent again once the server is back: what was made already
		// changes nothing the second time.
		s.rest()
		return false
	}
	if err == nil && !s.reached(version) {
		s.mu.Lock()
		c.made, s.behind = true, true
		s.mu.Unlock()
		return true
	}
	s.mu.Lock()
	s.sending = slices.DeleteFunc(s.sending, func(x *change) bool { return x == c })
	delete(s.shown, c.key)
	s.mu.Unlock()
	if err != nil {
		s.Refused(c.key, err)
		s.Changed([]string{c.key})
	}
	return true
}

// rest gives up until the server is back, unless it came back while it was tried.
func (s *Shared) rest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	if s.again {
		s.again = false
		s.start()
	}
}

// reached waits for the copy to be of that writing: a change leaves what is on
// its way only once the copy has it, or it would be seen to go and come back.
func (s *Shared) reached(version int) bool {
	late := time.NewTimer(echo)
	defer late.Stop()
	for {
		s.mu.Lock()
		if s.version >= version {
			s.mu.Unlock()
			return true
		}
		if s.moved == nil {
			s.moved = make(chan struct{})
		}
		moved := s.moved
		s.mu.Unlock()
		select {
		case <-moved:
		case <-late.C:
			return false
		}
	}
}

// at has the copy be of a writing.
func (s *Shared) at(version int) {
	s.version = version
	if s.moved != nil {
		close(s.moved)
		s.moved = nil
	}
}

// Arrive reads the documents, and sends what was changed here meanwhile.
func (s *Shared) Arrive(ctx context.Context) error {
	s.arriving.Lock()
	defer s.arriving.Unlock()
	s.mu.Lock()
	s.reading, s.heard = true, 0
	s.mu.Unlock()
	got, err := s.Read(ctx)
	s.mu.Lock()
	s.reading = false
	if err != nil {
		s.behind = true
		s.mu.Unlock()
		return err
	}
	var changed []string
	for k, doc := range got.Docs {
		if was, ok := s.docs[k]; !ok || was != doc {
			changed = append(changed, k)
		}
	}
	for k := range s.docs {
		if _, ok := got.Docs[k]; !ok {
			changed = append(changed, k)
		}
	}
	s.sending = slices.DeleteFunc(s.sending, func(c *change) bool { return c.made })
	s.docs, s.shown = got.Docs, nil
	if s.docs == nil {
		s.docs = map[string]string{}
	}
	s.at(got.Version)
	// One made while they were being read may not be in what was read.
	s.behind = s.heard > got.Version
	s.start()
	s.mu.Unlock()
	if len(changed) > 0 {
		slices.Sort(changed)
		s.Changed(changed)
	}
	return nil
}

// Edited follows what the server says was changed, by whomever.
func (s *Shared) Edited(e Edited) {
	s.mu.Lock()
	switch {
	case s.reading:
		s.heard = max(s.heard, e.Version)
		s.mu.Unlock()
		return
	case s.docs == nil || e.Version <= s.version:
		s.mu.Unlock() // not read yet, or read since
		return
	}
	next := e.Version == s.version+1
	if next && e.Key == "" {
		s.at(e.Version)
		s.mu.Unlock()
		return
	}
	if next && len(e.Edits) > 0 {
		if is, err := s.Shapes[e.Key].Apply(s.docs[e.Key], e.Edits); err == nil {
			s.docs[e.Key] = is
			delete(s.shown, e.Key)
			s.at(e.Version)
			s.mu.Unlock()
			s.Changed([]string{e.Key})
			return
		}
	}
	s.behind = true
	s.start()
	s.mu.Unlock()
}
