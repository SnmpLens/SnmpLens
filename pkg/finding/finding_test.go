package finding

import (
	"encoding/json"
	"testing"
)

// The report saved as JSON and the one that crosses from a server are read back by these
// numbers.
func TestTheGradesKeepTheirNumbers(t *testing.T) {
	b, err := json.Marshal([]Finding{{Good, "a", nil}, {Note, "b", nil}, {Warn, "c", nil}, {Bad, "d", []any{"port", 3}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `[{"grade":0,"code":"a"},{"grade":1,"code":"b"},{"grade":2,"code":"c"},{"grade":3,"code":"d","args":["port",3]}]`; got != want {
		t.Errorf("%s", got)
	}
}
