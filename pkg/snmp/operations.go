package snmp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The operations a person asks for. Each has a form that is watched and stopped
// while it runs (Watch), which the other is, unwatched.

// Get reads one object of each target.
func (c *Client) Get(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 V3Params) []*BulkResult {
	return c.GetWatched(SnmpRequest{targets, oid, community, version, port, timeoutSec, retries, v3, 0}, nil)
}

func (c *Client) GetWatched(req SnmpRequest, w *Watch) []*BulkResult {
	return c.operate(req, w, func(_ string, g *gosnmp.GoSNMP) (*Result, error) {
		result, err := g.Get([]string{req.OID})
		if err != nil {
			return nil, fmt.Errorf("get failed: %v", explain(err))
		}
		// The status before the varbind: a refused GET carries the request's
		// own varbind back, holding NULL (errstatus.go).
		if result.Error != gosnmp.NoError {
			return nil, fmt.Errorf("get failed: %v", answered(result.Error))
		}
		if len(result.Variables) == 0 {
			return nil, fmt.Errorf("no result returned")
		}
		return ResultOf(result.Variables[0]), nil
	})
}

// GetNext reads the object after oid of each target.
func (c *Client) GetNext(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 V3Params) []*BulkResult {
	return c.GetNextWatched(SnmpRequest{targets, oid, community, version, port, timeoutSec, retries, v3, 0}, nil)
}

func (c *Client) GetNextWatched(req SnmpRequest, w *Watch) []*BulkResult {
	return c.operate(req, w, func(_ string, g *gosnmp.GoSNMP) (*Result, error) {
		result, err := g.GetNext([]string{req.OID})
		if err != nil {
			return nil, fmt.Errorf("getnext failed: %v", explain(err))
		}
		switch result.Error {
		case gosnmp.NoError:
		case gosnmp.NoSuchName:
			// Not a missing object, in a GETNEXT: SNMPv1's end of the MIB view,
			// which v2c and v3 answer as an endOfMibView value instead.
			return nil, fmt.Errorf("getnext failed: the agent answered noSuchName (nothing follows this OID in what it serves)")
		default:
			return nil, fmt.Errorf("getnext failed: %v", answered(result.Error))
		}
		if len(result.Variables) == 0 {
			return nil, fmt.Errorf("no result returned")
		}
		return ResultOf(result.Variables[0]), nil
	})
}

// GetBulk sends each target one GETBULK.
func (c *Client) GetBulk(targets []string, oid, community, version string, port, timeoutSec, retries, nonRepeaters, maxRepetitions int, v3 V3Params) []*BulkResult {
	return c.GetBulkWatched(GetBulkRequest{SnmpRequest{targets, oid, community, version, port, timeoutSec, retries, v3, 0}, nonRepeaters, maxRepetitions}, nil)
}

func (c *Client) GetBulkWatched(req GetBulkRequest, w *Watch) []*BulkResult {
	return c.operate(req.SnmpRequest, w, func(_ string, g *gosnmp.GoSNMP) (*Result, error) {
		if g.Version == gosnmp.Version1 {
			return nil, fmt.Errorf("GETBULK is not supported for SNMP v1")
		}
		// Refused rather than cut to what the message has room for: 256
		// non-repeaters went out as none.
		first, times := req.NonRepeaters, req.MaxRepetitions
		if first < 0 || first > math.MaxUint8 {
			return nil, fmt.Errorf("getbulk failed: the non-repeaters go from 0 to %d, not %d", math.MaxUint8, first)
		}
		if times < 0 || times > math.MaxInt32 {
			return nil, fmt.Errorf("getbulk failed: the repetitions go from 0 to %d, not %d", math.MaxInt32, times)
		}
		result, err := g.GetBulk([]string{req.OID}, uint8(first), uint32(times))
		if err != nil {
			return nil, fmt.Errorf("getbulk failed: %v", explain(err))
		}
		// tooBig included: the repetitions are the person's to lower, and the
		// error says so better than a quietly shorter answer would.
		if result.Error != gosnmp.NoError {
			return nil, fmt.Errorf("getbulk failed: %v", answered(result.Error))
		}
		results := make([]*Result, len(result.Variables))
		for i, variable := range result.Variables {
			results[i] = ResultOf(variable)
		}
		return &Result{Oid: req.OID, Type: "GetBulkResponse", Value: results}, nil
	})
}

// Set writes one object of each target.
func (c *Client) Set(targets []string, oid, community, value, valueType, version string, port, timeoutSec, retries int, v3 V3Params) []*BulkResult {
	return c.SetWatched(SetRequest{SnmpRequest{targets, oid, community, version, port, timeoutSec, retries, v3, 0}, value, valueType, nil}, nil)
}

func (c *Client) SetWatched(req SetRequest, w *Watch) []*BulkResult {
	return c.operate(req.SnmpRequest, w, func(_ string, g *gosnmp.GoSNMP) (*Result, error) {
		// One mapping of SMI syntax to ASN.1 tag, shared with SetMultiple: two of
		// them drift, and a wrong tag comes back as wrongType with nothing saying
		// which mapping produced it.
		pdu, err := buildPDU(SetVar{req.OID, req.Value, req.ValueType, req.Octets})
		if err != nil {
			return nil, err
		}
		packet, err := g.Set([]gosnmp.SnmpPDU{pdu})
		if err != nil {
			return nil, fmt.Errorf("set failed: %v", explain(err))
		}
		if packet.Error != gosnmp.NoError {
			return nil, errors.New(setRefused + packet.Error.String())
		}
		if len(packet.Variables) == 0 {
			return nil, fmt.Errorf("the agent returned no varbinds")
		}
		return ResultOf(packet.Variables[0]), nil
	})
}

// Walk reads everything each target answers under oid.
func (c *Client) Walk(targets []string, oid, community, version string, port, timeoutSec, retries int, v3 V3Params) []*BulkResult {
	return c.WalkWatched(SnmpRequest{targets, oid, community, version, port, timeoutSec, retries, v3, 0}, nil, nil)
}

// WalkWatched is Walk, gone on with after the object after names for a target:
// the last one an earlier walk of it read.
func (c *Client) WalkWatched(req SnmpRequest, after map[string]string, w *Watch) []*BulkResult {
	return c.operate(req, w, func(target string, g *gosnmp.GoSNMP) (*Result, error) {
		results := []*Result{}
		// walk.go, not gosnmp's Walk and BulkWalk, which end on an error-status
		// in silence.
		err := walkFrom(g, req.OID, after[target], func(pdu gosnmp.SnmpPDU) error {
			r := ResultOf(pdu)
			results = append(results, r)
			w.read(target, r)
			return nil
		})
		walked := &Result{Oid: req.OID, Type: "WalkResponse", Value: results}
		switch {
		case err == nil:
			return walked, nil
		case len(results) == 0:
			walked = nil
		}
		return walked, fmt.Errorf("walk failed: %v", err)
	})
}

// MultiResult is one target's answer to a batched GET: one entry per OID that
// was asked for, keyed by the OID as it was REQUESTED rather than as the agent
// spelled it back.
//
// Agents normalise: ask for `1.3.6.1.2.1.1.3.0` and the varbind can come back
// as `.1.3.6.1.2.1.1.3.0`. Keying by the reply would then miss every lookup,
// so the request order is what maps a varbind to its OID, with the name used
// only to detect a reordered or short reply.
type MultiResult struct {
	Target         string             `json:"target"`
	Results        map[string]*Result `json:"results"`
	Errors         map[string]string  `json:"errors,omitempty"`
	ResponseTimeMs int64              `json:"responseTimeMs"`
}

// MaxVarbindsPerGet bounds one request.
//
// Exported because it is the only thing that turns a count of OIDs into a
// count of REQUESTS, and the screen that states a preset's cost before it runs
// has to do exactly that. A second copy of the number somewhere else is a copy
// that stops matching the first time this one is tuned.
//
// gosnmp refuses more than its MaxOids (60 by default) and its own comment
// says a high value "can cause remote devices to fail". 30 is half that: large
// enough that a realistic dashboard preset is one or two round trips, small
// enough that the PDU stays well inside any agent's reply buffer.
const MaxVarbindsPerGet = 30

// GetMany reads several OIDs from several targets, one connection per target.
//
// This replaces a loop that called Get once per OID. That loop opened a fresh
// socket and asked for ONE varbind each time, and the OIDs were walked
// SERIALLY while only the targets ran concurrently — so a session with ten
// OIDs against an unreachable device spent ten full timeouts, one after
// another, on the poll clock that runs with no window open. The interruption
// check sat between OIDs, so a stop could not land inside that.
//
// Everything an agent is asked for now travels in one PDU per chunk: for the
// usual session that is one round trip per target instead of one per OID.
//
// A connection failure is reported PER OID rather than once for the target.
// The scheduler breaks a series on a failed reading, and a target-level error
// that produced no per-OID entries would leave every series looking as though
// nothing had been polled at all — which is indistinguishable from a paused
// session. So is a refusal (readOIDs): an error-status is an error on the OIDs
// it concerns and never a value, and SNMPv1's noSuchName costs the one OID it
// names rather than its whole chunk.
//
// A device that failed as a whole is not asked for the chunks that are left, and
// each of their OIDs says so and why (DeviceError gives back the why).
//
// The context is the poll's, and it is what makes a session STOPPABLE while it
// is on the wire. Chunking is serial within one target, so without it a stop
// waited for every remaining chunk: measured against a silent device, 90 OIDs
// (three chunks) took 12.0 s to stop, and a preset at pkg/preset's sanity bound
// of 500 OIDs would be seventeen chunks — over a minute of an application that
// will not close. gosnmp consults the context between retries and for the dial,
// so the wait was then bounded by ONE request timeout rather than by the whole
// round, and is not waited for at all since the socket is closed (dial).
func (c *Client) GetMany(ctx context.Context, targets []string, oids []string, community, version string, port, timeoutSec, retries int, v3 V3Params) []*MultiResult {
	req := SnmpRequest{targets, "", community, version, port, timeoutSec, retries, v3, 0}
	var w *Watch
	if ctx != nil {
		w = &Watch{Context: func(string) context.Context { return ctx }}
	}
	return c.GetManyWatched(req, oids, w)
}

// GetManyWatched is GetMany, watched: req's OID is not read.
func (c *Client) GetManyWatched(req SnmpRequest, oids []string, w *Watch) []*MultiResult {
	out := make([]*MultiResult, len(req.Targets))
	if len(oids) == 0 {
		return out[:0]
	}
	// In the caller's order: the goroutines finish in whatever order the network
	// allows, and a caller that zips this against its target list would otherwise
	// attribute one device's readings to another.
	var wg sync.WaitGroup
	for i, t := range req.Targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = c.getManyOne(t, req, oids, w)
		}()
	}
	wg.Wait()
	return out
}

func (c *Client) getManyOne(target string, req SnmpRequest, oids []string, w *Watch) *MultiResult {
	start, ctx := time.Now(), w.context(target)
	m := &MultiResult{
		Target:  target,
		Results: make(map[string]*Result, len(oids)),
		Errors:  make(map[string]string),
	}
	g, end, err := c.dial(ctx, target, req, w)
	if err != nil {
		for _, oid := range oids {
			m.Errors[oid] = err.Error()
		}
	} else {
		readOIDs(ctx, g.Get, oids, m.Results, m.Errors)
		end()
	}
	why := endedBy(ctx)
	if off := c.off(req.Version); off != nil {
		why = off.Error()
	}
	if why != "" {
		for oid := range m.Errors {
			m.Errors[oid] = why
		}
	}
	m.ResponseTimeMs = time.Since(start).Milliseconds()
	return m
}
