package main

import (
	"os/exec"
	"strings"
	"testing"
)

// What the race detector is not compiled into shares no function with the rest of the program:
// a copy of a generic one would be taken for everybody's, and the detector would no longer see
// what it orders.
func TestWhatIsNotWatchedSharesNothing(t *testing.T) {
	args := append(append([]string{"list", "-export", "-f", "{{.ImportPath}} {{.Export}}"}, watched(true, nil)...), unwatched...)
	out, err := exec.Command("go", args...).Output()
	if err != nil {
		t.Fatalf("go %s: %v", strings.Join(args, " "), err)
	}
	seen := 0
	for line := range strings.Lines(string(out)) {
		pkg, archive, _ := strings.Cut(strings.TrimSpace(line), " ")
		symbols, err := exec.Command("go", "tool", "nm", archive).Output()
		if err != nil || !strings.Contains(string(symbols), " T ") {
			t.Fatalf("the functions of %s cannot be listed: %v", pkg, err)
		}
		seen++
		for symbol := range strings.Lines(string(symbols)) {
			if strings.Contains(symbol, " T ") && strings.Contains(symbol, "go.shape.") {
				t.Errorf("%s has a copy of %s: it is to be compiled with the race detector", pkg, strings.TrimSpace(symbol))
				break
			}
		}
	}
	if seen != len(unwatched) {
		t.Errorf("%d packages of %d were looked at", seen, len(unwatched))
	}
}

// Every test is in one process and one only, however many a package has.
func TestEachTestIsDealtOnce(t *testing.T) {
	for _, n := range []int{0, 1, 24, 25, 26, 657} {
		names := make([]string, n)
		for i := range names {
			names[i] = "Test" + strings.Repeat("x", i)
		}
		dealt := map[string]int{}
		for _, hand := range hands(names, 25) {
			if len(hand) == 0 || len(hand) > 25 {
				t.Errorf("%d tests: a process has %d", n, len(hand))
			}
			for _, name := range hand {
				dealt[name]++
			}
		}
		for _, name := range names {
			if dealt[name] != 1 {
				t.Errorf("%d tests: one is run %d times", n, dealt[name])
			}
		}
	}
}

func TestWhatATestTookIsRead(t *testing.T) {
	out := "=== RUN   TestA\n--- PASS: TestA (1.50s)\n    --- PASS: TestA/within (1.00s)\n" +
		"no line's end--- FAIL: TestB (0.25s)\n--- SKIP: TestC (0.00s)\nPASS\n"
	list := times(done{share: share{binary: binary{pkg: "p"}}, out: []byte(out)})
	if len(list) != 3 || list[0].name != "p TestA" || list[0].took.Seconds() != 1.5 || list[1].name != "p TestB" {
		t.Errorf("%+v", list)
	}
	if said := told([]byte(out)); said != "no line's end--- FAIL: TestB (0.25s)\nPASS\n" {
		t.Errorf("%q", said)
	}
}
