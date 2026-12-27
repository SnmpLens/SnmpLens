package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/finding"
	"SnmpLens/pkg/network"
)

var pathCode = regexp.MustCompile(`"(path\.[A-Za-z]+)"`)

// Path is a way of four steps: the second limits its answers, the third is two routers used
// in turn then two others, and one packet in five is lost before the host. A server gives
// it as this computer does.
func (f fakeTools) Path(ctx context.Context, q network.PathRequest, each func(network.PathNews)) error {
	about := fmt.Sprintf("path %s %s %d %s", q.Target, q.Over, q.Rounds, q.Every)
	if q.Port > 0 {
		about += " port " + strconv.Itoa(q.Port)
	}
	if q.Names {
		about += " names"
	}
	if q.Largest {
		about += " largest"
	}
	f.note(about)
	if f.netErr != nil {
		return f.netErr
	}
	at := time.Now()
	each(network.PathNews{Start: &network.PathStart{Address: "192.0.2.80", At: at.Add(-2 * time.Minute)}})
	host := network.PathEnd
	if q.Over == network.PathTCP {
		host = network.PathOpen
	}
	rounds := 120
	if q.Rounds > 0 {
		rounds = q.Rounds
	}
	for n := 1; n <= rounds; n++ {
		s := float64(n - 1)
		p := func(hop int, what, from string, ms float64) network.PathProbe {
			if what == network.PathLost {
				from, ms = "", 0
			}
			return network.PathProbe{Round: n, Hop: hop, S: s, What: what, From: from, Ms: ms}
		}
		limited, third, lost := network.PathStep, "203.0.113."+strconv.Itoa(1+n%2), n%5 == 0
		if n%3 != 1 {
			limited = network.PathLost
		}
		if n > 80 {
			third = "203.0.113." + strconv.Itoa(3+n%2)
		}
		end := host
		if lost {
			end = network.PathLost
		}
		each(network.PathNews{Probes: []network.PathProbe{p(1, network.PathStep, "10.0.0.254", 0.4), p(2, limited, "198.51.100.1", 3),
			p(3, network.PathStep, third, 9+float64(n%4)), p(4, end, "192.0.2.80", 41+float64(n%7))}, Rounds: []network.PathRound{{S: s, Reached: !lost}}})
	}
	if q.Names {
		each(network.PathNews{Names: map[string]string{"10.0.0.254": "box.lan", "192.0.2.80": "www.example"}})
	}
	if q.Largest {
		each(network.PathNews{Largest: &network.PathLargest{Octets: 1400, Link: 1500, Step: 3, Black: true}})
	}
	if f.ipHold != nil {
		select {
		case <-f.ipHold: // the server goes
			return errors.New("the server is gone")
		case <-ctx.Done():
		}
	}
	return nil
}

func (f fakeTools) Largest(ctx context.Context, target string, each func(network.PathLargest)) (network.PathLargest, error) {
	f.note("largest " + target)
	each(network.PathLargest{Trying: 1500, Link: 1500})
	if f.ipHold != nil {
		<-ctx.Done()
		return network.PathLargest{}, nil
	}
	return network.PathLargest{Octets: 1400, Link: 1500, By: "10.0.0.254"}, f.netErr
}

func followedTo(t *testing.T, target string) (*shell, *tracePage) {
	t.Helper()
	s := openNetwork(t, netTraceroute)
	s.frame()
	p := &s.u.network.trace
	p.target.SetText(target)
	return s, p
}

func TestAPathIsFollowed(t *testing.T) {
	s, p := followedTo(t, "www.example")
	s.wants("At most 30 probes leave every 1 s.", "Follows the way to a host")
	p.largest.Value = true
	s.frame()
	s.wants("The largest packet takes up to 165 more.")
	s.push(&p.ask.run)
	s.settle("the path", func() bool { return p.ask.cancel == nil && p.ask.report != nil })
	if got := s.lastCall(); got != "path www.example icmp 0 1s names largest" {
		t.Errorf("asked %q", got)
	}
	s.frame()
	s.wants("The host answers at step 4, in 4", "20 % of what goes to the host is lost (24 of 120), and it begins between steps 3 and 4.",
		"Step 2 answers little: a router that limits its answers, not a loss.", "The way changed at ", "from step 3 on",
		"Packets over 1,400 bytes vanish after step 3", "box.lan (10.0.0.254)", "www.example (192.0.2.80)", "203.0.113.4", "66.7 %", "120 rounds")
	// The last step's times are drawn, until another is pressed.
	s.wants("Step 4: www.example (192.0.2.80)")
	s.push(&p.steps[1])
	s.frame()
	s.wants("Step 1: box.lan (10.0.0.254)")
	if drawn := s.drawn(); strings.Contains(drawn, "From:") || strings.Contains(drawn, "From this computer") {
		t.Errorf("a window alone says where from:\n%s", drawn)
	}
	if pathLosesFrom(p.ask.report) != 4 {
		t.Errorf("a loss is shown from step %d on", pathLosesFrom(p.ask.report))
	}

	text := sectionsText(s.u.pathSections(true))
	for _, w := range []string{"Verdict", "[X]", "The way to www.example (192.0.2.80), ICMP", "4\twww.example (192.0.2.80)\t20 %\t120", "Changes of the way"} {
		if !strings.Contains(text, w) {
			t.Errorf("the text has no %q:\n%s", w, text)
		}
	}
	if _, err := json.Marshal(p.ask.report); err != nil {
		t.Error(err)
	}
}

// Once is the traceroute as it was; a port is asked for with TCP alone.
func TestAPathOverTCPAndOnce(t *testing.T) {
	s, p := followedTo(t, "www.example")
	if strings.Contains(s.drawn(), "Port:") {
		t.Error("a port is asked for without TCP")
	}
	p.over.Choose(2)
	p.rounds.Choose(1)
	p.names.Value = false
	s.frame()
	s.wants("Port:")
	p.ask.port.SetText("70000")
	s.said = nil
	s.push(&p.ask.run)
	if said := s.settle("a port that is none", func() bool { return len(s.said) > 0 }); !strings.Contains(said[0], "70000") {
		t.Errorf("said %q", said)
	}
	p.ask.port.SetText("443")
	s.push(&p.ask.run)
	s.settle("the path", func() bool { return p.ask.cancel == nil && p.ask.report != nil })
	if got := s.lastCall(); got != "path www.example tcp 1 1s port 443" {
		t.Errorf("asked %q", got)
	}
	s.frame()
	s.wants("Port 443 is open: the host takes the connection at step 4", "TCP 443", "1 round")
}

func TestAPathThatIsStopped(t *testing.T) {
	s, p := followedTo(t, "8.8.8.8")
	s.app.ipHold = make(chan struct{})
	s.push(&p.ask.run)
	s.settle("the rounds", func() bool { return p.ask.report != nil && p.ask.report.Rounds == 120 })
	s.frame()
	s.wants("Stop", "Asking")
	if s.u.netRunning(netTraceroute) == "" {
		t.Error("the list of tools does not say that it goes on")
	}
	s.push(&p.ask.stop)
	s.settle("the stop", func() bool { return p.ask.cancel == nil })
	if p.ask.report.Rounds != 120 || len(s.said) > 0 || p.ask.failed != "" {
		t.Errorf("stopped with %d rounds, saying %q and %q", p.ask.report.Rounds, s.said, p.ask.failed)
	}

	// What a server found before it went is kept, with why it ended.
	s.push(&p.ask.run)
	s.settle("the rounds", func() bool { return p.ask.report != nil && p.ask.report.Rounds == 120 })
	close(s.app.ipHold)
	if said := s.settle("the end", func() bool { return p.ask.cancel == nil && len(s.said) > 0 }); said[0] != "It stopped: the server is gone" || p.ask.report == nil || p.ask.report.Rounds != 120 {
		t.Errorf("said %q with %v", said, p.ask.report)
	}

	s.app.ipHold, s.app.netErr = nil, errors.New("no route")
	s.push(&p.ask.run)
	s.settle("a failure", func() bool { return p.ask.failed != "" })
	s.frame()
	s.wants("no route")
}

func TestAFollowedPathIsMasked(t *testing.T) {
	s, p := followedTo(t, "www.example")
	p.largest.Value = true
	s.push(&p.ask.run)
	s.settle("the path", func() bool { return p.ask.cancel == nil && p.ask.report != nil })
	s.u.anon.on = true
	s.frame()
	got := s.drawn() + sectionsText(s.u.pathSections(true))
	for _, secret := range []string{"192.0.2.80", "203.0.113", "10.0.0.254", "box.lan", "198.51.100.1"} {
		if strings.Contains(got, secret) {
			t.Errorf("%s is shown", secret)
		}
	}
	report := &network.PathReport{}
	for _, c := range []finding.Finding{{Code: "path.refused", Args: []any{"address", "192.0.2.1", "step", 3, "why", network.PathNoHost}},
		{Code: "path.largestBy", Args: []any{"octets", 1400, "address", "192.0.2.1"}}} {
		if text := s.u.pathWords(report, c); strings.Contains(text, "192.0.2.1") {
			t.Errorf("%q", text)
		}
	}
}

// What the Assistant is told has the loss of each step.
func TestAPathIsToldToTheAssistant(t *testing.T) {
	s, p := followedTo(t, "www.example")
	s.push(&p.ask.run)
	s.settle("the path", func() bool { return p.ask.cancel == nil && p.ask.report != nil })
	said := &screenSaid{}
	s.u.pathSaid(said)
	text := strings.Join(said.lines, "\n")
	for _, w := range []string{"the host answered 96", "found: path.loss ", "hop 2: 198.51.100.1, 66.7 % lost of 120, 3.00 ms on average", "hop 4: 192.0.2.80, 20 % lost"} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
}

func TestEveryPathFindingIsSaid(t *testing.T) {
	s := openNetwork(t, netTraceroute)
	args := map[string]any{"steps": 5, "ms": 12.5, "port": 443, "at": 61.0, "address": "192.0.2.1", "step": 3, "error": "no", "lost": 4, "of": 20, "percent": 20.0,
		"from": 2, "to": 3, "count": 2, "all": 20.0, "low": 1.0, "high": 90.0, "octets": 1400}
	var all []any
	for k, v := range args {
		all = append(all, k, v)
	}
	of, codes := &network.PathReport{}, map[string][]any{}
	for _, c := range network.PathCodes() {
		codes[c] = all
	}
	list := []string{}
	tcp := &network.PathReport{Request: network.PathRequest{Over: network.PathTCP, Port: 443}}
	for c, args := range codes {
		// The time of the day alone is not written the same: an agent is told all in UTC.
		noon := func(r *network.PathReport) *network.PathReport {
			r.At = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
			return r
		}
		local := pathClock(noon(of), 61)
		for _, r := range []*network.PathReport{of, noon(tcp)} {
			f := finding.Finding{Code: c, Args: args}
			if said, want := agentWords(t).Path(r, f), strings.ReplaceAll(s.u.pathWords(r, f), local, "12:01:01"); said != want {
				t.Errorf("an agent is told %q where the window says %q", said, want)
			}
		}
		list = append(list, s.u.pathWords(of, finding.Finding{Code: c, Args: args}))
		if text := list[len(list)-1]; text == c || !strings.Contains(text, " ") || strings.ContainsAny(text, "{}") {
			t.Errorf("%s is said as %q", c, text)
		}
	}
	seen := map[string]bool{}
	for _, why := range []string{network.PathNoNet, network.PathNoHost, network.PathFiltered, network.PathBarred} {
		text := s.u.pathWords(of, finding.Finding{Code: "path.refused", Args: append([]any{"why", why}, all...)})
		if said := agentWords(t).Path(of, finding.Finding{Code: "path.refused", Args: append([]any{"why", why}, all...)}); said != text {
			t.Errorf("an agent is told %q where the window says %q", said, text)
		}
		if seen[text] {
			t.Errorf("%s is said as another: %q", why, text)
		}
		seen[text] = true
	}
	if first := s.u.pathWords(of, finding.Finding{Code: "path.slow", Args: []any{"from", 0, "to", 1, "ms", 30.0, "all", 31.0}}); !strings.Contains(first, "before step 1") {
		t.Errorf("%q", first)
	}
	if _, err := os.Stat("../../pkg/network/path_judge.go"); err != nil {
		t.Skip(err)
	}
	source, err := os.ReadFile("../../pkg/network/path_judge.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range pathCode.FindAllStringSubmatch(string(source), -1) {
		if _, ok := codes[m[1]]; !ok {
			t.Errorf("%s is said and not listed", m[1])
		}
	}
}

// The ping finds the largest echo, and draws its round trips.
func TestAPingFindsTheLargestSize(t *testing.T) {
	s := openNetwork(t, netPing)
	p := &s.u.network.ping
	s.frame()
	p.target.SetText("10.0.0.1")
	s.push(&p.biggest.run)
	s.settle("the size", func() bool { return p.biggest.cancel == nil && p.biggest.report != nil })
	if got := s.lastCall(); got != "largest 10.0.0.1" {
		t.Errorf("asked %q", got)
	}
	s.frame()
	s.wants("10.0.0.1 – The largest packet that goes through is 1,400 bytes: 10.0.0.254 says that more is too big. In an echo, that is 1,372 bytes of data.")

	s.app.ipHold = make(chan struct{})
	s.push(&p.biggest.run)
	s.settle("a size", func() bool { return p.biggest.report != nil && p.biggest.report.Trying > 0 })
	s.frame()
	s.wants("Trying packets of 1,500 bytes")
	s.push(&p.biggest.stop)
	s.settle("the stop", func() bool { return p.biggest.cancel == nil })
	s.frame()
	if strings.Contains(s.drawn(), "largest packet") {
		t.Error("something is said of a search that was stopped")
	}

	s.app.ipHold = nil
	s.push(&p.run)
	s.settle("the ping", func() bool { return !p.running && len(p.replies) == 4 })
	s.frame()
	if p.chartSt.size.Y == 0 {
		t.Error("the round trips are not drawn")
	}

	// Over TCP there is no size, nor from a computer that cannot look for it.
	p.mode.Choose(pingTCP)
	s.frame()
	if s.shows(&p.biggest.run) {
		t.Error("a size is looked for over TCP")
	}
}
