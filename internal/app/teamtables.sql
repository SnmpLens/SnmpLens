-- What a document has many of is a row each, and the rest of it a row a field, less
-- those. A credential is sealed before it comes here (settings.go).
CREATE TABLE document_fields (
	document TEXT NOT NULL,
	field    TEXT NOT NULL,
	value    <json> NOT NULL,
	PRIMARY KEY (document, field)
);
CREATE TABLE targets (
	address  TEXT PRIMARY KEY,
	place    INTEGER, -- in the list, NULL for one that is no longer in it
	label    TEXT,
	group_id TEXT,
	override <json>,  -- how it is asked, where that is not as the others are
	location <json>
);
CREATE TABLE target_groups (
	id     TEXT PRIMARY KEY,
	place  INTEGER NOT NULL,
	name   TEXT,
	fields <json> NOT NULL
);
CREATE TABLE credential_profiles (
	id     TEXT PRIMARY KEY,
	place  INTEGER NOT NULL,
	name   TEXT,
	fields <json> NOT NULL
);
CREATE TABLE maps (
	id     TEXT PRIMARY KEY,
	place  INTEGER NOT NULL,
	name   TEXT,
	fields <json> NOT NULL
);
CREATE TABLE map_places (
	map    TEXT NOT NULL,
	view   TEXT NOT NULL,
	device TEXT NOT NULL,
	spot   <json> NOT NULL,
	PRIMARY KEY (map, view, device)
);
-- What each device of the maps said last (teammap.go).
CREATE TABLE map_seen (
	address TEXT PRIMARY KEY,
	at      <time> NOT NULL,
	said    <json> NOT NULL
);
