package assistant

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The test binary stands for Claude Code: started with a script in its
// environment, it answers as the program does, in the lines recorded from
// version 2.1.355.
func TestMain(m *testing.M) {
	if script := os.Getenv("ASSISTANT_TEST"); script != "" {
		play(script)
		return
	}
	os.Exit(m.Run())
}

const (
	initOurs  = `{"type":"system","subtype":"init","tools":["mcp__snmplens__targets"],"mcp_servers":[{"name":"snmplens","status":"connected"}]}`
	initShell = `{"type":"system","subtype":"init","tools":["mcp__snmplens__targets","Bash"],"mcp_servers":[{"name":"snmplens","status":"connected"}]}`
	initOther = `{"type":"system","subtype":"init","tools":[],"mcp_servers":[{"name":"snmplens","status":"connected"},{"name":"mail","status":"connected"}]}`
	initNone  = `{"type":"system","subtype":"init","tools":[],"mcp_servers":[{"name":"snmplens","status":"failed"}]}`
	success   = `{"type":"result","subtype":"success","is_error":false,"result":"x"}`
)

func text(s string) string {
	b, _ := json.Marshal(s)
	return `{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"text"}}}` + "\n" +
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":` + string(b) + `}}}`
}

func play(script string) {
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var asked struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Request struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		_ = json.Unmarshal(in.Bytes(), &asked)
		if asked.Type == "control_request" {
			fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true}`)
			continue
		}
		switch script {
		case "answers":
			if asked.Message.Content == "slow" {
				fmt.Println(initOurs)
				fmt.Println(text("one"))
				continue
			}
			fmt.Println("a notice, not a line of the protocol")
			fmt.Println(initOurs)
			fmt.Println(text("Let me look."))
			fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"mcp__snmplens__targets","input":{"a":1}}]}}`)
			fmt.Println(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","is_error":true}]}}`)
			fmt.Println(text("You asked: " + asked.Message.Content))
			fmt.Println(success)
		case "shell":
			fmt.Println(initShell)
			fmt.Println(text("never shown"))
		case "other server":
			fmt.Println(initOther)
		case "no server":
			fmt.Println(initNone)
		case "unsaid":
			fmt.Println(text("never shown"))
		case "own tool":
			fmt.Println(initOurs)
			fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}`)
		case "signed out":
			fmt.Println(initOurs)
			fmt.Println(`{"type":"assistant","error":"authentication_failed","message":{"content":[{"type":"text","text":"Not logged in"}]}}`)
			fmt.Println(`{"type":"result","subtype":"success","is_error":true,"result":"Not logged in"}`)
		case "crash":
			fmt.Fprintln(os.Stderr, "out of memory")
			os.Exit(3)
		case "stuck":
			time.Sleep(time.Minute)
		}
	}
	if script == "stuck" {
		time.Sleep(time.Minute)
	}
}

func start(t *testing.T, script string) (*Session, chan Event) {
	t.Helper()
	t.Setenv("ASSISTANT_TEST", script)
	events := make(chan Event, 100)
	self, _ := os.Executable()
	s, err := Start(Options{Path: self, Server: []string{"snmplens", "mcp"}, Dir: filepath.Join(t.TempDir(), "a"), System: "Be brief."}, func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, events
}

// until collects what is said up to an event of kind k.
func until(t *testing.T, events chan Event, k Kind) []Event {
	t.Helper()
	var out []Event
	for {
		select {
		case e := <-events:
			out = append(out, e)
			if e.Kind == k {
				return out
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("still waiting, after %+v", out)
		}
	}
}

func TestAnAnswerIsReadAsItComes(t *testing.T) {
	s, events := start(t, "answers")
	for _, q := range []string{"how many?", "and \"now\"?\nhere"} {
		if err := s.Ask(q); err != nil {
			t.Fatal(err)
		}
		got := until(t, events, Done)
		want := []Event{{Kind: Text, Text: "Let me look."}, {Kind: Call, ID: "t1", Tool: "targets", Input: `{"a":1}`},
			{Kind: CallDone, ID: "t1", Failed: true}, {Kind: Text, Text: "\n\nYou asked: " + q}, {Kind: Done}}
		if !slices.Equal(got, want) {
			t.Errorf("%q:\n%+v\nwant\n%+v", q, got, want)
		}
	}
	// Stopped, it says so and answers the next question.
	if err := s.Ask("slow"); err != nil {
		t.Fatal(err)
	}
	until(t, events, Text)
	if err := s.Ask("another"); !errors.Is(err, errBusy) {
		t.Errorf("a second question at once: %v", err)
	}
	s.Stop()
	if got := until(t, events, Done); !got[len(got)-1].Stopped || got[len(got)-1].Err != nil {
		t.Errorf("stopped: %+v", got)
	}
	if err := s.Ask("again"); err != nil {
		t.Error(err)
	}
	until(t, events, Done)
	s.Close()
	if got := until(t, events, Ended); got[len(got)-1].Err != nil {
		t.Errorf("closed: %+v", got)
	}
	if err := s.Ask("late"); err == nil {
		t.Error("a question to a session that ended")
	}
}

// Whatever a session has beside SnmpLens's tools ends it, before a word of
// its answer is shown.
func TestASessionWithOtherToolsIsEnded(t *testing.T) {
	for script, want := range map[string]error{
		"shell": ErrTools, "other server": ErrTools, "unsaid": ErrTools, "own tool": ErrTools, "no server": ErrServer,
	} {
		s, events := start(t, script)
		if err := s.Ask("x"); err != nil {
			t.Fatal(err)
		}
		got := until(t, events, Ended)
		if len(got) != 1 || !errors.Is(got[0].Err, want) {
			t.Errorf("%s: %+v, want %v alone", script, got, want)
		}
	}
}

func TestWhatGoesWrongIsSaid(t *testing.T) {
	s, events := start(t, "signed out")
	_ = s.Ask("x")
	if got := until(t, events, Done); !errors.Is(got[len(got)-1].Err, ErrSignedOut) {
		t.Errorf("signed out: %+v", got)
	}
	s, events = start(t, "crash")
	_ = s.Ask("x")
	if got := until(t, events, Ended); got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "out of memory") {
		t.Errorf("a crash: %+v", got)
	}
	// One that does not end by itself is ended.
	s, events = start(t, "stuck")
	from := time.Now()
	s.Close()
	if until(t, events, Ended); time.Since(from) > 15*time.Second {
		t.Errorf("closing took %s", time.Since(from))
	}
}

// What holds the program to SnmpLens's tools is on its command line.
func TestTheProgramIsHeldToOurTools(t *testing.T) {
	args := arguments("c", "s")
	for _, pair := range [][2]string{{"--tools", ""}, {"--setting-sources", ""}, {"--allowedTools", "mcp__snmplens"}, {"--permission-mode", "dontAsk"}, {"--mcp-config", "c"}, {"--system-prompt-file", "s"}} {
		if i := slices.Index(args, pair[0]); i < 0 || args[i+1] != pair[1] {
			t.Errorf("%s is not %q in %q", pair[0], pair[1], args)
		}
	}
	for _, alone := range []string{"--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence"} {
		if !slices.Contains(args, alone) {
			t.Errorf("%s is missing", alone)
		}
	}
}
