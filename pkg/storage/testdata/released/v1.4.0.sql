CREATE TABLE sessions (
		id           TEXT PRIMARY KEY,
		oid          TEXT NOT NULL,
		targets      TEXT NOT NULL,
		interval_ms  INTEGER NOT NULL,
		snmp_version TEXT NOT NULL,
		started_at   TEXT NOT NULL,
		stopped_at   TEXT,
		thresholds   TEXT,
		active       INTEGER NOT NULL DEFAULT 1
	);
CREATE TABLE data_points (
		id               INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id       TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		target           TEXT NOT NULL,
		timestamp        TEXT NOT NULL,
		value            REAL,
		delta            REAL,
		rate             REAL,
		response_time_ms INTEGER,
		error            TEXT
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
