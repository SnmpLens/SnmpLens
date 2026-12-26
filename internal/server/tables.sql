-- Who did what, and who was not let in (record.go). A row is written once and never changed.
CREATE TABLE record (
    seq         <number>,
    at          <time> NOT NULL,
    who         TEXT NOT NULL,
    place       TEXT NOT NULL,
    what        TEXT NOT NULL,
    about       TEXT NOT NULL,
    error       TEXT NOT NULL,
    code        TEXT NOT NULL,
    turned_away BOOLEAN NOT NULL
);
CREATE INDEX record_part ON record (turned_away, seq);
CREATE INDEX record_who ON record (who, seq);
