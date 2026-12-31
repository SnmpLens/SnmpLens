// Package team is what a window and a server several people share say to each
// other (design/server.md): who is there, the documents the team shares and what
// is changed in them, what is asked of a device, and the connection all of it
// goes through.
//
// It knows neither the application nor its accounts: internal/app answers for
// one side of it and asks from the other, and internal/server lets people in.
package team

import (
	"errors"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/remote"
	"SnmpLens/pkg/fido"
	"SnmpLens/pkg/openid"
)

// Number is that of what the two sides say to each other: a window and a server
// that share it work together, whatever their versions. It changes when one of
// them could no longer be understood by the other, which
// internal/server/testdata/protocol.txt is there to show: something new that may
// be missing without harm changes nothing.
const Number = 1

// Login is what a window says first. What it holds never changes: a server reads
// it of a window of any version, to tell that one what to install.
type Login struct {
	Team    int    `json:"team"`
	Version string `json:"version"`
	// From is what the computer calls itself, for its owner to know it by among
	// those that are signed in.
	From     string `json:"from,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	// Token takes the place of both, once the server has given one; Keep asks
	// for one that lasts.
	Token string `json:"token,omitempty"`
	Keep  bool   `json:"keep,omitempty"`
	// Invite lets in a computer the server does not know, where it lets in no other.
	Invite string `json:"invite,omitempty"`
	// Browser takes the place of a name and a password: a provider says who they are, in their
	// browser, where Another has them choose who they come in as.
	Browser bool `json:"browser,omitempty"`
	Another bool `json:"another,omitempty"`
	// Locked says that whoever is there locked the window, or left it alone: they are asked who
	// they are, whatever the token says.
	Locked bool `json:"locked,omitempty"`
	Answer
}

// Answer is what is said to an Ask, in place of a name and a password.
type Answer struct {
	Ticket string `json:"ticket,omitempty"`
	// Again is their password once more, and New another they chose.
	Again string `json:"again,omitempty"`
	New   string `json:"new,omitempty"`
	// Code is what an application says, or one they wrote down, and Name what they call the
	// application when it is added.
	Code string `json:"code,omitempty"`
	Name string `json:"called,omitempty"`
	// Key is what a security key signed, or made when it is one that is added.
	Key *fido.Answer `json:"key,omitempty"`
	// Back is what their browser came back with.
	Back *openid.Back `json:"back,omitempty"`
}

// Ask is what is asked of somebody whose password was right, before they come in.
type Ask struct {
	// Ticket goes with the answer, which is given within some minutes from the same computer.
	Ticket string `json:"ticket"`
	For    string `json:"for"`
	// Name is who is asked, as this server calls them: somebody who came by their browser
	// typed none.
	Name string `json:"name,omitempty"`
	// Why is why another password is to be chosen (accounts.DueGiven and the others), and
	// Least how many characters it has at least.
	Why   string `json:"why,omitempty"`
	Least int    `json:"least,omitempty"`
	// With are the kinds of second factor they have (accounts.ByCode, accounts.ByKey).
	With []string `json:"with,omitempty"`
	// Secret is what an application that is added says its codes by, Address the same as one
	// reads it, and Codes those to write down.
	Secret  string   `json:"secret,omitempty"`
	Address string   `json:"address,omitempty"`
	Codes   []string `json:"codes,omitempty"`
	// Question is what a security key signs, Keys what those they have are asked by, and User
	// who one that is added is told that it is for.
	Question []byte   `json:"question,omitempty"`
	Keys     [][]byte `json:"keys,omitempty"`
	User     []byte   `json:"user,omitempty"`
	// Browser is where their browser goes, "" when that could not be known now, which an
	// answer that says nothing asks again.
	Browser string `json:"browser,omitempty"`
	// Shown is the certificate of the connection it was asked on: what the window saw, and
	// nothing the other side says.
	Shown []byte `json:"-"`
}

// Update is the version a server runs, and what it has to make a window one of that version.
// A window of any version asks for it (Number), so what it holds never changes.
type Update struct {
	Version string       `json:"version"`
	Files   []UpdateFile `json:"files,omitempty"`
}

// UpdateFile is one of its files: the signed list of the release, or a package.
type UpdateFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// UpdatePiece is how much of a file is given at once.
const UpdatePiece = 1 << 20

// Invite is a code that lets one more computer in, until then.
type Invite struct {
	Code  string    `json:"code"`
	Until time.Time `json:"until"`
}

// What an Ask is for.
const (
	AsksAgain    = "again"    // the password once more, and a second factor when there is something in With
	AsksCode     = "code"     // their second factor
	AsksPassword = "password" // a new one
	AsksFactor   = "factor"   // a second factor to add, by a code it says or by touching it
	AsksKept     = "kept"     // that the codes were written down
	AsksBrowser  = "browser"  // that a provider says who they are, in their browser
)

// AskOf is what is asked before coming in goes on, nil when an error is no such thing.
func AskOf(err error) *Ask {
	if held := (*Held)(nil); errors.As(err, &held) {
		return held.More.Ask
	}
	return nil
}

// Welcome is what the server says to whoever it let in.
type Welcome struct {
	Team int `json:"team"`
	// ID is the server's, made at its first start and never changed: a window
	// keeps by it what is its person's own there. Server is what its
	// administrators call it.
	ID     string `json:"id"`
	Server string `json:"server,omitempty"`
	// Computer is what the server knows this one by (accounts.Computer.Key).
	Computer string `json:"computer,omitempty"`
	// Provider is what whoever signs people in by their browser is called, "" for nobody.
	Provider string `json:"provider,omitempty"`
	Person
	// Format is that of the dashboards the server keeps whole (preset.FormatVersion): one
	// from before did not say it.
	Format int `json:"format,omitempty"`
	// Shares are the documents the server keeps for its team, and what of them came later than
	// the rest: one from before the plans did not say it, and keeps none.
	Shares []string `json:"shares,omitempty"`
	// Token brings this window back without the password, until Until.
	Token string    `json:"token,omitempty"`
	Until time.Time `json:"until,omitzero"`
	// Shown is the certificate the server showed, as the window saw it.
	Shown []byte `json:"-"`
}

// Person is somebody who came in, and what they may do.
type Person struct {
	Name   string        `json:"name"`
	Role   accounts.Role `json:"role"`
	Writes bool          `json:"writes,omitempty"`
	Mibs   bool          `json:"mibs,omitempty"`
	Agent  bool          `json:"agent,omitempty"`
	Groups []string      `json:"groups,omitempty"`
}

// Scoped says they see some groups of targets and not the others.
func (p Person) Scoped() bool { return p.Role != accounts.Admin && len(p.Groups) > 0 }

// Refusal is an error a window has words for: its code goes with it.
type Refusal struct{ Code, Text string }

func (r *Refusal) Error() string     { return r.Text }
func (r *Refusal) ErrorCode() string { return r.Code }

// Is has a refusal that came from the other side be the one it is here.
func (r *Refusal) Is(target error) bool {
	var c interface{ ErrorCode() string }
	return errors.As(target, &c) && c.ErrorCode() == r.Code
}

// More is what else some refusals say.
type More struct {
	// Until is when an account that is locked opens by itself: never, without one.
	Until time.Time `json:"until,omitzero"`
	// Ask is what is asked next: the refusal is OneMore, or what is wrong with the answer
	// that was given.
	Ask *Ask `json:"ask,omitempty"`
	// Said is what a provider that lets nobody in says of it, in its words.
	Said string `json:"said,omitempty"`
}

// Held is a refusal that says more than its code.
type Held struct {
	*Refusal
	More More
}

func (h *Held) ErrorMore() any { return h.More }
func (h *Held) Unwrap() error  { return h.Refusal }

var (
	// Coming in.
	Refused   = &Refusal{"refused", accounts.ErrRefused.Error()}
	Disabled  = &Refusal{"disabled", accounts.ErrDisabled.Error()}
	SignedOut = &Refusal{"signedOut", accounts.ErrSignedOut.Error()}
	TooMany   = &Refusal{"tooMany", "too many wrong tries from this address: try again in a minute"}
	Locked    = &Refusal{"locked", accounts.ErrLocked.Error()}
	Crowded   = &Refusal{"crowded", accounts.ErrCrowded.Error()}
	Other     = &Refusal{"otherVersion", "this window and this server are of versions that do not go together"}
	OneMore   = &Refusal{"oneMore", "there is more to answer before coming in"}
	TooLate   = &Refusal{"tooLate", "it took too long to answer: begin again"}
	WrongCode = &Refusal{"wrongCode", accounts.ErrWrongCode.Error()}
	WrongKey  = &Refusal{"wrongKey", accounts.ErrWrongKey.Error()}
	SameKey   = &Refusal{"sameKey", accounts.ErrSameKey.Error()}
	NotKnown  = &Refusal{"notKnown", accounts.ErrNotKnown.Error()}
	BadInvite = &Refusal{"badInvite", accounts.ErrBadInvite.Error()}
	IsLocked  = &Refusal{"windowLocked", "this window is locked"}
	SayAgain  = &Refusal{"sayAgain", "say again who you are first"}
	Broken    = &Refusal{"broken", "the server cannot look up the accounts: its log says why"}

	// Asking.
	NotYours  = &Refusal{"notYours", "your account may not do this"}
	NotListed = &Refusal{"notListed", "this address is not one of the server's targets"}
	NotHere   = &Refusal{"notHere", "this is not done through a server"}
	Later     = &Refusal{"later", "this dashboard watches what this version of SnmpLens does not know, and would lose it: update this window to change it"}
	Earlier   = &Refusal{remote.NoMethod, "the server does not know how to do this: it is of an earlier version than this window"}
	NoPackage = &Refusal{"noPackage", "the server has no such package"}
	HeldGroup = &Refusal{"heldGroup", "some accounts see this group alone: what is in it is an administrator's to change"}
	OnlyReads = &Refusal{"onlyReads", "an AI agent reads, and does nothing else"}
	Busy      = &Refusal{"busy", "you have as many of these under way from the server as one person may"}
	// Changing an account.
	Taken     = &Refusal{"taken", accounts.ErrTaken.Error()}
	Nobody    = &Refusal{"nobody", accounts.ErrNobody.Error()}
	LastAdmin = &Refusal{"lastAdmin", accounts.ErrLastAdmin.Error()}
	NoFactor  = &Refusal{"noFactor", accounts.ErrNoFactor.Error()}
	Needed    = &Refusal{"factorNeeded", accounts.ErrNeeded.Error()}
	// Away is said on this side: nothing is asked while there is no connection.
	Away = &Refusal{"away", "the server cannot be reached"}
	// And so is why there is none, when it is worth looking at the address again.
	NoName       = &Refusal{"noName", "no computer has this name"}
	NotListening = &Refusal{"notListening", "the computer is there, and no server listens on this port"}
	Silent       = &Refusal{"silent", "nothing answers at this address"}
	NotServer    = &Refusal{"notServer", "what answers at this address is not a SnmpLens server"}
)

// Documents are the documents the team shares, and which writing of them they
// are.
type Documents struct {
	Version int               `json:"version"`
	Docs    map[string]string `json:"docs"`
}

// Edited is what was changed in one of them, and the writing it made of them. One
// without edits says that they are to be read again, and one that names none that
// nothing this window has was changed.
type Edited struct {
	Version int    `json:"version"`
	Key     string `json:"key,omitempty"`
	Edits   []Edit `json:"edits,omitempty"`
}

const (
	// EventEdited says that a document changed, with an Edited.
	EventEdited = "team:edited"
	// EventFiles says that the files the team shares changed, with the number of the last
	// change to them (internal/library).
	EventFiles = "team:files"
)
