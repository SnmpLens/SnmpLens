// Package incidents says what an incident is: a few events of the journal put together
// by somebody, who is on it, what was tried and how it ended (design/incidents.md).
//
// It performs no I/O. pkg/storage keeps them, the engine puts the next events of the same
// kind in those that are open.
package incidents

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"SnmpLens/pkg/events"
)

// What an incident may be. It goes from one to another by somebody's hand alone.
const (
	Open     = "open"
	Resolved = "resolved" // what was wrong is not any more
	Closed   = "closed"   // and there is nothing left to do about it
)

// Statuses are the three, in the order of an incident's life.
var Statuses = []string{Open, Resolved, Closed}

// Incident is one, without what is in it.
type Incident struct {
	Number int64  `json:"number"`
	Title  string `json:"title"`
	// Device is the address of the target it is about, as the events name it, "" for none.
	Device   string `json:"device,omitempty"`
	Severity string `json:"severity"`
	Status   string `json:"status"`
	// Assignee is who is on it, where several people share a server.
	Assignee string `json:"assignee,omitempty"`
	// Follows says that the next events of the same kind come into it by themselves.
	Follows  bool   `json:"follows,omitempty"`
	OpenedAt string `json:"openedAt"`
	OpenedBy string `json:"openedBy,omitempty"`
	// FirstAt and LastAt are when its first and its last event happened, and Events how many
	// came into it, those the journal no longer has included.
	FirstAt string `json:"firstAt,omitempty"`
	LastAt  string `json:"lastAt,omitempty"`
	Events  int    `json:"events"`
	// TouchedAt is when something last came into it, or was written or changed of it.
	TouchedAt string `json:"touchedAt"`
	// EndedAt is when it was resolved, or closed without being; Resolution what was said then.
	EndedAt    string `json:"endedAt,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	// RecoveredAt is when all it is about was over, by what the network says, "" while
	// something is not or when nobody can know. It changes nothing of the status.
	RecoveredAt string `json:"recoveredAt,omitempty"`
	// Previous is the incident there was before about the same thing, and Next the one there
	// was after, 0 for none.
	Previous int64 `json:"previous,omitempty"`
	Next     int64 `json:"next,omitempty"`
}

// Lasted is how long it lasted, or has so far: from its first event to its end.
func (i Incident) Lasted(now time.Time) time.Duration {
	from := i.FirstAt
	if from == "" {
		from = i.OpenedAt
	}
	began, err := time.Parse(time.RFC3339, from)
	if err != nil {
		return 0
	}
	if ended, err := time.Parse(time.RFC3339, i.EndedAt); err == nil {
		now = ended
	}
	return max(0, now.Sub(began))
}

// QuietAfter is how long nothing has happened in an open incident for it to be said: that
// it may be forgotten, and never that it is over.
const QuietAfter = 7 * 24 * time.Hour

// Quiet is for how long nothing has happened in an incident that is open, 0 when that is not
// worth saying.
func (i Incident) Quiet(now time.Time) time.Duration {
	at, err := time.Parse(time.RFC3339, i.TouchedAt)
	if err != nil || i.Status != Open || now.Sub(at) < QuietAfter {
		return 0
	}
	return now.Sub(at)
}

// Member is an event of an incident, as it was when it came in.
type Member struct {
	Event events.Event `json:"event"`
	// Subject is what it is about (SubjectOf), and Phase whether that begins or ends with it.
	Subject string `json:"subject"`
	Phase   string `json:"phase,omitempty"`
	// ByItself says that nobody put it there, and By who did.
	ByItself bool   `json:"byItself,omitempty"`
	By       string `json:"by,omitempty"`
	// Gone says that the journal no longer has it.
	Gone bool `json:"gone,omitempty"`
}

// What was done to an incident, or written of it.
const (
	DidOpen     = "open"
	DidAdd      = "add"    // Is: how many events
	DidRemove   = "remove" // Is: how many events
	DidNote     = "note"
	DidTitle    = "title"
	DidDevice   = "device"
	DidSeverity = "severity"
	DidStatus   = "status"
	DidAssignee = "assignee"
	DidFollows  = "follows" // Is: "yes" or ""
)

// Entry is one line of its history.
type Entry struct {
	ID int64  `json:"id"`
	At string `json:"at"`
	By string `json:"by,omitempty"`
	// Did is what was done, a Did* value, Was and Is what it changed.
	Did string `json:"did"`
	Was string `json:"was,omitempty"`
	Is  string `json:"is,omitempty"`
	// Text is what somebody wrote: a note, how it was resolved.
	Text string `json:"text,omitempty"`
}

// Detail is an incident with all that is in it, oldest first.
type Detail struct {
	Incident
	Members []Member `json:"members"`
	Entries []Entry  `json:"entries"`
}

// Draft is an incident about to be opened.
type Draft struct {
	Title    string `json:"title"`
	Device   string `json:"device,omitempty"`
	Severity string `json:"severity"`
	Assignee string `json:"assignee,omitempty"`
	Follows  bool   `json:"follows,omitempty"`
	Note     string `json:"note,omitempty"`
	// Events are those it is opened with, by ID.
	Events []string `json:"events"`
	// After is the newest event there was, by Seq, when somebody chose them: one of the
	// same kind that came since is among the next ones.
	After    int64 `json:"after,omitempty"`
	Previous int64 `json:"previous,omitempty"`
}

// Edit is one thing changed of an incident: what the window showed, and what it is to be.
// Field is a Did* value, from DidTitle on.
type Edit struct {
	Field string `json:"field"`
	Was   string `json:"was"`
	Is    string `json:"is"`
}

// Filter is which incidents are asked for: an empty field means no constraint.
type Filter struct {
	Statuses    []string `json:"statuses,omitempty"`
	MinSeverity string   `json:"minSeverity,omitempty"`
	Assignee    string   `json:"assignee,omitempty"`
	Unassigned  bool     `json:"unassigned,omitempty"`
	Device      string   `json:"device,omitempty"`
	// Category keeps those that hold an event of one, an events.Category* value.
	Category string `json:"category,omitempty"`
	// Search is part of a title, of a device, of what was written, or a number. Labelled are
	// the devices whose name in the window has it, which nobody else knows.
	Search   string   `json:"search,omitempty"`
	Labelled []string `json:"labelled,omitempty"`
	// Numbers are certain incidents, and Like those about the same things as some events.
	Numbers []int64  `json:"numbers,omitempty"`
	Like    []string `json:"like,omitempty"`
	// Within keeps those that are of certain devices and of no other: Sources and
	// TrapSources, as in events.Filter.
	Within      bool     `json:"within,omitempty"`
	Sources     []string `json:"sources,omitempty"`
	TrapSources []string `json:"trapSources,omitempty"`
	// Before is a number, to go on from, and Limit how many: 200 by default, 500 at most.
	Before int64 `json:"before,omitempty"`
	Limit  int   `json:"limit,omitempty"`
}

// Page is some of them, the last opened first.
type Page struct {
	Items []Incident `json:"items"`
	More  bool       `json:"more,omitempty"`
	// Counts are how many there are of each status, whatever the filter says of it.
	Counts map[string]int `json:"counts"`
}

// The bounds of what is written.
const (
	MaxTitle  = 200
	MaxText   = 10_000
	MaxName   = 255
	MaxEvents = 2000 // chosen at once
)

// refusal is why something is not done, by a name a window has words for.
type refusal struct{ code, text string }

func (r *refusal) Error() string     { return r.text }
func (r *refusal) ErrorCode() string { return r.code }

// Why an incident is not changed.
var (
	ErrNoTitle = &refusal{"incidentTitle", "an incident needs a title"}
	ErrTooLong = &refusal{"incidentLong", "this text is too long"}
	ErrNotOpen = &refusal{"incidentNotOpen", "only an open incident takes events"}
	ErrNoEvent = &refusal{"incidentNoEvent", "the journal no longer has these events"}
	ErrNoNote  = &refusal{"incidentNoNote", "there is nothing written"}
	ErrNobody  = &refusal{"incidentNobody", "nobody who may see to it has this name"}
	errField   = &refusal{"incidentField", "this cannot be changed of an incident"}
	// Somebody deleted it, or changed the same thing, since it was read: by the names the
	// engine's own have.
	ErrGone      = &refusal{"gone", "somebody has deleted this incident since it was opened"}
	ErrOvertaken = &refusal{"overtaken", "somebody has changed this incident since it was opened"}
)

// Check says what of a draft cannot be, and gives it as it is kept.
func (d Draft) Check() (Draft, error) {
	d.Title, d.Device, d.Assignee, d.Note = strings.TrimSpace(d.Title), strings.TrimSpace(d.Device), strings.TrimSpace(d.Assignee), strings.TrimSpace(d.Note)
	switch {
	case d.Title == "":
		return d, ErrNoTitle
	case long(d.Title, MaxTitle), long(d.Device, MaxName), long(d.Assignee, MaxName), long(d.Note, MaxText):
		return d, ErrTooLong
	case len(d.Events) > MaxEvents:
		return d, ErrTooLong
	}
	d.Severity = events.ParseSeverity(d.Severity).String()
	return d, nil
}

// Check says whether an edit is one, and gives it as it is kept.
func (e Edit) Check() (Edit, error) {
	e.Is = strings.TrimSpace(e.Is)
	switch e.Field {
	case DidTitle:
		if e.Is == "" {
			return e, ErrNoTitle
		}
		if long(e.Is, MaxTitle) {
			return e, ErrTooLong
		}
	case DidDevice, DidAssignee:
		if long(e.Is, MaxName) {
			return e, ErrTooLong
		}
	case DidSeverity:
		if events.ParseSeverity(e.Is).String() != e.Is {
			return e, errField
		}
	case DidStatus:
		if !slices.Contains(Statuses, e.Is) {
			return e, errField
		}
	case DidFollows:
		if e.Is != "" && e.Is != "yes" {
			return e, errField
		}
	default:
		return e, errField
	}
	return e, nil
}

// CheckNote is a note as it is kept.
func CheckNote(text string) (string, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", ErrNoNote
	case long(text, MaxText):
		return "", ErrTooLong
	}
	return text, nil
}

func long(s string, most int) bool { return utf8.RuneCountInString(s) > most }

// Of is a field of an incident as an Edit writes it.
func (i Incident) Of(field string) string {
	switch field {
	case DidTitle:
		return i.Title
	case DidDevice:
		return i.Device
	case DidSeverity:
		return i.Severity
	case DidStatus:
		return i.Status
	case DidAssignee:
		return i.Assignee
	case DidFollows:
		if i.Follows {
			return "yes"
		}
	}
	return ""
}
