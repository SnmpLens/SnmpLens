package native

import (
	"context"
	"errors"
	"image"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// This window as one of several of a server (design/server.md): where the connection
// is, who is here and what they may do, and what is said of a connection that was lost.
// door.go is how somebody comes in, and serversettings.go what is set of it. The server
// refuses what a role does not allow: what is switched off here only saves asking.

// teamSource is what the window asks of its server, and of one it may join.
type teamSource interface {
	Team() app.TeamState
	JoinServer(ctx context.Context, s app.ServerLogin, say func(code string) string) error
	LeaveServer(ctx context.Context) error
	LastServer() (app.ServerLogin, bool)
	SignIn(user, password, invite string, keep bool)
	SignInByBrowser(another bool, invite string, keep bool)
	AnswerServer(a team.Answer)
	LockServer()
	Touched() (minutes int, err error)
	TrustServer(certificate []byte)
	RetryServer()
	// Document and SaveDocument are what others change as well: was is what a page
	// read or wrote last.
	Document(key string) (string, error)
	SaveDocument(key, was, is string) error
	peopleSource
}

// teamUI is what the window keeps of its server.
type teamUI struct {
	// now is where the connection is, read at the start of each frame.
	now app.TeamState
	// begun says that what the window draws was read: at once for a window that works
	// on its own, and once connected in a team.
	begun bool
	// blocked is why somebody had to do something as of the last frame, so that the
	// door opens by itself once.
	blocked bool
	door    door
	idle    idleWatch
	// sign is the header's.
	sign       widget.Clickable
	signTip    kit.Tip
	try, enter widget.Clickable
	// tips say who may use what is switched off here, by the state of what it is.
	tips map[any]*kit.Tip
}

// refusals are what a server refuses, by its code, in this window's words.
var refusals = map[string]message{
	"notATarget":  {key: "native.refusal.notATarget"},
	"noAuthority": {key: "native.refusal.noAuthority"},

	app.ErrSimulatorHere.ErrorCode(): {key: "native.assistant.simOnServer"},
	agent.ErrNotAPlace.ErrorCode():   {key: "native.refusal.notAPlace"},
	agent.ErrPlaceTooBig.ErrorCode(): {key: "native.refusal.placeTooBig"},
	agent.ErrPlaceOpen.ErrorCode():   {key: "native.refusal.placeOpen"},
	agent.ErrPlacesFull.ErrorCode():  {key: "native.refusal.placesFull"},

	team.Refused.Code:   {key: "native.team.refusal.refused"},
	team.Disabled.Code:  {key: "native.team.refusal.disabled"},
	team.SignedOut.Code: {key: "native.team.refusal.signedOut"},
	team.TooMany.Code:   {key: "native.team.refusal.tooMany"},
	team.Locked.Code:    {key: "native.team.refusal.locked"},
	team.Crowded.Code:   {key: "native.team.refusal.crowded"},
	team.Other.Code:     {key: "native.team.refusal.otherVersion"},
	team.Broken.Code:    {key: "native.team.refusal.broken"},
	team.OneMore.Code:   {key: "native.team.refusal.oneMore"},
	team.TooLate.Code:   {key: "native.team.refusal.tooLate"},
	team.WrongCode.Code: {key: "native.team.refusal.wrongCode"},
	team.WrongKey.Code:  {key: "native.team.refusal.wrongKey"},
	team.SameKey.Code:   {key: "native.team.refusal.sameKey"},
	team.NotKnown.Code:  {key: "native.team.refusal.notKnown"},
	team.BadInvite.Code: {key: "native.team.refusal.badInvite"},
	team.IsLocked.Code:  {key: "native.team.refusal.windowLocked"},
	team.SayAgain.Code:  {key: "native.team.refusal.sayAgain"},
	team.NoFactor.Code:  {key: "native.team.refusal.noFactor"},
	team.Needed.Code:    {key: "native.team.refusal.factorNeeded"},
	team.NotYours.Code:  {key: "native.team.refusal.notYours"},
	team.NotListed.Code: {key: "native.team.refusal.notListed"},
	team.NotHere.Code:   {key: "native.team.refusal.notHere"},
	team.HeldGroup.Code: {key: "native.team.refusal.heldGroup"},
	team.Busy.Code:      {key: "native.team.refusal.busy"},
	team.OnlyReads.Code: {key: "native.team.refusal.onlyReads"},
	team.Away.Code:      {key: "native.team.refusal.away"},
	team.Earlier.Code:   {key: "native.team.refusal.noMethod"},
	team.Later.Code:     {key: "native.team.refusal.later"},
	team.NoPackage.Code: {key: "native.team.refusal.noPackage"},

	team.NoName.Code:       {key: "native.team.refusal.noName"},
	team.NotListening.Code: {key: "native.team.refusal.notListening"},
	team.Silent.Code:       {key: "native.team.refusal.silent"},
	team.NotServer.Code:    {key: "native.team.refusal.notServer"},
	team.Taken.Code:        {key: "native.team.refusal.taken"},
	team.Nobody.Code:       {key: "native.team.refusal.nobody"},
	team.LastAdmin.Code:    {key: "native.team.refusal.lastAdmin"},

	team.DirectoryAway.Code: {key: "native.team.refusal.directoryAway"},
	team.NoGroup.Code:       {key: "native.team.refusal.noGroup"},
	team.PasswordThere.Code: {key: "native.team.refusal.passwordThere"},
	team.ClosedThere.Code:   {key: "native.team.refusal.closedThere"},
	team.Elsewhere.Code:     {key: "native.team.refusal.elsewhere"},
	team.NoAnswer.Code:      {key: "native.team.refusal.directorySilent"},
	team.NoReader.Code:      {key: "native.team.refusal.directoryReader"},
	team.NoTLS.Code:         {key: "native.team.refusal.directoryNoTls"},
	team.NowhereThere.Code:  {key: "native.team.refusal.directoryNowhere"},
	team.SeveralThere.Code:  {key: "native.team.refusal.directorySeveral"},
	team.NotTrusted.Code:    {key: "native.team.refusal.directoryNotTrusted"},
	team.NobodyThere.Code:   {key: "native.team.refusal.directoryNobody"},
	team.Ours.Code:          {key: "native.team.refusal.directoryOurs"},
	team.NoGifts.Code:       {key: "native.team.refusal.directoryNoGroups"},
	team.TypeAgain.Code:     {key: "native.team.refusal.directoryPassword"},
	team.Meanwhile.Code:     {key: "native.team.refusal.directoryMeanwhile"},

	team.NoProvider.Code:     {key: "native.team.refusal.noProvider"},
	team.ProviderAway.Code:   {key: "native.team.refusal.providerAway"},
	team.ProviderSaidNo.Code: {key: "native.team.refusal.providerSaidNo"},
	team.NoAnswerOfIt.Code:   {key: "native.team.refusal.providerOdd"},
	team.NotAsked.Code:       {key: "native.team.refusal.providerNotAsked"},
	team.SomebodyElse.Code:   {key: "native.team.refusal.somebodyElse"},
	team.NoClaim.Code:        {key: "native.team.refusal.noClaim"},
	team.TooManyClaims.Code:  {key: "native.team.refusal.tooManyClaims"},
	team.Nameless.Code:       {key: "native.team.refusal.nameless"},
	team.NameTaken.Code:      {key: "native.team.refusal.nameTaken"},
	team.NotRenewed.Code:     {key: "native.team.refusal.notRenewed"},
	team.LongAgo.Code:        {key: "native.team.refusal.longAgo"},
	team.ProviderSilent.Code: {key: "native.team.refusal.providerSilent"},
	team.NoneThere.Code:      {key: "native.team.refusal.providerNone"},
	team.OtherIssuer.Code:    {key: "native.team.refusal.providerIssuer"},
	team.NotItsClient.Code:   {key: "native.team.refusal.providerClient"},
	team.NoClaims.Code:       {key: "native.team.refusal.providerNoClaims"},
	team.Anybody.Code:        {key: "native.team.refusal.providerAnybody"},
	team.SecretAgain.Code:    {key: "native.team.refusal.providerSecret"},

	accounts.TooShort: {key: "native.team.refusal.passwordShort"},
	accounts.TooLong:  {key: "native.team.refusal.passwordLong"},
	accounts.TooEasy:  {key: "native.team.refusal.passwordEasy"},
	accounts.WasUsed:  {key: "native.team.refusal.passwordUsed"},

	incidents.ErrNoTitle.ErrorCode(): {key: "native.team.refusal.incidentTitle"},
	incidents.ErrTooLong.ErrorCode(): {key: "native.team.refusal.incidentLong"},
	incidents.ErrNotOpen.ErrorCode(): {key: "native.team.refusal.incidentNotOpen"},
	incidents.ErrNoEvent.ErrorCode(): {key: "native.team.refusal.incidentNoEvent"},
	incidents.ErrNoNote.ErrorCode():  {key: "native.team.refusal.incidentNoNote"},
	incidents.ErrNobody.ErrorCode():  {key: "native.team.refusal.incidentNobody"},

	maintenance.ErrNoReason.ErrorCode(): {key: "native.team.refusal.maintReason"},
	maintenance.ErrNoDevice.ErrorCode(): {key: "native.team.refusal.maintDevice"},
	maintenance.ErrTooMany.ErrorCode():  {key: "native.team.refusal.maintMany"},
	maintenance.ErrEnds.ErrorCode():     {key: "native.team.refusal.maintEnds"},
	maintenance.ErrTooLong.ErrorCode():  {key: "native.team.refusal.maintLong"},
	maintenance.ErrADay.ErrorCode():     {key: "native.team.refusal.maintADay"},
	maintenance.ErrPast.ErrorCode():     {key: "native.team.refusal.maintPast"},
	maintenance.ErrNoDay.ErrorCode():    {key: "native.team.refusal.maintNoDay"},
	maintenance.ErrZone.ErrorCode():     {key: "native.team.refusal.maintZone"},
	maintenance.ErrAgain.ErrorCode():    {key: "native.team.refusal.maintAgain"},
	maintenance.ErrNotNow.ErrorCode():   {key: "native.team.refusal.maintNotNow"},
	maintenance.ErrBegun.ErrorCode():    {key: "native.team.refusal.maintBegun"},
	maintenance.ErrRunning.ErrorCode():  {key: "native.team.refusal.maintRunning"},

	library.ErrStandard.ErrorCode(): {key: "native.team.refusal.standardMib"},
	library.ErrThere.ErrorCode():    {key: "native.team.refusal.fileThere"},
	library.ErrFull.ErrorCode():     {key: "native.team.refusal.libraryFull"},
	library.BadName:                 {key: "native.team.refusal.badFileName"},

	engine.ErrGone.ErrorCode():      {key: "native.team.refusal.gone"},
	engine.ErrOvertaken.ErrorCode(): {key: "native.team.refusal.overtaken"},
	database.ErrAway.ErrorCode():    {key: "native.team.refusal.database"},
}

// refusal gives them, from any goroutine.
func (u *ui) refusal(code string) string {
	m, ok := refusals[code]
	if !ok {
		return ""
	}
	return u.spoken.Load().T(m.key)
}

// may says that whoever is here has a role that covers least.
func (u *ui) may(least accounts.Role) bool { return u.team.now.May(least) }

// away says that the server this window works on is not there: what is asked again from
// time to time waits for it, rather than say each time that it is not.
func (u *ui) away() bool { return u.team.now.Joined && !u.team.now.Connected }

// roleWords are the roles as a sentence names them, and roleOnly who may do what the
// others may not.
var (
	roleWords = map[accounts.Role]message{
		accounts.Reader:   {key: "native.team.role.reader"},
		accounts.Operator: {key: "native.team.role.operator"},
		accounts.Admin:    {key: "native.team.role.admin"},
	}
	roleOnly = map[accounts.Role]message{
		accounts.Operator: {key: "native.team.only.operator"},
		accounts.Admin:    {key: "native.team.only.admin"},
	}
)

// forRole is a button for whoever has a role that covers least, and for the others one
// that says who may press it.
func (u *ui) forRole(click *widget.Clickable, least accounts.Role, b kit.ButtonStyle) layout.Widget {
	return u.held(click, least, b.Layout, b.Off(true).Layout)
}

// held is the same of anything: as it is, or off with a tip. of is its state, by which
// the tip is kept.
func (u *ui) held(of any, least accounts.Role, as, off layout.Widget) layout.Widget {
	if u.may(least) {
		return as
	}
	return u.notFor(of, u.say(roleOnly[least]), off)
}

// operatesAll says that whoever is here is an operator who sees every target, and forWhole
// is a button of theirs. The pictures are, for a name that is taken by one they are not
// told of would be refused with no reason they could see; and what leaves for an address
// that is no target.
func (u *ui) operatesAll() bool { return u.may(accounts.Operator) && !u.team.now.Scoped() }

func (u *ui) forWhole(click *widget.Clickable, b kit.ButtonStyle) layout.Widget {
	switch {
	case !u.may(accounts.Operator):
		return u.forRole(click, accounts.Operator, b)
	case !u.operatesAll():
		return u.notFor(click, u.tr.T("native.team.only.whole"), b.Off(true).Layout)
	}
	return b.Layout
}

func (u *ui) notFor(of any, why string, off layout.Widget) layout.Widget {
	tip := u.team.tips[of]
	if tip == nil {
		if u.team.tips == nil {
			u.team.tips = map[any]*kit.Tip{}
		}
		tip = &kit.Tip{}
		u.team.tips[of] = tip
	}
	return func(gtx C) D { return u.th.Tip(tip, why).Layout(gtx, off) }
}

// lostFor is how long a connection has been lost before the page makes room to say it:
// a server that starts again is back before, and nothing moves under the pointer.
const lostFor = 3 * time.Second

// teamRead reads where the connection is, at the start of a frame.
func (u *ui) teamRead() {
	t := &u.team
	t.now = u.app.Team()
	was := t.blocked
	if t.blocked = t.now.Joined && t.now.Blocked(); t.blocked && !was && t.begun {
		t.door.open = true
	}
	if t.now.Connected {
		d := &t.door
		d.asked.asks(nil)
		d.open, d.other, d.invited, d.goes = false, nil, false, false
		d.provider = t.now.Provider
	}
}

// covered says that the window has nothing to draw yet, or nothing it may show: nobody has
// said who they are since it was locked.
func (t *teamUI) covered() bool { return t.now.Joined && (!t.begun || t.now.Locked) }

// teamUpdate reads the header's sign and the banner.
func (u *ui) teamUpdate(gtx C) {
	t := &u.team
	if t.sign.Clicked(gtx) {
		u.openSection("server")
	}
	if t.try.Clicked(gtx) {
		u.app.RetryServer()
	}
	if t.enter.Clicked(gtx) {
		t.door.open, t.door.was = true, doorComing
	}
	if t.door.open {
		u.doorUpdate(gtx)
	}
	if !u.settings.open {
		u.settings.server.join.giveUp()
	}
}

// teamName is what the server is called, and its address until it has said.
func (u *ui) teamName() string {
	if n := u.team.now.Server; n != "" {
		return n
	}
	return strings.TrimSuffix(u.team.now.Address, ":"+strconv.Itoa(app.DefaultServerPort))
}

// settingsKey is the settings' document, which holds the targets.
const settingsKey = "settings"

// docsArrived follows what others changed of what the team has together. A page being
// written in keeps what is written in it.
func (u *ui) docsArrived(docs map[string]bool) {
	if docs[settingsKey] {
		u.m.refreshHead()
		u.network.bookAt, u.known.bookAt, u.traps.labelsAt = time.Time{}, time.Time{}, time.Time{}
		if u.targets.open || u.isolated.on() {
			u.readTargets(u.app.Targets())
			u.isolationKept(u.targets.book)
		}
	}
	for _, key := range mapDocKeys {
		if docs[key] {
			u.network.topo.others = true
		}
	}
}

// reason is an error in this window's words: a refusal's, or what the system said.
func (u *ui) reason(err error) string {
	if held := (*team.Held)(nil); team.Locked.Is(err) && errors.As(err, &held) {
		if held.More.Until.IsZero() {
			return u.spoken.Load().T("native.team.refusal.lockedForGood")
		}
		return u.spoken.Load().T("native.team.refusal.lockedUntil", "time", held.More.Until.Local().Format("02/01/2006 15:04"))
	}
	var c interface{ ErrorCode() string }
	if errors.As(err, &c) {
		if w := u.refusal(c.ErrorCode()); w != "" {
			// What a provider says of its own no is theirs to read, and somebody else's words.
			if held := (*team.Held)(nil); team.ProviderSaidNo.Is(err) && errors.As(err, &held) && held.More.Said != "" && !u.anon.on {
				w += ": " + held.More.Said
			}
			return w
		}
	}
	if no := (*mib.TypedError)(nil); errors.As(err, &no) {
		return u.notTyped(no)
	}
	if v := snmp.DisabledVersion(err.Error()); v != "" {
		return u.spoken.Load().T("native.versions.refused", "version", "SNMP"+v)
	}
	return err.Error()
}

// person is somebody of this server as a page names them.
func (u *ui) person(name string) string {
	if name != "" && name == u.team.now.Name {
		return u.tr.T("native.taken.you")
	}
	return u.anon.shownSecret(name)
}

// failed says what went wrong, from any goroutine.
func (u *ui) failed(err error) { u.m.tell(message{text: u.reason(err)}, kit.StateBad) }

// teamSign is the header's: the server this window works on, and whether it is there.
func (u *ui) teamSign(gtx C, compact bool) D {
	t := &u.team
	if !t.now.Joined {
		return D{}
	}
	th := u.th
	c := th.C
	col, tip := c.Good, u.tr.T("native.team.signTip", "server", u.teamName(), "user", t.now.Name, "role", u.say(roleWords[t.now.Role]))
	if !t.now.Connected {
		col, tip = c.Bad, u.tr.T("native.team.signLost", "server", u.teamName())
	}
	return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
		return th.Tip(&t.signTip, tip).Layout(gtx, func(gtx C) D {
			return t.sign.Layout(gtx, func(gtx C) D {
				m := op.Record(gtx.Ops)
				dims := layout.Inset{Left: 10, Right: 10, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "server", 15, c.Text) }),
						layout.Rigid(func(gtx C) D {
							if compact {
								return D{}
							}
							gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(150))
							return layout.Inset{Left: 8}.Layout(gtx, th.Label(13, c.Text, u.teamName()).Medium().Layout)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D {
							d := gtx.Dp(8)
							kit.Fill(gtx, col, image.Rect(0, 0, d, d), d/2)
							return D{Size: image.Pt(d, d)}
						}))
				})
				call := m.Stop()
				r := image.Rectangle{Max: dims.Size}
				if t.sign.Hovered() {
					kit.Fill(gtx, c.Hover(), r, gtx.Dp(6))
				}
				kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
				call.Add(gtx.Ops)
				if gtx.Focused(&t.sign) {
					kit.FocusRing(gtx, th, dims.Size, gtx.Dp(6))
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return dims
			})
		})
	})
}

// teamBanner says that the connection is lost, what that leaves on screen, and what
// waits for it.
func (u *ui) teamBanner(gtx C) D {
	t := &u.team
	s := t.now
	if !s.Joined || !t.begun || s.Connected {
		return D{}
	}
	if due := s.Since.Add(lostFor); !s.Blocked() && gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return D{}
	}
	th, tr := u.th, u.tr
	c := th.C
	rec := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 16, Right: 16, Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		lines := []layout.Widget{
			th.Label(14, c.Text, tr.T("native.team.lost", "server", u.teamName(), "time", s.Since.Local().Format("15:04:05"))).Bold().Wrapped(2).Layout,
			th.Label(13, c.TextLight, u.lostWhy(gtx)).Wrapped(3).Layout,
		}
		button := th.Button(&t.try, kit.Secondary, tr.T("native.team.tryNow")).WithIcon("refresh-cw").Smaller()
		if s.Blocked() {
			button = th.Button(&t.enter, kit.Primary, tr.T("native.team.seeTo")).Smaller()
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "server", 22, c.Warn) }),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, func(gtx C) D { return u.rows(gtx, 3, lines...) }),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(button.Layout))
	})
	call := rec.Stop()
	size := image.Pt(gtx.Constraints.Max.X, dims.Size.Y)
	paint.FillShape(gtx.Ops, kit.Wash(c.Warn, 0.08), clip.Rect{Max: size}.Op())
	line := gtx.Dp(1)
	paint.FillShape(gtx.Ops, kit.Wash(c.Warn, 0.35), clip.Rect{Min: image.Pt(0, size.Y-line), Max: size}.Op())
	call.Add(gtx.Ops)
	return D{Size: size}
}

// lostWhy is why, when it is tried again, and what waits.
func (u *ui) lostWhy(gtx C) string {
	s := u.team.now
	parts := []string{u.tr.T("native.team.trying")}
	if s.Err != nil {
		parts = []string{sentence(u.reason(s.Err))}
		if again := u.tryAgainIn(gtx); again != "" {
			parts = append(parts, again)
		}
	}
	if s.Waiting > 0 {
		parts = append(parts, u.tr.T("native.team.waiting", "count", s.Waiting))
	}
	return strings.Join(parts, " ")
}

// tryAgainIn says when the server is tried again, counted down.
func (u *ui) tryAgainIn(gtx C) string {
	next := u.team.now.Next
	if next.IsZero() {
		return ""
	}
	left := next.Sub(gtx.Now)
	if left <= 0 {
		return u.tr.T("native.team.trying")
	}
	gtx.Execute(op.InvalidateCmd{At: next.Add(-left.Truncate(time.Second))})
	return u.tr.T("native.team.tryAgainIn", "count", int((left+time.Second-1)/time.Second))
}

// sentence is a text that ends as one.
func sentence(s string) string {
	if s = strings.TrimSpace(s); s == "" || strings.ContainsAny(s[len(s)-1:], ".!?") || strings.HasSuffix(s, "。") {
		return s
	}
	return s + "."
}
