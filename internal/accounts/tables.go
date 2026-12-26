package accounts

import (
	_ "embed"
	"errors"
	"time"

	"SnmpLens/pkg/database"
)

//go:embed tables.sql
var tables string

// Part is the tables, and their changes (database.Step).
var Part = database.Part{Name: "accounts", Steps: []database.Step{
	{Name: "the accounts", SQL: tables},
	{Name: "what an AI agent comes in with", SQL: `
		ALTER TABLE accounts ADD COLUMN agent BOOLEAN NOT NULL DEFAULT FALSE;
		ALTER TABLE account_tokens ADD COLUMN agent BOOLEAN NOT NULL DEFAULT FALSE;`},
	{Name: "the computers people come from", SQL: `
		-- The key a computer proved that it has, without which its token is worth nothing.
		ALTER TABLE account_tokens ADD COLUMN computer_key TEXT NOT NULL DEFAULT '';
		CREATE TABLE account_computers (
			account      TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
			computer_key TEXT NOT NULL,
			computer     TEXT NOT NULL,
			place        TEXT NOT NULL,
			made_at      <time> NOT NULL,
			seen_at      <time> NOT NULL,
			PRIMARY KEY (account, computer_key)
		);
		-- What was got wrong in a row: by one of those, or by all the others together, whose
		-- key is ''.
		CREATE TABLE account_locks (
			account      TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
			computer_key TEXT NOT NULL,
			failed       BIGINT NOT NULL,
			last_at      <time> NOT NULL,
			PRIMARY KEY (account, computer_key)
		);`},
	{Name: "what a password is held to", SQL: `
		-- given says that somebody else chose it.
		ALTER TABLE accounts ADD COLUMN given BOOLEAN NOT NULL DEFAULT FALSE;
		ALTER TABLE accounts ADD COLUMN password_at <time>;
		UPDATE accounts SET password_at = made_at;
		-- The ones there were before, as they were kept.
		CREATE TABLE account_passwords (
			account  TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
			password TEXT NOT NULL,
			until_at <time> NOT NULL
		);
		CREATE INDEX account_passwords_of ON account_passwords (account, until_at);`},
	{Name: "what else proves who somebody is", SQL: `
		-- What an application says its codes by is among the secrets (secrets.FactorRef). used is
		-- the last thirty seconds a code was taken of.
		CREATE TABLE account_factors (
			id      TEXT PRIMARY KEY,
			account TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
			kind    TEXT NOT NULL,
			name    TEXT NOT NULL,
			used    BIGINT NOT NULL,
			made_at <time> NOT NULL,
			seen_at <time> NOT NULL
		);
		CREATE INDEX account_factors_of ON account_factors (account);
		-- The codes somebody wrote down, kept as passwords are, those of one person with one salt.
		CREATE TABLE account_recovery (
			account TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
			code    TEXT NOT NULL,
			PRIMARY KEY (account, code)
		);
		-- The codes that let one more computer in, of which only the hash is here.
		CREATE TABLE account_invites (
			account  TEXT NOT NULL REFERENCES accounts(name) ON DELETE CASCADE,
			hash     <bytes> NOT NULL,
			made_at  <time> NOT NULL,
			until_at <time> NOT NULL
		);
		CREATE INDEX account_invites_of ON account_invites (account);`},
	{Name: "the security keys", SQL: `
		-- What a key is asked by, and what its signatures are looked at with: used is how many it
		-- has made.
		ALTER TABLE account_factors ADD COLUMN handle <bytes>;
		ALTER TABLE account_factors ADD COLUMN public_key <bytes>;
		CREATE UNIQUE INDEX account_factors_by ON account_factors (handle);`},
	{Name: "the accounts of a directory", SQL: `
		-- source is '' for an account of this server. Of one that a directory has: what it never
		-- changes of them, what people call them, what changes with their password there, and when
		-- it last answered for them.
		ALTER TABLE accounts ADD COLUMN source TEXT NOT NULL DEFAULT '';
		ALTER TABLE accounts ADD COLUMN outside_id TEXT;
		ALTER TABLE accounts ADD COLUMN called TEXT NOT NULL DEFAULT '';
		ALTER TABLE accounts ADD COLUMN stamp TEXT NOT NULL DEFAULT '';
		ALTER TABLE accounts ADD COLUMN confirmed_at <time>;
		CREATE UNIQUE INDEX accounts_by_outside ON accounts (outside_id);`},
}}

// load reads the accounts, in the order of their names.
func load(db database.Querier) ([]Account, error) {
	list, place := []Account{}, map[string]int{}
	rows, err := db.Query(`SELECT name, role, writes, mibs, agent, disabled, COALESCE(password, ''), COALESCE(password_at, made_at), given, made_at,
		source, COALESCE(outside_id, ''), called, stamp, COALESCE(confirmed_at, made_at) FROM accounts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a Account
		err = errors.Join(err, rows.Scan(&a.Name, &a.Role, &a.Writes, &a.Mibs, &a.Agent, &a.Disabled, &a.password, database.Time(&a.PasswordAt), &a.Given, database.Time(&a.Made),
			&a.Source, &a.outside, &a.Called, &a.stamp, database.Time(&a.Confirmed)))
		if a.Source == "" {
			a.Confirmed = time.Time{}
		}
		place[a.Name] = len(list)
		list = append(list, a)
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return nil, err
	}
	if rows, err = db.Query(`SELECT account, group_id FROM account_groups ORDER BY account, group_id`); err != nil {
		return nil, err
	}
	for rows.Next() {
		var name, group string
		err = errors.Join(err, rows.Scan(&name, &group))
		if i, ok := place[name]; ok {
			list[i].Groups = append(list[i].Groups, group)
		}
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return nil, err
	}
	if rows, err = db.Query(`SELECT account, id, hash, computer, place, computer_key, kept, agent, made_at, seen_at, until_at FROM account_tokens ORDER BY account, made_at, id`); err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var t Token
		err = errors.Join(err, rows.Scan(&name, &t.ID, &t.hash, &t.From, &t.Place, &t.Key, &t.Kept, &t.Agent, database.Time(&t.Made), database.Time(&t.Seen), database.Time(&t.Until)))
		if i, ok := place[name]; ok {
			list[i].Tokens = append(list[i].Tokens, t)
		}
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return nil, err
	}
	if rows, err = db.Query(`SELECT account, computer_key, computer, place, made_at, seen_at FROM account_computers ORDER BY account, seen_at DESC, computer_key`); err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var c Computer
		err = errors.Join(err, rows.Scan(&name, &c.Key, &c.Name, &c.Place, database.Time(&c.Made), database.Time(&c.Seen)))
		if i, ok := place[name]; ok {
			list[i].Computers = append(list[i].Computers, c)
		}
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return nil, err
	}
	if rows, err = db.Query(`SELECT account, computer_key, failed, last_at FROM account_locks ORDER BY account, computer_key`); err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var l Lock
		err = errors.Join(err, rows.Scan(&name, &l.Key, &l.Failed, database.Time(&l.Last)))
		if i, ok := place[name]; ok {
			list[i].Locks = append(list[i].Locks, l)
		}
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return nil, err
	}
	if rows, err = db.Query(`SELECT account, id, kind, name, used, handle, public_key, made_at, seen_at FROM account_factors ORDER BY account, made_at, id`); err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var f Factor
		err = errors.Join(err, rows.Scan(&name, &f.ID, &f.Kind, &f.Name, &f.used, &f.handle, &f.public, database.Time(&f.Made), database.Time(&f.Seen)))
		if i, ok := place[name]; ok {
			list[i].Factors = append(list[i].Factors, f)
		}
	}
	if err = errors.Join(err, rows.Err()); err != nil {
		return nil, err
	}
	if rows, err = db.Query(`SELECT account, COUNT(*) FROM account_recovery GROUP BY account`); err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var n int
		err = errors.Join(err, rows.Scan(&name, &n))
		if i, ok := place[name]; ok {
			list[i].Recovery = n
		}
	}
	return list, errors.Join(err, rows.Err())
}
