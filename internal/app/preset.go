package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/library"
	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// The preset library: where dashboard presets live on this machine, and how one
// gets in.
//
// A preset is a file somebody else wrote. Everything here exists because of
// that sentence — the directory it lands in, what is allowed to land there, and
// the fact that nothing is bound or polled as a side effect of importing one.

// presetSubdir is a SIBLING of mibs/, never a child.
//
// ListMibFiles enumerates the MIB directory and feeds what it finds to the MIB
// engine;
// a JSON file in there would be loaded as a module and reported as a broken
// MIB. mib-backups/, mib-drafts/ and mib-temp/ are siblings for the same
// reason, and this follows them.
const presetSubdir = "presets"

// PresetImportResult is one file's outcome, shaped like MibImportResult because
// it is shown in the same kind of list.
type PresetImportResult struct {
	FileName string `json:"fileName"`
	Success  bool   `json:"success"`
	Skipped  bool   `json:"skipped,omitempty"`
	Error    string `json:"error,omitempty"`
	Code     string `json:"code,omitempty"` // MibImportResult.Code
	// Problems is how many validation errors the imported file has. A preset
	// with problems still imports — see importSinglePreset — so this is the
	// difference between "in your library" and "ready to bind".
	Problems int `json:"problems"`
}

// PresetCost is what preset.Estimate says, plus the one number only this layer
// can compute.
type PresetCost struct {
	preset.Cost
	// RequestsPerDay is rounds multiplied by how many requests a round takes,
	// which depends on the transport's chunk size (snmp.MaxVarbindsPerGet).
	// pkg/preset deliberately does not know that number: a copy of it there
	// would stop matching the first time it is tuned.
	RequestsPerDay int `json:"requestsPerDay"`
	// VarbindsPerRequest is carried so the interface can say WHY the request
	// count is what it is rather than presenting it as a magic number.
	VarbindsPerRequest int `json:"varbindsPerRequest"`
}

// PresetDetail is everything one preset screen needs, in one call.
type PresetDetail struct {
	File   string         `json:"file"`
	Preset preset.Preset  `json:"preset"`
	Errors []preset.Error `json:"errors"`
	Cost   PresetCost     `json:"cost"`
}

// ensureBundledPresets writes each example preset out, ONCE.
//
// Deliberately NOT the shape ensureStandardMibs has. That one restores any
// bundled MIB that is absent at every start, because nearly every other MIB
// imports from those: self-healing is worth more there than obeying a deletion.
//
// A preset is the opposite: nothing depends on it, and it is a file the
// operator curates. Restoring one they deleted would be the application
// arguing with them, once per restart, forever. So a marker says which examples
// this library was offered: one deleted stays deleted, one a later version
// brings arrives, and deleting the directory brings them all back. One that a
// later version changes is brought up to date while nobody has touched it, which
// the marker says too: what was written.
//
// The marker and not the directory, which presetDir creates as a SIDE EFFECT of
// ListPresets: opening the preset settings once would have been enough for the
// examples never to come.
func (a *App) ensureBundledPresets() {
	if a.dataDir == "" {
		return
	}
	dir := filepath.Join(a.dataDir, presetSubdir)
	marker := filepath.Join(dir, extractedMarker)
	entries, err := bundledDir(a.presets, presetSubdir)
	if err != nil {
		logs.Warnf("could not read the embedded presets: %v", err)
		return
	}
	bundled := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			bundled = append(bundled, e.Name())
		}
	}
	offered, sums, marked := offeredPresets(marker, bundled)
	now := map[string][]byte{}
	for _, name := range bundled {
		if data, err := bundledFile(a.presets, presetSubdir+"/"+name); err != nil {
			logs.Warnf("could not read the embedded preset %s: %v", name, err)
		} else {
			now[name] = data
		}
	}
	if marked && !slices.ContainsFunc(bundled, func(name string) bool { return now[name] != nil && sums[name] != library.Sum(now[name]) }) {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logs.Warnf("could not create the preset directory: %v", err)
		return
	}
	if !marked {
		// A library that predates the marker: left alone, or the examples would
		// land on top of a curated folder.
		if existing, err := os.ReadDir(dir); err == nil && len(existing) > 0 {
			offered = bundled
		}
	}

	written := 0
	for _, name := range bundled {
		path := filepath.Join(dir, name)
		data := now[name]
		if data == nil {
			continue
		}
		is, err := os.ReadFile(path)
		if slices.Contains(offered, name) {
			// Deleted, it stays deleted; changed, it is somebody's.
			if sum := library.Sum(is); err != nil || sum != sums[name] && !slices.Contains(earlierExamples[name], sum) || sum == library.Sum(data) {
				continue
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			continue // a file of the operator's own under that name
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			logs.Warnf("could not write the preset %s: %v", name, err)
			continue
		}
		written++
	}
	writeMarker(marker, bundled, now)
	logs.Infof("Extracted %d example preset(s) to %s", written, dir)
}

// extractedMarker records which examples have been offered. Dotted, so
// preset.List skips it the way it skips any dotfile.
const extractedMarker = ".examples-extracted"

// firstExamples are what the marker of a version up to 1.15 stands for: it
// named none.
var firstExamples = []string{"cisco-generic.json", "host-resources.json", "interfaces.json", "switch-drawing.json", "switch-ports.json", "ups.json"}

// earlierExamples are the examples a version up to 1.17 wrote, whose marker did not say
// what was in them, that have changed since.
var earlierExamples = map[string][]string{
	"switch-drawing.json": {"8b4d09ac71881d2ce9b7e9f493f6b70b0c99b9dc7335f9d0f8a3baae33039bc7"},
	"ups.json": {
		"3e94a4890e72ff73b88c436d75287f969e91e3833f54489d941f6c201e9223ee",
		"43a4fc977b447da7256fff935a2a75b0d0c18404bff6642c19198dc54fa68945",
		"98cde4cba14253138e1e685704f91b3d0a5317d9f5bd692d89441478fbcc60c1",
	},
}

// offeredPresets is which of the bundled presets the marker says were offered, what
// was written of each, and whether there is a marker at all.
func offeredPresets(marker string, bundled []string) (offered []string, sums map[string]string, marked bool) {
	sums = map[string]string{}
	text, err := os.ReadFile(marker)
	if err != nil {
		return nil, sums, false
	}
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if sum, name, ok := strings.Cut(line, "  "); ok && slices.Contains(bundled, name) {
			sums[name] = sum
		} else if slices.Contains(bundled, line) {
			offered = append(offered, line)
		}
	}
	if len(offered) == 0 {
		return firstExamples, sums, true
	}
	return offered, sums, true
}

// writeMarker says what was offered, a name on a line as the versions before read it, and
// then what each was.
func writeMarker(path string, offered []string, were map[string][]byte) {
	var b strings.Builder
	b.WriteString("The example presets below have been written here once.\nDelete this file to have them written again.\n\n" + strings.Join(offered, "\n") + "\n\n")
	for _, name := range offered {
		if were[name] != nil {
			b.WriteString(library.Sum(were[name]) + "  " + name + "\n")
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		logs.Warnf("could not record that the presets were extracted: %v", err)
	}
}

// presetDir returns the preset directory, creating it on first use.
func (a *App) presetDir() (string, error) {
	if a.dataDir == "" {
		return "", fmt.Errorf("the configuration directory is not ready")
	}
	dir := a.folderOf(library.Presets).dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("could not create the preset directory: %w", err)
	}
	return dir, nil
}

// resolvePresetPath turns a name the renderer supplied into a path inside the
// preset directory, or refuses.
//
// The same shape as mib.SafeMibPath, and for the same reason: monitoring.db,
// service.json and the secret store all sit one directory above this one, and
// every method here takes a file name from outside.
func (a *App) resolvePresetPath(name string) (string, error) {
	dir, err := a.presetDir()
	if err != nil {
		return "", err
	}
	clean := filepath.Base(strings.TrimSpace(name))
	if clean == "" || clean == "." || clean == ".." || clean == string(filepath.Separator) {
		return "", fmt.Errorf("invalid preset file name %q", name)
	}
	full := filepath.Join(dir, clean)
	if filepath.Dir(full) != filepath.Clean(dir) {
		return "", fmt.Errorf("refusing a preset path outside the preset directory: %q", name)
	}
	return full, nil
}

// ListPresets returns the preset library.
//
// Named ListPresets rather than PresetList on purpose: tools/genbridge.mjs
// gives anything starting with List an empty ARRAY as its screenshot fixture,
// and a name it does not recognise gets null — which throws on the first .map
// in a generated file nobody reads.
func (a *App) ListPresets() []preset.Info {
	dir, err := a.presetDir()
	if err != nil {
		logs.Warnf("ListPresets: %v", err)
		return []preset.Info{}
	}
	list, err := preset.List(dir)
	if err != nil {
		logs.Warnf("ListPresets: %v", err)
		return []preset.Info{}
	}
	return list
}

// ReadPreset opens one preset: what it says, what is wrong with it, and what it
// would cost.
//
// One call rather than three, because they are one screen and three calls would
// let it show a cost computed from a file the error list no longer describes.
func (a *App) ReadPreset(name string) (PresetDetail, error) {
	path, err := a.resolvePresetPath(name)
	if err != nil {
		return PresetDetail{}, err
	}
	p, errs, err := preset.LoadFile(path)
	if err != nil {
		return PresetDetail{}, err
	}
	return PresetDetail{
		File:   filepath.Base(path),
		Preset: p,
		// Never nil. Validate builds its slice with append and returns nil on
		// success, which crosses the bridge as null and throws on .map — on
		// the VALID path, which is the one nobody tests by hand.
		Errors: nonNilErrors(errs),
		Cost:   presetCost(p),
	}, nil
}

// PresetEstimate is the cost alone, for a caller that has not opened the file.
func (a *App) PresetEstimate(name string) (PresetCost, error) {
	path, err := a.resolvePresetPath(name)
	if err != nil {
		return PresetCost{}, err
	}
	p, _, err := preset.LoadFile(path)
	if err != nil {
		return PresetCost{}, err
	}
	return presetCost(p), nil
}

// ListPresetWidgetKinds serves the frozen vocabulary to the interface.
//
// The descriptions are i18n key suffixes, not prose: the renderer looks up
// preset.widget.<kind>. Served from Go rather than mirrored in JavaScript
// because a hand-copied list drifts, and the first symptom would be a kind the
// library offers and the validator rejects.
func (a *App) ListPresetWidgetKinds() []preset.WidgetDoc {
	return preset.WidgetKinds()
}

// ImportPresetFiles copies preset files into the library.
//
// The shape of ImportMibFiles, including the part that matters most: this
// method reads any absolute path the renderer names, and ReadPreset hands back
// the content of anything in the destination — so the two together are an
// arbitrary-file-read primitive over the bridge, and what bounds its worth is
// what is allowed to land. The gate here is POSITIVE rather than a blacklist:
// a file gets in only if it parses as JSON and declares a formatVersion. A
// private key, a password file, a browser profile: none of those do.
//
// A preset that FAILS validation still imports, exactly as a MIB with a syntax
// error does. The error list with its field paths is what the library is for,
// and you cannot fix a file you were not allowed to keep. What it cannot do is
// bind — that check lives where binding happens.
func (a *App) ImportPresetFiles(paths []string) []PresetImportResult {
	results := make([]PresetImportResult, 0, len(paths))
	for _, src := range paths {
		results = append(results, a.importSinglePreset(src))
	}
	return results
}

func (a *App) importSinglePreset(src string) PresetImportResult {
	name := filepath.Base(src)
	fail := func(format string, args ...any) PresetImportResult {
		return PresetImportResult{FileName: name, Success: false, Error: fmt.Sprintf(format, args...)}
	}

	dst, err := a.resolvePresetPath(name)
	if err != nil {
		return fail("%v", err)
	}

	// Bounded before it is read: os.ReadFile on a renderer-named path is an
	// unbounded allocation, so a path to a large file — or to a device that
	// never ends — is a way to take the process down without a single packet.
	if info, err := os.Stat(src); err == nil && info.Size() > preset.MaxFileBytes {
		return fail("this file is %d KB; a preset is a small JSON document and nothing legitimate is over %d KB",
			info.Size()/1024, preset.MaxFileBytes/1024)
	}

	data, err := os.ReadFile(src)
	if err != nil {
		logs.Warnf("ImportPresetFiles: could not read %s: %v", src, err)
		return fail("read error: %v", err)
	}

	// The gate. Not a validity check — a preset with a bad OID is exactly what
	// the error list exists for — but a check that this is a preset AT ALL.
	if err := preset.Declared(data); err != nil {
		// pkg/mib already recognises the files people download by mistake — an
		// HTML error page, a PDF, a zip, UTF-16 — so the refusal names what the
		// file actually is.
		if summary, hint, reject := mib.ImportRejection(data); reject && summary != "" && !json.Valid(data) {
			return fail("%s", strings.TrimSuffix(summary+" — "+hint, " — "))
		}
		return fail("%v", err)
	}

	_, errs := preset.Parse(data)
	written, err := a.putFile(library.Presets, filepath.Base(dst), data)
	if err != nil {
		logs.Warnf("ImportPresetFiles: could not write %s: %v", dst, err)
		return PresetImportResult{FileName: name, Error: fmt.Sprintf("write error: %v", err), Code: engine.CodeOf(err)}
	}
	if !written {
		return PresetImportResult{FileName: name, Success: true, Skipped: true, Problems: len(errs)}
	}
	logs.Infof("ImportPresetFiles: imported %s (%d problem(s))", name, len(errs))
	return PresetImportResult{FileName: name, Success: true, Problems: len(errs)}
}

// ImportPresetDialog is the button next to the drop zone.
//
// Drag-and-drop is the path most files take, but a file manager is not always
// the way somebody has the file in front of them — and a dialog is also the
// only route when the window is not focused enough to receive a drop.
func (a *App) ImportPresetDialog() ([]PresetImportResult, error) {
	if a.desk == nil {
		return nil, fmt.Errorf("no window")
	}
	paths, err := a.desk.OpenFiles(FileDialog{
		Title: "Add dashboard presets",
		Filters: []FileFilter{
			{DisplayName: "Preset files", Pattern: "*.json;*"},
		},
	})
	if err != nil {
		return nil, err
	}
	// Cancelled. An empty ARRAY rather than nil: the caller renders a result
	// list, and null throws on .map.
	return a.ImportPresetFiles(paths), nil
}

// DeviceIdentity is what a device says it is, and which presets claim it.
type DeviceIdentity struct {
	Target string `json:"target"`
	// SysObjectID is the vendor and model as an OID. Presets match on it and
	// not on sysDescr, which is prose that differs between two firmware
	// revisions of the same switch.
	SysObjectID string `json:"sysObjectId,omitempty"`
	// Vendor is the organisation IANA assigned the sysObjectID's enterprise
	// number to (pkg/enterprise).
	Vendor   string `json:"vendor,omitempty"`
	SysDescr string `json:"sysDescr,omitempty"`
	SysName  string `json:"sysName,omitempty"`
	Error    string `json:"error,omitempty"`
	// Presets is the whole library, ORDERED for this device rather than
	// filtered to it. Match is advice to the person binding, never an automatic
	// action — hiding the rest would turn that advice into a decision, and a
	// preset that says nothing about which device it is for is still one
	// somebody downloaded for this one.
	Presets []preset.Info `json:"presets"`
	// Matched is how many of them claim this device, so the interface can say
	// so without recomputing the rule in JavaScript.
	Matched int `json:"matched"`
}

// IdentifyDevice asks a device what it is and orders the preset library for it.
//
// A separate method from TestConnection, which answers a different question —
// "did these credentials work" — and answers it with one varbind. This one is
// three varbinds in one request, and it exists because nothing in this
// application read sysObjectID before: preset.Match had no data source at all,
// so the matching rule was written and never wired.
//
// It never fails hard. A device that does not answer still gets the library
// back, unordered, because the operator picking a preset by hand is the normal
// path and an unreachable device must not take the picker away with it.
func (a *App) IdentifyDevice(req snmp.TestRequest) DeviceIdentity {
	out := DeviceIdentity{Target: req.Target, Presets: a.ListPresets()}

	const (
		oidSysDescr    = "1.3.6.1.2.1.1.1.0"
		oidSysObjectID = "1.3.6.1.2.1.1.2.0"
		oidSysName     = "1.3.6.1.2.1.1.5.0"
	)
	results := a.snmpClient.GetMany(context.Background(),
		[]string{req.Target}, []string{oidSysDescr, oidSysObjectID, oidSysName},
		req.Community, req.Version, req.Port, req.Timeout, 1, req.V3)

	if len(results) == 0 {
		out.Error = "no response"
		return out
	}
	m := results[0]
	if err, bad := m.Errors[oidSysObjectID]; bad {
		out.Error = err
	}
	text := func(oid string) string {
		if r := m.Results[oid]; r != nil {
			return fmt.Sprintf("%v", r.Value)
		}
		return ""
	}
	out.SysObjectID = text(oidSysObjectID)
	out.Vendor = enterprise.Vendor(out.SysObjectID)
	out.SysDescr = text(oidSysDescr)
	out.SysName = text(oidSysName)

	out.Presets, out.Matched = rankForDevice(out.Presets, out.SysObjectID)
	return out
}

// rankForDevice orders the library for one device and counts what claims it.
//
// Split out because the counting rule is the part worth testing and the SNMP
// round trip is the part that needs a device: with them in one function the
// only way to check that "3 presets match" is 3 is to have a switch.
func rankForDevice(list []preset.Info, sysObjectID string) ([]preset.Info, int) {
	if strings.TrimSpace(sysObjectID) == "" {
		// Nothing to rank by. The library comes back in its own order rather
		// than empty: picking by hand is the normal path.
		return list, 0
	}
	ranked := preset.Rank(list, sysObjectID)
	matched := 0
	for _, p := range ranked {
		if preset.MatchDepth(p.SysObjectIDPrefix, sysObjectID) > 0 {
			matched++
		}
	}
	return ranked, matched
}

// maxDiscoveredRows bounds what a binding reads of the tables a preset's rows are found
// in, all together: the switch with the most ports has a tenth of it.
const maxDiscoveredRows = 10_000

// discoverFor writes into a preset the rows a device has, and of what may be read several
// ways keeps the one it answers.
//
// The columns are first asked together whether there is anything in them: a model names
// those of ten makes, and a walk of each would be nine questions for nothing. Those that
// hold something are read side by side.
//
// A read that fails refuses the binding. An empty list of rows would expand to nothing, and
// the result would be a session that looks bound and draws empty widgets.
func (a *App) discoverFor(ctx context.Context, p preset.Preset, req snmp.SnmpRequest) (preset.Preset, error) {
	target := req.Targets[0]
	walks := preset.DiscoveryWalks(p)
	if a.snmpClient == nil && len(walks)+len(preset.VariantReadings(p)) > 0 {
		return p, fmt.Errorf("no SNMP client")
	}
	if len(walks) > 0 {
		next, err := a.snmpClient.NextOf(ctx, req, walks)
		if err != nil {
			return p, fmt.Errorf("discovering %s on %s: %w", walks[0], target, err)
		}
		held := slices.DeleteFunc(slices.Clone(walks), func(column string) bool {
			r := next[slices.Index(walks, column)]
			return r == nil || !strings.HasPrefix(strings.TrimPrefix(r.Oid, "."), column+".")
		})
		columns := map[string][]preset.Instance{}
		if len(held) > 0 {
			rows, _, err := a.snmpClient.TableRows(ctx, req, held, "", maxDiscoveredRows)
			if err != nil {
				return p, fmt.Errorf("discovering %s on %s: %w", held[0], target, err)
			}
			columns = rowsFound(held, rows)
		}
		p = preset.Expand(p, preset.Found(p, columns))
	}
	if ask := preset.VariantReadings(p); len(ask) > 0 {
		answered := map[string]bool{}
		for _, m := range a.snmpClient.GetMany(ctx, req.Targets, ask, req.Community, req.Version, req.Port, req.Timeout, req.Retries, req.V3) {
			if len(m.Results) == 0 && len(m.Errors) > 0 {
				return p, fmt.Errorf("%s: %s", target, m.Errors[ask[0]])
			}
			for _, oid := range ask {
				got := engine.ToReading(target, oid, m.Results[oid], m.Errors[oid], 0)
				answered[oid] = got.Error == "" && got.Value != nil
			}
		}
		p = preset.Choose(p, func(oid string) bool { return answered[oid] })
	}
	return p, ctx.Err()
}

// rowsFound are the rows each column has, in the order of the device.
func rowsFound(columns []string, rows []snmp.TableRow) map[string][]preset.Instance {
	out := make(map[string][]preset.Instance, len(columns))
	for _, column := range columns {
		var oids []string
		labels := map[string]string{}
		for _, row := range rows {
			if r := row.Cells[column]; r != nil {
				oid := column + "." + row.Instance
				oids, labels[oid] = append(oids, oid), rowLabel(r)
			}
		}
		out[column] = preset.InstancesFrom(column, oids, func(oid string) string { return labels[oid] })
	}
	return out
}

// PresetBind is the moment a preset stops being a file and starts being a
// monitoring: it creates one session for one equipment and starts it.
//
// ONE SESSION PER TARGET, never one session across several. The cost was stated
// per equipment, the credentials are per equipment, and the guardrail in
// pkg/monitor is per session — so one slow device backing off must not slow the
// healthy ones down with it.
//
// What to poll is materialised into the session's OWN columns: the OID list and
// the interval are what the poll clock reads, and it never opens the snapshot.
// A session whose layout cannot be decoded keeps polling and loses its
// dashboard; the other way round it would keep its dashboard and poll nothing.
//
// A preset with problems cannot be bound. It can be imported, listed and read —
// that is what the error list is for — but binding is the step that puts
// traffic on somebody's network, and doing that from a file this application
// has already said it does not understand is not a thing to do quietly.
func (a *App) PresetBind(fileName, target, snmpVersion string, conn engine.MonitorConnection) (storage.Session, error) {
	if a.host == nil {
		return storage.Session{}, fmt.Errorf("storage not initialized")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return storage.Session{}, fmt.Errorf("a preset is bound to an equipment; no target was given")
	}

	p, err := a.presetOn(context.Background(), fileName, target, snmpVersion, conn)
	if err != nil {
		return storage.Session{}, err
	}
	fileName = filepath.Base(fileName)
	version := p.FormatVersion
	var model *storage.Followed
	if written, _, err := a.presetToBind(fileName); err == nil {
		model = followed(written, p)
	}
	p, calcs := preset.Materialise(p)
	oids := preset.PollOIDs(p)
	if len(oids)+len(calcs) == 0 {
		return storage.Session{}, fmt.Errorf("%s polls nothing", fileName)
	}

	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = fileName
	}
	// The bands the preset carries are materialised into the session's OWN
	// threshold map — the same one the evaluator reads, editable afterwards like
	// any other session's. This used to be nil, with a comment saying what
	// counts as too much is the operator's judgement about their own network:
	// true of a percentage on a link the author has never seen, false of what a
	// preset is mostly written for — a port that is not up(1), a UPS on battery.
	return a.startBoard(engine.SessionDraft{Name: name, OIDs: oids, Calcs: calcs, Targets: []string{target},
		IntervalMs: p.IntervalSec * 1000, SnmpVersion: snmpVersion, Thresholds: engine.BandsOf(p.Widgets), Conn: conn,
		Preset: &storage.SessionPreset{
			File:          fileName,
			Name:          p.Name,
			FormatVersion: version,
			BoundAt:       time.Now().UTC().Format(time.RFC3339),
			Model:         model,
			Widgets:       p.Widgets,
		}})
}

// presetOn is a preset of the library with the rows a device has written into
// it.
func (a *App) presetOn(ctx context.Context, fileName, target, snmpVersion string, conn engine.MonitorConnection) (preset.Preset, error) {
	p, errs, err := a.presetToBind(fileName)
	if err != nil {
		return preset.Preset{}, err
	}
	if len(errs) > 0 {
		return preset.Preset{}, fmt.Errorf(
			"%s has %d problem(s) and cannot be bound until they are fixed", filepath.Base(fileName), len(errs))
	}

	// The walk happens HERE and only here. What is stored afterwards is a plain
	// preset with concrete OIDs, so the poll path stays GET-only and the cost is
	// arithmetic before the first tick.
	if preset.HasDiscovery(p) || len(preset.VariantReadings(p)) > 0 {
		expanded, err := a.discoverFor(ctx, p, snmp.SnmpRequest{Targets: []string{target}, Community: conn.Community, Version: snmpVersion,
			Port: conn.Port, Timeout: conn.TimeoutSec, Retries: conn.Retries, V3: conn.V3})
		if err != nil {
			return preset.Preset{}, err
		}
		// Validated AGAIN, because the walk decides how many OIDs there are: a
		// device with four hundred interfaces can push a preset past the sanity
		// bound its author never came close to.
		if errs := preset.Validate(expanded); len(errs) > 0 {
			return preset.Preset{}, fmt.Errorf(
				"%s does not fit this equipment: %s (%d problem(s) after discovery)",
				filepath.Base(fileName), errs[0].Field, len(errs))
		}
		p = expanded
	}
	return p, nil
}

// presetToBind reads a preset of the library. A server has no folder of them, its windows
// binding their own copies: what it binds itself, for a demonstration, came with SnmpLens.
func (a *App) presetToBind(name string) (preset.Preset, []preset.Error, error) {
	if a.serves {
		raw, err := bundledFile(a.presets, presetSubdir+"/"+name)
		if err != nil {
			return preset.Preset{}, nil, err
		}
		p, errs := preset.Parse(raw)
		return p, errs, nil
	}
	path, err := a.resolvePresetPath(name)
	if err != nil {
		return preset.Preset{}, nil, err
	}
	return preset.LoadFile(path)
}

// DeletePreset removes one preset from the library.
//
// Sessions already bound to it are untouched: what they poll and what they draw
// was snapshotted when they were bound, so a preset is a file you started from
// rather than a file they depend on. Deleting one cannot silently stop a
// monitoring.
func (a *App) DeletePreset(name string) error {
	path, err := a.resolvePresetPath(name)
	if err != nil {
		return err
	}
	return a.takeFile(library.Presets, filepath.Base(path))
}

// presetCost turns a preset into the numbers shown before it is bound.
//
// One target. Binding is per equipment, so multiplying here would state a cost
// for a device nobody named.
func presetCost(p preset.Preset) PresetCost {
	c := preset.Estimate(p)
	out := PresetCost{Cost: c, VarbindsPerRequest: snmp.MaxVarbindsPerGet}
	if c.OIDs == 0 {
		return out
	}
	// Ceiling: thirty-one OIDs is two requests, not one and a bit.
	perRound := (c.OIDs + snmp.MaxVarbindsPerGet - 1) / snmp.MaxVarbindsPerGet
	out.RequestsPerDay = c.PollsPerDay * perRound
	return out
}

func nonNilErrors(errs []preset.Error) []preset.Error {
	if errs == nil {
		return []preset.Error{}
	}
	return errs
}
