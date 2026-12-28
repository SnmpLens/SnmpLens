package app

import (
	"context"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/scanplan"
)

// The discoveries a server does again and again are its administrators', as a scan is:
// they ask addresses that are no target.

// --- The server's side ---

func (x *Answerer) TeamRepeats(ctx context.Context, seen uint64) (Repeats, error) {
	return x.t.a.repeater.state(ctx, seen)
}

func (x *Answerer) TeamChangeRepeat(id string, changes []team.Edit) (scanplan.Plan, error) {
	return x.t.a.repeater.change(id, changes)
}

func (x *Answerer) TeamRemoveRepeat(id string) error { return x.t.a.repeater.remove(id) }
func (x *Answerer) TeamRunRepeat(id string) error    { return x.t.a.repeater.run(id) }
func (x *Answerer) TeamStopRepeat(id string) error   { return x.t.a.repeater.halt(id) }

func (x *Answerer) TeamIgnoreFound(of []scanplan.Key, ignored bool) error {
	return x.t.a.repeater.ignore(of, ignored)
}

// RepeatName is what one is called, for what is written down of it.
func (t *TeamServer) RepeatName(id string) string {
	if p, _, err := t.a.repeater.plans(); err == nil {
		if is := p.Plan(id); is != nil {
			return is.Name
		}
	}
	return id
}

// --- The window's ---

// serverRepeats are those the server does.
type serverRepeats struct{ t *teamWindow }

func (s serverRepeats) state(ctx context.Context, seen uint64) (out Repeats, err error) {
	err = s.t.Call(ctx, nil, "TeamRepeats", []any{seen}, &out)
	return out, err
}

func (s serverRepeats) change(id string, changes []team.Edit) (out scanplan.Plan, err error) {
	err = s.t.Call(context.Background(), nil, "TeamChangeRepeat", []any{id, changes}, &out)
	return out, err
}

func (s serverRepeats) remove(id string) error {
	return s.t.Call(context.Background(), nil, "TeamRemoveRepeat", []any{id})
}

func (s serverRepeats) run(id string) error {
	return s.t.Call(context.Background(), nil, "TeamRunRepeat", []any{id})
}

func (s serverRepeats) halt(id string) error {
	return s.t.Call(context.Background(), nil, "TeamStopRepeat", []any{id})
}

func (s serverRepeats) ignore(of []scanplan.Key, ignored bool) error {
	return s.t.Call(context.Background(), nil, "TeamIgnoreFound", []any{of, ignored})
}
