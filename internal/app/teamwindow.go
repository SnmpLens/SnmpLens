package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/library"
	"SnmpLens/internal/remote"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/updater"
)

// This window as one of several of a server (design/server.md). Three things are the
// server's and nothing else: the supervision, as a system service's is; the documents
// a team shares, of which a copy is kept in memory so that nothing drawn waits for
// the network; and what is asked of the devices. The MIBs, the names and what is a
// person's own stay with the window.

// connection is the server a window works on, as the configuration directory keeps
// it: beside service.json, since it is read before there is a window. The token that
// brings it back is with the other credentials.
type connection struct {
	Address string `json:"address"`
	User    string `json:"user"`
	// Keep says that the person stays signed in here.
	Keep bool `json:"keep,omitempty"`
	// Trust is the server's certificate, when it was compared by the person.
	Trust []byte `json:"trust,omitempty"`
	// ID and Name are what the server says of itself.
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Provider is whom its people sign in at by their browser, "" for nobody, and Browser says
	// that this person did the last time.
	Provider string `json:"provider,omitempty"`
	Browser  bool   `json:"browser,omitempty"`
	// Off says that the window works on its own for now: what it takes to come back
	// is kept, but the password.
	Off bool `json:"off,omitempty"`
}

// connectionFile is its name.
const connectionFile = "connection.json"

// CanJoin says whether a window of this build can work on a server: one in a page
// reaches nothing but what its browser does.
const CanJoin = runtime.GOOS != "js"

// CanDiagnose says whether what SnmpLens costs can be read: a page knows nothing of the
// computer it is on.
const CanDiagnose = runtime.GOOS != "js"

func (c connection) keep(dir string) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return datadir.Write(filepath.Join(dir, connectionFile), raw)
}

// loadConnection is the server this window works on, false for none.
func loadConnection(dir string) (connection, bool) {
	c, ok := lastConnection(dir)
	return c, ok && !c.Off
}

// lastConnection is the server there was last, whether or not it is worked on.
func lastConnection(dir string) (c connection, ok bool) {
	raw, err := datadir.Read(filepath.Join(dir, connectionFile))
	if errors.Is(err, fs.ErrNotExist) {
		return c, false
	}
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if err == nil && c.Address == "" {
		err = errors.New("it names no server")
	}
	if err != nil {
		logs.Warnf("%s cannot be read, and this window works on its own: %v", connectionFile, err)
		return connection{}, false
	}
	return c, true
}

// What the window is told of its server: that where the connection is has changed,
// that documents were changed by somebody else, and that the server did not make a
// change that was shown.
// And that the files the team shares are no longer the same here: which kinds of them.
const (
	teamStateEvent     = "team:state"
	teamDocumentsEvent = "team:documents"
	teamRefusedEvent   = "team:refused"
	teamFilesEvent     = "team:library"
)

// teamWindow is the server's side of this window.
type teamWindow struct {
	a      *App
	link   *team.Link
	shared *team.Shared
	// dial reaches the server, for a test to put a distance there.
	dial func(ctx context.Context, address string) (net.Conn, error)

	mu     sync.Mutex
	at     connection
	client *remote.Client
	own    []netip.Addr
	joined map[string]joinedText
	say    func(code string) string
	// format is that of the dashboards its server keeps whole, 0 before it was reached.
	format int
	// shares are the documents it keeps (team.Welcome.Shares).
	shares []string

	// writing guards what the file says of the connection; naming has the last name
	// read be the last one taken.
	writing, naming sync.Mutex
	written         connection
	// agents has one thing at a time become of the agent (teamagent.go).
	agents sync.Mutex
	// agent says that this is no window, but the process an AI agent asks: it comes in by a
	// token of its own, and writes nothing here.
	agent bool
}

// joinedText is a document put together, and what it was made of.
type joinedText struct{ team, own, of, whole string }

// name is that of the person who works in it, as their server knows it.
func (t *teamWindow) name() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.at.User
}

func newTeamWindow(a *App, at connection) *teamWindow {
	t := &teamWindow{a: a, at: at, written: at, client: remote.Gone(team.Away), joined: map[string]joinedText{}}
	t.shared = &team.Shared{
		Send: func(ctx context.Context, key string, edits []team.Edit) (version int, err error) {
			err = t.Call(ctx, nil, "TeamChange", []any{key, edits}, &version)
			return version, err
		},
		Read: func(ctx context.Context) (docs team.Documents, err error) {
			err = t.Call(ctx, nil, "TeamDocuments", nil, &docs)
			return docs, err
		},
		Changed: func(keys []string) {
			if t.agent {
				return
			}
			t.dropTeamGrants(keys)
			if slices.Contains(keys, settingsKey) {
				t.named()
			}
			a.emit(teamDocumentsEvent, keys)
		},
		Refused: func(key string, err error) { a.emit(teamRefusedEvent, key, err.Error()) },
		Shapes:  map[string]team.Shape{},
	}
	for key, d := range teamDocuments {
		t.shared.Shapes[key] = d.shape
	}
	t.link = &team.Link{
		Version: updater.Version,
		Event:   t.event,
		Arrived: t.arrived,
		Changed: func(s team.State) {
			a.emit(teamStateEvent)
			if s.Connected {
				a.emitBackendChanged()
			} else if s.Err != nil && a.teamFiles != nil {
				a.teamFiles.settle()
			}
		},
		Kept: t.keepToken,
		Say:  t.words,
	}
	return t
}

// open begins to connect, with what there is to come in with.
func (t *teamWindow) open() {
	t.mu.Lock()
	keep := t.at.Keep
	t.mu.Unlock()
	token := ""
	if t.a.secrets != nil {
		var err error
		if token, err = t.a.secrets.Get(secrets.ServerTokenRef()); err != nil {
			logs.Warnf("server: the way back in cannot be read, and the password is asked for: %v", err)
		}
		if !keep {
			// Kept for the start that followed the signing in, and no other.
			_ = t.a.secrets.Delete(secrets.ServerTokenRef())
		}
	}
	t.openBy(t.a.secrets, token)
}

// openBy connects with a token, and the key of this computer, which store holds.
func (t *teamWindow) openBy(store secrets.Store, token string) {
	t.mu.Lock()
	at := t.at
	t.mu.Unlock()
	computer, err := computerKey(store, !t.agent)
	if err != nil {
		logs.Warnf("server: this computer is not known again: %v", err)
	}
	t.link.Open(team.Server{Address: at.Address, Trust: at.Trust, Known: true, User: at.User, Token: token, Keep: at.Keep, From: computerName(), Computer: computer, Dial: t.dial})
}

// computerKey is the key this computer is known by to its server, made at the first need of
// it when the caller may write here. One that could not be kept is given all the same, and is
// good until SnmpLens is closed.
func computerKey(store secrets.Store, may bool) (string, error) {
	if store == nil {
		return "", errors.New("this computer keeps no secrets")
	}
	key, err := store.Get(secrets.ServerComputerRef())
	if err == nil || !errors.Is(err, secrets.ErrNotFound) || !may {
		return key, err
	}
	if key, err = team.NewComputer(); err != nil {
		return "", err
	}
	return key, store.Set(secrets.ServerComputerRef(), key)
}

func computerName() string {
	name, _ := os.Hostname()
	return cutRunes(name, 60)
}

func (t *teamWindow) words(code string) string {
	t.mu.Lock()
	say := t.say
	t.mu.Unlock()
	if say == nil {
		return ""
	}
	return say(code)
}

func (t *teamWindow) keepToken(token string) {
	t.mu.Lock()
	keep := t.at.Keep
	t.mu.Unlock()
	if t.agent || t.a.secrets == nil || !keep && token != "" {
		return
	}
	var err error
	if token == "" {
		err = t.a.secrets.Delete(secrets.ServerTokenRef())
	} else {
		err = t.a.secrets.Set(secrets.ServerTokenRef(), token)
	}
	if err != nil {
		logs.Warnf("server: the way back in cannot be kept, and the password will be asked for: %v", err)
	}
}

// arrived is a new connection: it is the one everything goes through from now on, and
// the documents are read again.
func (t *teamWindow) arrived(ctx context.Context, c *remote.Client, w team.Welcome) error {
	if t.agent {
		t.mu.Lock()
		t.client, t.own, t.shares = c, nil, w.Shares
		t.mu.Unlock()
		return t.shared.Arrive(ctx)
	}
	t.mu.Lock()
	t.client, t.own, t.format, t.shares = c, nil, max(w.Format, formatBefore), w.Shares
	t.at.ID, t.at.Name, t.at.User, t.at.Provider = w.ID, w.Server, w.Name, w.Provider
	t.mu.Unlock()
	_ = t.write()
	t.a.link.Set(c)
	if t.a.teamFiles != nil {
		t.a.teamFiles.wake()
	}
	go t.settleAgent(w.Person)
	return t.shared.Arrive(ctx)
}

// named reads what the administrators call the server now.
func (t *teamWindow) named() {
	t.naming.Lock()
	name := serverSettings(t.a.loadSettings()).Name
	t.mu.Lock()
	t.at.Name = name
	t.mu.Unlock()
	t.naming.Unlock()
	_ = t.write()
}

// write has the file say what this window knows of its server now, when it says
// anything else. It is called after each change and as the window closes, so that
// the file ends with the last there was, whoever writes it.
func (t *teamWindow) write() error {
	t.writing.Lock()
	defer t.writing.Unlock()
	t.mu.Lock()
	at := t.at
	t.mu.Unlock()
	if reflect.DeepEqual(at, t.written) {
		return nil
	}
	if err := at.keep(t.a.dataDir); err != nil {
		logs.Warnf("server: %s cannot be written: %v", connectionFile, err)
		return err
	}
	t.written = at
	return nil
}

// leave has the next start work on its own, or on the server again.
func (t *teamWindow) leave(off bool) error {
	t.mu.Lock()
	t.at.Off = off
	t.mu.Unlock()
	return t.write()
}

func (t *teamWindow) event(name string, data []json.RawMessage) {
	switch name {
	case team.EventEdited:
		var e team.Edited
		if len(data) > 0 && json.Unmarshal(data[0], &e) == nil {
			t.shared.Edited(e)
		}
	case team.EventFiles:
		if t.a.teamFiles != nil {
			t.a.teamFiles.wake()
		}
	default:
		t.a.forwardServiceEvent(name, data)
	}
}

// Call asks the server, over the connection there is.
func (t *teamWindow) Call(ctx context.Context, take func(json.RawMessage), method string, params []any, results ...any) error {
	t.mu.Lock()
	c := t.client
	t.mu.Unlock()
	err := c.Call(ctx, take, method, params, results...)
	if errors.Is(err, team.Away) {
		return t.link.Words(team.Away)
	}
	return err
}

func (t *teamWindow) person() team.Person { return t.link.State().Person }

// --- The documents ---

// teamDocs are the documents of a team's window: the server's with what is the
// person's own put back in, and this computer's for the others.
type teamDocs struct{ t *teamWindow }

// ofServer is the file of what is the person's of a document, on this server.
func (d teamDocs) ofServer(key string) string {
	d.t.mu.Lock()
	id := d.t.at.ID
	d.t.mu.Unlock()
	return filepath.Join(serverDir(d.t.a.dataDir, id), key+stateFileSuffix)
}

// serverDir is where this computer keeps what is of one server: a name of its own, and never
// one that came from elsewhere.
func serverDir(dataDir, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(dataDir, "servers", hex.EncodeToString(sum[:8]))
}

func (d teamDocs) local() localDocuments { return localDocuments{d.t.a} }

// texts are what a document is made of.
func (d teamDocs) texts(key string) (j joinedText, err error) {
	j.team, _ = d.t.shared.Text(key)
	if key == settingsKey {
		if j.own, _, err = d.local().get(key); err != nil {
			return j, err
		}
	}
	j.of, _, err = d.t.a.files.get(d.ofServer(key))
	return j, err
}

func (d teamDocs) get(key string) (string, bool, error) {
	doc, shared := teamDocuments[key]
	switch {
	case key == mapSeenKey:
		return "", false, nil // the server knows it (teammap.go)
	case key == monitorViewKey, key == TargetsSaidKey:
		return d.t.a.files.get(d.ofServer(key))
	case !shared:
		return d.local().get(key)
	}
	j, err := d.texts(key)
	if err != nil {
		return "", false, err
	}
	d.t.mu.Lock()
	was, ok := d.t.joined[key]
	d.t.mu.Unlock()
	if ok && was.team == j.team && was.own == j.own && was.of == j.of {
		return was.whole, was.whole != "", nil
	}
	if j.team != "" || j.own != "" || j.of != "" {
		var p parts
		if p.team, err = team.Read(j.team); err != nil {
			return "", false, err
		}
		if p.of, err = team.Read(j.of); err != nil {
			return "", false, err
		}
		if j.own != "" {
			mine, err := team.Read(j.own)
			if err != nil {
				return "", false, err
			}
			p.own = doc.split(mine).own
		}
		if j.whole, err = team.Write(doc.join(p)); err != nil {
			return "", false, err
		}
	}
	d.t.mu.Lock()
	d.t.joined[key] = j
	d.t.mu.Unlock()
	return j.whole, j.whole != "", nil
}

func (d teamDocs) save(key, was, is string) error {
	doc, shared := teamDocuments[key]
	switch {
	case key == mapSeenKey:
		return nil
	case key == monitorViewKey, key == TargetsSaidKey:
		return d.keep(d.ofServer(key), key, is)
	case !shared:
		return d.local().save(key, was, is)
	}
	before, err := splitText(doc, was)
	if err != nil {
		return err
	}
	after, err := splitText(doc, is)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(before.own, after.own) {
		if err := d.saveOwn(after.own); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(before.of, after.of) {
		text, err := team.Write(after.of)
		if err != nil {
			return err
		}
		if err := d.keep(d.ofServer(key), key, text); err != nil {
			return err
		}
	}
	if key == mapsKey && !d.t.person().Role.Covers(accounts.Operator) {
		// A map lays itself out as it is drawn: theirs is on their screen, and the
		// team's is as it was.
		return nil
	}
	if key == settingsKey && !d.t.keeps(sharesSince) {
		// An earlier one takes a field it does not know from an administrator alone, and
		// would refuse an operator the name that was changed with it; and it would show
		// every address to somebody who sees a few targets.
		delete(before.team, TargetSinceField)
		delete(after.team, TargetSinceField)
	}
	from, err := team.Write(before.team)
	if err != nil {
		return err
	}
	to, err := team.Write(after.team)
	if err != nil || from == to {
		return err
	}
	if (key == plansKey || key == cablesKey) && !d.t.keeps(key) {
		return team.Earlier // it would be shown, and gone once the server answered
	}
	return d.t.shared.Change(key, from, to)
}

// keeps says that the server does: a document, or what came later in one (TeamShares).
func (t *teamWindow) keeps(what string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Contains(t.shares, what)
}

func splitText(doc teamDocument, text string) (parts, error) {
	whole, err := team.Read(text)
	if err != nil {
		return parts{}, err
	}
	return doc.split(whole), nil
}

// keep writes a file of this computer.
func (d teamDocs) keep(path, key, text string) error {
	d.t.a.files.put(path, document{text: text, ok: true, kept: func(err error) { d.t.a.documentKept(key, err) }})
	return nil
}

// saveOwn writes what is the person's wherever they work into this computer's own
// settings, and leaves the rest of them alone.
func (d teamDocs) saveOwn(own map[string]any) error {
	was, _, err := d.local().get(settingsKey)
	if err != nil {
		return err
	}
	doc, err := team.Read(was)
	if err != nil {
		return err
	}
	for _, path := range ownSettings {
		if v, ok := lookUp(own, path); ok {
			putIn(doc, path, v)
		} else {
			takeOut(doc, path)
		}
	}
	is, err := team.Write(doc)
	if err != nil || is == was {
		return err
	}
	return d.local().save(settingsKey, was, is)
}

func (d teamDocs) remove(key string) error {
	if _, shared := teamDocuments[key]; shared {
		return d.t.link.Words(team.NotHere)
	}
	return d.local().remove(key)
}

func (d teamDocs) settle(key string) error {
	_, shared := teamDocuments[key]
	if !shared && key != monitorViewKey && key != TargetsSaidKey {
		return d.local().settle(key)
	}
	err := d.t.a.files.settle(d.ofServer(key))
	if key == settingsKey {
		err = errors.Join(err, d.local().settle(key))
	}
	return err
}

// --- The place identifiers are kept in and devices are asked from ---

func (t *teamWindow) changeIdentifiers(changes []team.Edit) (out SnmpSaved, err error) {
	err = t.Call(context.Background(), nil, "TeamChangeIdentifiers", []any{changes}, &out)
	return out, err
}

func (t *teamWindow) changeOverride(address string, changes []team.Edit) error {
	return t.Call(context.Background(), nil, "TeamChangeOverride", []any{address, changes})
}

func (t *teamWindow) changeSink(id string, changes []team.Edit, secret string) (out notify.SinkConfig, err error) {
	err = t.Call(context.Background(), nil, "TeamChangeSink", []any{id, changes, secret}, &out)
	return out, err
}

func (t *teamWindow) changeRoute(id string, changes []team.Edit) (out notify.Route, err error) {
	err = t.Call(context.Background(), nil, "TeamChangeRoute", []any{id, changes}, &out)
	return out, err
}

func (t *teamWindow) saveAsProfile(address string, p CredentialProfile, transport TargetOverride) (out SnmpSaved, err error) {
	err = t.Call(context.Background(), nil, "TeamSaveAsProfile", []any{address, p, transport}, &out)
	return out, err
}

func (t *teamWindow) keyStatus() (out SettingsKeyState) {
	if err := t.Call(context.Background(), nil, "TeamKeyStatus", nil, &out); err != nil {
		out.Error = err.Error()
	}
	return out
}

func (t *teamWindow) test(ctx context.Context, i TestedIdentifiers) *snmp.BulkResult {
	var got team.DeviceAnswer
	if err := t.Call(ctx, nil, "TeamTest", []any{i}, &got); err != nil {
		return &snmp.BulkResult{Target: i.Target, Error: err.Error()}
	}
	return &snmp.BulkResult{Target: i.Target, Result: got.Result.Result(), Error: got.Error, ResponseTimeMs: got.TookMs}
}

// parted reads the parts of an answer as they come, in order.
func parted[T any](take func(T)) func(json.RawMessage) {
	return func(raw json.RawMessage) {
		var v T
		if json.Unmarshal(raw, &v) == nil {
			take(v)
		}
	}
}

func (t *teamWindow) find(ctx context.Context, addresses, profiles []string, found func(snmp.DiscoveryResult)) error {
	return t.Call(ctx, parted(found), "TeamFind", []any{addresses, profiles})
}

func (t *teamWindow) scan(ctx context.Context, cidr string, profiles []string, timeout int, progress func(snmp.Scanned)) (out []snmp.DiscoveryResult, err error) {
	if progress == nil {
		progress = func(snmp.Scanned) {}
	}
	err = t.Call(ctx, parted(progress), "TeamDiscover", []any{cidr, profiles, timeout}, &out)
	return out, err
}

// serverFiles are the files the team shares, asked of the server (teamlibrary.go).
type serverFiles struct{ t *teamWindow }

// changeOf is what changes the files of a kind, each being somebody else's to change.
var changeOf = map[library.Kind]string{library.MIBs: "TeamChangeMibs", library.Pictures: "TeamChangePictures", library.Presets: "TeamChangePresets"}

func (s serverFiles) Files(ctx context.Context, have int64) (out library.List, err error) {
	err = s.t.Call(ctx, nil, "TeamFiles", []any{have}, &out)
	return out, err
}
func (s serverFiles) Contents(ctx context.Context, sums []string) (out []library.Content, err error) {
	err = s.t.Call(ctx, nil, "TeamFileContents", []any{sums}, &out)
	return out, err
}
func (s serverFiles) Change(ctx context.Context, kind library.Kind, list []library.Change) (out []library.Outcome, err error) {
	err = s.t.Call(ctx, nil, changeOf[kind], []any{list}, &out)
	return out, err
}
func (s serverFiles) Switch(ctx context.Context, names []string, off bool) error {
	return s.t.Call(ctx, nil, map[bool]string{false: "TeamMibsOn", true: "TeamMibsOff"}[off], []any{names})
}
func (s serverFiles) Versions(ctx context.Context, name string) (out []library.Version, err error) {
	err = s.t.Call(ctx, nil, "TeamMibVersions", []any{name}, &out)
	return out, err
}
func (s serverFiles) Gone(ctx context.Context) (out []library.Version, err error) {
	err = s.t.Call(ctx, nil, "TeamMibsGone", nil, &out)
	return out, err
}
func (s serverFiles) Held(ctx context.Context, id int64) (out library.Held, err error) {
	err = s.t.Call(ctx, nil, "TeamMibVersion", []any{id}, &out)
	return out, err
}

func (t *teamWindow) listen() (out snmp.TrapListenerInfo, err error) {
	err = t.Call(context.Background(), nil, "TeamListen", nil, &out)
	return out, err
}

func (t *teamWindow) readings(ctx context.Context, most int, of []string, each func(team.SessionCurves)) error {
	return t.Call(ctx, parted(each), "TeamReadings", []any{most, of})
}

func (t *teamWindow) addresses() []netip.Addr {
	t.mu.Lock()
	own := t.own
	t.mu.Unlock()
	if own != nil {
		return own
	}
	var list []string
	if err := t.Call(context.Background(), nil, "TeamAddresses", nil, &list); err != nil {
		return nil
	}
	own = []netip.Addr{}
	for _, s := range list {
		if a, err := netip.ParseAddr(s); err == nil {
			own = append(own, a)
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.own = own
	return own
}

// farDevices are the server's devices, and from this computer what is no device of
// it: a notification sent to try something.
type farDevices struct {
	team.Devices
	own *snmp.Client
}

var _ devices = farDevices{}

// DiscoverWith and FindTargets are asked of the server otherwise (place): they are
// given identifiers, and this window has none.
func (farDevices) DiscoverWith(context.Context, string, []snmp.DiscoveryCredential, int, int, func(snmp.Scanned)) []snmp.DiscoveryResult {
	return nil
}
func (farDevices) FindTargets(context.Context, []string, []snmp.DiscoveryCredential, int, int, func(snmp.DiscoveryResult)) {
}

func (d farDevices) SendTrap(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) error {
	return d.own.SendTrap(target, port, community, version, trapOid, variables)
}
func (d farDevices) SendInform(target string, port int, community, version, trapOid string, variables []snmp.TrapVariable) snmp.InformResult {
	return d.own.SendInform(target, port, community, version, trapOid, variables)
}
func (d farDevices) SetDebugMode(on bool)           { d.own.SetDebugMode(on) }
func (d farDevices) GetDebugLog() []snmp.DebugEntry { return d.own.GetDebugLog() }
func (d farDevices) ClearDebugLog()                 { d.own.ClearDebugLog() }

// --- What a window drawn in Go asks of it ---

// TeamState is where this window is with its server.
type TeamState struct {
	// Joined says that it works on one: every window that does not is its own, and
	// may do anything.
	Joined bool
	// Address is the server's, Fingerprint that of the certificate a person
	// compared, "" for one an authority vouches for.
	Address, Fingerprint string
	// User is who was signed in last.
	User string
	team.State
	// Waiting is how many changes made here the server has not answered for.
	Waiting int
}

// May says that whoever is here has a role that covers least.
func (s TeamState) May(least accounts.Role) bool { return !s.Joined || s.Role.Covers(least) }

// MayWrite says that they may write to a device.
func (s TeamState) MayWrite() bool { return !s.Joined || s.Writes }

// MayAgent says that they may have an AI agent read what they see.
func (s TeamState) MayAgent() bool { return !s.Joined || s.Agent }

// MayMibs says that they may change the MIBs.
func (s TeamState) MayMibs() bool { return !s.Joined || s.Mibs }

// KeepsPlans says that what is drawn of a network to come is kept: a server of an earlier
// version does not know of it.
func (s TeamState) KeepsPlans() bool { return !s.Joined || slices.Contains(s.Shares, plansKey) }

// KeepsCables says that what is said of the cables is kept.
func (s TeamState) KeepsCables() bool { return !s.Joined || slices.Contains(s.Shares, cablesKey) }

// Team is where this window is with its server.
func (l *Lifecycle) Team() TeamState {
	t := l.a.team
	if t == nil {
		return TeamState{}
	}
	t.mu.Lock()
	at := t.at
	t.mu.Unlock()
	s := TeamState{Joined: true, Address: at.Address, User: at.User, State: t.link.State(), Waiting: t.shared.Waiting()}
	if at.Trust != nil {
		s.Fingerprint = team.Fingerprint(at.Trust)
	}
	s.Server = at.Name // as it is called now, and not when this window came
	return s
}

// TeamWords gives the window's words for what a server refuses, by its code.
func (l *Lifecycle) TeamWords(say func(code string) string) {
	if t := l.a.team; t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.say = say
	}
}

// ServerLogin is how somebody comes to a server.
type ServerLogin struct {
	// Address is its host, with a port when it is not DefaultServerPort.
	Address, User, Password string
	Keep                    bool
	// Browser is somebody who says who they are in their browser, and not here, and Another
	// has them choose there whom they come in as. Provider is whom they say it to, as far as
	// is known.
	Browser, Another bool
	Provider         string
	// Trust is the certificate it is known by, once compared: nil for the one there
	// was at this address, or for an authority to vouch for it.
	Trust []byte
	// Trusted says that a person compared it just now, and that Trust is what they
	// said.
	Trusted bool
	// Invite is the code that lets this computer in, where only those that are known come in.
	Invite string
	// Answer takes the place of the password once the server asked for more (team.AskOf).
	Answer team.Answer
}

// DefaultServerPort is where a server listens.
const DefaultServerPort = 7161

// JoinServer comes to a server, once, and has the next start of this window work on
// it: the documents, the pages and what they keep are read once, at the start. A
// certificate the server is not known by is a *team.Untrusted, which a person
// compares. One it cannot talk to is a *team.VersionError, whose connection is held for the
// update (FindUpdateOf) until LetGo. say gives the words of a refusal by its code.
func (l *Lifecycle) JoinServer(ctx context.Context, s ServerLogin, say func(code string) string) error {
	address, err := serverAddress(s.Address)
	if err != nil {
		return err
	}
	last, known := lastConnection(l.a.dataDir)
	if known = known && last.Address == address; known && !s.Trusted {
		s.Trust = last.Trust
	}
	computer, err := computerKey(l.a.secrets, true)
	if err != nil {
		return fmt.Errorf("this computer cannot keep what brings this window back to the server: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	c, w, err := team.Server{Address: address, Trust: s.Trust, Known: known, User: s.User, Password: s.Password, Keep: s.Keep, Invite: s.Invite, Answer: s.Answer,
		Browser: s.Browser && s.Answer.Ticket == "", Another: s.Another, From: computerName(), Computer: computer, Dial: l.a.dialServer, Holds: true}.Come(ctx, updater.Version, nil, say)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := l.a.secrets.Set(secrets.ServerTokenRef(), w.Token); err != nil {
		return err
	}
	return connection{Address: address, User: w.Name, Keep: s.Keep, Trust: s.Trust, ID: w.ID, Name: w.Server, Provider: w.Provider, Browser: s.Browser}.keep(l.a.dataDir)
}

// LeaveServer has the next start of this window work on its own again. What was
// changed here is sent first, and the server is told that this computer is no longer
// signed in, when it can be.
func (l *Lifecycle) LeaveServer(ctx context.Context) error {
	if t := l.a.team; t != nil {
		if err := t.leave(true); err != nil {
			_ = t.leave(false)
			return err
		}
		t.settle(ctx)
		if t.link.State().Connected {
			t.agents.Lock()
			if err := t.takeAgentBack(); err != nil {
				logs.Warnf("server: what the agent came in with was not taken back: %v", err)
			}
			t.agents.Unlock()
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_ = t.Call(ctx, nil, "SignOut", nil)
	} else if c, ok := lastConnection(l.a.dataDir); ok {
		c.Off = true
		if err := c.keep(l.a.dataDir); err != nil {
			return err
		}
	}
	if l.a.secrets != nil {
		_ = l.a.secrets.Delete(secrets.ServerTokenRef())
		_ = l.a.secrets.Delete(secrets.ServerAgentRef())
	}
	return nil
}

// LastServer is how this window came to its server the last time, without the
// password: false when it never did.
func (l *Lifecycle) LastServer() (ServerLogin, bool) {
	c, ok := lastConnection(l.a.dataDir)
	return ServerLogin{Address: strings.TrimSuffix(c.Address, ":"+strconv.Itoa(DefaultServerPort)), User: c.User, Keep: c.Keep, Trust: c.Trust, Provider: c.Provider, Browser: c.Browser}, ok
}

// SignIn comes back to the server with a password: the one of whoever is there now. invite is
// the code that lets this computer in, "" without one.
func (l *Lifecycle) SignIn(user, password, invite string, keep bool) {
	if t := l.a.team; t != nil {
		t.mu.Lock()
		t.at.Keep, t.at.Browser = keep, false
		t.mu.Unlock()
		t.link.SignIn(user, password, invite, keep)
	}
}

// SignInByBrowser is SignIn by the provider this server has people sign in at: it asks for
// their browser (team.AsksBrowser), and another has them choose there whom they come in as.
func (l *Lifecycle) SignInByBrowser(another bool, invite string, keep bool) {
	if t := l.a.team; t != nil {
		t.mu.Lock()
		t.at.Keep, t.at.Browser = keep, true
		t.mu.Unlock()
		t.link.SignInByBrowser(another, invite, keep)
	}
}

// LockServer has nothing more be shown here until somebody said to the server who they are,
// and Touched tells it that the window is used: for how many minutes it may be left alone, 0
// for as long as they like.
func (l *Lifecycle) LockServer() {
	if t := l.a.team; t != nil {
		t.link.Lock()
	}
}

func (l *Lifecycle) Touched() (minutes int, err error) {
	err = l.askTeam("Touched", nil, &minutes)
	return minutes, err
}

// AnswerServer goes on with what the server asked for after the password (team.AskOf).
func (l *Lifecycle) AnswerServer(a team.Answer) {
	if t := l.a.team; t != nil {
		t.link.Reply(a)
	}
}

// TrustServer takes the certificate a server shows now for its own, or an authority
// for whoever answers for it when there is none.
func (l *Lifecycle) TrustServer(certificate []byte) {
	if t := l.a.team; t != nil {
		t.mu.Lock()
		t.at.Trust = certificate
		t.mu.Unlock()
		_ = t.write()
		t.link.Trust(certificate)
	}
}

// settleWithin is how long what was changed here is given to reach the server before
// the window is gone.
const settleWithin = 3 * time.Second

// settle waits for the server to have what was changed here, while there is one to
// answer.
func (t *teamWindow) settle(ctx context.Context) {
	if !t.link.State().Connected {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, settleWithin)
	defer cancel()
	if left := t.shared.Settle(ctx); left > 0 {
		logs.Infof("server: %d changes made here had not reached it", left)
	}
}

// RetryServer tries to come back now.
func (l *Lifecycle) RetryServer() {
	if t := l.a.team; t != nil {
		t.link.Retry()
	}
}

// Document is one of the interface's documents as it is shown, "" for none.
func (l *Lifecycle) Document(key string) (string, error) {
	if err := checkDocument(key, ""); err != nil {
		return "", err
	}
	text, _, err := l.a.documents().get(key)
	return text, err
}

// SaveDocument writes a document a page has a copy of: was is what it read or wrote
// last, so that what others changed since stays.
func (l *Lifecycle) SaveDocument(key, was, is string) error {
	if err := checkDocument(key, is); err != nil {
		return err
	}
	docs := l.a.documents()
	if err := docs.save(key, was, is); err != nil {
		return err
	}
	return docs.settle(key)
}

// serverAddress is an address as somebody writes it, with the port a server listens
// on when they give none.
func serverAddress(s string) (string, error) {
	host, port := netaddr.SplitTarget(strings.TrimSpace(s), DefaultServerPort)
	if err := netaddr.ValidTarget(host); err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}
