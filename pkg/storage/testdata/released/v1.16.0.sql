CREATE TABLE sessions (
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
	, conn TEXT, preset TEXT, calcs TEXT);
CREATE TABLE data_points (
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
CREATE INDEX idx_dp_session_ts ON data_points(session_id, timestamp);
CREATE TABLE query_history (
		id         TEXT PRIMARY KEY,
		timestamp  TEXT NOT NULL,
		operation  TEXT NOT NULL,
		success    INTEGER NOT NULL DEFAULT 0,
		data       TEXT NOT NULL
	);
CREATE INDEX idx_qh_timestamp ON query_history(timestamp);
CREATE TABLE events (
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
CREATE INDEX idx_ev_cat_seq ON events(category, seq);
CREATE INDEX idx_ev_ts      ON events(ts);
CREATE INDEX idx_ev_unacked ON events(category) WHERE acked = 0;
CREATE INDEX idx_ev_payload ON events(seq) WHERE payload_size > 0;
CREATE TABLE event_payloads (
		event_id TEXT PRIMARY KEY,
		body     TEXT NOT NULL
	);
CREATE TABLE notify_sinks (
		id      TEXT PRIMARY KEY,
		name    TEXT NOT NULL,
		kind    TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		config  TEXT NOT NULL DEFAULT '{}'
	);
CREATE TABLE notify_routes (
		id       TEXT PRIMARY KEY,
		name     TEXT NOT NULL,
		enabled  INTEGER NOT NULL DEFAULT 1,
		priority INTEGER NOT NULL DEFAULT 100,
		stop     INTEGER NOT NULL DEFAULT 0,
		match    TEXT NOT NULL DEFAULT '{}',
		sink_ids TEXT NOT NULL DEFAULT '[]'
	, pace TEXT);
CREATE TABLE notify_outbox (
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
		created_at  TEXT NOT NULL, incident TEXT, grp TEXT, pace TEXT, output TEXT,
		UNIQUE(event_id, sink_id)
	);
CREATE INDEX idx_ob_due ON notify_outbox(state, next_try_at);
CREATE INDEX idx_ob_dead ON notify_outbox(id) WHERE state = 'dead';
CREATE INDEX idx_ob_sent ON notify_outbox(id) WHERE state = 'sent';
CREATE INDEX idx_ob_sink ON notify_outbox(sink_id, next_try_at, id) WHERE state = 'pending';
CREATE TABLE notify_watermark (
		id                 INTEGER PRIMARY KEY CHECK (id = 1),
		routed_through_seq INTEGER NOT NULL
	);
CREATE TABLE notify_windows (
		grp       TEXT PRIMARY KEY,
		sink_id   TEXT NOT NULL,
		closes_at TEXT NOT NULL,
		thread    TEXT NOT NULL,
		held      INTEGER NOT NULL DEFAULT 0,
		over      INTEGER NOT NULL DEFAULT 0,
		every_sec INTEGER NOT NULL,
		first     INTEGER NOT NULL DEFAULT 0
	);
CREATE TABLE event_episodes (
		dedup_key  TEXT PRIMARY KEY,
		kind       TEXT NOT NULL,
		session_id TEXT,
		target     TEXT NOT NULL,
		oid        TEXT,
		first_seen TEXT NOT NULL,
		fired_at   TEXT,
		corr_id    TEXT
	);
CREATE INDEX idx_ob_incident ON notify_outbox(incident, sink_id, id) WHERE incident IS NOT NULL;
CREATE INDEX idx_ob_waiting ON notify_outbox(next_try_at) WHERE state = 'waiting';
CREATE INDEX idx_ob_held ON notify_outbox(grp, id) WHERE state = 'held';
CREATE INDEX idx_ob_grouped ON notify_outbox(id) WHERE state = 'grouped';
CREATE INDEX idx_ob_dropped ON notify_outbox(id) WHERE state = 'dropped';
