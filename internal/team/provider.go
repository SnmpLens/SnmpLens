package team

import (
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/pkg/openid"
)

// What windows are told of the OpenID Connect provider a server has people sign in at
// (design/server.md, "OpenID Connect").

// ProviderNow is what is kept of it, but for what it knows the server by, and how it goes.
type ProviderNow struct {
	accounts.Provider
	// Secret says that there is one, which is never given.
	Secret bool `json:"secret,omitempty"`
	// Asked is when it last answered, and Failed when it did not, "" being the Why of one that
	// has answered since.
	Asked  time.Time `json:"asked,omitzero"`
	Failed time.Time `json:"failed,omitzero"`
	Why    string    `json:"why,omitempty"`
}

// ProviderTrial is what came of asking one what it is, or the certificate it shows when nobody
// the server trusts has signed it.
type ProviderTrial struct {
	openid.About
	Certificate *ShownCertificate `json:"certificate,omitempty"`
}

// ProviderSays is what a provider says of whoever tried it, and what they would come in as.
type ProviderSays struct {
	openid.Person
	Says []openid.Said `json:"says"`
	// By are the claims that give them something, and Rights what they give: with none, No is
	// why they would not come in.
	By     []accounts.Claimed `json:"by,omitempty"`
	Rights accounts.Rights    `json:"rights"`
	No     string             `json:"no,omitempty"`
	// Renewed says that they would be looked up while they are signed in, and When that the
	// provider says when it asked them who they are: without, nobody knows that it did.
	Renewed bool `json:"renewed,omitempty"`
	When    bool `json:"when,omitempty"`
}

var (
	// Coming in by a provider. ProviderAway is one that cannot be asked, for whatever reason:
	// the server's log says which.
	NoProvider     = &Refusal{"noProvider", "this server takes a name and a password: nobody signs in to it by their browser"}
	ProviderAway   = &Refusal{"providerAway", "the provider that says who people are cannot be asked now"}
	ProviderSaidNo = &Refusal{"providerSaidNo", "the provider lets nobody in"}
	NoAnswerOfIt   = &Refusal{"providerOdd", "what the browser came back with is no answer to what was asked: begin again"}
	NotAsked       = &Refusal{"providerNotAsked", openid.ErrNotAgain.Error()}
	SomebodyElse   = &Refusal{"somebodyElse", "the provider answered for somebody else than whose window this is"}
	NoClaim        = &Refusal{"noClaim", accounts.ErrNoClaim.Error()}
	TooManyClaims  = &Refusal{"tooManyClaims", accounts.ErrOverflow.Error()}
	Nameless       = &Refusal{"nameless", accounts.ErrNameless.Error()}
	NameTaken      = &Refusal{"nameTaken", accounts.ErrNameTaken.Error()}
	// NotRenewed is somebody who is signed out since the provider no longer answers for them.
	NotRenewed = &Refusal{"notRenewed", openid.ErrOver.Error()}
	LongAgo    = &Refusal{"longAgo", "it has been a day since the provider answered for them"}

	// Asking it, as an administrator is told.
	ProviderSilent = &Refusal{"providerSilent", openid.ErrAway.Error()}
	NoneThere      = &Refusal{"providerNone", openid.ErrNotOne.Error()}
	OtherIssuer    = &Refusal{"providerIssuer", openid.ErrIssuer.Error()}
	NotItsClient   = &Refusal{"providerClient", openid.ErrClient.Error()}
	NoClaims       = &Refusal{"providerNoClaims", accounts.ErrNoClaims.Error()}
	Anybody        = &Refusal{"providerAnybody", accounts.ErrAnybody.Error()}
	SecretAgain    = &Refusal{"providerSecret", accounts.ErrSecretAgain.Error()}
)
