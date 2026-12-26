package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/fido"
)

// A key is asked to sign the question of the server and the certificate this window saw, and
// is asked nothing when one of the two is missing.
func TestAKeySignsWhatThisWindowSaw(t *testing.T) {
	var asked fido.Request
	did := ""
	by := func(what string) byKey {
		return func(_ context.Context, r fido.Request) (fido.Answer, error) {
			asked, did = r, what
			return fido.Answer{ID: []byte("k")}, nil
		}
	}
	use := func(a team.Ask) error {
		did = ""
		_, err := useKey(t.Context(), a, "ana", by("make"), by("sign"))
		return err
	}
	ask := team.Ask{For: team.AsksCode, Question: []byte("q"), Keys: [][]byte{[]byte("k")}, Shown: []byte("the certificate")}
	if err := use(ask); err != nil || did != "sign" || !slices.Equal(asked.ClientData, fido.ClientData(fido.Signing, []byte("q"), []byte("the certificate"))) || len(asked.Known) != 1 {
		t.Errorf("%s, %+v, %v", did, asked, err)
	}
	ask.For, ask.User = team.AsksFactor, []byte("u")
	if err := use(ask); err != nil || did != "make" || !slices.Equal(asked.ClientData, fido.ClientData(fido.Making, []byte("q"), []byte("the certificate"))) || string(asked.User) != "u" || asked.Name != "ana" {
		t.Errorf("%s, %+v, %v", did, asked, err)
	}
	for what, a := range map[string]team.Ask{
		"no question":    {For: team.AsksCode, Shown: ask.Shown},
		"no certificate": {For: team.AsksCode, Question: ask.Question},
		"nobody":         {For: team.AsksFactor, Question: ask.Question, Shown: ask.Shown},
	} {
		if err := use(a); !errors.Is(err, fido.ErrWrong) || did != "" {
			t.Errorf("%s: %s, %v", what, did, err)
		}
	}
}
