package native

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// runsOf is the text cut into its tokens' classes, the plain parts as "",
// two neighbours of one class as one run: what tokenize.test.mjs reads out of
// highlight()'s markup.
func runsOf(text string, toks []smiToken) [][2]string {
	rs := []rune(text)
	var runs [][2]string
	push := func(from, to int, class string) {
		if from >= to {
			return
		}
		piece := string(rs[from:to])
		if n := len(runs); n > 0 && runs[n-1][1] == class {
			runs[n-1][0] += piece
			return
		}
		runs = append(runs, [2]string{piece, class})
	}
	at := 0
	for _, t := range toks {
		push(at, t.start, "")
		push(t.start, t.end, t.class)
		at = t.end
	}
	push(at, len(rs), "")
	return runs
}

func TestTheTokeniserIsTheWebviews(t *testing.T) {
	raw, err := os.ReadFile("testdata/smitokens.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name string
		Text string
		Runs [][2]string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 10 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		got := runsOf(c.Text, tokeniseSMI(c.Text))
		if len(got) == 0 && len(c.Runs) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.Runs) {
			t.Errorf("%s:\n got %q\nwant %q", c.Name, got, c.Runs)
		}
	}
}
