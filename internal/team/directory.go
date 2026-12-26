package team

import (
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/pkg/directory"
)

// What an administrator's window is told of the directory a server asks who people are
// (design/server.md, "A directory").

// DirectoryNow is what is kept of it, but for the password it is read by, and how it goes.
type DirectoryNow struct {
	accounts.Directory
	// Password says that there is one, which is never given.
	Password bool `json:"password,omitempty"`
	// Asked is when it last answered, and by which of its servers.
	Asked time.Time `json:"asked,omitzero"`
	By    string    `json:"by,omitempty"`
	// Failed is when it did not, "" being the Why of one that has answered since.
	Failed time.Time `json:"failed,omitzero"`
	Why    string    `json:"why,omitempty"`
}

// DirectoryTrial is what came of asking one: what it is, or the certificate it shows when
// nobody the server trusts has signed it.
type DirectoryTrial struct {
	// By is which of its servers answered.
	By          string            `json:"by,omitempty"`
	Is          directory.Root    `json:"is"`
	Certificate *ShownCertificate `json:"certificate,omitempty"`
	// Somebody is who has the name that was given, nil for nobody.
	Somebody *Somebody `json:"somebody,omitempty"`
}

// ShownCertificate is one to be compared with what the directory's administrators say.
type ShownCertificate struct {
	At          string    `json:"at"`
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	Until       time.Time `json:"until"`
	Fingerprint string    `json:"fingerprint"`
	// PEM is what accounts.Directory.Authorities holds once it is trusted.
	PEM string `json:"pem"`
}

// Somebody is a person of the directory, and what they would come in as.
type Somebody struct {
	directory.Person
	// Ours says that an account of the server has their name, and comes first.
	Ours bool `json:"ours,omitempty"`
	// Groups are those they are in, of the ones that give something, by name.
	Groups []string        `json:"groups,omitempty"`
	Rights accounts.Rights `json:"rights"`
}

// ComesIn says that they may.
func (s Somebody) ComesIn() bool { return !s.Ours && s.Closed == "" && len(s.Groups) > 0 }

// DirectoryGroups are groups whose name has some text in it, and whether there are more.
type DirectoryGroups struct {
	List []directory.Group `json:"list"`
	More bool              `json:"more,omitempty"`
}

var (
	// Coming in by a directory. DirectoryAway is one that cannot be asked, for whatever reason:
	// the record says which.
	DirectoryAway = &Refusal{"directoryAway", "the directory that says who people are cannot be asked now"}
	NoGroup       = &Refusal{"noGroup", accounts.ErrNoGroup.Error()}
	PasswordThere = &Refusal{"passwordThere", (&directory.ClosedError{Why: directory.Password}).Error()}
	ClosedThere   = &Refusal{"closedThere", (&directory.ClosedError{}).Error()}
	Elsewhere     = &Refusal{"elsewhere", accounts.ErrElsewhere.Error()}

	// Asking it, as an administrator is told.
	NoAnswer     = &Refusal{"directorySilent", directory.ErrAway.Error()}
	NoReader     = &Refusal{"directoryReader", directory.ErrReader.Error()}
	NoTLS        = &Refusal{"directoryNoTls", directory.ErrNoTLS.Error()}
	NowhereThere = &Refusal{"directoryNowhere", directory.ErrNowhere.Error()}
	SeveralThere = &Refusal{"directorySeveral", directory.ErrSeveral.Error()}
	NotTrusted   = &Refusal{"directoryNotTrusted", "the directory shows a certificate that nobody this server trusts has signed"}
	NobodyThere  = &Refusal{"directoryNobody", "nobody in the directory has this name"}
	Ours         = &Refusal{"directoryOurs", accounts.ErrOurs.Error()}
	NoGifts      = &Refusal{"directoryNoGroups", accounts.ErrNoGifts.Error()}
	TypeAgain    = &Refusal{"directoryPassword", accounts.ErrPasswordAgain.Error()}
	Meanwhile    = &Refusal{"directoryMeanwhile", accounts.ErrMeanwhile.Error()}
)
