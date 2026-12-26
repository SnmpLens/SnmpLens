package database

import "testing"

func TestParametersAreNumbered(t *testing.T) {
	for in, want := range map[string]string{
		`SELECT 1`:                   `SELECT 1`,
		`a = ? AND b IN (?,?)`:       `a = $1 AND b IN ($2,$3)`,
		`?1 OR ?2 OR ?1`:             `$1 OR $2 OR $1`,
		`?2 OR ? OR ?1 OR ?`:         `$2 OR $3 OR $1 OR $4`,
		`'?' || ? || "a?b"`:          `'?' || $1 || "a?b"`,
		`'it''s?' = ?`:               `'it''s?' = $1`,
		"? -- why?\n ?":              "$1 -- why?\n $2",
		`? /* and ? */ ?`:            `$1 /* and ? */ $2`,
		`'never closed ?`:            `'never closed ?`,
		`-- nothing after ?`:         `-- nothing after ?`,
		"/* nor ?":                   "/* nor ?",
		`LIMIT ?`:                    `LIMIT $1`,
		`a->'x' = ? AND s LIKE '%?'`: `a->'x' = $1 AND s LIKE '%?'`,
	} {
		if got := numbered(in); got != want {
			t.Errorf("%s\n became %s", in, got)
		}
	}
}

func TestADocumentLosesItsNULsAndNothingElse(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":"b"}`:          `{"a":"b"}`,
		`{"a":"\u0000"}`:     `{"a":"\ufffd"}`,
		`{"a":"\\u0000"}`:    `{"a":"\\u0000"}`,
		`{"a":"\\\u0000"}`:   `{"a":"\\\ufffd"}`,
		`{"a":"\"\u0000\""}`: `{"a":"\"\ufffd\""}`,
		`\`:                  `\`,
	} {
		if got := JSON([]byte(in)); got != want {
			t.Errorf("%s became %s", in, got)
		}
	}
}
