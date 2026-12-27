package native

import (
	"os"
	"sync"
	"testing"

	"SnmpLens/internal/worded"
)

// theirs is read once for all the tests.
var theirs = sync.OnceValues(func() (*worded.Words, error) { return worded.English(os.DirFS("../../frontend/src/i18n")) })

// agentWords are the sentences an AI agent is told what a tool found by. The test of every
// tool holds them to the window's.
func agentWords(t *testing.T) *worded.Words {
	t.Helper()
	w, err := theirs()
	if err != nil {
		t.Fatal(err)
	}
	return w
}
