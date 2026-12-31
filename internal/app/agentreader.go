package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/snmp"
)

// AgentReader is SnmpLens as an AI agent sees it, through the MCP server
// (internal/mcpserver): the targets the person granted it in Settings > Agent,
// queried with the identifiers SnmpLens holds for them, and the MIBs the
// window shows. It is the only way the agent's process reaches either, so what
// it refuses is refused whatever tool is called, and no credential leaves it.
//
// In a team's window the targets are the server's, and so is the asking
// (teamagent.go).
//
// What is supervised — the traps, the incidents, the sessions and what they
// polled — it asks of the supervision that runs, wherever that is
// (agentsupervision.go).
//
// It runs in a process of its own, beside the window or without one. It opens
// no engine — that would start a supervision as a side effect of a question,
// and take the directory's lock from the window — and it writes nothing: the
// secret store is one file rewritten whole, and a second process writing it
// could undo what the window just kept.
type AgentReader struct {
	a *App

	// line is the connection to the server the window works on, when it does.
	line agentLine

	// openMu guards the secret store, opened at the first request.
	openMu sync.Mutex

	// mibMu serialises the loads; loaded is what the last one was made from
	// and checked when that was last compared with the disk.
	mibMu   sync.Mutex
	loaded  string
	checked time.Time

	// busy holds a slot for each target: one request at a time to a device,
	// however many questions the agent asks at once.
	busyMu sync.Mutex
	busy   map[string]chan struct{}

	// names holds the addresses the targets named by a host name have.
	names hostNames

	// scans are the port maps and the maps of the network.
	scans agentScans
	// where is what the devices say of where they are, asked apart: a map being
	// made would hold it up.
	where agentScans
	// each are the readings of one device or of one address, which are light
	// enough to go on several at a time (agentdevices.go, agenttests.go).
	each agentScans
}

// ErrAgentOff is any question asked while the person allows no agent.
var ErrAgentOff = errors.New("access for AI agents is switched off in SnmpLens: it is switched on in SnmpLens, Settings > Agent, by the person using it")

// ErrNotGranted is a question about a device the person did not grant.
var ErrNotGranted = errors.New("this target is not one the person granted: call the targets tool for those that are; others are granted in SnmpLens, Settings > Agent")

// Dir is where the calls are recorded, beside what is allowed.
func (r *AgentReader) Dir() string { return r.a.agentDir() }

// Locale is the language the person chose for their window, "" for the system's: this
// computer's to say, whatever server they work on.
func (r *AgentReader) Locale() string {
	d, _, err := settingsOf(localDocuments{r.a})
	if err != nil {
		return ""
	}
	var s string
	field(d, &s, "locale")
	return s
}

// Allowed is ErrAgentOff unless the person allows an agent. The file is read
// at every question, so what the window takes back is taken back at once.
func (r *AgentReader) Allowed() error {
	_, err := r.access()
	return err
}

func (r *AgentReader) access() (agent.Access, error) {
	acc, err := agent.Load(r.Dir())
	if err != nil {
		logs.Warnf("agent: %s cannot be read, nothing is allowed: %v", agent.FileName, err)
	}
	if !acc.Enabled {
		return acc, ErrAgentOff
	}
	return acc, nil
}

// AgentDevice is a target the agent may query, as it is described to it:
// which identifiers are used by the name the person gave them, and never what
// they are.
type AgentDevice struct {
	Address string
	Label   string
	Group   string
	Version string
	// Barred says that this version is switched off: nothing is sent to it.
	Barred bool
	// Identifiers is the credential profile's name; empty for the default
	// identifiers or the target's own.
	Identifiers string
	// Place is where the person wrote that it is, without their notes, which are
	// written for themselves.
	Place TargetPlace
	// Asset is what it is called in the person's register of assets.
	Asset string
	// Since is when it was added and changed and how it came, and Said what it last told
	// SnmpLens that it is: no question is asked of it.
	Since TargetSince
	Said  TargetSaid
}

// Devices are the granted targets, in the order of the target list. One the
// list has switched off is among them: that switch is which targets the
// Operations tab sends to, and the grant is this one's.
func (r *AgentReader) Devices() ([]AgentDevice, error) {
	acc, err := r.access()
	if err != nil {
		return nil, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return nil, err
	}
	book := readTargetBook(d)
	names := map[string]string{}
	for _, p := range book.Profiles {
		names[p.ID] = p.Name
	}
	groups := map[string]string{}
	for _, g := range book.Groups {
		groups[g.ID] = g.Name
	}
	identity, off := identitiesOf(d), versionsOffOf(d)
	raw, _, err := r.a.documents().get(TargetsSaidKey)
	if err != nil {
		return nil, err
	}
	said := ReadTargetsSaid(raw)
	out := []AgentDevice{}
	for _, t := range book.List {
		if !acc.Allows(t.Address) {
			continue
		}
		dev := AgentDevice{Address: t.Address, Label: t.Label, Version: identity(t.Address).SnmpVersion, Identifiers: names[book.Profile(t.Address)]}
		dev.Barred = off.Has(dev.Version)
		if g := book.GroupOf(t.Address); g != defaultGroup {
			dev.Group = groups[g]
		}
		dev.Place = book.Place(t.Address)
		dev.Place.Notes, dev.Asset = "", book.Asset(t.Address)
		dev.Since, dev.Said = book.Since(t.Address), said[t.Address]
		out = append(out, dev)
	}
	return out, nil
}

// Device is the granted target named by its address, or by its label when only
// one bears it.
func (r *AgentReader) Device(name string) (AgentDevice, error) {
	devices, err := r.Devices()
	if err != nil {
		return AgentDevice{}, err
	}
	name = strings.TrimSpace(name)
	var labelled []AgentDevice
	for _, d := range devices {
		if d.Address == name {
			return d, nil
		}
		if d.Label != "" && strings.EqualFold(d.Label, name) {
			labelled = append(labelled, d)
		}
	}
	switch len(labelled) {
	case 0:
		return AgentDevice{}, ErrNotGranted
	case 1:
		return labelled[0], nil
	}
	return AgentDevice{}, fmt.Errorf("%d targets are labelled %q: name one by its address", len(labelled), name)
}

// request is what a granted device is asked with, its credentials opened, and
// holds the device until release.
func (r *AgentReader) request(ctx context.Context, name string) (req snmp.SnmpRequest, release func(), err error) {
	dev, err := r.Device(name)
	if err != nil {
		return req, nil, err
	}
	if err := r.openSecrets(); err != nil {
		return req, nil, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return req, nil, err
	}
	id, err := r.a.open(targetIdentity(d, dev.Address))
	if err != nil {
		return req, nil, err
	}
	r.busyMu.Lock()
	slot := r.busy[dev.Address]
	if slot == nil {
		slot = make(chan struct{}, 1)
		r.busy[dev.Address] = slot
	}
	r.busyMu.Unlock()
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return req, nil, ctx.Err()
	}
	return snmp.SnmpRequest{
		Targets: []string{dev.Address}, Community: id.Community, Version: id.SnmpVersion, V3: id.v3(),
		Port: id.Port, Timeout: id.Timeout, Retries: id.Retries, Repetitions: id.Repetitions,
	}, func() { <-slot }, nil
}

// readOnlySecrets is the store with its writes refused.
type readOnlySecrets struct{ secrets.Store }

var errReadOnlySecrets = errors.New("the agent's process does not write the secret store")

func (readOnlySecrets) Set(string, string) error { return errReadOnlySecrets }
func (readOnlySecrets) Delete(string) error      { return errReadOnlySecrets }

// openSecrets opens the store once an agent is allowed and asks something of a
// device. One that could not be opened — a keychain still locked — is tried
// again at the next question.
func (r *AgentReader) openSecrets() error {
	r.openMu.Lock()
	defer r.openMu.Unlock()
	if r.a.secrets != nil || r.a.team != nil {
		return nil // the server has the identifiers
	}
	store, err := secrets.Open(r.a.dataDir)
	if err != nil {
		return fmt.Errorf("the stored identifiers cannot be opened: %w", err)
	}
	r.a.secrets = readOnlySecrets{store}
	return nil
}

// Get reads OIDs from a granted device.
func (r *AgentReader) Get(ctx context.Context, device string, oids []string) (*snmp.MultiResult, error) {
	req, release, err := r.request(ctx, device)
	if err != nil {
		return nil, err
	}
	defer release()
	res := r.a.snmpClient.GetMany(ctx, req.Targets, oids, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3)
	if len(res) == 0 {
		return nil, fmt.Errorf("%s did not answer", device)
	}
	if len(res[0].Results) == 0 {
		if why := r.stoppedDevice(req.Targets[0]); why != nil {
			return nil, why
		}
	}
	return res[0], nil
}

// stoppedDevice says so when what did not answer at address is a simulated
// device that nobody started: SnmpLens knows it, and "connection refused" sends
// the person looking at a network that has nothing to do with it. nil for any
// other address, and for one that is running and refused the question.
func (r *AgentReader) stoppedDevice(address string) error {
	if r.a.team != nil {
		return nil // whichever device it is, it is the server that asked it
	}
	kept, err := r.keptSimulated()
	if err != nil {
		return nil
	}
	host, port := netaddr.SplitTarget(address, snmp.DefaultPort)
	for _, d := range kept {
		if d.Port != port || !strings.EqualFold(strings.TrimSpace(d.Address), host) {
			continue
		}
		// The port taken is a device running, in the window or elsewhere.
		probe, err := net.ListenPacket("udp", d.Listen())
		if err != nil {
			return nil
		}
		probe.Close()
		return fmt.Errorf("this target is a device simulated by SnmpLens, %q, and it is not running: the person starts it in SnmpLens, Simulator", d.Name)
	}
	return nil
}

// Walk reads a page of a granted device's subtree (snmp.Client.WalkPage).
func (r *AgentReader) Walk(ctx context.Context, device, oid, after string, limit int) ([]*snmp.Result, bool, error) {
	req, release, err := r.request(ctx, device)
	if err != nil {
		return nil, false, err
	}
	defer release()
	req.OID = oid
	read, more, err := r.a.snmpClient.WalkPage(ctx, req, after, limit)
	return read, more, r.unanswered(err, len(read), req)
}

// unanswered is err, or why nothing came back when SnmpLens knows it.
func (r *AgentReader) unanswered(err error, read int, req snmp.SnmpRequest) error {
	if err != nil && read == 0 {
		if why := r.stoppedDevice(req.Targets[0]); why != nil {
			return why
		}
	}
	return err
}

// Table reads a page of a granted device's table (snmp.Client.TableRows).
func (r *AgentReader) Table(ctx context.Context, device string, columns []string, after string, limit int) ([]snmp.TableRow, bool, error) {
	req, release, err := r.request(ctx, device)
	if err != nil {
		return nil, false, err
	}
	defer release()
	rows, more, err := r.a.snmpClient.TableRows(ctx, req, columns, after, limit)
	return rows, more, r.unanswered(err, len(rows), req)
}

// mibCheckEvery bounds how often the disk is looked at for MIBs that changed.
const mibCheckEvery = 2 * time.Second

// ErrStillReading is a question about the MIBs whose time ran out first.
var ErrStillReading = errors.New("SnmpLens is still reading the MIBs: ask again in a moment")

// within answers with what read finds, or ErrStillReading once ctx is done.
// Reading the MIBs cannot be interrupted and is worth finishing: it goes on,
// and the next question finds it done.
func within[T any](ctx context.Context, read func() (T, error)) (T, error) {
	return inTime(ctx, ErrStillReading, read)
}

// inTime answers with what read finds, or late once the question's time has run
// out: what cannot be interrupted goes on without it.
func inTime[T any](ctx context.Context, late error, read func() (T, error)) (T, error) {
	type answer struct {
		v   T
		err error
	}
	done := make(chan answer, 1)
	go func() {
		var a answer
		// A panic here ends the process: the caller's recover does not
		// reach another goroutine.
		defer func() {
			if p := recover(); p != nil {
				logs.Errorf("agent: panic: %v\n%s", p, debug.Stack())
				a.err = errors.New("SnmpLens failed on this call")
			}
			done <- a
		}()
		a.v, a.err = read()
	}()
	select {
	case a := <-done:
		return a.v, a.err
	case <-ctx.Done():
		var none T
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return none, late
		}
		return none, ctx.Err()
	}
}

// MIBs is the MIB service with the MIBs the window shows loaded: loaded at the
// first question, and again when the person added, removed, replaced or
// switched one since.
func (r *AgentReader) MIBs(ctx context.Context) (*mib.Service, error) {
	if err := r.Allowed(); err != nil {
		return nil, err
	}
	return within(ctx, r.readMIBs)
}

func (r *AgentReader) readMIBs() (*mib.Service, error) {
	r.mibMu.Lock()
	defer r.mibMu.Unlock()
	if r.loaded != "" && time.Since(r.checked) < mibCheckEvery {
		return r.a.mibService, nil
	}
	if c := r.a.teamFiles; c != nil {
		if c.reread(); c.none() {
			return nil, errNoTeamMibs
		}
	}
	now := r.mibStamp()
	if now != r.loaded {
		start := time.Now()
		res := r.a.loadKeptMibs()
		logs.Infof("agent: loaded %d MIB files in %s", len(res.Diagnostics), time.Since(start).Round(time.Millisecond))
		r.loaded = now
	}
	r.checked = time.Now()
	return r.a.mibService, nil
}

// mibStamp says which MIBs a load would be made from: the files it would be
// given, and every file of the library with its size and when it was written,
// one switched off among them, since a module may import it. The folder's own
// time says nothing of a file written over in place, which is how an import
// replaces a module: the old one went on answering. Never empty.
func (r *AgentReader) mibStamp() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q", r.a.keptMibFiles())
	for _, f := range r.a.mibService.Files() {
		// A link is stamped by the file it names, which is what is read.
		if info, err := os.Stat(f.Path); err == nil {
			fmt.Fprintf(&b, "\n%q %d %d", f.Path, info.Size(), info.ModTime().UnixNano())
		}
	}
	return b.String()
}

// FindModules lists the modules a name or an OID finds, the library's and the
// index's, at most limit, and how many there are. It is the Library's search
// (MibLibrarySearch) without the sources' object names, which take a few
// hundred megabytes to read into a process that may live for one question.
//
// The files of the modules it gives are the only ones judged: the Library
// judges every file, which it lists, and over a folder of 1 459 MIBs that is
// longer than a call may take.
func (r *AgentReader) FindModules(ctx context.Context, text string, limit int) ([]MibLibraryRow, int, error) {
	if _, err := r.MIBs(ctx); err != nil {
		return nil, 0, err
	}
	type found struct {
		rows  []MibLibraryRow
		total int
	}
	f, err := within(ctx, func() (f found, err error) {
		f.rows, f.total, err = r.findModules(text, limit)
		return f, err
	})
	return f.rows, f.total, err
}

func (r *AgentReader) findModules(text string, limit int) ([]MibLibraryRow, int, error) {
	s, err := r.a.libraryListing(r.a.keptMibSources(), false)
	if err != nil {
		return nil, 0, err
	}
	text = strings.TrimSpace(text)
	var names []string
	if libraryOIDQuery.MatchString(text) {
		names = r.a.libraryOnPath(s, strings.TrimPrefix(text, "."))
	} else {
		names = s.libraryNamed(text, true)
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !s.known(name) })
	given := names[:min(max(limit, 0), len(names))]
	files := map[string]bool{}
	for _, name := range given {
		if n := s.graph[name]; n.Present {
			files[n.File] = true
		}
	}
	s.judge(r.a.mibFileStatuses(files))
	rows := []MibLibraryRow{}
	for _, name := range given {
		if row, ok := s.row(r.a.mibService, name); ok {
			rows = append(rows, row)
		}
	}
	return rows, len(names), nil
}
