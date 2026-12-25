package snmp

import (
	"context"
	"errors"
	"fmt"

	"github.com/gosnmp/gosnmp"
)

// ErrNextRoot is what a caller of Record returns to go on with the next root: it has
// enough of this one.
var ErrNextRoot = errors.New("enough of this subtree")

// Record walks everything a device answers under each of roots and hands every
// varbind to keep, in the order the device gives them: the recording a
// simulator model is made from (app_simrecord.go). Unlike Walk it keeps the
// varbinds as gosnmp decoded them — their types are what a recording is for —,
// walks one device, and stops when ctx is done or keep returns an error. One that
// is ErrNextRoot stops the walk of that root alone.
func (c *Client) Record(ctx context.Context, req SnmpRequest, roots []string, keep func(gosnmp.SnmpPDU) error) error {
	if len(req.Targets) != 1 {
		return errors.New("a recording walks one device")
	}
	g, end, err := c.dial(ctx, req.Targets[0], req, nil)
	if err != nil {
		return err
	}
	defer end()
	for _, root := range roots {
		// walk.go: a refusal is an error, not a subtree with nothing in it —
		// a port map of a switch that refused every table was an empty map.
		err := walk(g, root, func(pdu gosnmp.SnmpPDU) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return keep(pdu)
		})
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil && !errors.Is(err, ErrNextRoot) {
			return fmt.Errorf("walking %s: %w", root, err)
		}
	}
	return nil
}
