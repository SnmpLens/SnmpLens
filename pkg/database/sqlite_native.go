//go:build !js

package database

import (
	"errors"

	// The driver: SQLite in pure Go. A browser has none (design/wasm-demo.md), and is
	// given the one it carries instead (sqlite_js.go).
	sqlite "modernc.org/sqlite"
)

func refused(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqliteConstraint
}
