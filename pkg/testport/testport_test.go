package testport

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const many = size + size/2 // more than a block

// Another process running at the same time is given none of this one's ports, and none
// comes twice.
func TestNoPortIsGivenTwice(t *testing.T) {
	var got []string
	for range many {
		got = append(got, fmt.Sprint(Free(t, "udp", "127.0.0.1")))
	}
	if os.Getenv("SNMPLENS_TEST_PORTS") != "" {
		fmt.Println("ports", strings.Join(got, " "))
		return
	}
	other := exec.Command(os.Args[0], "-test.run=^TestNoPortIsGivenTwice$", "-test.v")
	other.Env = append(os.Environ(), "SNMPLENS_TEST_PORTS=1")
	out, err := other.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for line := range strings.Lines(string(out)) {
		if ports, ok := strings.CutPrefix(line, "ports "); ok {
			got = append(got, strings.Fields(ports)...)
		}
	}
	if len(got) != 2*many {
		t.Fatalf("%d ports\n%s", len(got), out)
	}
	slices.Sort(got)
	if all := len(got); len(slices.Compact(got)) != all {
		t.Errorf("one was given twice: %s", got)
	}
}

func TestNothingAnswersAtAClosedPort(t *testing.T) {
	if c, err := net.Dial("tcp", Closed(t, "tcp")); err == nil {
		c.Close()
		t.Error("something does")
	}
}
