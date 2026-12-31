package snmp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gosnmp/gosnmp"
)

// What ended an operation before it was over, as BulkResult.Error or Partial
// says it: a person, or the time it was allowed.
const (
	Stopped   = "stopped"
	OutOfTime = "out of time"
)

// Watch follows an operation while it runs, and stops it. Its functions are
// called on the goroutine of the target they name, several at once, and each
// may be nil.
type Watch struct {
	// Context is each target's own: once it is done, what is being waited for
	// is given up at once, and the others go on.
	Context func(target string) context.Context
	// Sent and Answered are a request that left, again when it was not
	// answered, and an answer that came.
	Sent, Answered func(target string)
	// Read is each object of a walk, as it comes.
	Read func(target string, r *Result)
	// Done is a target there is nothing more to ask.
	Done func(r *BulkResult)
}

func (w *Watch) context(target string) context.Context {
	if w == nil || w.Context == nil {
		return context.Background()
	}
	return w.Context(target)
}

func (w *Watch) read(target string, r *Result) {
	if w != nil && w.Read != nil {
		w.Read(target, r)
	}
}

func (w *Watch) done(r *BulkResult) {
	if w != nil && w.Done != nil {
		w.Done(r)
	}
}

// on has g say what it sends and what it is answered.
func (w *Watch) on(target string, g *gosnmp.GoSNMP) {
	if w == nil {
		return
	}
	if w.Sent != nil {
		g.OnSent = func(*gosnmp.GoSNMP) { w.Sent(target) }
	}
	if w.Answered != nil {
		g.OnRecv = func(*gosnmp.GoSNMP) { w.Answered(target) }
	}
}

// dial connects to one target. Once ctx is done the socket is closed under
// whatever waits on it: gosnmp looks at its context between two attempts and
// not while it waits, so a stop took up to a whole timeout. The function
// returned ends the connection.
func (c *Client) dial(ctx context.Context, target string, req SnmpRequest, w *Watch) (*gosnmp.GoSNMP, func(), error) {
	g, err := c.newGoSNMP(target, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)
	if err != nil {
		return nil, nil, err
	}
	// Before Connect: gosnmp dials with DialContext, and gives itself a
	// context when it has none.
	ctx, cancel := context.WithCancel(ctx)
	g.Context = ctx
	g.MaxRepetitions = uint32(max(0, req.Repetitions)) // read by walkFrom
	w.on(target, g)
	if err := g.Connect(); err != nil {
		cancel()
		return nil, nil, fmt.Errorf("connect failed: %v", err)
	}
	conn := g.Conn
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	gone := c.live.add(&exchange{req.Version, cancel})
	if err := c.off(req.Version); err != nil { // since, and before it was there to be ended
		cancel()
	}
	return g, func() { gone(); stop(); cancel(); g.Conn.Close() }, nil
}

// endedBy is what ended an operation when ctx did, "" when it did not: gosnmp's
// own words for a socket closed under it say nothing of that.
//
// A context past its deadline may have no error yet: the socket has the same
// deadline and a timer of its own, which may be the first to go off.
func endedBy(ctx context.Context) string {
	switch err := ctx.Err(); {
	case err == nil:
		if at, ok := ctx.Deadline(); ok && time.Until(at) <= time.Millisecond {
			return OutOfTime
		}
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return OutOfTime
	}
	return Stopped
}

// operate runs ask on every target at once, each over a connection of its own.
// What ask returns with an error is what was read before it: kept, as Partial,
// for whoever watches, who is shown both.
func (c *Client) operate(req SnmpRequest, w *Watch, ask func(target string, g *gosnmp.GoSNMP) (*Result, error)) []*BulkResult {
	return concurrentExecute(req.Targets, func(t string) *BulkResult {
		start, ctx := time.Now(), w.context(t)
		out := &BulkResult{Target: t}
		g, end, err := c.dial(ctx, t, req, w)
		if err == nil {
			out.Result, err = ask(t, g)
			end()
		}
		if err != nil {
			why := endedBy(ctx)
			if off := c.off(req.Version); off != nil {
				why = off.Error() // and not that its socket was closed
			} else if why == "" {
				why = err.Error()
			}
			if w != nil && out.Result != nil {
				out.Partial = why
			} else {
				out.Result, out.Error = nil, why
			}
		}
		out.ResponseTimeMs = time.Since(start).Milliseconds()
		w.done(out)
		return out
	})
}
