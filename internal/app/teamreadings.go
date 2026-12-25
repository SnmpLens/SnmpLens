package app

import (
	"context"
	"encoding/json"
	"time"

	"SnmpLens/internal/accounts"
)

// What a window shows of the sessions when it opens is the newest readings of
// each curve, and no more is sent: MonitorLoadSessionData gives whole rows, every
// one with its session's identifier, its address and its OID.

// Curve is the newest readings of one object of one device, oldest first.
type Curve struct {
	OID    string     `json:"oid"`
	Target string     `json:"target"`
	Type   string     `json:"type,omitempty"`
	AtMs   []int64    `json:"at"`
	Value  []*float64 `json:"v"`
	Rate   []*float64 `json:"r,omitempty"`
	TookMs []int      `json:"ms"`
	// Errors are why a reading has no value, by its place.
	Errors map[int]string `json:"e,omitempty"`
}

// SessionCurves are one session's.
type SessionCurves struct {
	ID     string  `json:"id"`
	Curves []Curve `json:"curves"`
}

func init() { needs["TeamReadings"] = accounts.Reader }

// TeamReadings gives the newest most readings of every curve of every session,
// a session at a time.
func (t *Team) TeamReadings(ctx context.Context, most int, part func(SessionCurves)) error {
	all, err := t.a.host.MonitorLoadSessions()
	if err != nil {
		return err
	}
	for _, s := range all {
		if err := ctx.Err(); err != nil {
			return err
		}
		pts, err := t.a.host.MonitorLoadSessionData(s.ID, most*max(1, len(s.Series()))*max(1, len(s.Targets)))
		if err != nil {
			return err
		}
		by := map[[2]string]*Curve{}
		out := SessionCurves{ID: s.ID}
		var order [][2]string
		for _, p := range pts {
			k := [2]string{p.OID, p.Target}
			c := by[k]
			if c == nil {
				c = &Curve{OID: p.OID, Target: p.Target}
				by[k] = c
				order = append(order, k)
			}
			at, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
			c.Type = p.SnmpType
			c.AtMs, c.Value, c.TookMs = append(c.AtMs, at.UnixMilli()), append(c.Value, p.Value), append(c.TookMs, p.ResponseTimeMs)
			if p.Rate != nil && c.Rate == nil {
				c.Rate = make([]*float64, len(c.Value)-1, len(pts))
			}
			if c.Rate != nil {
				c.Rate = append(c.Rate, p.Rate)
			}
			if p.Error != "" {
				if c.Errors == nil {
					c.Errors = map[int]string{}
				}
				c.Errors[len(c.Value)-1] = p.Error
			}
		}
		for _, k := range order {
			out.Curves = append(out.Curves, *by[k])
		}
		part(out)
	}
	return nil
}

// Readings asks the server for them, each session told as it comes.
func (l *Lifecycle) Readings(ctx context.Context, most int, each func(SessionCurves)) error {
	return l.a.team.client.Call(ctx, func(raw json.RawMessage) {
		var c SessionCurves
		if json.Unmarshal(raw, &c) == nil {
			each(c)
		}
	}, "TeamReadings", []any{most})
}
