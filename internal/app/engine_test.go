package app

import (
	"encoding/json"
	"testing"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator/simtest"
)

// testEngine opens an engine on dir for a, sharing a's secret store as startup
// does, and closes it when the test ends. emitter may be nil.
func testEngine(t *testing.T, a *App, dir string, emitter engine.Emitter) *engine.Engine {
	t.Helper()
	eng := engine.New(engine.Options{DataDir: dir, Secrets: a.secrets, Emitter: emitter})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	a.useEngine(eng)
	return eng
}

// sessionCommunity is the community kept for a session in the secret store.
func sessionCommunity(t *testing.T, a *App, id string) string {
	t.Helper()
	raw, err := a.secrets.Get(secrets.SessionRef(id))
	if err != nil {
		return ""
	}
	var creds struct {
		Community string `json:"community"`
	}
	if err := json.Unmarshal([]byte(raw), &creds); err != nil {
		t.Fatal(err)
	}
	return creds.Community
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	return simtest.FreePort(t, "") // where a trap listener is
}
