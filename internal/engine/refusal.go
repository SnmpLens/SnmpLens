package engine

import "errors"

// refusal is an error with a name, which crosses to another process with it: a window
// says it in its own words, and knows by it what there is to do.
type refusal struct{ code, text string }

func (r *refusal) Error() string     { return r.text }
func (r *refusal) ErrorCode() string { return r.code }

// CodeOf is an error's name, "" when it has none.
func CodeOf(err error) string {
	var c interface{ ErrorCode() string }
	if errors.As(err, &c) {
		return c.ErrorCode()
	}
	return ""
}

var (
	// ErrGone is something that somebody has deleted since it was read.
	ErrGone = &refusal{"gone", "somebody has deleted it since it was opened"}
	// ErrOvertaken is something that somebody has saved since it was read.
	ErrOvertaken = &refusal{"overtaken", "somebody has saved it since it was opened"}
)
