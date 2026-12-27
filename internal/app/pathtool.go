package app

import (
	"context"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/network"
)

// pathTools follow the way to a host (design/advanced-tools.md, "The path").
type pathTools interface {
	// Path follows it as mtr does, until the rounds asked for are over or it is stopped, and
	// says what became of each probe: a network.PathTally makes a report of that, so what
	// comes from a server is a few numbers a round, however long it goes on.
	Path(ctx context.Context, q network.PathRequest, each func(network.PathNews)) error
	// Largest finds the largest packet that gets to a host without being cut in pieces.
	Largest(ctx context.Context, target string, each func(network.PathLargest)) (network.PathLargest, error)
}

func (ownTools) Path(ctx context.Context, q network.PathRequest, each func(network.PathNews)) error {
	return network.FollowPath(ctx, q, each)
}

func (ownTools) Largest(ctx context.Context, target string, each func(network.PathLargest)) (network.PathLargest, error) {
	return network.FindLargest(ctx, target, each)
}

// DevicePath follows the way to a device they see, as DeviceTrace does. Whether a port of it
// is open is an operator's to try.
func (x *Answerer) DevicePath(ctx context.Context, q network.PathRequest, each func(network.PathNews)) error {
	if x.scope() != nil || q.Over == network.PathTCP && !x.who().Role.Covers(accounts.Operator) {
		return team.NotYours
	}
	end, err := x.toDevice(q.Target)
	if err != nil {
		return err
	}
	defer end()
	return ownTools{}.Path(ctx, q, each)
}

func (x *Answerer) TeamPath(ctx context.Context, q network.PathRequest, each func(network.PathNews)) error {
	end, err := x.anywhere()
	if err != nil {
		return err
	}
	defer end()
	return ownTools{}.Path(ctx, q, each)
}

// DeviceLargest is for whoever sees the device, as its ping is. Which router says that a
// packet is too big is not for somebody held to some groups: it may be somebody else's.
func (x *Answerer) DeviceLargest(ctx context.Context, target string, each func(network.PathLargest)) (network.PathLargest, error) {
	end, err := x.toDevice(target)
	if err != nil {
		return network.PathLargest{}, err
	}
	defer end()
	told := func(l network.PathLargest) network.PathLargest {
		if x.scope() != nil {
			l.By = ""
		}
		return l
	}
	l, err := ownTools{}.Largest(ctx, target, func(l network.PathLargest) { each(told(l)) })
	return told(l), err
}

func (x *Answerer) TeamLargest(ctx context.Context, target string, each func(network.PathLargest)) (network.PathLargest, error) {
	return anywhere(x, func() (network.PathLargest, error) { return ownTools{}.Largest(ctx, target, each) })
}

func (s serverTools) Path(ctx context.Context, q network.PathRequest, each func(network.PathNews)) error {
	return orStopped(ctx, s.t.Call(ctx, parted(each), s.of("Path", q.Target), []any{q}))
}

func (s serverTools) Largest(ctx context.Context, target string, each func(network.PathLargest)) (network.PathLargest, error) {
	return farReport(ctx, s.t, s.of("Largest", target), target, each)
}
