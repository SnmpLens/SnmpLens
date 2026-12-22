// Package assistant runs the AI agent a person already has as the assistant of
// SnmpLens's window (design/mcp.md, The assistant): their own program, signed
// in as they signed it in, given SnmpLens's tools and nothing else.
//
// What a device sends reaches the agent — a sysDescr, an ifAlias, a trap's
// text — and is written by whoever configures the device. So an agent with a
// shell, or with the person's files, is one a device could talk into using
// them. Every session is started with none of its own tools, and says at each
// question which it has: one that has any other is ended before it answers.
package assistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/agentcli"
)

// Kind is what an Event says.
type Kind int

const (
	// Text is a piece of the answer, to add to what came before.
	Text Kind = iota
	// Call is a tool the agent uses, Input its arguments as JSON.
	Call
	// CallDone is that call's end, Failed when it was refused or failed.
	CallDone
	// Done is the end of an answer: Err when there was none to give, Stopped
	// when the person stopped it.
	Done
	// Ended is the end of the session: nothing comes after it. Err says why,
	// nil when Close asked for it.
	Ended
)

// Event is what a session says while it answers.
type Event struct {
	Kind    Kind
	Text    string
	ID      string
	Tool    string
	Input   string
	Failed  bool
	Stopped bool
	Err     error
}

// Options are what a session is started with.
type Options struct {
	// Path is the program, as agentcli found it.
	Path string
	// Server is the command of SnmpLens's MCP server.
	Server []string
	// Dir is the session's own directory, made if need be. The program reads
	// what it remembers of the directory it is started in: started in the
	// person's, it brought notes about something else entirely into the
	// conversation, and sent them.
	Dir string
	// System is what the agent is told of its part.
	System string
}

var (
	// ErrSignedOut is a program nobody is signed in to.
	ErrSignedOut = errors.New("nobody is signed in to Claude Code: run claude in a terminal, sign in, then ask again")
	// ErrTools is an agent that has more than SnmpLens's tools.
	ErrTools = errors.New("this version of Claude Code kept tools of its own, so SnmpLens ended the session")
	// ErrServer is an agent that did not get SnmpLens's tools.
	ErrServer = errors.New("the agent could not start SnmpLens's server")
	errBusy   = errors.New("the assistant is still answering")
	errEnded  = errors.New("the session has ended")
)

const (
	toolPrefix = "mcp__" + agentcli.ServerName + "__"
	// lineMax bounds one line of the program's: a tool's answer is one, and is
	// 40 KB at most.
	lineMax = 16 << 20
	// closeGrace is how long the program has to end by itself.
	closeGrace = 3 * time.Second
)

// Session is one conversation, which remembers what was said in it.
type Session struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	emit   func(Event)
	ended  chan struct{}

	mu       sync.Mutex
	in       io.WriteCloser
	busy     bool // a question waits for its answer
	stopped  bool // the person stopped it
	closing  bool
	over     bool
	why      error // why the session was ended from here
	requests int
}

// Start starts a session. emit is called from one goroutine, in order.
func Start(o Options, emit func(Event)) (*Session, error) {
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	// Given as files: on Windows the program may be a .cmd, whose arguments
	// cannot carry the quotes of a JSON text.
	config := filepath.Join(o.Dir, "mcp.json")
	system := filepath.Join(o.Dir, "instructions.txt")
	server := map[string]any{"command": o.Server[0], "args": o.Server[1:]}
	body, err := json.Marshal(map[string]any{"mcpServers": map[string]any{agentcli.ServerName: server}})
	if err != nil {
		return nil, err
	}
	if err := errors.Join(os.WriteFile(config, body, 0o600), os.WriteFile(system, []byte(o.System), 0o600)); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := agentcli.Command(ctx, o.Path, arguments(config, system)...)
	cmd.Dir = o.Dir
	// Set when SnmpLens itself was started from a session of the program,
	// which then refuses to run inside itself.
	cmd.Env = slices.DeleteFunc(cmd.Env, func(e string) bool {
		k, _, _ := strings.Cut(e, "=")
		return k == "CLAUDECODE" || k == "CLAUDE_CODE_ENTRYPOINT" || k == "CLAUDE_CODE_SSE_PORT"
	})
	cmd.WaitDelay = closeGrace
	errs := &tail{}
	cmd.Stderr = errs
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	s := &Session{cmd: cmd, cancel: cancel, emit: emit, in: in, ended: make(chan struct{})}
	go s.read(out, errs)
	return s, nil
}

// arguments are what holds Claude Code to SnmpLens's tools: none of its own,
// no server but ours, none of the person's settings, hooks and commands, and
// anything else refused rather than asked about.
func arguments(config, system string) []string {
	return []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--tools", "", "--allowedTools", strings.TrimSuffix(toolPrefix, "__"), "--permission-mode", "dontAsk",
		"--strict-mcp-config", "--mcp-config", config, "--setting-sources", "", "--disable-slash-commands",
		"--no-session-persistence", "--system-prompt-file", system,
	}
}

// Ask puts a question. One at a time: the answer ends with Done.
func (s *Session) Ask(question string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over || s.closing {
		return errEnded
	}
	if s.busy {
		return errBusy
	}
	if err := s.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": question}}); err != nil {
		return err
	}
	s.busy, s.stopped = true, false
	return nil
}

// Stop ends the answer under way; the conversation goes on.
func (s *Session) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy || s.stopped || s.over {
		return
	}
	s.stopped = true
	s.requests++
	_ = s.send(map[string]any{"type": "control_request", "request_id": fmt.Sprintf("stop-%d", s.requests),
		"request": map[string]any{"subtype": "interrupt"}})
}

// Close ends the session, and waits for the program to be gone.
func (s *Session) Close() {
	s.mu.Lock()
	if !s.closing {
		s.closing = true
		_ = s.in.Close()
	}
	s.mu.Unlock()
	select {
	case <-s.ended:
	case <-time.After(closeGrace):
		s.cancel()
		<-s.ended
	}
}

func (s *Session) send(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.in.Write(append(line, '\n'))
	return err
}

// end ends the session for a reason found here.
func (s *Session) end(why error) {
	s.mu.Lock()
	if s.why == nil {
		s.why = why
	}
	s.mu.Unlock()
	s.cancel()
}

// line is what is read of a line of the program's.
type line struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	// Parent is set on what an agent started by the agent says.
	Parent  string   `json:"parent_tool_use_id"`
	Tools   []string `json:"tools"`
	Servers []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	Event struct {
		Type  string `json:"type"`
		Block struct {
			Type string `json:"type"`
		} `json:"content_block"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	// Error is why an answer could not be had.
	Error   json.RawMessage `json:"error"`
	IsError bool            `json:"is_error"`
	Result  string          `json:"result"`
}

type block struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	ToolID  string          `json:"tool_use_id"`
	IsError bool            `json:"is_error"`
}

func (s *Session) read(out io.Reader, errs *tail) {
	defer close(s.ended)
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64<<10), lineMax)
	t := turn{s: s}
	for lines.Scan() {
		var l line
		if json.Unmarshal(lines.Bytes(), &l) != nil {
			continue // not the protocol: a notice of the program's
		}
		if err := t.take(l); err != nil {
			s.end(err)
			break
		}
	}
	if err := lines.Err(); err != nil {
		s.end(err)
	}
	_, _ = io.Copy(io.Discard, out)
	err := s.cmd.Wait()
	s.cancel()
	s.mu.Lock()
	why := s.why
	if why == nil && !s.closing {
		why = errors.New("the agent stopped")
		if said := errs.last(); said != "" {
			why = fmt.Errorf("the agent stopped: %s", said)
		} else if err != nil {
			why = fmt.Errorf("the agent stopped: %w", err)
		}
	}
	s.over, s.busy = true, false
	s.mu.Unlock()
	s.emit(Event{Kind: Ended, Err: why})
}

// turn is the answer being read.
type turn struct {
	s *Session
	// checked says the session has said which tools it has.
	checked bool
	wrote   bool
	apart   bool // the next text starts a paragraph
	signed  bool // nobody is signed in
}

func (t *turn) take(l line) error {
	if l.Parent != "" {
		return nil
	}
	switch l.Type {
	case "system":
		if l.Subtype != "init" {
			return nil
		}
		if err := held(l); err != nil {
			return err
		}
		t.checked = true
	case "stream_event":
		// Said again before every answer, so an answer nothing vouched for is
		// not shown.
		if !t.checked {
			return ErrTools
		}
		switch e := l.Event; {
		case e.Type == "content_block_start" && e.Block.Type == "text":
			t.apart = t.wrote
		case e.Type == "content_block_delta" && e.Delta.Type == "text_delta" && e.Delta.Text != "":
			text := e.Delta.Text
			if t.apart {
				text, t.apart = "\n\n"+strings.TrimLeft(text, "\n"), false
			}
			t.wrote = true
			t.s.emit(Event{Kind: Text, Text: text})
		}
	case "assistant":
		if strings.Contains(string(l.Error), "authentication_failed") {
			t.signed = true
		}
		for _, b := range blocks(l.Message.Content) {
			if b.Type != "tool_use" {
				continue
			}
			name, ours := strings.CutPrefix(b.Name, toolPrefix)
			if !ours {
				return ErrTools
			}
			t.s.emit(Event{Kind: Call, ID: b.ID, Tool: name, Input: string(b.Input)})
		}
	case "user":
		for _, b := range blocks(l.Message.Content) {
			if b.Type == "tool_result" {
				t.s.emit(Event{Kind: CallDone, ID: b.ToolID, Failed: b.IsError})
			}
		}
	case "result":
		done := Event{Kind: Done}
		t.s.mu.Lock()
		done.Stopped = t.s.stopped
		t.s.busy = false
		t.s.mu.Unlock()
		switch {
		case done.Stopped:
		case t.signed:
			done.Err = ErrSignedOut
		case l.IsError || l.Subtype != "success":
			said := strings.TrimSpace(l.Result)
			if said == "" {
				said = strings.ReplaceAll(l.Subtype, "_", " ")
			}
			done.Err = errors.New(said)
		}
		*t = turn{s: t.s}
		t.s.emit(done)
	}
	return nil
}

// held says whether a session has SnmpLens's tools and nothing else.
func held(l line) error {
	for _, tool := range l.Tools {
		if !strings.HasPrefix(tool, toolPrefix) {
			return fmt.Errorf("%w (%s)", ErrTools, tool)
		}
	}
	for _, server := range l.Servers {
		if server.Name != agentcli.ServerName {
			return fmt.Errorf("%w (%s)", ErrTools, server.Name)
		}
		if server.Status == "failed" {
			return ErrServer
		}
	}
	if len(l.Servers) == 0 {
		return ErrServer
	}
	return nil
}

// blocks are a message's, which is a text alone when it has none.
func blocks(content json.RawMessage) []block {
	var out []block
	_ = json.Unmarshal(content, &out)
	return out
}

// tail keeps the end of what a program says on its standard error.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - 4096; over > 0 {
		t.buf = slices.Delete(t.buf, 0, over)
	}
	return len(p), nil
}

func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := bytes.Split(bytes.TrimSpace(t.buf), []byte("\n"))
	return strings.ToValidUTF8(string(bytes.TrimSpace(lines[len(lines)-1])), "")
}
