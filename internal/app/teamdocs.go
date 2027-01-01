package app

import (
	"maps"
	"slices"
	"strings"

	"SnmpLens/internal/team"
)

// Four of the interface's documents are a team's (design/server.md): the settings,
// the network maps, the plans and the cables. Not all of them: a theme, a language, how one looks at a
// map are a person's, wherever they work, and which targets their operations go
// to, the map they have on screen are theirs of one server. A window works on the
// document whole, as it does alone, and it is divided here, where it is kept.

const (
	settingsKey    = "settings"
	mapsKey        = "snmplens_native_maps"
	plansKey       = "snmplens_native_plans"
	cablesKey      = "snmplens_native_cables"
	mapSeenKey     = "snmplens_native_map_seen"
	monitorViewKey = "snmpMonitorView"
)

// parts are what a document is divided into, each with the fields that are its.
type parts struct {
	// team is the server's, own the person's wherever they work, and of theirs
	// on this server.
	team, own, of map[string]any
}

// teamDocument is how one document is divided, and put together again.
type teamDocument struct {
	shape team.Shape
	split func(whole map[string]any) parts
	join  func(p parts) (whole map[string]any)
}

// TeamShares are the documents a server keeps for its team, said to each window that comes,
// and what it knows in them that an earlier one does not.
func TeamShares() []string {
	return append(slices.Sorted(maps.Keys(teamDocuments)), sharesSince, sharesVersions, sharesOutage, team.TakesOctets)
}

// sharesOutage is a server that says what stops with some devices, and reads the layers that
// join two sites itself (outage.go).
const sharesOutage = "outage"

// sharesSince is a server that knows TargetSinceField.
const sharesSince = settingsKey + "/" + TargetSinceField

var teamDocuments = map[string]teamDocument{
	settingsKey: {
		shape: team.Shape{Lines: map[string]func(string) string{"targets": lineAddress}},
		split: splitSettings, join: joinSettings,
	},
	mapsKey: {
		// The x of a place without its y is nobody's place.
		shape: team.Shape{Records: [][]string{{"maps", "*", "others", "*", "spots", "*"}, {"speeds", "*"}, {"maps", "*", "part"}}},
		split: splitMaps, join: joinMaps,
	},
	plansKey: {
		// A field each, by its ID.
		shape: team.Shape{Records: [][]string{{"*", "spots", "*"}}},
		split: splitPlans, join: joinPlans,
	},
	// A field each, by the port it is known by, and nothing in it is a person's own.
	cablesKey: {
		split: func(whole map[string]any) parts {
			return parts{team: whole, own: map[string]any{}, of: map[string]any{}}
		},
		join: func(p parts) map[string]any { return p.team },
	},
}

func lineAddress(line string) string {
	if list := parseTargets(line); len(list) == 1 {
		return list[0].Address
	}
	return ""
}

// ownSettings are the fields of the settings that are a person's, wherever they
// work.
var ownSettings = [][]string{
	{"theme"}, {"look"}, {"locale"}, {"autoGetEnabled"}, {"autoFillSetEnabled"}, {"skipSetConfirm"}, {"operationTimeouts"}, {"updates"},
	{"traps", "nativeNotifications"}, {"monitor", "systemNotifications"}, {"monitor", "alertSound"},
}

// takeOut takes what is at path out of doc, and gives it.
func takeOut(doc map[string]any, path []string) (any, bool) {
	for _, k := range path[:len(path)-1] {
		next, ok := doc[k].(map[string]any)
		if !ok {
			return nil, false
		}
		doc = next
	}
	k := path[len(path)-1]
	v, ok := doc[k]
	delete(doc, k)
	return v, ok
}

func putIn(doc map[string]any, path []string, v any) {
	for _, k := range path[:len(path)-1] {
		next, ok := doc[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			doc[k] = next
		}
		doc = next
	}
	doc[path[len(path)-1]] = v
}

// splitSettings leaves to the team neither what is ownSettings nor which targets
// are switched off: that says where one's own operations go, and one person's
// choice would be another's surprise.
func splitSettings(whole map[string]any) parts {
	p := parts{team: whole, own: map[string]any{}, of: map[string]any{}}
	for _, path := range ownSettings {
		if v, ok := takeOut(whole, path); ok {
			putIn(p.own, path, v)
		}
	}
	text, ok := whole["targets"].(string)
	if !ok {
		return p
	}
	list, off := parseTargets(text), []any{}
	for i := range list {
		if !list[i].Enabled {
			off = append(off, list[i].Address)
			list[i].Enabled = true
		}
	}
	whole["targets"] = serializeTargets(list)
	if len(off) > 0 {
		p.of["off"] = off
	}
	return p
}

// lookUp is what is at path in doc.
func lookUp(doc map[string]any, path []string) (any, bool) {
	for _, k := range path[:len(path)-1] {
		doc, _ = doc[k].(map[string]any)
	}
	v, ok := doc[path[len(path)-1]]
	return v, ok
}

func joinSettings(p parts) map[string]any {
	whole := p.team
	for _, path := range ownSettings {
		if v, ok := lookUp(p.own, path); ok {
			putIn(whole, path, v)
		}
	}
	text, ok := whole["targets"].(string)
	if off, _ := p.of["off"].([]any); ok && len(off) > 0 {
		list := parseTargets(text)
		for i := range list {
			list[i].Enabled = !slices.Contains(off, any(list[i].Address))
		}
		whole["targets"] = serializeTargets(list)
	}
	return whole
}

// MapViewKey is what the places of a view of a map are kept under: "site",
// "site core".
func MapViewKey(core bool, by string) string {
	if by == "" {
		by = "network"
	}
	if core {
		by += " core"
	}
	return by
}

// OwnMapFields are the fields of a map that are how one person looks at it, and
// OwnMapsFields those of the document. The places of the view shown are kept with
// the map itself, as those of the others are kept under theirs (mapView): a team
// has them all under theirs, since each person shows another.
var (
	OwnMapFields  = []string{"group", "core", "joined", "folded", "traffic", "layers"}
	OwnMapsFields = []string{"shown", "still"}
	MapViewFields = []string{"w", "h", "spots", "shape", "from"}
)

func mapViewKeyOf(own map[string]any) string {
	core, _ := own["core"].(bool)
	by, _ := own["group"].(string)
	return MapViewKey(core, by)
}

func splitMaps(whole map[string]any) parts {
	p := parts{team: whole, own: map[string]any{}, of: map[string]any{}}
	for _, k := range OwnMapsFields {
		if v, ok := takeOut(whole, []string{k}); ok {
			p.of[k] = v
		}
	}
	looks := map[string]any{}
	list, _ := whole["maps"].([]any)
	for _, m := range list {
		m, ok := m.(map[string]any)
		id, _ := m["id"].(string)
		if !ok || id == "" {
			continue
		}
		own := map[string]any{}
		for _, k := range OwnMapFields {
			if v, ok := takeOut(m, []string{k}); ok {
				own[k] = v
			}
		}
		if len(own) > 0 {
			looks[id] = own
		}
		places := map[string]any{}
		for _, k := range MapViewFields {
			if v, ok := takeOut(m, []string{k}); ok {
				places[k] = v
			}
		}
		if len(places) > 0 {
			putIn(m, []string{"others", mapViewKeyOf(own)}, places)
		}
	}
	if len(looks) > 0 {
		p.of["looks"] = looks
	}
	return p
}

func joinMaps(p parts) map[string]any {
	whole := p.team
	for _, k := range OwnMapsFields {
		if v, ok := p.of[k]; ok {
			whole[k] = v
		}
	}
	looks, _ := p.of["looks"].(map[string]any)
	list, _ := whole["maps"].([]any)
	for _, m := range list {
		m, ok := m.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		own, _ := looks[id].(map[string]any)
		maps.Copy(m, own)
		others, _ := m["others"].(map[string]any)
		if places, ok := takeOut(m, []string{"others", mapViewKeyOf(own)}); ok {
			if places, ok := places.(map[string]any); ok {
				maps.Copy(m, places)
			}
			if len(others) == 0 {
				delete(m, "others")
			}
		}
	}
	return whole
}

// splitPlans leaves to each person what they have the devices of a plan gathered by. All
// the rest is what was drawn.
func splitPlans(whole map[string]any) parts {
	p := parts{team: whole, own: map[string]any{}, of: map[string]any{}}
	by := map[string]any{}
	for id, m := range whole {
		if m, ok := m.(map[string]any); ok {
			if v, ok := takeOut(m, []string{"group"}); ok {
				by[id] = v
			}
		}
	}
	if len(by) > 0 {
		p.of["groups"] = by
	}
	return p
}

func joinPlans(p parts) map[string]any {
	by, _ := p.of["groups"].(map[string]any)
	for id, v := range by {
		if m, ok := p.team[id].(map[string]any); ok {
			m["group"] = v
		}
	}
	return p.team
}

// teamPart is a document less what is a person's.
func teamPart(key, text string) (string, error) {
	doc, err := team.Read(text)
	if err != nil {
		return "", err
	}
	return team.Write(teamDocuments[key].split(doc).team)
}

// arrangesTargets are the fields of the settings that name and arrange the targets
// and do nothing else: an operator's to change. Every other one says who is asked,
// how or as whom.
var arrangesTargets = []string{"targetGroups", "targetGroupAssignments", "targetLocations", assetsField, TargetSinceField}

// arranges says that an edit of a team's document only names or arranges. listed
// says which addresses are targets: a line is named again, never added, taken away
// or given another address, or whoever may name could have the server ask their own
// computer and be sent the community it uses.
func arranges(key string, e team.Edit, listed func(address string) bool) bool {
	if key != settingsKey {
		return true
	}
	if len(e.Path) == 0 {
		return false
	}
	if e.Path[0].Field == "targets" {
		if e.Order != nil {
			return len(e.Path) == 1
		}
		return len(e.Path) == 2 && e.Value != nil && listed(e.Path[1].Element)
	}
	return slices.Contains(arrangesTargets, e.Path[0].Field)
}

// personal says that an edit is of something a team does not share.
func personal(key string, e team.Edit) bool {
	fields := make([]string, len(e.Path))
	for i, s := range e.Path {
		fields[i] = s.Field
	}
	at := strings.Join(fields, "/") + "/"
	if key == settingsKey {
		return slices.ContainsFunc(ownSettings, func(p []string) bool { return strings.HasPrefix(at, strings.Join(p, "/")+"/") })
	}
	switch {
	case key == cablesKey:
		return false
	case key == plansKey:
		return len(fields) > 1 && fields[1] == "group"
	case len(fields) == 0:
		return false
	case fields[0] == "maps" && len(fields) > 2:
		return slices.Contains(OwnMapFields, fields[2]) || slices.Contains(MapViewFields, fields[2])
	}
	return slices.Contains(OwnMapsFields, fields[0])
}

// forgets says that a change comes of not knowing what it takes away: a window from before the
// cables had a type writes a plan again without it, where one that knows it writes "".
func forgets(key string, e team.Edit) bool {
	return key == plansKey && e.Value == nil && e.Order == nil && len(e.Path) == 5 && e.Path[2].Field == "cables" &&
		(e.Path[4].Field == "cableType" || e.Path[4].Field == "cableId")
}
