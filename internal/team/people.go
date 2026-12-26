package team

import "time"

// What an administrator's window is told of who comes to a server, and of what they
// did there.

// Here is one window that is connected.
type Here struct {
	Name string `json:"name"`
	// From is where it is, and What what the computer calls itself.
	From  string    `json:"from"`
	What  string    `json:"what,omitempty"`
	Since time.Time `json:"since"`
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
}
