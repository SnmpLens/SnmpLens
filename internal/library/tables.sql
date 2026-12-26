-- What the files hold, each once however many files and versions hold it.
CREATE TABLE library_contents (
    sum  TEXT PRIMARY KEY, -- SHA-256 of the file
    size BIGINT NOT NULL,  -- of the file
    body <bytes> NOT NULL  -- the file, compressed (gzip)
);

-- The files there are.
CREATE TABLE library_files (
    kind         TEXT NOT NULL,
    name         TEXT NOT NULL,
    -- The name on a computer to which a capital is its small letter.
    folded       TEXT NOT NULL,
    sum          TEXT NOT NULL REFERENCES library_contents (sum),
    module       TEXT NOT NULL,
    switched_off BOOLEAN NOT NULL,
    author       TEXT NOT NULL, -- none for what came with SnmpLens
    at           <time> NOT NULL,
    PRIMARY KEY (kind, name)
);
CREATE UNIQUE INDEX library_files_folded ON library_files (kind, folded);

-- What each of them held, and holds: a row that has no sum is one taken away.
CREATE TABLE library_versions (
    version <number>,
    kind    TEXT NOT NULL,
    name    TEXT NOT NULL,
    folded  TEXT NOT NULL,
    sum     TEXT REFERENCES library_contents (sum),
    author  TEXT NOT NULL,
    at      <time> NOT NULL
);
CREATE INDEX library_versions_of ON library_versions (kind, folded, version);
CREATE INDEX library_versions_holding ON library_versions (sum);
