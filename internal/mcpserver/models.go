package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/scanplan"
)

// The models: what is watched of a kind of device, which a preset is the file of. And what is
// done again and again to find devices, and the plans of what is not there yet.

const (
	modelsDefault = 50
	modelsMax     = 200
	foundDefault  = 50
	foundMax      = 200
	runsShown     = 5
	plansDevices  = 100
	plansMax      = 500
)

type modelsIn struct {
	Model  string `json:"model,omitempty" jsonschema:"read this one whole, by its file or its name: what preset_check and preset_propose take"`
	Target string `json:"target,omitempty" jsonschema:"ask this device what it is, and say which models are for it"`
	Search string `json:"search,omitempty" jsonschema:"only those with this in their name, vendor or description"`
	After  string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
}

type modelsOut struct {
	// Device is what the one asked about says it is.
	Device *modelled      `json:"device,omitempty"`
	Models []model        `json:"models" jsonschema:"for a device, those that are for it, the best first"`
	Preset *preset.Preset `json:"preset,omitempty" jsonschema:"the one asked for"`
	Cost   *cost          `json:"cost,omitempty"`
	Total  int            `json:"total"`
	Note   string         `json:"note,omitempty"`
	page
}

type modelled struct {
	Target string `json:"target"`
	Name   string `json:"name,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Descr  string `json:"description,omitempty"`
}

type model struct {
	File        string   `json:"file"`
	Name        string   `json:"name"`
	Vendor      string   `json:"vendor,omitempty"`
	Description string   `json:"description,omitempty"`
	Objects     int      `json:"objects,omitempty" jsonschema:"read at each poll"`
	Seconds     int      `json:"everySeconds,omitempty"`
	Beside      bool     `json:"beside,omitempty" jsonschema:"it goes beside a device's own model"`
	Followed    []string `json:"followedBy,omitempty" jsonschema:"the granted devices watched with it"`
	Next        string   `json:"givenNext,omitempty" jsonschema:"the devices added next it is given to"`
	Problems    int      `json:"problems,omitempty" jsonschema:"what makes it unusable"`
}

type discoveriesIn struct {
	Found  string `json:"found,omitempty" jsonschema:"which of the devices found: waiting (for the person to add or ignore them), which it is when left out, ignored, or all"`
	Search string `json:"search,omitempty" jsonschema:"only the devices found with this in their address, name, vendor or description"`
	After  string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit  int    `json:"limit,omitempty" jsonschema:"devices found in a page: 50 unless given, 200 at most"`
}

type discoveriesOut struct {
	Scans []repeated  `json:"scans,omitempty" jsonschema:"on the first page"`
	Found []newDevice `json:"found" jsonschema:"devices that answered and are no targets, the last found first"`
	Total int         `json:"total" jsonschema:"how many of those there are, on every page"`
	Note  string      `json:"note,omitempty"`
	page
}

type repeated struct {
	Name        string   `json:"name"`
	Range       string   `json:"range"`
	On          bool     `json:"on"`
	When        string   `json:"when" jsonschema:"by the clock of the computer that does it"`
	Identifiers []string `json:"identifiers" jsonschema:"the names of those it asks with"`
	Group       string   `json:"group,omitempty" jsonschema:"the group a device found goes to"`
	Adds        bool     `json:"addsByItself,omitempty"`
	Next        string   `json:"next,omitempty"`
	Now         string   `json:"now,omitempty" jsonschema:"how far the one under way has got"`
	Invalid     string   `json:"cannotBeDone,omitempty"`
	Runs        []ran    `json:"lastRuns,omitempty"`
}

type ran struct {
	At       string `json:"at"`
	How      string `json:"how"`
	Answered int    `json:"answered,omitempty"`
	New      int    `json:"new,omitempty"`
	Added    int    `json:"added,omitempty"`
	Refused  int    `json:"refusedIdentifiers,omitempty"`
	Times    int    `json:"times,omitempty" jsonschema:"how many of its times were skipped or missed"`
}

type newDevice struct {
	Address string `json:"address"`
	Scan    string `json:"scan"`
	Name    string `json:"name,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Descr   string `json:"description,omitempty"`
	First   string `json:"first"`
	Last    string `json:"last"`
	Same    string `json:"seemsToBe,omitempty" jsonschema:"the address of a device that is known already, and that this seems to be"`
	Ignored bool   `json:"ignored,omitempty"`
}

type plansIn struct {
	Plan    string `json:"plan,omitempty" jsonschema:"read this one, by its name or ID: its devices and its cables"`
	Compare bool   `json:"compare,omitempty" jsonschema:"read the granted devices, and say of this plan what is in place and what is not as it was drawn: only what differs is listed"`
	Fresh   bool   `json:"fresh,omitempty" jsonschema:"with compare, read them again instead of answering from what was read in the last minutes"`
	After   string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit   int    `json:"limit,omitempty" jsonschema:"devices in a page: 100 unless given, 500 at most"`
}

type plansOut struct {
	Plans   []plan          `json:"plans"`
	Devices []plannedDevice `json:"devices,omitempty"`
	Cables  []plannedCable  `json:"cables,omitempty" jsonschema:"those that leave the devices of this page"`
	Built   *built          `json:"comparison,omitempty"`
	page
}

type plan struct {
	ID      string         `json:"id"`
	Name    string         `json:"name,omitempty"`
	Devices int            `json:"devices"`
	Cables  int            `json:"cables"`
	Kinds   map[string]int `json:"kinds,omitempty"`
	ToBuy   int            `json:"notThereYet" jsonschema:"how many of the devices are to be put in place"`
}

type plannedDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Kind    string `json:"kind,omitempty"`
	There   bool   `json:"there,omitempty" jsonschema:"it is in place already"`
	Target  string `json:"target,omitempty" jsonschema:"the granted device it is"`
	Address string `json:"address,omitempty"`
	Subnet  string `json:"subnet,omitempty"`
	VLAN    string `json:"vlan,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Model   string `json:"model,omitempty"`
	Asset   string `json:"asset,omitempty"`
	Group   string `json:"group,omitempty"`
	Site    string `json:"site,omitempty"`
	place
	foundDevice
}

type plannedCable struct {
	A     string `json:"a" jsonschema:"a device's id"`
	APort string `json:"aPort,omitempty"`
	B     string `json:"b"`
	BPort string `json:"bPort,omitempty"`
	Media string `json:"medium,omitempty"`
	Type  string `json:"cableType,omitempty"`
	Label string `json:"cableId,omitempty"`
	There bool   `json:"there,omitempty"`
	foundCable
}

func addModels(s *mcp.Server, rs source) {
	add(s, rs, tool[modelsIn, modelsOut]{
		name: "models", title: "Read the models", device: true,
		description: "The models of SnmpLens's library: what is watched of a kind of device, its limits and its dashboard, each a preset. The list and which devices follow each; those that are for a device, which is asked what it is; or one whole, to explain it or to propose a better one.",
		asked: func(in modelsIn) (string, string) {
			return in.Target, asked(in.Model, in.Search)
		},
		run: tools.models,
	})
	add(s, rs, tool[discoveriesIn, discoveriesOut]{
		name: "discoveries", title: "Read the repeated discoveries",
		description: "The scans of the network SnmpLens does again and again by itself, how the last ones went, and the devices they found that are not targets yet. Scans nothing. Given for the ranges the person lets the network tests reach.",
		asked:       func(in discoveriesIn) (string, string) { return "", asked(in.Found, in.Search) },
		run:         tools.discoveries,
	})
	add(s, rs, tool[plansIn, plansOut]{
		name: "plans", title: "Read the planned networks", device: true, // to compare one
		description: "The networks the person drew that are not there yet: which there are, or the devices and the cables of one. With compare, what is in place of one and what is not as it was drawn: devices missing or not what was planned, cables in other ports, never plugged in or that nobody drew. What exists is in topology.",
		asked:       func(in plansIn) (string, string) { return "", in.Plan },
		run:         tools.plans,
	})
}

func (t tools) models(ctx context.Context, in modelsIn) (modelsOut, error) {
	out := modelsOut{Models: []model{}}
	list, err := t.r.PresetModels()
	if err != nil {
		return out, err
	}
	followed, noted := t.followers(ctx)
	out.Note = noted
	lineOf := func(m app.AgentModel) model {
		line := model{
			File: m.File, Name: cut(m.Name, 200), Vendor: cut(m.Vendor, 100), Description: cut(m.Description, 300),
			Objects: m.OIDs, Seconds: m.IntervalSec, Beside: m.Match.Addition, Followed: followed[m.File], Problems: m.Problems,
		}
		if m.Next {
			line.Next = "those it recognises"
			if m.NextGroup != "" {
				line.Next = "those of the group " + strconv.Quote(cut(m.NextGroup, nameLength))
			}
		}
		if n := len(line.Followed); n > 20 {
			line.Followed = append(slices.Clone(line.Followed[:20]), "and "+strconv.Itoa(n-20)+" others")
		}
		return line
	}
	if in.Model != "" {
		got, err := t.r.PresetModel(in.Model)
		if err != nil {
			return out, err
		}
		i := slices.IndexFunc(list, func(m app.AgentModel) bool { return m.File == got.File })
		if i >= 0 {
			out.Models = append(out.Models, lineOf(list[i]))
		}
		out.Preset, out.Total = &got.Preset, 1
		c := got.Cost
		out.Cost = &cost{Objects: c.OIDs, Requests: c.RequestsPerDay, AtMost: c.Discovered > 0, Watched: c.Watched}
		return out, nil
	}
	if in.Target != "" {
		is, err := t.r.Fitting(ctx, in.Target)
		if err != nil {
			return out, err
		}
		out.Device = &modelled{Target: is.Target, Name: cut(is.Name, nameLength), Vendor: is.Vendor, Kind: is.Kind, Descr: cut(is.Describe, valueMax)}
		fits := map[string]int{}
		for i, m := range is.Models {
			fits[m.File] = i + 1
		}
		list = slices.DeleteFunc(list, func(m app.AgentModel) bool { return fits[m.File] == 0 })
		slices.SortStableFunc(list, func(a, b app.AgentModel) int { return cmp.Compare(fits[a.File], fits[b.File]) })
		if len(list) == 0 || list[0].Match.Addition {
			out.Note = strings.TrimSpace(out.Note + " No model of the library is for this device in particular: whether it answers can be watched, and preset_format says how a model for it is written.")
		}
	}
	if search := strings.ToLower(strings.TrimSpace(in.Search)); search != "" {
		list = slices.DeleteFunc(list, func(m app.AgentModel) bool {
			return !strings.Contains(strings.ToLower(m.Name+" "+m.Vendor+" "+m.Description+" "+m.File), search)
		})
	}
	out.Total = len(list)
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	from = min(from, len(list))
	size, more := sizeOf(out), false
	for i, m := range list[from:] {
		line := lineOf(m)
		if size += sizeOf(line); i > 0 && (i == modelsDefault || size > pageBytes) {
			more = true
			break
		}
		out.Models = append(out.Models, line)
	}
	out.page = pageOf(more, nil, func() string { return strconv.Itoa(from + len(out.Models)) })
	return out, nil
}

// followers are the devices each model is followed by, as the sessions say, and why that is
// not known when it is not.
func (t tools) followers(ctx context.Context) (map[string][]string, string) {
	out := map[string][]string{}
	all, err := t.r.Sessions(ctx, "")
	if err != nil {
		return out, "Which devices follow each is not known: " + err.Error() + "."
	}
	for _, s := range all {
		for _, target := range s.Targets {
			if s.Model != "" && !slices.Contains(out[s.Model], target) {
				out[s.Model] = append(out[s.Model], target)
			}
		}
	}
	return out, ""
}

func (t tools) discoveries(ctx context.Context, in discoveriesIn) (discoveriesOut, error) {
	out := discoveriesOut{Found: []newDevice{}}
	which, err := oneOf("choice", in.Found, []string{"waiting", "ignored", "all"})
	if err != nil {
		return out, err
	}
	got, hidden, err := t.r.Discoveries(ctx)
	if err != nil {
		return out, err
	}
	groups, profiles, err := t.r.GroupsAndProfiles()
	if err != nil {
		return out, err
	}
	if hidden > 0 {
		out.Note = strconv.Itoa(hidden) + " other scans are of ranges the network tests may not reach: the person lists a range in SnmpLens, Settings > Agent."
	}
	names := map[string]string{}
	for _, p := range got.Plans {
		names[p.ID] = cut(p.Name, nameLength)
		if in.After != "" {
			continue
		}
		line := repeated{Name: names[p.ID], Range: p.CIDR, On: p.On, When: whenSaid(p.When), Group: cut(groups[p.Group], nameLength), Adds: p.Add, Next: stamp(p.Next), Invalid: p.Invalid, Identifiers: []string{}}
		for _, id := range p.Profiles {
			line.Identifiers = append(line.Identifiers, firstOf(profiles[id], "some that were deleted"))
		}
		if g := got.Going; g != nil && g.Plan == p.ID {
			line.Now = strconv.Itoa(g.Done) + " of " + strconv.Itoa(g.Total) + " addresses"
		}
		for _, r := range p.Runs[:min(len(p.Runs), runsShown)] {
			line.Runs = append(line.Runs, ran{At: stamp(r.At), How: r.How, Answered: r.Answered, New: r.New, Added: r.Added, Refused: r.Refused, Times: r.Times})
		}
		out.Scans = append(out.Scans, line)
	}
	search := strings.ToLower(strings.TrimSpace(in.Search))
	list := slices.DeleteFunc(got.Found, func(f scanplan.Found) bool {
		return which != "all" && f.Ignored != (which == "ignored") ||
			!strings.Contains(strings.ToLower(f.Address+" "+f.Name+" "+f.Vendor+" "+f.Description), search)
	})
	slices.SortStableFunc(list, func(a, b scanplan.Found) int { return b.First.Compare(a.First) })
	out.Total = len(list)
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	from = min(from, len(list))
	limit, size, more := clamp(in.Limit, foundDefault, foundMax), sizeOf(out), false
	for i, f := range list[from:] {
		line := newDevice{Address: f.Address, Scan: names[f.Plan], Name: cut(f.Name, nameLength), Vendor: f.Vendor, Descr: cut(f.Description, 200),
			First: stamp(f.First), Last: stamp(f.Last), Same: f.Same, Ignored: f.Ignored}
		if size += sizeOf(line); i > 0 && (i == limit || size > pageBytes) {
			more = true
			break
		}
		out.Found = append(out.Found, line)
	}
	out.page = pageOf(more, nil, func() string { return strconv.Itoa(from + len(out.Found)) })
	return out, nil
}

// whenSaid is when a scan is done.
func whenSaid(w scanplan.When) string {
	if w.Every > 0 {
		if w.Every == 1 {
			return "every hour"
		}
		return "every " + strconv.Itoa(w.Every) + " hours"
	}
	at := time.Date(2026, 1, 1, w.At/60, w.At%60, 0, 0, time.UTC).Format("15:04")
	if w.Day == 0 {
		return "every day at " + at
	}
	return "every " + time.Weekday(w.Day%7).String() + " at " + at
}

func (t tools) plans(ctx context.Context, in plansIn) (plansOut, error) {
	out := plansOut{Plans: []plan{}}
	all, err := t.r.Plans()
	if err != nil {
		return out, err
	}
	lineOf := func(p app.AgentPlan) plan {
		line := plan{ID: p.ID, Name: p.Name, Devices: len(p.Devices), Cables: len(p.Cables), Kinds: map[string]int{}}
		for i := range p.Devices {
			d := &p.Devices[i]
			line.Kinds[cmp.Or(d.Kind, "unknown")]++
			if !d.There && !d.Refers() {
				line.ToBuy++
			}
		}
		return line
	}
	name := strings.TrimSpace(in.Plan)
	if name == "" {
		for _, p := range all {
			out.Plans = append(out.Plans, lineOf(p))
		}
		return out, nil
	}
	p, err := planNamed(all, name)
	if err != nil {
		return out, err
	}
	out.Plans, out.Devices, out.Cables = append(out.Plans, lineOf(p)), []plannedDevice{}, []plannedCable{}
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	from = min(from, len(p.Devices))
	var beside *besidePlan
	if in.Compare {
		if beside, err = t.besideOf(ctx, p, in.Fresh); err != nil {
			return out, err
		}
		out.Built = beside.count(from == 0)
	}
	leaves := map[string][]plannedCable{}
	for i, c := range p.Cables {
		line := plannedCable{A: c.A, APort: c.APort, B: c.B, BPort: c.BPort, Media: c.Media, Type: c.CableType, Label: c.CableID, There: c.There}
		if beside != nil {
			if line.foundCable = beside.cable(i); line.State == "" {
				continue // as it was drawn
			}
		}
		leaves[c.A] = append(leaves[c.A], line)
	}
	limit, size, next := clamp(in.Limit, plansDevices, plansMax), sizeOf(out), len(p.Devices)
	for i := from; i < len(p.Devices); i++ {
		d := &p.Devices[i]
		line := plannedDevice{
			ID: d.ID, Name: d.Name, Kind: d.Kind, There: d.There || d.Refers(), Target: d.Target, Address: d.Address, Subnet: d.Subnet, VLAN: d.VLAN,
			Vendor: d.Vendor, Model: d.Model, Asset: d.Asset, Group: d.Group, Site: d.Place.Site, place: placeOf("", d.Place.OnMap()),
		}
		if dev, ok := p.Granted[d.ID]; ok {
			line.Name, line.Address = cmp.Or(dev.Label, d.Name), dev.Address
			if host, _ := netaddr.SplitTarget(dev.Address, 0); host != "" && d.Address != "" {
				line.Address = d.Address
			}
		}
		if beside != nil {
			if line.foundDevice = beside.device(i); line.Found == "" && len(leaves[d.ID]) == 0 {
				continue
			}
		}
		if size += sizeOf(line) + sizeOf(leaves[d.ID]); len(out.Devices) > 0 && (len(out.Devices) == limit || size > pageBytes) {
			next = i
			break
		}
		out.Devices = append(out.Devices, line)
		out.Cables = append(out.Cables, leaves[d.ID]...)
	}
	out.page = pageOf(next < len(p.Devices), nil, func() string { return strconv.Itoa(next) })
	return out, nil
}

func planNamed(all []app.AgentPlan, name string) (app.AgentPlan, error) {
	var named []app.AgentPlan
	for _, p := range all {
		if p.ID == name {
			return p, nil
		}
		if p.Name != "" && strings.EqualFold(p.Name, name) {
			named = append(named, p)
		}
	}
	switch len(named) {
	case 0:
		return app.AgentPlan{}, errors.New("no plan goes by this name: call the plans tool without plan for those there are")
	case 1:
		return named[0], nil
	}
	return app.AgentPlan{}, errors.New("several plans are named so: name one by its id")
}
