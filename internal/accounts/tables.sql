CREATE TABLE accounts (
    name     TEXT PRIMARY KEY,
    role     TEXT NOT NULL,
    writes   BOOLEAN NOT NULL,
    mibs     BOOLEAN NOT NULL,
    disabled BOOLEAN NOT NULL,
    -- As password.go writes it, none for somebody who proves who they are elsewhere.
    password TEXT,
    made_at  <time> NOT NULL
);

-- The groups of targets an account is held to: one that has none here sees them all.
CREATE TABLE account_groups (
    account  TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
    group_id TEXT NOT NULL,
    PRIMARY KEY (account, group_id)
);

-- The computers that come back without a password. Of what one shows, only the hash is here.
CREATE TABLE account_tokens (
    id       TEXT PRIMARY KEY,
    account  TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
    hash     <bytes> NOT NULL,
    computer TEXT NOT NULL,
    place    TEXT NOT NULL,
    kept     BOOLEAN NOT NULL,
    made_at  <time> NOT NULL,
    seen_at  <time> NOT NULL,
    until_at <time> NOT NULL
);
CREATE INDEX account_tokens_of ON account_tokens (account, seen_at);
