package app

import (
	"context"
	"time"

	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/storage"
)

// newestReadings gives the newest most readings of every curve of some sessions, a
// session at a time and in their order: what a window shows when it opens.
// MonitorLoadSessionData gives whole rows, each with its session's identifier, its
// address and its OID, which is most of what a server would send.
func newestReadings(ctx context.Context, host remote.Host, most int, of []string, each func(team.SessionCurves)) error {
	all, err := host.MonitorLoadSessions()
	if err != nil {
		return err
	}
	at := make(map[string]int, len(all))
	for i, s := range all {
		at[s.ID] = i
	}
	for _, id := range of {
		if err := ctx.Err(); err != nil {
			return err
		}
		i, ok := at[id]
		if !ok {
			continue // gone meanwhile
		}
		c, err := curvesOf(host, all[i], most)
		if err != nil {
			return err
		}
		each(c)
	}
	return nil
}

func curvesOf(host remote.Host, s storage.Session, most int) (team.SessionCurves, error) {
	out := team.SessionCurves{ID: s.ID}
	// A round is a row a curve, so the newest rounds are the newest rows.
	rows, err := host.MonitorLoadSessionData(s.ID, most*max(1, len(s.Series()))*max(1, len(s.Targets)))
	if err != nil {
		return out, err
	}
	at := map[[2]string]int{}
	for _, p := range rows {
		k := [2]string{p.OID, p.Target}
		i, ok := at[k]
		if !ok {
			i = len(out.Curves)
			at[k] = i
			out.Curves = append(out.Curves, team.Curve{OID: p.OID, Target: p.Target})
		}
		when, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
		out.Curves[i].Add(team.Reading{
			AtMs: when.UnixMilli(), Value: p.Value, Delta: p.Delta, Rate: p.Rate,
			TookMs: p.ResponseTimeMs, Error: p.Error, Type: p.SnmpType,
		})
	}
	return out, nil
}
