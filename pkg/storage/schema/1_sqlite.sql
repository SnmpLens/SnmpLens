-- The monitoring database as SQLite keeps it: step 1 of the "monitoring" part
-- (pkg/database, Migrate).
--
-- It is also every database a SnmpLens up to 1.16 left, which had no steps: hence
-- IF NOT EXISTS everywhere, and the columns added since each table first came, which
-- schema.go gives the older ones.

CREATE TABLE IF NOT EXISTS sessions (
    id           TEXT PRIMARY KEY,
    name         TEXT,
    oid          TEXT NOT NULL,
    targets      TEXT NOT NULL,
    interval_ms  INTEGER NOT NULL,
    snmp_version TEXT NOT NULL,
    started_at   TEXT NOT NULL,
    stopped_at   TEXT,
    thresholds   TEXT,
    active       INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS data_points (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id       TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    target           TEXT NOT NULL,
    timestamp        TEXT NOT NULL,
    value            REAL,
    delta            REAL,
    rate             REAL,
    response_time_ms INTEGER,
    error            TEXT,
    snmp_type        TEXT,
    oid              TEXT
);

CREATE INDEX IF NOT EXISTS idx_dp_session_ts ON data_points(session_id, timestamp);

CREATE TABLE IF NOT EXISTS query_history (
    id         TEXT PRIMARY KEY,
    timestamp  TEXT NOT NULL,
    operation  TEXT NOT NULL,
    success    INTEGER NOT NULL DEFAULT 0,
    data       TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_qh_timestamp ON query_history(timestamp);

-- ===================== EVENT JOURNAL =====================
-- Apart from query_history on purpose: that table records what a person ASKED
-- for, this one what HAPPENED, with or without a window.
--
-- seq is a named INTEGER PRIMARY KEY, an alias of the rowid, because SQLite
-- cannot index the implicit one.
CREATE TABLE IF NOT EXISTS events (
    seq          INTEGER PRIMARY KEY AUTOINCREMENT,
    id           TEXT    NOT NULL UNIQUE,
    ts           TEXT    NOT NULL,
    category     TEXT    NOT NULL,
    kind         TEXT    NOT NULL,
    severity     INTEGER NOT NULL,
    state        TEXT    NOT NULL DEFAULT 'oneshot',
    source       TEXT,
    oid          TEXT,
    session_id   TEXT,
    session_name TEXT,
    dedup_key    TEXT,
    corr_id      TEXT,
    title_key    TEXT    NOT NULL,
    params       TEXT    NOT NULL DEFAULT '{}',
    summary      TEXT    NOT NULL,
    value        REAL,
    payload_size INTEGER NOT NULL DEFAULT 0,
    acked        INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_ev_cat_seq ON events(category, seq);
CREATE INDEX IF NOT EXISTS idx_ev_ts      ON events(ts);
CREATE INDEX IF NOT EXISTS idx_ev_unacked ON events(category) WHERE acked = 0;
-- Payload retention walks back from the newest event that HAS one. Without
-- this, a journal of sixty thousand payload-less traps is scanned end to
-- end on every trim to discover there is nothing to cap.
CREATE INDEX IF NOT EXISTS idx_ev_payload ON events(seq) WHERE payload_size > 0;

-- Bulk detail kept out of the spine so listing the journal never reads a
-- 1500-varbind trap. No FOREIGN KEY: reaping is explicit, because we refuse
-- to bet deletion on a connection-scoped pragma.
CREATE TABLE IF NOT EXISTS event_payloads (
    event_id TEXT PRIMARY KEY,
    body     TEXT NOT NULL
);

-- ===================== NOTIFICATION ROUTING =====================
CREATE TABLE IF NOT EXISTS notify_sinks (
    id      TEXT PRIMARY KEY,
    name    TEXT NOT NULL,
    kind    TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    config  TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS notify_routes (
    id       TEXT PRIMARY KEY,
    name     TEXT NOT NULL,
    enabled  INTEGER NOT NULL DEFAULT 1,
    priority INTEGER NOT NULL DEFAULT 100,
    stop     INTEGER NOT NULL DEFAULT 0,
    match    TEXT NOT NULL DEFAULT '{}',
    sink_ids TEXT NOT NULL DEFAULT '[]'
);

-- The outbox is SELF-CONTAINED: subject and body are rendered at enqueue
-- time. The dispatcher therefore never joins back to events, the two tables
-- trim on independent schedules, and -- the real prize -- event retention
-- can never blank or strand the dead-letter list, which is the only
-- feedback channel once the window is closed.
CREATE TABLE IF NOT EXISTS notify_outbox (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id    TEXT NOT NULL,
    sink_id     TEXT NOT NULL,
    event_json  TEXT NOT NULL,
    subject     TEXT NOT NULL DEFAULT '',
    body        TEXT NOT NULL DEFAULT '',
    attempts    INTEGER NOT NULL DEFAULT 0,
    next_try_at TEXT NOT NULL,
    last_error  TEXT,
    state       TEXT NOT NULL DEFAULT 'pending',  -- pending|sent|dead, and pace.go's
    created_at  TEXT NOT NULL,
    UNIQUE(event_id, sink_id)
);

CREATE INDEX IF NOT EXISTS idx_ob_due ON notify_outbox(state, next_try_at);

-- Partial, for the dead-letter ceiling: idx_ob_due leads on state and then
-- next_try_at, which is the wrong order for "the newest N dead rows". The
-- same reasoning as the partial index behind the payload cap — the trimmer
-- runs on a write path and must not scan the table.
CREATE INDEX IF NOT EXISTS idx_ob_dead ON notify_outbox(id) WHERE state = 'dead';
-- The same for the ceiling on delivered ones.
CREATE INDEX IF NOT EXISTS idx_ob_sent ON notify_outbox(id) WHERE state = 'sent';
-- What is due for ONE destination: another's backlog must not be read to
-- find it.
CREATE INDEX IF NOT EXISTS idx_ob_sink ON notify_outbox(sink_id, next_try_at, id) WHERE state = 'pending';

-- How far routing has got through the event journal.
--
-- One row, enforced by the CHECK. It is written in the SAME transaction as
-- the outbox rows it accounts for, so it can never name events whose
-- deliveries were not written — which is the whole guarantee that lets
-- routing happen off the producer's goroutine.
CREATE TABLE IF NOT EXISTS notify_watermark (
    id                 INTEGER PRIMARY KEY CHECK (id = 1),
    routed_through_seq INTEGER NOT NULL
);

-- Seeded to the newest event that EXISTS, never to zero, and seeded here
-- rather than by the router's first flush. Lazily created, a crash before
-- that first flush leaves the row absent, and the "absent means MAX(seq)"
-- rule then skips exactly the events it was meant to protect. Seeding at
-- MAX(seq) on an existing database also means upgrading does not re-route
-- two weeks of history.
INSERT OR IGNORE INTO notify_watermark (id, routed_through_seq)
    SELECT 1, COALESCE(MAX(seq), 0) FROM events;

-- A group of alerts one message will say (pace.go): when it leaves, and how
-- many it holds, the ones past the ceiling counted in over.
CREATE TABLE IF NOT EXISTS notify_windows (
    grp       TEXT PRIMARY KEY,
    sink_id   TEXT NOT NULL,
    closes_at TEXT NOT NULL,
    thread    TEXT NOT NULL,
    held      INTEGER NOT NULL DEFAULT 0,
    over      INTEGER NOT NULL DEFAULT 0,
    every_sec INTEGER NOT NULL,
    first     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS event_episodes (
    dedup_key  TEXT PRIMARY KEY,
    kind       TEXT NOT NULL,
    session_id TEXT,
    target     TEXT NOT NULL,
    oid        TEXT,
    first_seen TEXT NOT NULL,
    fired_at   TEXT,
    corr_id    TEXT
);
