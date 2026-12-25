package topology

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Group is devices of a map that something puts together.
type Group struct {
	// Key tells it from the others, however its name is written, and Name is what
	// it is called.
	Key, Name string
	// Around is the device a group nobody named is told by.
	Around string
	Nodes  []string
}

// How the site of a device is known: a person wrote it, the device says it, or it
// is that of what the device is plugged into.
const (
	SiteWritten = iota + 1
	SiteSaid
	SiteBeside
)

// SiteOf is how the site of a device is known, and Beside what it was taken from.
type SiteOf struct {
	How    int
	Beside string
}

// Sites sorts the devices of a map by the site they are in. written is what a person
// wrote of a node; what the node says of itself, its Location, is free text: "Paris,
// 3rd floor, rack 12" and "Rack 4 - PARIS" are one site.
//
// A device nobody says anything of is in the site of what it is plugged into, a
// link between two routers leading elsewhere. Those that no cable joins to any of
// the others are a group of their own, with no name.
func Sites(g *Graph, written map[string]string) ([]Group, map[string]SiteOf) {
	how := map[string]SiteOf{}
	at := map[string]string{} // the key of each node's
	spelt := map[string]map[string]int{}
	put := func(id, name string, by SiteOf) {
		key := SiteKey(name)
		at[id], how[id] = key, by
		if spelt[key] == nil {
			spelt[key] = map[string]int{}
		}
		spelt[key][name]++
	}
	var known [][]string // the words of the sites a person wrote
	names := map[string]string{}
	for _, n := range g.Nodes {
		if name := strings.TrimSpace(written[n.ID]); SiteKey(name) != "" {
			put(n.ID, name, SiteOf{How: SiteWritten})
			if key := SiteKey(name); names[key] == "" {
				names[key], known = name, append(known, strings.Fields(key))
			}
		}
	}
	// The longest first: "Paris Nord" is not "Paris".
	slices.SortStableFunc(known, func(a, b []string) int { return len(b) - len(a) })

	parts := map[string][]string{}
	for _, n := range g.Nodes {
		if at[n.ID] != "" || n.Location == "" {
			continue
		}
		words := strings.Fields(SiteKey(n.Location))
		if i := slices.IndexFunc(known, func(k []string) bool { return holdsWords(words, k) }); i >= 0 {
			put(n.ID, names[strings.Join(known[i], " ")], SiteOf{How: SiteSaid})
			continue
		}
		if p := siteParts(n.Location); len(p) > 0 {
			parts[n.ID] = p
		}
	}
	// What is plugged into what, a link between two routers leading elsewhere.
	kinds := map[string]string{}
	for _, n := range g.Nodes {
		kinds[n.ID] = n.Kind
	}
	linked := map[string][]string{}
	for i := range g.Links {
		if l := &g.Links[i]; l.Wired() && l.A != l.B && (kinds[l.A] != "router" || kinds[l.B] != "router") {
			linked[l.A], linked[l.B] = append(linked[l.A], l.B), append(linked[l.B], l.A)
		}
	}
	last := siteIsLast(parts, linked)
	for _, n := range g.Nodes {
		if p := parts[n.ID]; len(p) > 0 {
			name := p[0]
			if last {
				name = p[len(p)-1]
			}
			put(n.ID, name, SiteOf{How: SiteSaid})
		}
	}

	// From each of them outwards, by the cables.
	spread := func(from []string) {
		for len(from) > 0 {
			id := from[0]
			from = from[1:]
			for _, o := range linked[id] {
				if at[o] == "" {
					at[o], how[o] = at[id], SiteOf{How: SiteBeside, Beside: id}
					from = append(from, o)
				}
			}
		}
	}
	// What carries the others is asked first, and is what a group is told by.
	order := make([]string, 0, len(g.Nodes))
	for _, carries := range []bool{true, false} {
		for _, n := range g.Nodes {
			if (n.Kind == "switch" || n.Kind == "router") == carries {
				order = append(order, n.ID)
			}
		}
	}
	spread(slices.DeleteFunc(slices.Clone(order), func(id string) bool { return at[id] == "" }))
	around := map[string]string{}
	slices.SortStableFunc(order, func(a, b string) int { return len(linked[b]) - len(linked[a]) })
	for _, id := range order {
		if at[id] == "" && len(linked[id]) > 0 {
			key := "~" + id
			at[id], around[key] = key, id
			spread([]string{id})
		}
	}

	in := map[string]*Group{}
	var out []*Group
	for _, n := range g.Nodes {
		key := at[n.ID]
		if key == "" {
			continue
		}
		if in[key] == nil {
			in[key] = &Group{Key: key, Name: cmp.Or(names[key], mostWritten(spelt[key])), Around: around[key]}
			out = append(out, in[key])
		}
		in[key].Nodes = append(in[key].Nodes, n.ID)
	}
	groups := make([]Group, len(out))
	for i, o := range out {
		groups[i] = *o
	}
	return groups, how
}

// mostWritten is the way a name is written most often.
func mostWritten(spelt map[string]int) string {
	best := ""
	for _, name := range slices.Sorted(maps.Keys(spelt)) {
		if best == "" || spelt[name] > spelt[best] {
			best = name
		}
	}
	return best
}

// SiteKey is a name as two people would write it the same: in lower case, its
// words apart by one space, and nothing but them.
func SiteKey(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

func holdsWords(words, some []string) bool {
	for i := 0; i+len(some) <= len(words); i++ {
		if slices.Equal(words[i:i+len(some)], some) {
			return true
		}
	}
	return false
}

// siteIsLast says whether the site is at the end of what the devices say, "rack 4,
// Paris", or at its beginning, "Paris, rack 4": where what is cabled together says
// the same, or else where fewer names are met. An end that is the same everywhere is
// a country's or a company's, and tells nothing apart.
func siteIsLast(parts, linked map[string][]string) bool {
	first, last := map[string]bool{}, map[string]bool{}
	agree := 0
	for id, p := range parts {
		if len(p) > 1 {
			first[SiteKey(p[0])], last[SiteKey(p[len(p)-1])] = true, true
		}
		for _, o := range linked[id] {
			if q := parts[o]; len(q) > 0 {
				if SiteKey(p[0]) == SiteKey(q[0]) {
					agree--
				}
				if SiteKey(p[len(p)-1]) == SiteKey(q[len(q)-1]) {
					agree++
				}
			}
		}
	}
	switch {
	case len(last) < 2:
		return false
	case len(first) < 2 || agree != 0:
		return len(first) < 2 || agree > 0
	}
	return len(last) < len(first)
}

var (
	sitePosition  = regexp.MustCompile(`\[[^\]]*\]|\([-+0-9.,;° ]*\)`)
	siteSeparator = regexp.MustCompile(`[,;/\\|>»\r\n]+|\s[-–—]+\s`)
	// siteAttached is a detail and its number in one word: "rack12", "U4".
	siteAttached = regexp.MustCompile(`^(rack|baie|bay|room|salle|floor|row|bat|bât|bldg|r|u|b)[-#.]?\d+[a-z]?$`)
)

// siteDetails are the words for a place in a site, in the languages SnmpLens
// speaks. An office is none: it is what many call a site.
var siteDetails = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(`rack racks baie armoire coffret schrank armario cabinet closet cupboard placard bay row rangée rangee reihe fila room salle local
		raum sala cuarto floor étage etage stock stockwerk planta piso level niveau ebene nivel shelf unit building bldg bâtiment batiment bât bat
		gebäude gebaeude edificio u`) {
		out[w] = true
	}
	return out
}()

// siteUnsaid is what is there when nobody wrote anything.
var siteUnsaid = func() map[string]bool {
	out := map[string]bool{}
	for _, s := range strings.Split(`unknown|unset|undefined|none|null|n a|na|not set|not specified|default|location|syslocation|snmp location|your location|
sitting on the dock of the bay|right here right now|inconnu|unbekannt|desconocido|未知|test|here|somewhere|tbd|todo|x|xx|xxx`, "|") {
		out[SiteKey(s)] = true
	}
	return out
}()

// siteParts are the names in what a device says of where it is, without those of a
// place in the site: a floor, a room, a rack. They are kept when there is nothing
// else and they have no number, "Server room".
func siteParts(said string) []string {
	if siteUnsaid[SiteKey(said)] {
		return nil
	}
	var names, details []string
	for _, part := range siteSeparator.Split(sitePosition.ReplaceAllString(said, " "), -1) {
		words := strings.Fields(strings.Trim(strings.TrimSpace(part), `"'.:_-`))
		cut, detail := len(words), false
		for i, w := range words {
			w = strings.Trim(strings.ToLower(w), ".:#")
			numbered := i+1 < len(words) && isCode(words[i+1])
			switch {
			case siteAttached.MatchString(w):
				cut = min(cut, i)
			case !siteDetails[w]:
				continue
			case i > 0 && words[i-1][0] >= '0' && words[i-1][0] <= '9': // "3rd floor"
				cut = min(cut, i-1)
			case numbered:
				cut = min(cut, i)
			default:
				detail = true
			}
		}
		name := strings.Trim(strings.Join(words[:cut], " "), " -:.,#")
		key := SiteKey(name)
		if key == "" || siteUnsaid[key] || !strings.ContainsFunc(key, unicode.IsLetter) {
			continue
		}
		if detail {
			details = append(details, name)
		} else {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return details
	}
	return names
}

// isCode says that a word numbers what is before it: "12", "B2", "A".
func isCode(w string) bool {
	return strings.ContainsFunc(w, unicode.IsDigit) || len(w) == 1
}
