package team

import (
	"log/slog"
	"strings"
	"time"

	"SnmpLens/pkg/logs"
)

// What an administrator's window is told of who comes to a server, and of what they
// did there.

// Here is one window that is connected.
type Here struct {
	Name string `json:"name"`
	// From is where it is, and What what the computer calls itself.
	From  string    `json:"from"`
	What  string    `json:"what,omitempty"`
	Since time.Time `json:"since"`
	// Agent says that it is no window, but the AI agent of this person.
	Agent bool `json:"agent,omitempty"`
}

// CommandLine is where somebody was who did it at the server itself, whose name is then that
// of the computer's account they used.
const CommandLine = "command line"

// Done is one thing somebody did, or was refused.
type Done struct {
	// Seq is its number, by which what came before it is asked for.
	Seq int64     `json:"seq,omitempty"`
	At  time.Time `json:"at"`
	// Who is the account, as it was typed when nobody has it, and From where they
	// were.
	Who  string `json:"who,omitempty"`
	From string `json:"from,omitempty"`
	// What is what they did, by the name a window has words for ("session.stop"),
	// and About what it was done to.
	What  string `json:"what"`
	About string `json:"about,omitempty"`
	// Error is why it was not done, and Code the name a window has words for it by.
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

// RecordQuestion is what is asked of what was done: the newest Most, of one person
// when Who says so, and of what holds Text or was one of Did, which are the names of
// what a window calls by words that hold it; older than Before, by its number.
type RecordQuestion struct {
	Most   int      `json:"most"`
	Before int64    `json:"before,omitempty"`
	Who    string   `json:"who,omitempty"`
	Text   string   `json:"text,omitempty"`
	Did    []string `json:"did,omitempty"`
	// Agents asks for what the AI agents asked, and not for what people did.
	Agents bool `json:"agents,omitempty"`
}

// LogNow is what a server says of itself: the newest lines of its log, of which it keeps as
// many as Kept in memory, from Level up, and how sending them to a collector goes, nil when
// they are sent to none.
type LogNow struct {
	Lines []logs.Line `json:"lines"`
	Level slog.Level  `json:"level"`
	Kept  int         `json:"kept"`
	// Started is since when.
	Started time.Time   `json:"started"`
	Forward *Forwarding `json:"forward,omitempty"`
}

// Forwarding is how sending the log and the record to a syslog collector goes.
type Forwarding struct {
	// To is where, as udp://, tcp:// or tls://HOST:PORT.
	To string `json:"to"`
	// Last is when something was last sent, and Waiting how many lines of the record were
	// not yet.
	Last    time.Time `json:"last,omitzero"`
	Waiting int       `json:"waiting,omitempty"`
	// Error is why it does not go, since Since.
	Error string    `json:"error,omitempty"`
	Since time.Time `json:"since,omitzero"`
}

// AgentQuestion is what an AI agent asks, as its owner's own list of its calls says it:
// never what it was answered.
type AgentQuestion struct {
	// Client is the program that asks, as it calls itself, and Tool what it asks with.
	Client string `json:"client,omitempty"`
	Tool   string `json:"tool"`
	// Target is the device it is about, "" for none in particular, and Asked the rest: the
	// OIDs, or the words it looks for.
	Target string `json:"target,omitempty"`
	Asked  string `json:"asked,omitempty"`
}

// String is one line of it.
func (q AgentQuestion) String() string {
	s := strings.Join(strings.Fields(strings.Join([]string{q.Tool, q.Target, q.Asked}, " ")), " ")
	if q.Client != "" {
		return q.Client + ": " + s
	}
	return s
}
