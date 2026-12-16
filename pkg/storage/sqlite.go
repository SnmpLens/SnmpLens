//go:build !js

package storage

import (
	"errors"

	// The driver: SQLite in pure Go. A browser has none (design/wasm-demo.md),
	// and is given the one it carries instead (sqlite_js.go).
	sqlite "modernc.org/sqlite"
)

// permanentWrite reports whether a write will fail the same way for ever.
//
// Decided on the CODE, never on the text -- the rule pkg/notify already follows
// for deciding whether a delivery is worth retrying, and for the same reason:
// the message ends with whatever the engine wrote, and matching on it is how a
// retryable failure gets discarded or an unretryable one gets retried for ever.
//
// A constraint failure is the permanent case: the row will be refused on every
// attempt. Everything else -- SQLITE_BUSY above all, which is ordinary on a
// machine where the trap listener and the router are also writing -- is
// transient, and keeping those points is the whole point of the put-back.
func permanentWrite(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	return e.Code()&0xff == sqliteConstraint
}
