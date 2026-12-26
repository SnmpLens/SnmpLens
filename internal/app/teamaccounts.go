package app

import (
	"context"
	"errors"
	"strings"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/fido"
	"SnmpLens/pkg/flatpak"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/openid"
)

// What a window asks its server of the people who come to it: an administrator's of
// everybody, and anybody's of themselves. Who may is the server's to say.

// ErrNoServer is a question only a server answers, asked of a window that works on its
// own.
var ErrNoServer = errors.New("this window works on its own, without a server")

func (l *Lifecycle) askTeam(method string, params []any, results ...any) error {
	t := l.a.team
	if t == nil {
		return ErrNoServer
	}
	return t.Call(context.Background(), nil, method, params, results...)
}

// ServerSettings are what the administrators decided of the server this window works on.
func (l *Lifecycle) ServerSettings() ServerSettings { return serverSettings(l.a.loadSettings()) }

// SaveServerSettings changes them.
func (l *Lifecycle) SaveServerSettings(s ServerSettings) error {
	if l.a.team == nil {
		return ErrNoServer
	}
	s.Name = cutRunes(strings.TrimSpace(s.Name), MaxServerName)
	err := l.a.changeSettings(func(d settingsDoc) error {
		return errors.Join(d.set(s.Name, "server", "name"), d.set(s.Follow, "server", "follow"))
	})
	l.a.team.named()
	return err
}

// Accounts are the people who have an account on the server.
func (l *Lifecycle) Accounts() (list []accounts.Account, err error) {
	err = l.askTeam("Accounts", nil, &list)
	return list, err
}

// AccountAdd gives somebody an account.
func (l *Lifecycle) AccountAdd(name, password string, r accounts.Rights) error {
	return l.askTeam("AccountAdd", []any{name, password, r})
}

// AccountSetRights changes what somebody may do, was being what it was when it was
// opened. Their windows come back by themselves, as they are from then on.
func (l *Lifecycle) AccountSetRights(name string, was, is accounts.Rights) error {
	changes, err := team.Changes(was, is)
	if err != nil || len(changes) == 0 {
		return err
	}
	return l.askTeam("AccountSetRights", []any{name, changes})
}

// AccountSetPassword gives somebody another password, and signs them out everywhere.
func (l *Lifecycle) AccountSetPassword(name, password string) error {
	return l.askTeam("AccountSetPassword", []any{name, password})
}

// AccountRemove takes an account away.
func (l *Lifecycle) AccountRemove(name string) error {
	return l.askTeam("AccountRemove", []any{name})
}

// AccountUnlock opens an account to whoever was locked out of it, and AccountForget has one of
// its computers be one it never came from.
func (l *Lifecycle) AccountUnlock(name string) error {
	return l.askTeam("AccountUnlock", []any{name})
}

func (l *Lifecycle) AccountForget(name, key string) error {
	return l.askTeam("AccountForget", []any{name, key})
}

// Own is what the server keeps of whoever is here, and OwnForget has one of their computers be
// one they never came from.
func (l *Lifecycle) Own() (a accounts.Account, err error) {
	err = l.askTeam("Own", nil, &a)
	return a, err
}

func (l *Lifecycle) OwnForget(key string) error { return l.askTeam("OwnForget", []any{key}) }

// Prove is whoever is here saying again who they are, which the server asks for before what
// matters (team.SayAgain).
func (l *Lifecycle) Prove(a team.Answer) error { return l.askTeam("Prove", []any{a}) }

// OwnFactor is what one more second factor is made with, an application or a security key, and
// OwnFactorAdd adds it: with the first come the codes to write down.
func (l *Lifecycle) OwnFactor() (ask team.Ask, err error) {
	if err = l.askTeam("OwnFactor", nil, &ask); err == nil {
		ask.Shown = l.a.team.link.State().Shown
	}
	return ask, err
}

func (l *Lifecycle) OwnFactorAdd(secret string, a team.Answer) (recovery []string, err error) {
	err = l.askTeam("OwnFactorAdd", []any{secret, a}, &recovery)
	return recovery, err
}

// UsesKeys says that this computer has a security key asked for what a server wants signed.
func (l *Lifecycle) UsesKeys() bool {
	// A sandbox is not shown the devices.
	return fido.Supported() && !flatpak.Sandboxed()
}

// UseKey has a security key answer what a server asks, once it is plugged in and touched: to
// sign, or to be one more of those of name.
func (l *Lifecycle) UseKey(ctx context.Context, ask team.Ask, name string) (*fido.Answer, error) {
	return useKey(ctx, ask, name, fido.Make, fido.Sign)
}

type byKey func(context.Context, fido.Request) (fido.Answer, error)

func useKey(ctx context.Context, ask team.Ask, name string, make, sign byKey) (*fido.Answer, error) {
	if len(ask.Question) == 0 || len(ask.Shown) == 0 || ask.For == team.AsksFactor && len(ask.User) == 0 {
		return nil, fido.ErrWrong
	}
	doing, do := fido.Signing, sign
	if ask.For == team.AsksFactor {
		doing, do = fido.Making, make
	}
	a, err := do(ctx, fido.Request{ClientData: fido.ClientData(doing, ask.Question, ask.Shown), Known: ask.Keys, User: ask.User, Name: name})
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// OwnFactorRemove takes away a second factor of whoever is here, and OwnRecovery gives them
// other codes to write down.
func (l *Lifecycle) OwnFactorRemove(id string) error {
	return l.askTeam("OwnFactorRemove", []any{id})
}

func (l *Lifecycle) OwnRecovery() (codes []string, err error) {
	err = l.askTeam("OwnRecovery", nil, &codes)
	return codes, err
}

// AccountInvite makes the code that lets one more computer of somebody in, and AccountUnfactor
// takes away the second factors of somebody who lost them.
func (l *Lifecycle) AccountInvite(name string) (i team.Invite, err error) {
	err = l.askTeam("AccountInvite", []any{name}, &i)
	return i, err
}

func (l *Lifecycle) AccountUnfactor(name string) error {
	return l.askTeam("AccountUnfactor", []any{name})
}

// SignInRules are what coming in to the server takes.
func (l *Lifecycle) SignInRules() (r accounts.Rules, err error) {
	err = l.askTeam("SignInRules", nil, &r)
	return r, err
}

// SetSignInRules changes them, was being what they were when they were opened.
func (l *Lifecycle) SetSignInRules(was, is accounts.Rules) error {
	changes, err := team.Changes(was, is)
	if err != nil || len(changes) == 0 {
		return err
	}
	return l.askTeam("SetSignInRules", []any{changes})
}

// TeamDirectory is the directory the server asks who people are, and how it goes with it.
func (l *Lifecycle) TeamDirectory() (d team.DirectoryNow, err error) {
	err = l.askTeam("Directory", nil, &d)
	return d, err
}

// SetTeamDirectory changes it, was being what it was when it was opened. The password of the
// account that reads it is "" for the one there is.
func (l *Lifecycle) SetTeamDirectory(was, is accounts.Directory, password string) error {
	changes, err := team.Changes(was, is, "addresses", "gives")
	if err != nil || len(changes) == 0 && password == "" {
		return err
	}
	return l.askTeam("SetDirectory", []any{changes, password})
}

// TryTeamDirectory asks the directory as it would be, and who has a name when one is given.
func (l *Lifecycle) TryTeamDirectory(was, is accounts.Directory, password, name string) (t team.DirectoryTrial, err error) {
	changes, err := team.Changes(was, is, "addresses", "gives")
	if err == nil {
		err = l.askTeam("TryDirectory", []any{changes, password, name}, &t)
	}
	return t, err
}

// TeamDirectoryGroups are its groups whose name has some text in it.
func (l *Lifecycle) TeamDirectoryGroups(was, is accounts.Directory, password, text string) (g team.DirectoryGroups, err error) {
	changes, err := team.Changes(was, is, "addresses", "gives")
	if err == nil {
		err = l.askTeam("DirectoryGroups", []any{changes, password, text}, &g)
	}
	return g, err
}

// TeamProvider is the OpenID Connect provider people sign in at, and how the server gets on
// with it.
func (l *Lifecycle) TeamProvider() (p team.ProviderNow, err error) {
	err = l.askTeam("Provider", nil, &p)
	return p, err
}

// SetTeamProvider changes it, was being what it was when it was opened. secret is what the
// server does by there, "" for nothing, and nil for what there is.
func (l *Lifecycle) SetTeamProvider(was, is accounts.Provider, secret *string) error {
	changes, err := team.Changes(was, is, "gives", "scopes")
	if err != nil || len(changes) == 0 && secret == nil {
		return err
	}
	return l.askTeam("SetProvider", []any{changes, secret})
}

// TryTeamProvider asks the provider as it would be what it is.
func (l *Lifecycle) TryTeamProvider(was, is accounts.Provider, secret *string) (t team.ProviderTrial, err error) {
	changes, err := team.Changes(was, is, "gives", "scopes")
	if err == nil {
		err = l.askTeam("TryProvider", []any{changes, secret}, &t)
	}
	return t, err
}

// SignInAtProvider is where the browser of whoever is here goes to see what the provider, as
// it would be, says of them, and ProviderSaysOf what it does: nobody comes in by it.
func (l *Lifecycle) SignInAtProvider(was, is accounts.Provider, secret *string) (ask team.Ask, err error) {
	changes, err := team.Changes(was, is, "gives", "scopes")
	if err == nil {
		err = l.askTeam("SignInAtProvider", []any{changes, secret}, &ask)
	}
	return ask, err
}

func (l *Lifecycle) ProviderSaysOf(back openid.Back) (says team.ProviderSays, err error) {
	err = l.askTeam("ProviderSaysOf", []any{back}, &says)
	return says, err
}

// AccountFrom makes the account of somebody of the directory before they come.
func (l *Lifecycle) AccountFrom(name string) (a accounts.Account, err error) {
	err = l.askTeam("AccountFrom", []any{name}, &a)
	return a, err
}

// AccountsHere are the windows that are connected now.
func (l *Lifecycle) AccountsHere() (list []team.Here, err error) {
	err = l.askTeam("AccountsHere", nil, &list)
	return list, err
}

// ServerRecord is who did what on the server, the newest first.
func (l *Lifecycle) ServerRecord(q team.RecordQuestion) (list []team.Done, err error) {
	err = l.askTeam("Record", []any{q}, &list)
	return list, err
}

// ServerLog is what the server said of itself, the newest first, and how it sends that to a
// collector.
func (l *Lifecycle) ServerLog(q logs.Question) (now team.LogNow, err error) {
	err = l.askTeam("Log", []any{q}, &now)
	return now, err
}

// OwnPassword changes the password of whoever is here, who gives the one they had, and
// signs them out everywhere else.
func (l *Lifecycle) OwnPassword(was, is string) error {
	var w team.Welcome
	if err := l.askTeam("OwnPassword", []any{was, is}, &w); err != nil {
		return err
	}
	// What this window came in by is worth nothing any more.
	l.a.team.link.ComeBackBy(w.Token)
	go l.a.team.settleAgent(w.Person) // nor is what their agent does
	return nil
}

// TakeEvents has whoever is here see to some events, or nobody when mine is false, and
// gives how many. Only those still held by whom this window shows, "" for nobody: when
// two people take one at once, the second is not to take it from the first unawares.
func (l *Lifecycle) TakeEvents(ids []string, held string, mine bool) (int, error) {
	t := l.a.team
	if t == nil {
		return 0, ErrNoServer
	}
	if len(ids) == 0 {
		return 0, nil // no condition is every event
	}
	by := ""
	if mine {
		by = t.person().Name
	}
	return l.a.host.EventsTake(events.Filter{IDs: ids, TakenBy: held, Untaken: held == ""}, by)
}
