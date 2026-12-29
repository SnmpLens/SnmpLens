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

// A port that one of the two has is not given for both.
func TestAPortForBothIsFreeOverEach(t *testing.T) {
	for _, network := range []string{"tcp", "udp"} {
		mine.Lock()
		if len(mine.starts) == 0 {
			mine.Unlock()
			Free(t, network, "127.0.0.1")
			mine.Lock()
		}
		// The ports that come next are held over one of the two, fifty in a row.
		each := size - 1
		var kept []int
		for i := range size / 2 {
			n := (mine.given + i) % (each * len(mine.starts))
			kept = append(kept, mine.starts[n/each]+1+n%each)
		}
		mine.Unlock()
		for _, port := range kept {
			at := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
			if network == "udp" {
				if c, err := net.ListenPacket(network, at); err == nil {
					defer c.Close()
				}
			} else if l, err := net.Listen(network, at); err == nil {
				defer l.Close()
			}
		}
		got := Both(t, "127.0.0.1")
		if slices.Contains(kept, got) {
			t.Errorf("%d is given, which something has over %s", got, network)
		}
		for _, over := range []string{"tcp", "udp"} {
			if err := opens(over, net.JoinHostPort("127.0.0.1", fmt.Sprint(got))); err != nil {
				t.Errorf("%s: %v", over, err)
			}
		}
	}
}

func TestNothingAnswersAtAClosedPort(t *testing.T) {
	if c, err := net.Dial("tcp", Closed(t, "tcp")); err == nil {
		c.Close()
		t.Error("something does")
	}
}
