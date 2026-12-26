package accounts

import (
	_ "embed"
	"errors"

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
}}

// load reads the accounts, in the order of their names.
func load(db database.Querier) ([]Account, error) {
	list, place := []Account{}, map[string]int{}
	rows, err := db.Query(`SELECT name, role, writes, mibs, agent, disabled, COALESCE(password, ''), made_at FROM accounts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a Account
		err = errors.Join(err, rows.Scan(&a.Name, &a.Role, &a.Writes, &a.Mibs, &a.Agent, &a.Disabled, &a.password, database.Time(&a.Made)))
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
	if rows, err = db.Query(`SELECT account, id, hash, computer, place, kept, agent, made_at, seen_at, until_at FROM account_tokens ORDER BY account, made_at, id`); err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var t Token
		err = errors.Join(err, rows.Scan(&name, &t.ID, &t.hash, &t.From, &t.Place, &t.Kept, &t.Agent, database.Time(&t.Made), database.Time(&t.Seen), database.Time(&t.Until)))
		if i, ok := place[name]; ok {
			list[i].Tokens = append(list[i].Tokens, t)
		}
	}
	return list, errors.Join(err, rows.Err())
}
