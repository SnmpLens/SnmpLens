package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/snmpdiag"
)

// What is asked of a granted device beside its objects: why it does not answer, what time it
// says it is, and its sheet.

const (
	clocksPage    = 100
	clockOffBy    = 5 // seconds
	sheetDefault  = 50
	sheetMax      = 200
	sheetServers  = 8
	sheetProblems = 10
)

type diagnoseIn struct {
	Target string `json:"target" jsonschema:"the device, by its address or label as the targets tool lists it"`
	Fresh  bool   `json:"fresh,omitempty" jsonschema:"ask it again instead of answering from what was found in the last two minutes: after something was changed"`
}

type diagnoseOut struct {
	Target  string `json:"target"`
	Read    string `json:"read" jsonschema:"when it was asked"`
	Answers bool   `json:"answers" jsonschema:"whether it answers with the identifiers SnmpLens has for it"`
	Stopped string `json:"stopped,omitempty" jsonschema:"why it does not answer, when SnmpLens knows"`
	// Findings say what is wrong, and what is right.
	Findings []found    `json:"findings" jsonschema:"what was found, and what to do about it"`
	Asked    askedAs    `json:"askedAs" jsonschema:"the identifiers it was asked with, which are never given"`
	Address  string     `json:"address,omitempty"`
	Port     int        `json:"port,omitempty"`
	From     string     `json:"from,omitempty" jsonschema:"the address the questions left from: what the device's access list has to allow"`
	Echo     *echo      `json:"echo,omitempty" jsonschema:"what became of a few pings"`
	Engine   *itsEngine `json:"engine,omitempty" jsonschema:"what its SNMPv3 engine says of itself to anybody"`
	Versions []askedIn  `json:"versions,omitempty" jsonschema:"each version of SNMP it was asked in"`
	Device   *itself    `json:"device,omitempty"`
	Sees     []sees     `json:"sees,omitempty" jsonschema:"the parts of what a device may have, and whether these identifiers show any of it: answered, nothing (it has none, or does not show it), silent"`
	Speed    *speed     `json:"speed,omitempty"`
	Largest  *largest   `json:"largestAnswer,omitempty"`
}

type askedAs struct {
	Whose   string `json:"whose" jsonschema:"own (written for this target), profile, or defaults"`
	Profile string `json:"profile,omitempty"`
	Version string `json:"version,omitempty"`
	Level   string `json:"level,omitempty"`
	Auth    string `json:"authentication,omitempty"`
	Priv    string `json:"privacy,omitempty"`
}

type echo struct {
	Sent  int     `json:"sent"`
	Back  int     `json:"back"`
	AvgMs float64 `json:"averageMs,omitempty"`
	Error string  `json:"error,omitempty" jsonschema:"why none could be sent, which says nothing of the device"`
}

type itsEngine struct {
	State    string `json:"state"`
	ID       string `json:"id,omitempty"`
	Vendor   string `json:"vendor,omitempty"`
	Boots    int64  `json:"boots,omitempty"`
	UpSec    int64  `json:"upSeconds,omitempty"`
	MaxTaken int64  `json:"largestMessage,omitempty" jsonschema:"in octets"`
}

type askedIn struct {
	Version string  `json:"version"`
	Level   string  `json:"level,omitempty"`
	State   string  `json:"state" jsonschema:"answered, denied (it answers and refuses), silent, refused (nothing listens there), unreachable, failed (this computer could not send it)"`
	Why     string  `json:"why,omitempty"`
	TookMs  float64 `json:"tookMs,omitempty"`
}

type itself struct {
	Name   string `json:"name,omitempty"`
	Descr  string `json:"description,omitempty"`
	OID    string `json:"objectId,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	UpSec  int64  `json:"upSeconds,omitempty"`
}

type sees struct {
	Part  string `json:"part"`
	State string `json:"state"`
}

type speed struct {
	Sent     int     `json:"sent"`
	Lost     int     `json:"lost"`
	LeastMs  float64 `json:"leastMs,omitempty"`
	MedianMs float64 `json:"medianMs,omitempty"`
	MostMs   float64 `json:"mostMs,omitempty"`
}

type largest struct {
	Octets  int `json:"octets,omitempty" jsonschema:"the largest answer that came back"`
	LostAt  int `json:"lostAt,omitempty" jsonschema:"about how large the smallest that did not come back would have been"`
	PerWalk int `json:"valuesAtOnce,omitempty" jsonschema:"how many values a walk may ask for at once so that its answers come back"`
}

type clocksIn struct {
	Targets []string `json:"targets,omitempty" jsonschema:"the devices, by address or label; every granted device when left out"`
	Site    string   `json:"site,omitempty" jsonschema:"only those of this site"`
	Group   string   `json:"group,omitempty" jsonschema:"only those of this group, as the targets tool gives it"`
	Kind    string   `json:"kind,omitempty" jsonschema:"only those of this kind, as the map gives it: switch, router, server and the like. The map is read for it"`
	OffBy   float64  `json:"offBySeconds,omitempty" jsonschema:"how far from this computer's clock a clock may be before it is said to be off: 5 seconds unless given"`
	Wrong   bool     `json:"onlyWrong,omitempty" jsonschema:"leave out the clocks that are right"`
	Fresh   bool     `json:"fresh,omitempty" jsonschema:"ask again instead of answering from what was read in the last two minutes"`
	After   string   `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
}

type clocksOut struct {
	Read     string     `json:"read" jsonschema:"when they were asked, by this computer's clock, which they are compared with"`
	Devices  int        `json:"devices"`
	Off      int        `json:"off" jsonschema:"how many are off by more than what was asked"`
	Adrift   int        `json:"unsynchronised" jsonschema:"how many have a time server and follow none"`
	Untold   int        `json:"notSaid" jsonschema:"how many do not say how they keep the time: neither known to be right nor wrong"`
	Silent   int        `json:"noTime" jsonschema:"how many gave no time"`
	Computer string     `json:"thisComputer,omitempty" jsonschema:"said when the devices agree with each other and not with this computer: it is the one to look at"`
	Watch    *watching  `json:"watch,omitempty" jsonschema:"the time servers SnmpLens compares its own clock with again and again, when the person has it do so; on the first page"`
	Clocks   []timekept `json:"clocks" jsonschema:"the wrong ones first"`
	page
}

// watching is how the watch of the time servers stands.
type watching struct {
	Asked     string          `json:"asked,omitempty" jsonschema:"when they were last asked"`
	EverySecs float64         `json:"everySeconds"`
	MostSecs  float64         `json:"alertsPastSeconds"`
	AheadMs   *int64          `json:"clockAheadMs,omitempty" jsonschema:"how far the clock of the computer that supervises is ahead of theirs, behind when it is negative"`
	Off       string          `json:"clockOffSince,omitempty" jsonschema:"there is an alert: that clock is too far from theirs"`
	None      string          `json:"noneSince,omitempty" jsonschema:"there is an alert: none of them gives the time"`
	Servers   []watchedServer `json:"servers"`
	Note      string          `json:"note,omitempty"`
}

type watchedServer struct {
	Name    string `json:"name"`
	Is      string `json:"is" jsonschema:"right; silent; unknown (its name has no address); unset (it says that it does not have the time); kiss (it does not want to be asked); astray (another time than the others); or not asked yet"`
	Stratum int    `json:"stratum,omitempty"`
	Since   string `json:"since,omitempty" jsonschema:"when it went wrong"`
}

// watchOf is how the watch stands, nil when nothing is watched or nothing supervises.
func (t tools) watchOf(ctx context.Context) *watching {
	st, err := t.r.TimeWatch(ctx)
	if err != nil || !st.On() {
		return nil
	}
	out := &watching{Asked: stamp(st.At), EverySecs: st.Every.Seconds(), MostSecs: st.Most.Seconds(), Servers: []watchedServer{}}
	if st.Stale(time.Now()) {
		out.Note = "They have not been asked for a while: this is how it was then."
	}
	if st.By != "" {
		ahead := -st.Offset.Milliseconds()
		out.AheadMs = &ahead
	}
	if st.Clock.Told() {
		out.Off = stamp(st.Clock.Since)
	}
	if st.None.Told() {
		out.None = stamp(st.None.Since)
	}
	for _, w := range st.Watched {
		line := watchedServer{Name: w.Name, Is: cmp.Or(w.Why, "right"), Stratum: w.Stratum, Since: stamp(w.Since)}
		if w.Why == "" && w.At.IsZero() {
			line.Is = "not asked yet"
		}
		out.Servers = append(out.Servers, line)
	}
	return out
}

type timekept struct {
	Target  string `json:"target"`
	Label   string `json:"label,omitempty"`
	Time    string `json:"time,omitempty" jsonschema:"what time it said it was, in its own zone"`
	NoZone  bool   `json:"noZone,omitempty" jsonschema:"it did not say which zone that is in, so it is compared with nothing"`
	AheadMs *int64 `json:"aheadMs,omitempty" jsonschema:"how far ahead of this computer's clock, behind when it is negative"`
	DoubtMs int64  `json:"doubtMs,omitempty" jsonschema:"how far off that may be"`
	Off     bool   `json:"off,omitempty"`
	Synced  string `json:"synchronised" jsonschema:"yes, no, or not said"`
	Stratum int    `json:"stratum,omitempty"`
	Follows string `json:"follows,omitempty" jsonschema:"the time server it follows"`
	// Servers are those it was given.
	Servers []string `json:"servers,omitempty"`
	Error   string   `json:"error,omitempty"`

	rank int
}

type sheetIn struct {
	Target  string `json:"target" jsonschema:"the device, by its address or label as the targets tool lists it"`
	Section string `json:"section,omitempty" jsonschema:"what to read: summary (what it is, its processors, memory, disks and batteries), which it is when left out, interfaces (with what goes through each and its errors), processes, or software"`
	Search  string `json:"search,omitempty" jsonschema:"of the interfaces, the processes or the software, only those with this in their name"`
	Fresh   bool   `json:"fresh,omitempty" jsonschema:"read it again instead of answering from what was read in the last two minutes"`
	After   string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit   int    `json:"limit,omitempty" jsonschema:"lines in a page: 50 unless given, 200 at most"`
}

type sheetOut struct {
	Target     string      `json:"target"`
	Read       string      `json:"read"`
	System     *facts      `json:"system,omitempty"`
	Processors []processor `json:"processors,omitempty"`
	Load       *[3]float64 `json:"loadAverage,omitempty" jsonschema:"over 1, 5 and 15 minutes, in processes"`
	Memory     []store     `json:"memory,omitempty"`
	Disks      []store     `json:"disks,omitempty"`
	Power      *power      `json:"power,omitempty"`
	Interfaces []iface     `json:"interfaces,omitempty"`
	Processes  []running   `json:"processes,omitempty"`
	Software   []installed `json:"software,omitempty"`
	Total      int         `json:"total,omitempty" jsonschema:"how many lines there are, on every page"`
	NotWhole   string      `json:"notWhole,omitempty" jsonschema:"said when the device has more than SnmpLens reads"`
	NotGiven   []string    `json:"notGiven,omitempty" jsonschema:"what the device does not give over SNMP to these identifiers: not known, and not nothing"`
	Failed     []notRead   `json:"failed,omitempty" jsonschema:"what was not read to its end"`
	Others     []string    `json:"otherSections,omitempty" jsonschema:"the sections there are to ask for beside this one"`
	page
}

type notRead struct {
	Section string `json:"section"`
	Error   string `json:"error"`
}

type facts struct {
	Name     string `json:"name,omitempty"`
	Descr    string `json:"description,omitempty"`
	Location string `json:"location,omitempty"`
	Contact  string `json:"contact,omitempty"`
	ObjectID string `json:"objectId,omitempty"`
	Vendor   string `json:"vendor,omitempty"`
	Model    string `json:"model,omitempty"`
	Serial   string `json:"serial,omitempty"`
	Version  string `json:"version,omitempty"`
	Units    int    `json:"otherChassis,omitempty" jsonschema:"the other members of a stack"`
	UpSec    int64  `json:"upSeconds,omitempty"`
	AgentSec int64  `json:"agentUpSeconds,omitempty" jsonschema:"since its SNMP agent started, when that is not since it did"`
	Users    *int   `json:"users,omitempty"`
	Running  *int   `json:"processes,omitempty"`
}

type processor struct {
	Name string   `json:"name,omitempty"`
	Load *float64 `json:"loadPercent"`
}

type store struct {
	Name    string   `json:"name,omitempty"`
	Size    int64    `json:"sizeBytes,omitempty"`
	Used    int64    `json:"usedBytes,omitempty" jsonschema:"without the cache, which the system gives back"`
	Cache   int64    `json:"cacheBytes,omitempty"`
	Percent *float64 `json:"usedPercent,omitempty"`
}

type power struct {
	OnBattery bool `json:"onBattery"`
	Seconds   int  `json:"onBatterySeconds,omitempty"`
	Low       bool `json:"batteryLow,omitempty"`
	Replace   bool `json:"replaceBattery,omitempty"`
	Bypassed  bool `json:"bypassed,omitempty" jsonschema:"what is behind it is fed past it"`
	Off       bool `json:"off,omitempty"`
	Charge    *int `json:"chargePercent,omitempty"`
	Minutes   *int `json:"minutesLeft,omitempty"`
	Alarms    int  `json:"alarms,omitempty"`
}

type iface struct {
	Index     int      `json:"ifIndex"`
	Name      string   `json:"name"`
	Alias     string   `json:"alias,omitempty"`
	Enabled   bool     `json:"enabled"`
	Up        bool     `json:"up"`
	Speed     float64  `json:"speedBps,omitempty"`
	MAC       string   `json:"mac,omitempty"`
	MTU       int      `json:"mtu,omitempty"`
	Addresses []string `json:"addresses,omitempty"`
	In        *through `json:"in,omitempty" jsonschema:"what came in over five seconds"`
	Out       *through `json:"out,omitempty"`
}

type through struct {
	Bps     *float64 `json:"bps,omitempty"`
	Use     *float64 `json:"percentOfSpeed,omitempty"`
	Errors  *float64 `json:"percentInError,omitempty"`
	Dropped *float64 `json:"droppedPerSecond,omitempty"`
}

type running struct {
	PID     int      `json:"pid"`
	Name    string   `json:"name"`
	Path    string   `json:"path,omitempty"`
	Active  bool     `json:"running" jsonschema:"it has a processor now, and does not wait for something"`
	CPUSec  *float64 `json:"cpuSeconds,omitempty" jsonschema:"since it started"`
	MemoryB *int64   `json:"memoryBytes,omitempty"`
}

type installed struct {
	Name string `json:"name"`
	At   string `json:"installed,omitempty"`
}

func addDevices(s *mcp.Server, rs source) {
	add(s, rs, tool[diagnoseIn, diagnoseOut]{
		name: "snmp_diagnose", title: "Why a device does not answer", device: true,
		description: "Why a granted device does not answer over SNMP, or answers badly: the way there, its SNMPv3 engine, each version with the identifiers it has, what those show, how fast and how large its answers are. Each cause is told apart (nothing listens, a wrong user, a wrong key, a clock, an access list, answers too large) with what to do. Use it when another tool gets no answer from a device. It takes up to a minute or two: ask again when told to.",
		asked:       func(in diagnoseIn) (string, string) { return in.Target, "" },
		run:         tools.diagnose,
	})
	add(s, rs, tool[clocksIn, clocksOut]{
		name: "clocks", title: "What time the devices have", device: true,
		description: "What time each granted device says it is, how far that is from this computer's clock, and how it is kept: the time server it follows, its stratum. The wrong ones first. And how the time servers stand that SnmpLens watches. A clock that is off makes logs lie and certificates and SNMPv3 fail.",
		asked: func(in clocksIn) (string, string) {
			n := narrowed{Site: in.Site, Group: in.Group, Kind: in.Kind}
			return strings.Join(in.Targets, ", "), n.words()
		},
		run: tools.clocks,
	})
	add(s, rs, tool[sheetIn, sheetOut]{
		name: "device_sheet", title: "A device's sheet", device: true,
		description: "One granted device in one call: what it is (model, serial number, version, how long it has been up), its processors, memory, disks and batteries; or a section of it, its interfaces with what goes through each, its processes, its software. Whatever its make, without knowing which tables to read. What the device does not give is named.",
		asked:       func(in sheetIn) (string, string) { return in.Target, asked(in.Section, in.Search) },
		run:         tools.sheet,
	})
}

func (t tools) diagnose(ctx context.Context, in diagnoseIn) (diagnoseOut, error) {
	r, at, err := t.r.Diagnose(ctx, in.Target, in.Fresh)
	if err != nil {
		return diagnoseOut{Target: in.Target, Findings: []found{}}, err
	}
	out := t.diagnosed(&r.Report)
	out.Read, out.Stopped = stamp(at), r.Stopped
	return out, nil
}

func (t tools) diagnosed(r *snmpdiag.Report) diagnoseOut {
	out := diagnoseOut{
		Target: r.Target, Answers: r.Spoken() != nil, Findings: foundIn(r.Findings, t.words().SNMP), Address: r.Address, Port: r.Port, From: r.From,
		Asked: askedAs{Whose: r.As.Whose, Profile: r.As.Name, Version: r.As.Version, Level: r.As.Level, Auth: r.As.Auth, Priv: r.As.Priv},
	}
	if e := r.Echo; e != nil {
		out.Echo = &echo{Sent: e.Sent, Back: e.Back, AvgMs: thousandth(e.AvgMs), Error: cut(e.Err, readingLength)}
	}
	if e := r.Engine; e != nil {
		out.Engine = &itsEngine{State: e.State, ID: e.ID, Vendor: e.Vendor, Boots: e.Boots, UpSec: e.UpSec, MaxTaken: e.Takes}
	}
	for _, list := range [][]snmpdiag.Try{r.Versions, r.Lower} {
		for _, v := range list {
			out.Versions = append(out.Versions, askedIn{Version: v.Version, Level: v.Level, State: v.State, Why: cut(oneLine(cmp.Or(v.Why, v.Err)), readingLength), TookMs: thousandth(v.TookMs)})
		}
	}
	if d := r.Device; d != nil {
		out.Device = &itself{Name: cut(d.Name, nameLength), Descr: cut(d.Text, valueMax), OID: d.OID, Vendor: d.Vendor, UpSec: d.UpSec}
	}
	for _, o := range r.Opens {
		out.Sees = append(out.Sees, sees{o.Name, o.State})
	}
	if p := r.Speed; p != nil {
		out.Speed = &speed{Sent: p.Sent, Lost: p.Lost, LeastMs: thousandth(p.LeastMs), MedianMs: thousandth(p.HalfMs), MostMs: thousandth(p.MostMs)}
	}
	if s := r.Size; s != nil && s.Held > 0 {
		out.Largest = &largest{Octets: s.Held, LostAt: s.Broke, PerWalk: s.Values}
	}
	return out
}

func (t tools) clocks(ctx context.Context, in clocksIn) (clocksOut, error) {
	out := clocksOut{Clocks: []timekept{}}
	devices, err := t.surveyDevices(ctx, surveyIn{Targets: in.Targets, Site: in.Site, Group: in.Group})
	if err != nil {
		return out, err
	}
	if in.Kind != "" {
		m, err := t.r.Map(ctx, nil, nil, false)
		if err != nil {
			return out, err
		}
		words := mapWords{m, nodeNames(m)}
		keep, err := words.scope(narrowed{Kind: in.Kind})
		if err != nil {
			return out, err
		}
		of := map[string]bool{}
		for id, d := range m.Asked {
			of[d.Address] = keep.node(id)
		}
		devices = slices.DeleteFunc(devices, func(d app.AgentDevice) bool { return !of[d.Address] })
	}
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	addresses := make([]string, len(devices))
	for i, d := range devices {
		addresses[i] = d.Address
	}
	read, at, err := t.r.Clocks(ctx, addresses, in.Fresh && from == 0)
	if err != nil {
		return out, err
	}
	most := time.Duration(cmp.Or(max(in.OffBy, 0), clockOffBy) * float64(time.Second))
	out.Read, out.Devices = stamp(at), len(devices)
	if from == 0 {
		out.Watch = t.watchOf(ctx)
	}
	var all []timekept
	var said []*clocks.Clock
	for _, d := range devices {
		c := read[d.Address]
		k := keptBy(c, most)
		k.Target, k.Label = d.Address, d.Label
		said = append(said, c.Clock)
		switch {
		case k.Off:
			out.Off++
		case k.Time == "":
			out.Silent++
		}
		switch k.Synced {
		case "no":
			out.Adrift++
		case notSaid:
			if k.Time != "" {
				out.Untold++
			}
		}
		if !in.Wrong || k.rank < 3 {
			all = append(all, k)
		}
	}
	if by, of, yes := clocks.ItIsYou(said, most); yes {
		way := "ahead of"
		if by < 0 {
			by, way = -by, "behind"
		}
		out.Computer = fmt.Sprintf("%d devices that follow a time server agree with each other, and are %s %s this computer: its clock is the one that is wrong", of, by.Round(100*time.Millisecond), way)
	}
	slices.SortStableFunc(all, func(a, b timekept) int { return cmp.Compare(a.rank, b.rank) })
	more := false
	from = min(from, len(all))
	for size, i := 0, from; i < len(all); i++ {
		if size += sizeOf(all[i]); i > from && (size > pageBytes || i-from >= clocksPage) {
			more = true
			break
		}
		out.Clocks = append(out.Clocks, all[i])
	}
	out.page = pageOf(more, nil, func() string { return strconv.Itoa(from + len(out.Clocks)) })
	return out, nil
}

const notSaid = "not said"

// keptBy is what a device says of its clock, ranked by how wrong it is.
func keptBy(c app.AgentClock, most time.Duration) timekept {
	k := timekept{Synced: notSaid, Error: cut(oneLine(c.Err), readingLength), rank: 4}
	if c.Clock == nil {
		k.rank = 2
		return k
	}
	switch c.Clock.State {
	case layers.ClockAdrift:
		k.Synced = "no"
	case layers.ClockUntold:
	default:
		k.Synced = "yes"
	}
	k.Stratum = c.Clock.Stratum
	if s := c.Clock.Follows(); s != nil {
		k.Follows = serverOf(s)
	}
	for _, s := range c.Clock.Servers[:min(len(c.Clock.Servers), sheetServers)] {
		k.Servers = append(k.Servers, serverOf(&s))
	}
	d := c.Clock.Date
	switch {
	case d == nil:
	case !d.Zone:
		k.Time, k.NoZone = d.At.Format("2006-01-02T15:04:05"), true
	default:
		ahead := d.Apart.Milliseconds()
		k.Time, k.AheadMs, k.DoubtMs, k.Off = d.At.Format(time.RFC3339), &ahead, d.Within.Milliseconds(), d.Off(most)
	}
	switch {
	case k.Off:
		k.rank = 0
	case k.Synced == "no":
		k.rank = 1
	case d == nil:
		k.rank = 2
	case k.Synced == notSaid:
		k.rank = 3
	}
	return k
}

func serverOf(s *layers.Ask) string {
	name := cut(oneLine(s.Name), nameLength)
	switch {
	case !s.Server.IsValid():
		return name
	case name == "" || name == s.Server.String():
		return s.Server.String()
	}
	return name + " (" + s.Server.String() + ")"
}

// The sections as they are asked for.
const (
	sheetSummary    = "summary"
	sheetInterfaces = "interfaces"
	sheetProcesses  = "processes"
	sheetSoftware   = "software"
)

var sheetSections = []string{sheetSummary, sheetInterfaces, sheetProcesses, sheetSoftware}

var sheetOf = map[string][]devicesheet.Section{
	sheetSummary:    {devicesheet.System, devicesheet.Hardware, devicesheet.Power},
	sheetInterfaces: {devicesheet.Interfaces},
	sheetProcesses:  {devicesheet.Processes},
	sheetSoftware:   {devicesheet.Software},
}

var sectionNames = map[devicesheet.Section]string{
	devicesheet.System: "system", devicesheet.Hardware: "hardware", devicesheet.Power: "power",
	devicesheet.Interfaces: sheetInterfaces, devicesheet.Processes: sheetProcesses, devicesheet.Software: sheetSoftware,
}

func (t tools) sheet(ctx context.Context, in sheetIn) (sheetOut, error) {
	out := sheetOut{Target: in.Target}
	section, err := oneOf("section", in.Section, sheetSections)
	if err != nil {
		return out, err
	}
	section = cmp.Or(section, sheetSummary)
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	s, at, err := t.r.DeviceSheet(ctx, in.Target, sheetOf[section], in.Fresh && from == 0)
	if err != nil {
		return out, err
	}
	out.Read = stamp(at)
	for _, part := range sheetOf[section] {
		if why := s.Failed[part]; why != "" {
			out.Failed = append(out.Failed, notRead{sectionNames[part], cut(oneLine(why), readingLength)})
		} else if part == devicesheet.Power {
			if s.Power == nil {
				continue // most devices are no UPS
			}
		} else if !s.Has(part) {
			out.NotGiven = append(out.NotGiven, sectionNames[part])
		}
		if s.More[part] {
			out.NotWhole = "the device has more " + sectionNames[part] + " than SnmpLens reads: these are the first"
		}
	}
	for _, other := range sheetSections {
		listed := true
		if f := s.System; f != nil {
			listed = other != sheetProcesses && other != sheetSoftware || other == sheetProcesses && f.ListsProcesses || other == sheetSoftware && f.ListsSoftware
		}
		if other != section && listed {
			out.Others = append(out.Others, other)
		}
	}
	limit := clamp(in.Limit, sheetDefault, sheetMax)
	switch section {
	case sheetSummary:
		out.summary(s)
	case sheetInterfaces:
		out.Interfaces = pageFrom(&out, ports(s, in.Search), from, limit)
	case sheetProcesses:
		out.Processes = pageFrom(&out, processes(s, in.Search), from, limit)
	case sheetSoftware:
		out.Software = pageFrom(&out, software(s, in.Search), from, limit)
	}
	return out, nil
}

// pageFrom is the page of a list that begins at from.
func pageFrom[T any](out *sheetOut, all []T, from, limit int) []T {
	from = min(from, len(all))
	rest, size, n := all[from:], 0, 0
	for n < len(rest) && n < limit {
		if size += sizeOf(rest[n]); size > pageBytes && n > 0 {
			break
		}
		n++
	}
	out.Total = len(all)
	out.page = pageOf(n < len(rest), nil, func() string { return strconv.Itoa(from + n) })
	return rest[:n]
}

func (out *sheetOut) summary(s app.AgentSheet) {
	if f := s.System; f != nil {
		out.System = &facts{
			Name: cut(f.Name, nameLength), Descr: cut(f.Description, valueMax), Location: cut(f.Location, nameLength), Contact: cut(f.Contact, nameLength),
			ObjectID: f.ObjectID, Vendor: f.Vendor, Model: cut(f.Model, nameLength), Serial: cut(f.Serial, nameLength), Version: cut(f.Version, nameLength),
			Units: len(f.Units), UpSec: int64(f.Up.Seconds()), Users: f.Users, Running: f.Running,
		}
		if f.Agent != f.Up {
			out.System.AgentSec = int64(f.Agent.Seconds())
		}
	}
	if h := s.Hardware; h != nil {
		for _, p := range h.Processors {
			out.Processors = append(out.Processors, processor{cut(p.Name, nameLength), rounded(p.Load)})
		}
		out.Load, out.Memory, out.Disks = h.Average, stores(h.Memory), stores(h.Disks)
	}
	if p := s.Power; p != nil {
		out.Power = &power{OnBattery: p.OnBattery, Seconds: p.Seconds, Low: p.Low, Replace: p.Replace, Bypassed: p.Bypassed, Off: p.Off, Charge: p.Charge, Minutes: p.Minutes, Alarms: p.Alarms}
	}
}

func stores(all []devicesheet.Store) []store {
	var out []store
	for _, s := range all {
		line := store{Name: cut(s.Name, nameLength), Size: int64(s.Size), Used: int64(s.Used - s.Cache), Cache: int64(s.Cache)}
		if use, ok := s.Use(); ok {
			line.Percent = rounded(use)
		}
		out = append(out, line)
	}
	return out
}

func ports(s app.AgentSheet, search string) []iface {
	if s.Interfaces == nil || s.Interfaces.Reading == nil {
		return nil
	}
	var out []iface
	for _, p := range s.Interfaces.Reading.Ports {
		if search != "" && !holds(search, p.Name, p.Alias) {
			continue
		}
		also := s.Interfaces.Also[p.Index]
		line := iface{Index: p.Index, Name: cut(p.Name, nameLength), Alias: cut(p.Alias, nameLength), Enabled: p.Enabled, Up: p.Up, Speed: p.Speed, MAC: also.MAC, MTU: also.MTU, Addresses: also.Addresses}
		if r, ok := s.Rates[p.Index]; ok {
			line.In = throughOf(r.In.Bits, r.In.Use, r.In.Errors, r.In.Dropped)
			line.Out = throughOf(r.Out.Bits, r.Out.Use, r.Out.Errors, r.Out.Dropped)
		}
		out = append(out, line)
	}
	return out
}

func throughOf(bits, use, wrong, dropped *float64) *through {
	if bits == nil && wrong == nil && dropped == nil {
		return nil
	}
	short := func(f *float64) *float64 {
		if f == nil {
			return nil
		}
		return rounded(*f)
	}
	return &through{short(bits), short(use), short(wrong), short(dropped)}
}

func processes(s app.AgentSheet, search string) []running {
	var out []running
	for _, p := range s.Processes {
		if search != "" && !holds(search, p.Name, p.Path) {
			continue
		}
		// The arguments are left out: a password is often one of them.
		line := running{PID: p.PID, Name: cut(p.Name, nameLength), Path: cut(p.Path, nameLength), Active: p.Running}
		if p.CPU != nil {
			line.CPUSec = rounded(p.CPU.Seconds())
		}
		if p.Memory != nil {
			m := int64(*p.Memory)
			line.MemoryB = &m
		}
		out = append(out, line)
	}
	return out
}

func software(s app.AgentSheet, search string) []installed {
	var out []installed
	for _, p := range s.Software {
		if search != "" && !holds(search, p.Name) {
			continue
		}
		line := installed{Name: cut(p.Name, nameLength)}
		if !p.Installed.IsZero() {
			line.At = p.Installed.Format(time.DateOnly)
		}
		out = append(out, line)
	}
	return out
}

// pageStart is where a page whose lines are numbered begins, 0 for the first.
func pageStart(after string) (int, error) {
	after = strings.TrimSpace(after)
	if after == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(after)
	if err != nil || n < 1 {
		return 0, errNoPage
	}
	return n, nil
}

var errNoPage = errors.New("after is the next of a page this tool gave")
