package snmp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// Reads that come a page at a time, for an asker that must be told where it
// stopped: the MCP server (internal/mcpserver), whose answers are read by a
// model and whose questions may be asked in a loop. Walk and Record go to the
// end of what they are given; these stop at a number of varbinds or rows, or
// when ctx is done, and say how to go on.

// errPageFull ends a walk whose page is full.
var errPageFull = errors.New("the page is full")

// one connects to the single device req names, ctx bounding every request; end
// ends the connection.
func (c *Client) one(ctx context.Context, req SnmpRequest) (g *gosnmp.GoSNMP, end func(), err error) {
	if len(req.Targets) != 1 {
		return nil, nil, errors.New("a page is read from one device")
	}
	g, end, err = c.dial(ctx, req.Targets[0], req, nil)
	return g, end, readable(ctx, err)
}

// readable is an error of a page as it is shown: the context's own when it is
// done, since gosnmp's words for it say nothing.
func readable(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// WalkPage reads at most limit objects under req.OID, after the object after
// ("" for the beginning), and says whether more follow. What was read before an
// error comes back with it.
func (c *Client) WalkPage(ctx context.Context, req SnmpRequest, after string, limit int) (page []*Result, more bool, err error) {
	g, end, err := c.one(ctx, req)
	if err != nil {
		return nil, false, err
	}
	defer end()
	// One more than the page, which is how it is known that more follow.
	g.MaxRepetitions = min(cmp.Or(g.MaxRepetitions, walkRepetitions), uint32(max(1, limit+1)))
	err = walkFrom(g, req.OID, after, func(pdu gosnmp.SnmpPDU) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(page) == limit {
			return errPageFull
		}
		page = append(page, ResultOf(pdu))
		return nil
	})
	if errors.Is(err, errPageFull) {
		return page, true, nil
	}
	return page, false, readable(ctx, err)
}

// TableRow is one conceptual row: the sub-OID its cells share, and each cell
// by its column's OID. A column the row has no value in is absent.
type TableRow struct {
	Instance string
	Cells    map[string]*Result
}

// maxTableColumns bounds the columns asked for in one request: a row of
// ifTable's twenty-two columns is three requests.
const maxTableColumns = 10

// tableColumn is one column being read: where it has got to, and the cells
// read and not yet put into a row.
type tableColumn struct {
	oid, last string
	ahead     []tableCell
	done      bool
}

type tableCell struct {
	instance string
	result   *Result
}

// TableRows reads at most limit rows of the table whose columns are given,
// after the instance after ("" for the first), in the order of their instances,
// and says whether more follow. What was read before an error comes back with
// it.
//
// A walk of the table goes down one column after another, so its first page
// would hold ifIndex for every interface and nothing else. The columns are read
// side by side instead, each from where it has got to, and merged by instance:
// a row is given once every column has said what it has next, so a column with
// no value in a row leaves a hole there and does not shift the rest.
func (c *Client) TableRows(ctx context.Context, req SnmpRequest, columns []string, after string, limit int) (rows []TableRow, more bool, err error) {
	g, end, err := c.one(ctx, req)
	if err != nil {
		return nil, false, err
	}
	defer end()

	cols := make([]*tableColumn, len(columns))
	for i, oid := range columns {
		oid = "." + strings.TrimPrefix(oid, ".")
		cols[i] = &tableColumn{oid: oid, last: oid}
		if after != "" {
			cols[i].last = oid + "." + strings.TrimPrefix(after, ".")
		}
	}
	reps := uint32(max(1, min(limit+1, 20)))
	width := maxTableColumns
	if most := g.MaxRepetitions; most > 0 {
		// The device is not to be asked for more values than this at once.
		width = min(width, int(most))
		reps = min(reps, max(1, most/uint32(min(width, max(1, len(cols))))))
	}
	for {
		// Every column must know its next cell before a row can be given.
		var empty []*tableColumn
		for _, col := range cols {
			if !col.done && len(col.ahead) == 0 {
				empty = append(empty, col)
			}
		}
		if len(empty) > 0 {
			if err := ctx.Err(); err != nil {
				return rows, false, err
			}
			if err := readColumns(g, empty[:min(width, len(empty))], &reps, &width); err != nil {
				return rows, false, readable(ctx, err)
			}
			continue
		}
		next := ""
		for _, col := range cols {
			if len(col.ahead) > 0 && (next == "" || compareOIDs(col.ahead[0].instance, next) < 0) {
				next = col.ahead[0].instance
			}
		}
		if next == "" {
			return rows, false, nil
		}
		if len(rows) == limit {
			return rows, true, nil
		}
		row := TableRow{Instance: next, Cells: map[string]*Result{}}
		for _, col := range cols {
			if len(col.ahead) > 0 && col.ahead[0].instance == next {
				row.Cells[strings.TrimPrefix(col.oid, ".")] = col.ahead[0].result
				col.ahead = col.ahead[1:]
			}
		}
		rows = append(rows, row)
	}
}

// readColumns asks once for what follows in each of cols, GETBULK in SNMPv2c
// and v3 and GETNEXT in v1, and gives each column what came back for it. A
// request the agent finds too big is left for the next call to ask smaller:
// fewer repetitions first, then fewer columns.
func readColumns(g *gosnmp.GoSNMP, cols []*tableColumn, reps *uint32, width *int) error {
	oids := make([]string, len(cols))
	for i, col := range cols {
		oids[i] = col.last
	}
	var packet *gosnmp.SnmpPacket
	var err error
	if g.Version == gosnmp.Version1 {
		packet, err = g.GetNext(oids)
	} else {
		packet, err = g.GetBulk(oids, 0, *reps)
	}
	if err != nil {
		return explain(err)
	}
	switch at := int(packet.ErrorIndex); {
	case packet.Error == gosnmp.NoSuchName:
		// SNMPv1's end of the MIB, about the varbind it names and no other.
		if at < 1 || at > len(cols) {
			at = 1
			if len(cols) > 1 {
				*width = 1
				return nil
			}
		}
		cols[at-1].done = true
		return nil
	case packet.Error == gosnmp.TooBig && g.Version != gosnmp.Version1 && *reps > 1:
		*reps /= 2
		return nil
	case packet.Error == gosnmp.TooBig && len(cols) > 1:
		*width = max(1, len(cols)/2)
		return nil
	case packet.Error != gosnmp.NoError:
		return answered(packet.Error)
	case len(packet.Variables) == 0:
		return errors.New("the agent answered nothing")
	}
	// The varbinds come a repetition at a time, one for each column in the
	// order asked; an agent short of room leaves out the last of them, whose
	// columns are asked again.
	for i, pdu := range packet.Variables {
		col := cols[i%len(cols)]
		if col.done {
			continue
		}
		switch pdu.Type {
		case gosnmp.EndOfMibView, gosnmp.NoSuchObject, gosnmp.NoSuchInstance:
			col.done = true
			continue
		}
		instance, inside := strings.CutPrefix(pdu.Name, col.oid+".")
		if !inside {
			col.done = true
			continue
		}
		if compareOIDs(col.last, pdu.Name) >= 0 {
			return fmt.Errorf("OID not increasing: %s >= %s", col.last, pdu.Name)
		}
		col.last = pdu.Name
		col.ahead = append(col.ahead, tableCell{instance, ResultOf(pdu)})
	}
	return nil
}

// NextOf asks for the object that follows each of oids, in as few GETNEXT as
// fit: nil for one nothing follows. A table is asked so whether it has rows that
// begin in a given way, without being walked.
func (c *Client) NextOf(ctx context.Context, req SnmpRequest, oids []string) ([]*Result, error) {
	g, end, err := c.one(ctx, req)
	if err != nil {
		return nil, err
	}
	defer end()
	out := make([]*Result, len(oids))
	left := make([]int, len(oids))
	for i := range left {
		left[i] = i
	}
	for width := MaxVarbindsPerGet; len(left) > 0; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		now := left[:min(width, len(left))]
		ask := make([]string, len(now))
		for i, n := range now {
			ask[i] = "." + strings.TrimPrefix(oids[n], ".")
		}
		packet, err := g.GetNext(ask)
		if err != nil {
			return nil, readable(ctx, explain(err))
		}
		switch at := int(packet.ErrorIndex); {
		case packet.Error == gosnmp.NoSuchName && (len(now) == 1 || at >= 1 && at <= len(now)):
			// SNMPv1's end of the MIB, about the varbind it names and no other.
			left = slices.Delete(slices.Clone(left), max(at, 1)-1, max(at, 1))
			continue
		case (packet.Error == gosnmp.TooBig || packet.Error == gosnmp.NoSuchName) && len(now) > 1:
			width = len(now) / 2
			continue
		case packet.Error != gosnmp.NoError:
			return nil, answered(packet.Error)
		case len(packet.Variables) != len(now):
			return nil, errors.New("the agent did not answer all that was asked")
		}
		for i, pdu := range packet.Variables {
			switch pdu.Type {
			case gosnmp.EndOfMibView, gosnmp.NoSuchObject, gosnmp.NoSuchInstance:
			default:
				out[now[i]] = ResultOf(pdu)
			}
		}
		left = left[len(now):]
	}
	return out, nil
}
