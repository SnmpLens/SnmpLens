package app

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/snmp"
)

// OpRun follows an operation while it runs, and stops it: all of it, or what is
// asked of one device, which leaves the others going. A window makes one, gives
// it to RunOperation and looks at it as often as it draws.
type OpRun struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	started time.Time
	order   []*opTarget
	targets map[string]*opTarget
	// tail is the last objects a walk read, the newest last.
	tail []OpRead
	// saving is its entry in the history, nil when there is none.
	saving *saving
}

// opTail is how many of them are kept.
const opTail = 6

// OpRead is an object a walk read, and where.
type OpRead struct {
	Target string
	*snmp.Result
}

// OpState is where an operation is with one target.
type OpState int

const (
	OpAsking OpState = iota
	OpDone
	// OpFailed is a target that did not answer, or refused.
	OpFailed
	// OpCut is one that was stopped, by a person or by the time allowed.
	OpCut
)

// OpTarget is an operation as it stands for one target.
type OpTarget struct {
	Target string
	State  OpState
	// Requests counts what was sent. Attempt is the one being waited for: 1,
	// then one more each time nothing came, of Attempts.
	Requests, Attempt, Attempts int
	// Objects counts what a walk read, Before being those of the walk it goes
	// on with, and At the last of them.
	Objects, Before int
	At              string
	// Began and Ended are zero before it began and until it ended.
	Began, Ended time.Time
	// Why is the error, or what cut it.
	Why string
}

type opTarget struct {
	OpTarget
	ctx    context.Context
	cancel context.CancelFunc
}

// NewOpRun is an operation about to run.
func NewOpRun() *OpRun {
	r := &OpRun{started: time.Now(), targets: map[string]*opTarget{}}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	return r
}

// Stop gives up what is being asked of target, or of every one for "". What was
// read is kept.
func (r *OpRun) Stop(target string) {
	if target == "" {
		r.cancel()
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.targets[target]; t != nil {
		t.cancel()
	}
}

// Lost waits for an operation that is over to be in the history, and says that it could not be
// written there.
func (r *OpRun) Lost() bool {
	if r.saving == nil {
		return false
	}
	<-r.saving.done
	return r.saving.lost
}

// Progress is where it is: since when, each target as it stands, and the last
// objects read.
func (r *OpRun) Progress() (started time.Time, targets []OpTarget, last []OpRead) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.order {
		targets = append(targets, t.OpTarget)
	}
	return r.started, targets, slices.Clone(r.tail)
}

// Ask says which targets are about to be asked, limit being how long each may
// take, 0 for as long as it needs; the functions returned are for the requests.
// before is the walk that is gone on with, nil for none.
func (r *OpRun) Ask(reqs []snmp.SnmpRequest, limit time.Duration, before *Ran) *snmp.Watch {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range reqs {
		for _, target := range q.Targets {
			t := &opTarget{OpTarget: OpTarget{Target: target, Attempts: max(q.Retries, 0) + 1, Began: time.Now()}}
			if before != nil {
				for _, b := range before.Results {
					if b != nil && b.Target == target {
						t.Before = varbinds(b)
						t.Objects = t.Before
					}
				}
			}
			if limit > 0 {
				t.ctx, t.cancel = context.WithTimeout(r.ctx, limit)
			} else {
				t.ctx, t.cancel = context.WithCancel(r.ctx)
			}
			r.order = append(r.order, t)
			r.targets[target] = t
		}
	}
	return &snmp.Watch{
		Context: func(target string) context.Context {
			r.mu.Lock()
			defer r.mu.Unlock()
			if t := r.targets[target]; t != nil {
				return t.ctx
			}
			return r.ctx
		},
		Sent: func(target string) {
			r.change(target, func(t *opTarget) { t.Requests++; t.Attempt = t.Attempt%t.Attempts + 1 })
		},
		Answered: func(target string) { r.change(target, func(t *opTarget) { t.Attempt = 0 }) },
		Read: func(target string, o *snmp.Result) {
			r.change(target, func(t *opTarget) {
				t.Objects, t.At = t.Objects+1, o.Oid
				if len(r.tail) == opTail {
					r.tail = slices.Delete(r.tail, 0, 1)
				}
				r.tail = append(r.tail, OpRead{target, o})
			})
		},
		Done: func(b *snmp.BulkResult) {
			r.change(b.Target, func(t *opTarget) { t.end(cmp.Or(b.Error, b.Partial)) })
		},
	}
}

func (r *OpRun) change(target string, do func(*opTarget)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.targets[target]; t != nil {
		do(t)
	}
}

func (t *opTarget) end(why string) {
	t.Ended, t.Why, t.Attempt = time.Now(), why, 0
	switch why {
	case "":
		t.State = OpDone
	case snmp.Stopped, snmp.OutOfTime:
		t.State = OpCut
	default:
		t.State = OpFailed
	}
	t.cancel()
}
