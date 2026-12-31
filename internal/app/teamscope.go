package app

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
)

// scope is what somebody held to some groups of targets sees: those targets, and the
// addresses their notifications come from.
type scope struct {
	a       *App
	targets map[string]bool
	list    []string // the same, in order

	mu      sync.Mutex
	senders map[string]bool
	// named says that some targets are written as names, asked when they were last
	// looked for, and asking that they are being.
	named  bool
	asked  time.Time
	asking bool
}

// scopes are those of the people there are, for the settings they were worked out
// from.
type scopes struct {
	settings string
	of       map[string]*scope
}

// scope is what p, who is held to some groups, sees now.
func (t *TeamServer) scope(p team.Person) *scope {
	text, _, _ := t.docs.get(settingsKey)
	name := sightOf(p).name()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.scopes.of == nil || t.scopes.settings != text {
		t.scopes = scopes{settings: text, of: map[string]*scope{}}
	}
	if s := t.scopes.of[name]; s != nil {
		return s
	}
	s := &scope{a: t.a, targets: targetsOf(text, p.Groups), senders: map[string]bool{}}
	s.list = slices.Sorted(maps.Keys(s.targets))
	for _, a := range s.list {
		if ip := literalHost(a); ip != "" {
			s.senders[ip] = true
		} else {
			s.named = true
		}
	}
	t.scopes.of[name] = s
	return s
}

// hasAll says that they see every one of these, and that there is one.
func (s *scope) hasAll(targets []string) bool {
	return len(targets) > 0 && !slices.ContainsFunc(targets, func(t string) bool { return !s.targets[t] })
}

// concerns says that an event is of one of their devices. It is asked as the event
// comes, by what receives the notifications, and waits for nothing: a target written
// as a name is looked for meanwhile, and what is missed is in the journal.
func (s *scope) concerns(category, source string) bool {
	if s.targets[source] {
		return true
	}
	if category != events.CategoryTrap {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.named && !s.asking && time.Since(s.asked) > resolveKeep {
		s.asking = true
		go s.resolve(context.Background())
	}
	return s.senders[source]
}

// resolve looks for the addresses of the targets written as names.
func (s *scope) resolve(ctx context.Context) {
	found := make([][]string, len(s.list))
	var wg sync.WaitGroup
	for i, a := range s.list {
		wg.Go(func() { found[i] = s.a.names.of(ctx, a) })
	}
	wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked, s.asking = time.Now(), false
	for _, list := range found {
		for _, ip := range list {
			s.senders[ip] = true
		}
	}
}

// sendersNow are the addresses their notifications come from, looked for if they
// have to be.
func (s *scope) sendersNow(ctx context.Context) []string {
	s.mu.Lock()
	stale := s.named && time.Since(s.asked) > resolveKeep
	s.mu.Unlock()
	if stale {
		s.resolve(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.senders))
}

// withinScope says that an edit of the settings is of what somebody held to some
// groups sees: they name their targets, say where they are, move them from one of their
// groups to another, and say which cables are in their ports.
func withinScope(key string, e team.Edit, s *scope, book *TargetBook) bool {
	if key == cablesKey {
		return len(e.Path) > 0 && e.Order == nil && s.targets[cableOfDevice(e.Path[0].Field)]
	}
	if key != settingsKey || len(e.Path) != 2 || e.Order != nil {
		return false
	}
	switch e.Path[0].Field {
	case "targets":
		return s.targets[e.Path[1].Element]
	case "targetLocations", assetsField, TargetSinceField:
		return s.targets[e.Path[1].Field]
	case "targetGroupAssignments":
		if !s.targets[e.Path[1].Field] {
			return false
		}
		to := defaultGroup
		if e.Value != nil {
			to = stringOf(e.Value)
		}
		return book.hasGroup(to) && slices.ContainsFunc(s.list, func(a string) bool { return book.GroupOf(a) == to })
	}
	return false
}
