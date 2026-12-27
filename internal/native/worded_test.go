package native

import (
	"os"
	"testing"

	"SnmpLens/internal/worded"
)

// agentWords are the sentences an AI agent is told what a tool found by. The test of every
// tool holds them to the window's.
func agentWords(t *testing.T) *worded.Words {
	t.Helper()
	w, err := worded.English(os.DirFS("../../frontend/src/i18n"))
	if err != nil {
		t.Fatal(err)
	}
	return w
}
