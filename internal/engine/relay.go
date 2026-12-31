package engine

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
)

// buildSink is notify.Build with what a trap destination needs of the engine:
// the identity an SNMPv3 trap leaves under, and the port not to forward to.
func (eng *Engine) buildSink(cfg notify.SinkConfig, secret string) (notify.Sink, bool) {
	sink, ok := notify.Build(cfg, secret)
	if t, isTrap := sink.(notify.TrapSink); isTrap {
		t.Engine, t.Listening, t.Disabled = eng.trapSender.Load(), eng.snmpClient.TrapListenerPort(), eng.versions.off()
		return t, ok
	}
	if p, isProgram := sink.(notify.ProgramSink); isProgram {
		p.Allowed = eng.programs.Check
		return p, ok
	}
	return sink, ok
}

// trapSecretFor is the credentials of a trap destination being edited: those
// typed, over those it holds — unless it was pointed elsewhere, where the ones
// it holds do not follow it (NotifySaveSink).
func (eng *Engine) trapSecretFor(cfg notify.SinkConfig, typed string) (string, error) {
	if held, ok := eng.storedSink(cfg.ID); !ok || !notify.SameDestination(held, cfg) {
		return typed, nil
	}
	holds, err := eng.sinkSecret(cfg.ID)
	if err != nil {
		return "", err
	}
	return notify.MergeTrapSecret(holds, typed), nil
}

// checkTrapSink says why a trap destination could send nothing. One with no
// credentials at all is let through, since a backup restored without its
// passphrase brings it back so; one that lacks some of them is not, because a
// destination moved to another version still says it holds one.
func (eng *Engine) checkTrapSink(cfg notify.SinkConfig) error {
	if err := notify.ValidateTrap(cfg.Trap); err != nil {
		return err
	}
	secret, err := eng.trapSecretFor(cfg, cfg.Secret)
	if secret == "" || err != nil {
		return err
	}
	if sink, ok := eng.buildSink(cfg, secret); ok {
		return sink.(notify.TrapSink).Check()
	}
	return nil
}

// relayedTrap is a received notification ready to be sent on: body empty when
// it is not to be, with why when that is a loss.
type relayedTrap struct {
	body string
	why  error
}

// relay prepares e's notification from what the journal keeps of it. An error
// is a journal that could not be read, and the event is routed again.
func (eng *Engine) relay(e events.Event) (*relayedTrap, error) {
	payload, err := eng.storage.EventPayload(e.ID)
	if err != nil {
		return nil, fmt.Errorf("could not read the notification to forward: %w", err)
	}
	if payload == "" {
		return &relayedTrap{why: errors.New("the journal no longer keeps what this notification carried")}, nil
	}
	body, identity, err := snmp.Relay(payload, e.Source)
	if err != nil {
		return &relayedTrap{why: err}, nil
	}
	if !eng.relays.first(identity, e.ID, time.Now()) {
		return &relayedTrap{}, nil
	}
	return &relayedTrap{body: body}, nil
}

// relayOnce is how long one notification is recognised as already forwarded.
//
// Two managers that forward to each other would send one trap back and forth
// for ever, faster than anybody reads; and a device that sends to both, or
// sends an INFORM again whose acknowledgement was lost, would have it forwarded
// twice. The notification's own uptime tells it from the next one like it, so
// this only has to outlast a lap. Not much longer: a device that restarts twice
// says coldStart twice with the same uptime.
const relayOnce = time.Minute

// maxRelays bounds the memory of a storm. Past it the notifications are
// forwarded without being remembered, which is what they are for.
const maxRelays = 50000

// relayMemory is the notifications forwarded lately, by what tells one from
// another (snmp.Relay), each with the event that brought it: the same event is
// routed again when the write of its deliveries failed, and is no duplicate.
type relayMemory struct {
	mu    sync.Mutex
	seen  map[string]relayRecord
	swept time.Time

	// said is when each destination's losses were last reported.
	said map[string]time.Time
}

type relayRecord struct {
	eventID string
	at      time.Time
}

func (m *relayMemory) first(identity, eventID string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[string]relayRecord{}
	}
	if now.Sub(m.swept) >= relayOnce {
		for k, r := range m.seen {
			if now.Sub(r.at) >= relayOnce {
				delete(m.seen, k)
			}
		}
		m.swept = now
	}
	if r, ok := m.seen[identity]; ok && now.Sub(r.at) < relayOnce {
		return r.eventID == eventID
	}
	if len(m.seen) < maxRelays {
		m.seen[identity] = relayRecord{eventID, now}
	}
	return true
}

// notRelayedQuiet is how often a destination is said to be missing
// notifications that could not be prepared.
const notRelayedQuiet = 10 * time.Minute

// reportNotRelayed says that a notification will not reach a destination: in
// the log each time, and in the journal as the lost delivery it is, not each
// time — the cause is a storm, or a journal kept too short for one.
func (eng *Engine) reportNotRelayed(sinkID string, e events.Event, why error) {
	logs.Warnf("notify: event %s was not forwarded to %s: %v", e.ID, eng.sinkName(sinkID), why)
	m := &eng.relays
	now := time.Now()
	m.mu.Lock()
	if m.said == nil {
		m.said = map[string]time.Time{}
	}
	quiet := now.Sub(m.said[sinkID]) < notRelayedQuiet
	if !quiet {
		m.said[sinkID] = now
	}
	m.mu.Unlock()
	if quiet {
		return
	}
	lost := eng.deadLetterEvent(notify.GivenUp{SinkID: sinkID, Count: 1, Err: why})
	lost.TitleKey = "events.sinkNotForwarded"
	lost.Summary = "A notification was not forwarded to " + eng.sinkName(sinkID) + ": " + why.Error()
	if err := eng.recordEvent(lost, ""); err != nil {
		logs.Warnf("notify: could not record that: %v", err)
	}
}
