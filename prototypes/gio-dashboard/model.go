package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sort"
	"sync"
	"time"

	"SnmpLens/internal/remote"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// keepPoints bounds what the window holds per reading: at the demo's 2 s, a
// quarter of an hour.
const keepPoints = 450

// point is one reading as the window draws it.
type point struct {
	at    time.Time
	value *float64
	rate  *float64
	err   string
	typ   string
}

// model is everything the window draws, fed by the supervision over the
// socket. The window reads it under mu on its own goroutine; the client's
// event goroutine writes it and asks for a frame.
type model struct {
	mu       sync.Mutex
	hello    remote.Hello
	sessions []storage.Session // those bound from a preset, oldest first
	// series by session, then by OID: each preset session polls one target.
	series map[string]map[string][]point
	status string
	lost   error

	client     *remote.Client
	invalidate func()
}

func newModel(invalidate func()) *model {
	return &model{series: map[string]map[string][]point{}, invalidate: invalidate}
}

// connect dials the supervision, lists the sessions bound from a preset and
// loads their recent history, then follows monitor:samples.
func (m *model) connect(socket string) error {
	conn, err := net.DialTimeout("unix", socket, 3*time.Second)
	if err != nil {
		return err
	}
	// "" accepts any version: this is a separate binary, not the same
	// executable the real hello check expects.
	c, err := remote.NewClient(conn, "", m.onEvent)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.client = c
	m.hello = c.Hello()
	m.mu.Unlock()
	if err := m.reload(); err != nil {
		c.Close()
		return err
	}
	go func() {
		<-c.Done()
		m.mu.Lock()
		m.lost = c.Err()
		m.mu.Unlock()
		m.invalidate()
	}()
	return nil
}

func (m *model) reload() error {
	all, err := m.client.MonitorLoadSessions()
	if err != nil {
		return err
	}
	var bound []storage.Session
	for _, s := range all {
		if s.Preset != nil {
			bound = append(bound, s)
		}
	}
	sort.SliceStable(bound, func(i, j int) bool { return bound[i].StartedAt < bound[j].StartedAt })
	loaded := map[string]map[string][]point{}
	for _, s := range bound {
		pts, err := m.client.MonitorLoadSessionData(s.ID, keepPoints*64)
		if err != nil {
			return err
		}
		byOID := map[string][]point{}
		for _, p := range pts {
			byOID[p.OID] = append(byOID[p.OID], fromStored(p))
		}
		for oid, ps := range byOID {
			if len(ps) > keepPoints {
				byOID[oid] = ps[len(ps)-keepPoints:]
			}
		}
		loaded[s.ID] = byOID
	}
	m.mu.Lock()
	m.sessions = bound
	// Samples that arrived while the history loaded are kept rather than
	// replaced by the older copy.
	for id, byOID := range m.series {
		if l, ok := loaded[id]; ok {
			for oid, ps := range byOID {
				if len(ps) > 0 && (len(l[oid]) == 0 || ps[len(ps)-1].at.After(l[oid][len(l[oid])-1].at)) {
					l[oid] = append(l[oid], ps[len(ps)-1])
				}
			}
		}
	}
	m.series = loaded
	m.status = fmt.Sprintf("%d dashboard(s)", len(bound))
	m.mu.Unlock()
	m.invalidate()
	return nil
}

func fromStored(p storage.DataPoint) point {
	t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
	return point{at: t, value: p.Value, rate: p.Rate, err: p.Error, typ: p.SnmpType}
}

// onEvent runs on the client's event goroutine, in order.
func (m *model) onEvent(name string, data []json.RawMessage) {
	switch name {
	case "monitor:samples":
		if len(data) == 0 {
			return
		}
		var msg struct {
			SessionID string          `json:"sessionId"`
			Points    []monitor.Point `json:"points"`
		}
		if err := json.Unmarshal(data[0], &msg); err != nil {
			log.Printf("monitor:samples: %v", err)
			return
		}
		m.mu.Lock()
		byOID := m.series[msg.SessionID]
		if byOID == nil {
			byOID = map[string][]point{}
			m.series[msg.SessionID] = byOID
		}
		for _, p := range msg.Points {
			t, _ := time.Parse(time.RFC3339Nano, p.Timestamp)
			ps := append(byOID[p.OID], point{at: t, value: p.Value, rate: p.Rate, err: p.Error, typ: p.SnmpType})
			if len(ps) > keepPoints {
				ps = ps[len(ps)-keepPoints:]
			}
			byOID[p.OID] = ps
		}
		m.mu.Unlock()
		m.invalidate()
	case "monitor:state":
		go func() {
			if err := m.reload(); err != nil {
				log.Printf("reloading the sessions: %v", err)
			}
		}()
	}
}

// latest is the most recent reading of oid in a session.
func latest(byOID map[string][]point, oid string) *point {
	ps := byOID[oid]
	if len(ps) == 0 {
		return nil
	}
	return &ps[len(ps)-1]
}
