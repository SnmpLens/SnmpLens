package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/directory"
	"SnmpLens/pkg/fido"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/openid"
	"SnmpLens/pkg/updater"
)

// fakeTeam is the server the window works on: none, until a test says which.
type fakeTeam struct {
	teamMu   sync.Mutex
	state_   app.TeamState
	last     app.ServerLogin
	teamDid  []string
	joinErr  func(app.ServerLogin) error
	people   []accounts.Account
	here     []team.Here
	record   []team.Done
	log      team.LogNow
	settings app.ServerSettings
	rules    accounts.Rules
	teamFail error
	// unsure has what matters be asked for first, with what is in with; touched is how often
	// the server was told that somebody is here.
	unsure bool
	with   []string
	// asked counts the questions a provider's person was sent to their browser with, for whom
	// inBrowser is.
	inBrowser bool
	asked     int
	touched   int
	// key answers in place of a security key, nil on a computer that uses none.
	key func(ctx context.Context, ask team.Ask, name string) (*fido.Answer, error)
	// directory is the one it asks, trial what came of asking it, and groups its own.
	directory team.DirectoryNow
	trial     func(is accounts.Directory, password, name string) (team.DirectoryTrial, error)
	groups    []directory.Group
	// provider is the one people sign in at by their browser, tries what came of asking it, asks
	// where a browser is sent to see what it says, and says what it said.
	provider team.ProviderNow
	tries    func(is accounts.Provider, secret string) (team.ProviderTrial, error)
	asks     team.Ask
	says     func(openid.Back) (team.ProviderSays, error)
}

// changes is what the server becomes once a window works on it, which reads it meanwhile.
func (f *fakeTeam) changes(change func(*fakeTeam)) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	change(f)
}

// ofSecret is a secret as it was given: kept, none, or this one.
func ofSecret(s *string) string {
	if s == nil {
		return "kept"
	} else if *s == "" {
		return "none"
	}
	return *s
}

func (f *fakeTeam) TeamProvider() (team.ProviderNow, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return f.provider, f.teamFail
}
func (f *fakeTeam) SetTeamProvider(_, is accounts.Provider, secret *string) error {
	err := f.sure(fmt.Sprintf("provider %v %s %s %s", is.On, is.Issuer, is.Client, ofSecret(secret)))
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	if err == nil {
		if f.provider.Provider = is; secret != nil {
			f.provider.Secret = *secret != ""
		}
	}
	return err
}
func (f *fakeTeam) TryTeamProvider(_, is accounts.Provider, secret *string) (team.ProviderTrial, error) {
	if err := f.sure(fmt.Sprintf("try provider %s %s", is.Issuer, ofSecret(secret))); err != nil {
		return team.ProviderTrial{}, err
	}
	return f.tries(is, ofSecret(secret))
}
func (f *fakeTeam) SignInAtProvider(_, is accounts.Provider, secret *string) (team.Ask, error) {
	return f.asks, f.sure(fmt.Sprintf("sign in at %s %s", is.Issuer, ofSecret(secret)))
}
func (f *fakeTeam) ProviderSaysOf(back openid.Back) (team.ProviderSays, error) {
	_ = f.teamSays("says of " + back.Code)
	return f.says(back)
}
func (f *fakeTeam) SignInByBrowser(another bool, invite string, keep bool) {
	_ = f.teamSays(fmt.Sprintf("by browser %v %q %v", another, invite, keep))
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.state_.Err = nil // which is being asked for
}

func (f *fakeTeam) TeamDirectory() (team.DirectoryNow, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return f.directory, f.teamFail
}
func (f *fakeTeam) SetTeamDirectory(_, is accounts.Directory, password string) error {
	err := f.sure(fmt.Sprintf("directory %v %v %q %q", is.On, is.Addresses, is.Reader, password))
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	if err == nil {
		if is.Kind = directory.ActiveDirectory; is.Base == "" {
			is.Base = "DC=corp,DC=example"
		}
		f.directory.Directory, f.directory.Password = is, true
	}
	return err
}
func (f *fakeTeam) TryTeamDirectory(_, is accounts.Directory, password, name string) (team.DirectoryTrial, error) {
	if err := f.sure(fmt.Sprintf("try %v %q %q", is.Addresses, password, name)); err != nil {
		return team.DirectoryTrial{}, err
	}
	return f.trial(is, password, name)
}
func (f *fakeTeam) TeamDirectoryGroups(_, is accounts.Directory, password, text string) (team.DirectoryGroups, error) {
	err := f.sure(fmt.Sprintf("groups %q", text))
	return team.DirectoryGroups{List: f.groups}, err
}
func (f *fakeTeam) AccountFrom(name string) (accounts.Account, error) {
	return accounts.Account{Name: strings.ToLower(name), Role: accounts.Operator, Source: accounts.FromDirectory}, f.sure("from " + name)
}

// answersKeysWith is how a security key of this computer answers, nil when it uses none.
func (f *fakeTeam) answersKeysWith(key func(context.Context, team.Ask, string) (*fido.Answer, error)) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.key = key
}

func (f *fakeTeam) keyNow() func(context.Context, team.Ask, string) (*fido.Answer, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return f.key
}

func (f *fakeTeam) UsesKeys() bool { return f.keyNow() != nil }
func (f *fakeTeam) UseKey(ctx context.Context, ask team.Ask, name string) (*fido.Answer, error) {
	if key := f.keyNow(); key != nil {
		return key(ctx, ask, name)
	}
	return nil, fido.ErrNone
}

func (f *fakeTeam) teamSays(did string) error {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.teamDid = append(f.teamDid, did)
	return f.teamFail
}

func (f *fakeTeam) teamAsked() []string {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return slices.Clone(f.teamDid)
}

// isAt puts the connection somewhere.
func (f *fakeTeam) isAt(s app.TeamState) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.state_ = s
}

func (f *fakeTeam) Team() app.TeamState {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return f.state_
}

// answered is what there is in an answer.
func answered(a team.Answer) string {
	var out []string
	for _, x := range [][2]string{{"ticket", a.Ticket}, {"again", a.Again}, {"new", a.New}, {"code", a.Code}, {"called", a.Name}} {
		if x[1] != "" {
			out = append(out, x[0]+"="+x[1])
		}
	}
	if a.Key != nil {
		out = append(out, "key="+string(a.Key.ID))
	}
	if a.Back != nil {
		out = append(out, "back="+a.Back.Code+a.Back.Error)
	}
	return strings.Join(out, " ")
}

func (f *fakeTeam) JoinServer(_ context.Context, l app.ServerLogin, say func(string) string) error {
	did := fmt.Sprintf("join %s %s %s %v %q %v", l.Address, l.User, l.Password, l.Keep, l.Trust, l.Trusted)
	if l.Browser {
		did += fmt.Sprintf(" by browser %v", l.Another)
	}
	if l.Answer.Ticket != "" {
		did += " " + answered(l.Answer)
	}
	_ = f.teamSays(did)
	if f.joinErr != nil {
		return f.joinErr(l)
	}
	return nil
}
func (f *fakeTeam) LeaveServer(context.Context) error   { return f.teamSays("leave") }
func (f *fakeTeam) LastServer() (app.ServerLogin, bool) { return f.last, f.last.Address != "" }
func (f *fakeTeam) SignIn(user, password, invite string, keep bool) {
	if invite != "" {
		password += " by " + invite
	}
	_ = f.teamSays(fmt.Sprintf("sign in %s %s %v", user, password, keep))
}

// LockServer locks the window as the connection does: at once, whether the server is told or
// not.
func (f *fakeTeam) LockServer() {
	_ = f.teamSays("lock")
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.state_.Locked, f.state_.Connected = true, false
	f.state_.Err = &team.Held{Refusal: team.OneMore, More: team.More{Ask: &team.Ask{Ticket: "t", For: team.AsksAgain}}}
}
func (f *fakeTeam) Touched() (int, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.touched++
	return f.rules.IdleMinutes, f.teamFail
}

// Prove is right with the password "it is me", and lets everything be done from then on.
func (f *fakeTeam) Prove(a team.Answer) error {
	if f.inBrowser {
		if a.Back == nil {
			_ = f.teamSays("ask again")
			return f.asksThere(team.SayAgain)
		} else if a.Back.Code != "it-is-me" {
			return f.asksThere(team.SomebodyElse)
		}
		a.Again, a.Code = "it is me", "by "+a.Back.Code
	}
	if a.Again != "it is me" {
		return team.Refused
	}
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.unsure = false
	did := "prove " + a.Code
	if a.Key != nil {
		did += "key " + string(a.Key.ID)
	}
	f.teamDid = append(f.teamDid, did)
	return nil
}
func (f *fakeTeam) OwnFactor() (team.Ask, error) {
	err := f.sure("a factor")
	return team.Ask{For: team.AsksFactor, Question: []byte("which?"), Secret: "ABCDEFGH234567AB", Address: "otpauth://totp/Paris:ana?secret=ABCDEFGH234567AB&issuer=Paris"}, err
}
func (f *fakeTeam) OwnFactorAdd(secret string, a team.Answer) ([]string, error) {
	if a.Key != nil {
		return nil, f.sure("add key " + string(a.Key.ID) + " " + a.Name)
	}
	if a.Code != "123456" {
		return nil, team.WrongCode
	}
	return []string{"aaaa-bbbb-cccc", "dddd-eeee-ffff"}, f.sure("add code " + secret + " " + a.Name)
}
func (f *fakeTeam) OwnFactorRemove(id string) error { return f.sure("remove factor " + id) }
func (f *fakeTeam) OwnRecovery() ([]string, error) {
	return []string{"gggg-hhhh-iiii"}, f.sure("other codes")
}
func (f *fakeTeam) AccountInvite(name string) (team.Invite, error) {
	return team.Invite{Code: "let-me-in", Until: time.Date(2027, 1, 2, 9, 0, 0, 0, time.Local)}, f.sure("invite " + name)
}
func (f *fakeTeam) AccountUnfactor(name string) error { return f.sure("unfactor " + name) }

// sure is something a server asks first who is there for, when it is told to.
func (f *fakeTeam) asksThere(why *team.Refusal) error {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.asked++
	ask := browserAsk(strconv.Itoa(f.asked))
	return &team.Held{Refusal: why, More: team.More{Ask: &ask}}
}

func (f *fakeTeam) sure(did string) error {
	f.teamMu.Lock()
	unsure, with := f.unsure, f.with
	f.teamMu.Unlock()
	if unsure && f.inBrowser {
		return f.asksThere(team.SayAgain)
	}
	if unsure {
		return &team.Held{Refusal: team.SayAgain, More: team.More{Ask: &team.Ask{For: team.AsksAgain, With: with, Question: []byte("who?")}}}
	}
	return f.teamSays(did)
}
func (f *fakeTeam) TrustServer(certificate []byte) {
	_ = f.teamSays("trust " + string(certificate))
}
func (f *fakeTeam) AnswerServer(a team.Answer) { _ = f.teamSays("answer " + answered(a)) }
func (f *fakeTeam) RetryServer()               { _ = f.teamSays("retry") }
func (f *fakeTeam) OwnPassword(was, is string) error {
	return f.teamSays("own password " + was + " " + is)
}
func (f *fakeTeam) Accounts() ([]accounts.Account, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return slices.Clone(f.people), f.teamFail
}
func (f *fakeTeam) AccountAdd(name, password string, r accounts.Rights) error {
	return f.sure(fmt.Sprintf("add %s %s %+v", name, password, r))
}
func (f *fakeTeam) AccountSetRights(name string, was, r accounts.Rights) error {
	if reflect.DeepEqual(was, r) {
		return nil
	}
	return f.teamSays(fmt.Sprintf("rights %s %+v", name, r))
}
func (f *fakeTeam) AccountSetPassword(name, password string) error {
	return f.teamSays("password " + name + " " + password)
}
func (f *fakeTeam) AccountRemove(name string) error { return f.sure("remove " + name) }
func (f *fakeTeam) AccountUnlock(name string) error { return f.teamSays("unlock " + name) }
func (f *fakeTeam) AccountForget(name, key string) error {
	return f.teamSays("forget " + name + " " + key)
}
func (f *fakeTeam) Own() (accounts.Account, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	for _, a := range f.people {
		if a.Name == f.state_.Name {
			return a, f.teamFail
		}
	}
	return accounts.Account{Name: f.state_.Name}, f.teamFail
}
func (f *fakeTeam) OwnForget(key string) error { return f.teamSays("forget mine " + key) }
func (f *fakeTeam) SignInRules() (accounts.Rules, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	if f.rules == (accounts.Rules{}) {
		return accounts.FirstRules, f.teamFail
	}
	return f.rules, f.teamFail
}
func (f *fakeTeam) SetSignInRules(was, is accounts.Rules) error {
	err := f.sure(fmt.Sprintf("rules %+v", is))
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	if err == nil {
		f.rules = is
	}
	return err
}
func (f *fakeTeam) AccountsHere() ([]team.Here, error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return slices.Clone(f.here), f.teamFail
}
func (f *fakeTeam) ServerRecord(q team.RecordQuestion) ([]team.Done, error) {
	of := map[bool]string{false: "activity", true: "agents"}[q.Agents]
	err := f.teamSays(fmt.Sprintf("%s %d %q %q", of, q.Most, q.Text, q.Did))
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return slices.Clone(f.record), err
}
func (f *fakeTeam) ServerLog(q logs.Question) (team.LogNow, error) {
	err := f.teamSays(fmt.Sprintf("log %d %q %s", q.Most, q.Text, q.Level))
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return f.log, err
}
func (f *fakeTeam) ServerSettings() app.ServerSettings {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	return f.settings
}
func (f *fakeTeam) SaveServerSettings(s app.ServerSettings) error {
	err := f.teamSays(fmt.Sprintf("server %q %v", s.Name, s.Follow))
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	if err == nil {
		f.settings = s
	}
	return err
}

// answers has every question of the team fail with err, or work again for nil.
func (f *fakeTeam) answers(err error) {
	f.teamMu.Lock()
	defer f.teamMu.Unlock()
	f.teamFail = err
}

// atServer is a window's server, with what becomes of the connection.
func atServer(role accounts.Role, change func(*app.TeamState)) app.TeamState {
	s := app.TeamState{Joined: true, Address: "nms.example:7161", Fingerprint: "AA:BB", User: "ana"}
	s.Connected, s.Since = true, time.Now()
	s.Server, s.Person = "Paris", team.Person{Name: "ana", Role: role}
	if change != nil {
		change(&s)
	}
	return s
}

func lostWith(err error) func(*app.TeamState) {
	return func(s *app.TeamState) {
		s.Connected, s.Err, s.Since = false, err, time.Now()
		if errors.Is(err, team.Away) {
			s.Next = time.Now().Add(20 * time.Second)
		}
	}
}

// newMember is a window that works on a server and has read what it shows.
func newMember(t *testing.T, width int, role accounts.Role) *shell {
	t.Helper()
	s := newShell(t, width)
	s.app.isAt(atServer(role, nil))
	s.u.team.begun = true
	s.frame()
	return s
}

func marshalled(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Nothing is shown before the server was read, but what stands between the two, and a
// window that works on its own never sees it.
// A second window of an account opened on an empty tab, with nothing that said why.
func TestAWindowThatMayNotOpenSaysWhy(t *testing.T) {
	s := newShell(t, 1200)
	s.u.shut = true
	s.u.m.setStatus(message{key: "native.otherWindow"})
	s.frame()
	s.wants("SnmpLens is already open in another window")
	if strings.Contains(s.drawn(), "Operations") {
		t.Error("the tabs are drawn")
	}
	s.press("2", key.ModShortcut)
	if s.u.tab.Selected != 0 {
		t.Error("a shortcut opened a tab nobody sees")
	}
}

func TestTheDoorIsAllThereIsUntilTheServerIsRead(t *testing.T) {
	s := newShell(t, 1200)
	s.wants("Operations")
	s.app.last = app.ServerLogin{Address: "nms.example", User: "ana", Keep: true}
	s.app.isAt(atServer(accounts.Reader, func(s *app.TeamState) { s.Connected, s.Server, s.Role = false, "", "" }))
	s.frame()
	s.wants("Connecting to nms.example…")
	if strings.Contains(s.drawn(), "Operations") {
		t.Error("the tabs are drawn")
	}
	s.press("2", key.ModShortcut)
	if s.u.tab.Selected != 0 {
		t.Error("a shortcut opened a tab nobody sees")
	}

	s.app.isAt(atServer(accounts.Reader, lostWith(team.Away)))
	s.frame()
	s.wants("Paris does not answer", "The server cannot be reached.", "Next attempt in 20 seconds.")
	s.push(&s.u.team.door.try)

	s.app.isAt(atServer(accounts.Reader, lostWith(team.SignedOut)))
	s.frame()
	s.wants("Sign in to Paris", "This computer is not signed in any more.")
	d := &s.u.team.door
	if d.name.Text() != "ana" || !d.keep.Value {
		t.Errorf("filled with %q, kept %v", d.name.Text(), d.keep.Value)
	}
	s.frame()
	if !s.gtx.Focused(&d.password) {
		t.Error("the password does not have the keyboard")
	}
	d.password.SetText("correct horse")
	s.press(key.NameReturn, 0)
	s.press(key.NameReturn, 0) // nothing is left to give
	if d.password.Len() != 0 {
		t.Error("the password stays")
	}

	s.app.isAt(atServer(accounts.Reader, lostWith(oneMore(team.Ask{Ticket: "t", For: team.AsksPassword, Why: accounts.DueOld, Least: 15}, team.OneMore))))
	s.frame()
	s.wants("Choose your password", "has been the same for as long as this server allows")
	d.asked.is.SetText("le chat dort sur le toit")
	d.asked.again.SetText("le chat dort sur le toit")
	s.push(&d.asked.send)

	s.app.isAt(atServer(accounts.Reader, lostWith(&team.Held{Refusal: team.Locked, More: team.More{Until: time.Date(2026, 12, 26, 9, 15, 0, 0, time.Local)}})))
	s.frame()
	s.wants("Sign in to Paris", "this account is locked until 26/12/2026 09:15.")

	s.app.isAt(atServer(accounts.Reader, lostWith(&team.Untrusted{Shown: []byte("first"), Changed: true})))
	s.frame()
	s.wants("Is it the right server?", "This server does not show the certificate it was known by", "AA\nBB", "snmplens server fingerprint")
	// What is trusted is what was compared, whatever is shown since.
	s.push(&d.trust)

	s.app.isAt(atServer(accounts.Reader, lostWith(&team.VersionError{Server: "v1.18.0", Window: "v1.17.0", Newer: true})))
	var opened string
	s.u.browse = func(u string) { opened = u }
	s.frame()
	// An update is looked for in the background, and there is nothing to press until it is known.
	s.settle("whether there is an update", func() bool { return !s.u.upd.looking })
	s.wants("The server runs SnmpLens v1.18.0 and this window v1.17.0, which is too old for it.")
	s.push(&d.get)
	if opened != "https://github.com/SnmpLens/SnmpLens/releases/tag/v1.18.0" {
		t.Errorf("opened %q", opened)
	}
	s.u.upd.checked(updater.UpdateInfo{Available: true, From: updater.FromServer, CanSelfApply: true, CurrentVersion: "1.17.0", LatestVersion: "1.18.0"})
	s.frame()
	s.wants("too old for it", "Install & restart")
	s.push(&s.u.upd.install)
	s.settle("the install", func() bool { return !s.u.upd.downloading })
	if s.app.applied != 1 {
		t.Errorf("installed %d times", s.app.applied)
	}
	if want := []string{"retry", "sign in ana correct horse true", "answer ticket=t new=le chat dort sur le toit", "trust first"}; !slices.Equal(s.app.teamAsked(), want) {
		t.Errorf("asked %q, not %q", s.app.teamAsked(), want)
	}

	s.app.isAt(atServer(accounts.Reader, nil))
	s.frame()
	s.wants("Reading Paris…")
	s.u.team.begun = true
	s.frame()
	s.wants("Operations", "Paris")
}

// A connection that is lost for a moment moves nothing under the pointer; one that is
// lost is said, with what waits; and one somebody has to see to opens the door once.
func TestALostConnectionIsSaid(t *testing.T) {
	s := newMember(t, 1200, accounts.Operator)
	banner := func() bool { return strings.Contains(s.drawn(), "The connection to Paris was lost at") }
	s.app.isAt(atServer(accounts.Operator, lostWith(team.Away)))
	s.frame()
	if banner() {
		t.Error("said at once")
	}
	s.app.isAt(atServer(accounts.Operator, func(st *app.TeamState) {
		lostWith(team.Away)(st)
		st.Since, st.Waiting = time.Now().Add(-lostFor), 2
	}))
	s.frame()
	s.wants("The connection to Paris was lost at", "The server cannot be reached. Next attempt in 20 seconds. 2 changes wait for the server.")
	s.push(&s.u.team.try)
	if got := s.app.teamAsked(); !slices.Equal(got, []string{"retry"}) {
		t.Errorf("asked %q", got)
	}

	s.app.isAt(atServer(accounts.Operator, lostWith(team.Disabled)))
	s.frame()
	s.frame()
	s.wants("Sign in to Paris", "This account is switched off")
	s.press(key.NameEscape, 0)
	s.frame()
	if s.u.team.door.open {
		t.Fatal("Escape does not close it")
	}
	s.wants("The connection to Paris was lost at")
	s.push(&s.u.team.enter)
	if !s.u.team.door.open {
		t.Error("the banner does not open it")
	}
	s.app.isAt(atServer(accounts.Operator, nil))
	s.frame()
	if s.u.team.door.open || banner() {
		t.Error("something is left of it")
	}
}

// The first connection is waited for by whoever draws, and a window that works on its
// own waits for nothing.
func TestTheStartWaitsForTheServer(t *testing.T) {
	var at app.TeamState
	var mu sync.Mutex
	is := func(s app.TeamState) { mu.Lock(); at = s; mu.Unlock() }
	m := newModel(func() {})
	m.teamOf = func() app.TeamState { mu.Lock(); defer mu.Unlock(); return at }
	if !m.awaitServer(t.Context()) {
		t.Fatal("a window that works on its own waited")
	}
	is(atServer(accounts.Reader, lostWith(team.Away)))
	ctx, cancel := context.WithCancel(t.Context())
	came := make(chan bool, 1)
	go func() { came <- m.awaitServer(ctx) }()
	m.onEvent("team:state")
	select {
	case <-came:
		t.Fatal("it did not wait")
	case <-time.After(30 * time.Millisecond):
	}
	is(atServer(accounts.Reader, nil))
	m.onEvent("team:state")
	m.onEvent("team:state")
	if !<-came {
		t.Error("the connection was missed")
	}
	is(atServer(accounts.Reader, lostWith(team.Away)))
	m = newModel(func() {})
	m.teamOf = func() app.TeamState { mu.Lock(); defer mu.Unlock(); return at }
	go func() { came <- m.awaitServer(ctx) }()
	cancel()
	if <-came {
		t.Error("the end of the application was taken for the server")
	}
}

// What somebody else changed of the maps is shown, with what this window alone knows
// left as it was, and nothing is written back.
func TestTheMapsOfOthersAreFollowed(t *testing.T) {
	s, p := openLarge(t)
	s.fromPanel(p, panelMore, &p.setup)
	was := s.kept()
	id := p.graph.Nodes[0].ID
	reads := len(s.app.netCalls())

	theirs := readNetMaps(s.app.stateOf(mapsKey))
	spot := theirs.Maps[0].Spots[id]
	spot.X, spot.Y, spot.Hand = theirs.Maps[0].W/2, theirs.Maps[0].H/2, true
	theirs.Maps[0].Spots[id] = spot
	theirs.Maps[0].Name = "Backbone"
	theirs.Maps = append(theirs.Maps, &netMap{ID: "77", Name: "Lyon"})
	text := marshalled(t, theirs)
	_ = s.app.StateSave(mapsKey, text)

	// Not while something is held.
	p.drag = &topoDrag{pan: true}
	s.u.m.onEvent("team:documents", []string{mapsKey})
	s.frame()
	s.frame()
	if p.doc.Maps[0].Name == "Backbone" {
		t.Fatal("the map moved under the pointer")
	}
	p.drag = nil
	s.settle("theirs", func() bool { return p.shown().Name == "Backbone" && !p.stale })
	if at := *p.pos[id]; at != (topoPoint{spot.X, spot.Y}) {
		t.Errorf("at %v, not %v", at, spot)
	}
	if p.name.Text() != "Backbone" || len(p.doc.Maps) != len(was.Maps)+1 {
		t.Errorf("named %q, %d maps", p.name.Text(), len(p.doc.Maps))
	}
	if !p.dirtyAt.IsZero() || s.app.stateOf(mapsKey) != text {
		t.Error("it is written back")
	}
	if got := len(s.app.netCalls()); got != reads {
		t.Errorf("%d devices asked again", got-reads)
	}

	// The one shown is gone: another is.
	theirs.Maps = theirs.Maps[1:]
	_ = s.app.StateSave(mapsKey, marshalled(t, theirs))
	s.u.m.onEvent("team:documents", []string{mapsKey})
	s.settle("the other map", func() bool { return p.shown().ID == "77" })
}
