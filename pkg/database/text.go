package database

import (
	"database/sql"
	"slices"
	"strconv"
	"strings"
)

// numbered is a statement with its parameters as PostgreSQL has them: ?3 is $3, and a "?" the
// one after the highest so far, as SQLite counts them.
func numbered(q string) string {
	if !strings.Contains(q, "?") {
		return q
	}
	var b strings.Builder
	b.Grow(len(q) + 16)
	// until copies q up to the end that follows i, itself included.
	until := func(i int, end string) int {
		if at := strings.Index(q[i:], end); at >= 0 {
			return i + at + len(end)
		}
		return len(q)
	}
	for i, n := 0, 0; i < len(q); {
		next := i + 1
		switch {
		case q[i] == '\'' || q[i] == '"':
			next = until(i+1, q[i:i+1])
		case strings.HasPrefix(q[i:], "--"):
			next = until(i, "\n")
		case strings.HasPrefix(q[i:], "/*"):
			next = until(i, "*/")
		case q[i] == '?':
			for next < len(q) && q[next] >= '0' && q[next] <= '9' {
				next++
			}
			which := n + 1
			if next > i+1 {
				which, _ = strconv.Atoi(q[i+1 : next])
			}
			n = max(n, which)
			b.WriteString("$" + strconv.Itoa(which))
			i = next
			continue
		}
		b.WriteString(q[i:next])
		i = next
	}
	return b.String()
}

// clean is what is written, without what PostgreSQL has no place for in a text: a NUL, and
// octets that are not UTF-8. Refused, a notification would be lost over one of them.
func clean(args []any) []any {
	var out []any
	for i, a := range args {
		var is any
		switch v := a.(type) {
		case string:
			if s := Text(v); s != v {
				is = s
			}
		case *string:
			if v != nil && Text(*v) != *v {
				is = Text(*v)
			}
		case sql.NullString:
			if s := Text(v.String); s != v.String {
				is = sql.NullString{String: s, Valid: v.Valid}
			}
		case []string:
			if slices.ContainsFunc(v, func(s string) bool { return Text(s) != s }) {
				list := make([]string, len(v))
				for j, s := range v {
					list[j] = Text(s)
				}
				is = list
			}
		}
		if is == nil {
			continue
		}
		if out == nil {
			out = slices.Clone(args)
		}
		out[i] = is
	}
	if out == nil {
		return args
	}
	return out
}

const unreadable = "\uFFFD"

// Text is s as both databases keep it: UTF-8, with no NUL.
func Text(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", unreadable), unreadable)
}

// JSON is a document encoding/json wrote, as a column of that type takes it: PostgreSQL
// refuses \u0000 in it, and with it the whole row.
func JSON(raw []byte) string {
	s := string(raw)
	const nul = `\u0000`
	if !strings.Contains(s, nul) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], nul):
			b.WriteString(`\ufffd`)
			i += len(nul)
		case s[i] == '\\' && i+1 < len(s):
			b.WriteString(s[i : i+2]) // whatever it escapes, a backslash included
			i += 2
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}
