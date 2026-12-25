package topology

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Place is where in a site a device is. A number is kept as one, "2" and not "2nd
// floor", and anything else as it was written.
type Place struct{ Site, Building, Floor, Room, Rack, Unit string }

// PlaceLevel is how finely the devices of a site are sorted.
type PlaceLevel int

const (
	ByFloor PlaceLevel = iota + 1
	ByRoom
	ByRack
)

// parts are what a place is told by at a level, but for its site.
func (p Place) parts(level PlaceLevel) []string {
	return []string{p.Building, p.Floor, p.Room, p.Rack}[:level+1]
}

// Said says that a place is known at a level.
func (p Place) Said(level PlaceLevel) bool { return p.parts(level)[level] != "" }

// PlaceGroup is the devices of one place.
type PlaceGroup struct {
	// Group is the place: its Name and what it is Around are its site's.
	Group
	// Keys are the site and each part of the place as two people would write them
	// the same, "" for one nobody said; Place is how they are written.
	Keys  []string
	Place Place
	// Unsaid says that nobody said of these devices what they are sorted by.
	Unsaid bool
}

// The parts of a place a word may be of.
const (
	detailBuilding = iota + 1
	detailFloor
	detailRoom
	detailRow
	detailRack
	detailUnit
)

// siteDetails are the words for a place in a site, in the languages SnmpLens
// speaks. An office is none: it is what many call a site.
var siteDetails = func() map[string]int {
	out := map[string]int{}
	for detail, words := range map[int]string{
		detailBuilding: "building bldg bâtiment batiment bât bat gebäude gebaeude edificio",
		detailFloor:    "floor étage etage stock stockwerk planta piso level niveau ebene nivel",
		detailRoom:     "room salle local raum sala cuarto closet cupboard placard",
		detailRow:      "row rangée rangee reihe fila",
		detailRack:     "rack racks baie bay armoire coffret schrank armario cabinet shelf",
		detailUnit:     "u unit",
	} {
		for _, w := range strings.Fields(words) {
			out[w] = detail
		}
	}
	return out
}()

// siteAttached is a detail and its number in one word: "rack12", "U4", "u12-14".
var siteAttached = regexp.MustCompile(`^(?:(rack|baie|bay|room|salle|floor|row|bat|bât|bldg|r|b)[-#.]?(\d+[a-z]?)|(u)[-#.]?(\d+(?:-u?\d+)?))$`)

// attachedDetail is what such a word says, 0 when it is none.
func attachedDetail(w string) (detail int, value string) {
	m := siteAttached.FindStringSubmatch(w)
	switch {
	case m == nil:
		return 0, ""
	case m[3] != "":
		return detailUnit, m[4]
	case m[1] == "r":
		return detailRack, m[2]
	case m[1] == "b":
		return detailBuilding, m[2]
	}
	return siteDetails[m[1]], m[2]
}

// detailWord is a word as those are written.
func detailWord(w string) string { return strings.Trim(strings.ToLower(w), ".:#") }

// SaidPlace reads where in its site a device says it is: "Paris, 3rd floor, network
// room, rack 12, U4". What it says of the site is Sites' to read.
func SaidPlace(said string) Place {
	if siteUnsaid[SiteKey(said)] {
		return Place{}
	}
	var out Place
	row := ""
	set := func(detail int, value string) {
		at := map[int]*string{detailBuilding: &out.Building, detailFloor: &out.Floor, detailRoom: &out.Room, detailRow: &row,
			detailRack: &out.Rack, detailUnit: &out.Unit}[detail]
		if *at == "" {
			*at = strings.Trim(value, `"'.:,;#_ `)
		}
	}
	for _, part := range siteSeparator.Split(sitePosition.ReplaceAllString(said, " "), -1) {
		part = strings.Trim(strings.TrimSpace(part), `"'.:_`)
		words := strings.Fields(part)
		for i := 0; i < len(words); i++ {
			w := detailWord(words[i])
			if detail, value := attachedDetail(w); detail != 0 {
				set(detail, value)
				continue
			}
			detail := siteDetails[w]
			switch {
			case detail == 0:
			case i+1 < len(words) && isCode(words[i+1]):
				i++
				set(detail, words[i])
			case detail == detailFloor && i > 0 && unicode.IsDigit(rune(words[i-1][0])): // "3rd floor"
				digits := strings.IndexFunc(words[i-1], func(r rune) bool { return !unicode.IsDigit(r) })
				if digits < 0 {
					digits = len(words[i-1])
				}
				set(detail, words[i-1][:digits])
			case detail != detailUnit && detail != detailRow:
				set(detail, part) // "Server room"
			}
		}
	}
	if row != "" && out.Rack != "" {
		out.Rack = row + "-" + out.Rack // the racks of each row have the same numbers
	}
	return out
}

// tidy is what a person wrote with a number for each part that is one: "2e étage",
// in the field for the floor, is "2".
func (p Place) tidy() Place {
	for _, f := range []struct {
		at *string
		of func(Place) string
	}{
		{&p.Building, func(q Place) string { return q.Building }}, {&p.Floor, func(q Place) string { return q.Floor }},
		{&p.Room, func(q Place) string { return q.Room }}, {&p.Rack, func(q Place) string { return q.Rack }},
	} {
		*f.at = strings.TrimSpace(*f.at)
		if read := f.of(SaidPlace(*f.at)); read != "" {
			*f.at = read
		}
	}
	p.Site, p.Unit = strings.TrimSpace(p.Site), strings.TrimSpace(p.Unit)
	return p
}

// placeKey is a part of a place as two people would write it the same.
func placeKey(value string) string {
	key := SiteKey(value)
	if n, err := strconv.Atoi(key); err == nil {
		key = strconv.Itoa(n)
		if strings.HasPrefix(value, "-") {
			key = "-" + key // a basement
		}
	}
	return key
}

// Numbered says that a part of a place is a number or a letter, which says nothing
// without what it numbers.
func Numbered(value string) bool {
	return value != "" && !strings.Contains(value, " ") && isCode(value)
}

// TopUnit is the highest unit of a rack a device has, 0 when that is not said: "38",
// "U38", "38-40".
func (p Place) TopUnit() int {
	top := 0
	for _, f := range strings.FieldsFunc(p.Unit, func(r rune) bool { return r < '0' || r > '9' }) {
		if n, err := strconv.Atoi(f); err == nil && n <= maxUnit {
			top = max(top, n)
		}
	}
	return top
}

// maxUnit is higher than any rack.
const maxUnit = 100

// Places sorts the devices of a map by where in their site they are, and gives the
// place of each. written is what a person wrote of a node, which comes first, part
// by part; the rest is read from its Location.
//
// A device at the end of the network of which nothing is said is on the floor of
// what it is plugged into, and in no room: the switch is in a cupboard and it is
// not. Those of which nobody says what they are sorted by are together, a group for
// each floor that is known of them.
func Places(g *Graph, written map[string]Place, level PlaceLevel) ([]PlaceGroup, map[string]SiteOf, map[string]Place) {
	site := map[string]string{}
	for id, w := range written {
		site[id] = cmp.Or(w.Site, w.Building)
	}
	sites, how := Sites(g, site)
	in := map[string]*Group{}
	for i := range sites {
		for _, id := range sites[i].Nodes {
			in[id] = &sites[i]
		}
	}
	siteKey := func(id string) string {
		if in[id] == nil {
			return ""
		}
		return in[id].Key
	}
	at, by := make(placed, len(g.Nodes)), map[string]int{}
	for _, n := range g.Nodes {
		said, w := SaidPlace(n.Location), written[n.ID].tidy()
		if w.Site == "" {
			w.Building = "" // it is the site's name
		}
		p := Place{Site: w.Site}
		says := []string{said.Building, said.Floor, said.Room, said.Rack, said.Unit}
		for i, own := range []string{w.Building, w.Floor, w.Room, w.Rack, w.Unit} {
			value, known := own, SiteWritten
			switch {
			case own == "":
				if value, known = says[i], SiteSaid; placeKey(value) == siteKey(n.ID) {
					value = "" // "Server room" may be all it says, and is its site
				}
			case says[i] != "" && placeKey(says[i]) != placeKey(own):
				clear(says[i:]) // it has moved since: the rest it says is of where it was
			}
			*[]*string{&p.Building, &p.Floor, &p.Room, &p.Rack, &p.Unit}[i] = value
			if i == int(level) && value != "" {
				by[n.ID] = known
			}
		}
		at[n.ID] = p
	}
	at.fill(g, siteKey)
	beside := at.spread(g, siteKey)
	for id, o := range beside {
		if at[id].Said(level) {
			by[id], how[id] = SiteBeside, SiteOf{How: SiteBeside, Beside: o}
		}
	}

	found := map[string]int{}
	var out []PlaceGroup
	for _, n := range g.Nodes {
		p, keys := at[n.ID], []string{siteKey(n.ID)}
		if level == ByRack && !p.Said(level) {
			p.Room = "" // the switch in its cupboard stays with what is plugged into it
		}
		for _, part := range p.parts(level) {
			keys = append(keys, placeKey(part))
		}
		key := strings.Join(keys, "/")
		if strings.Trim(key, "/") == "" {
			continue
		}
		i, ok := found[key]
		if !ok {
			i = len(out)
			found[key] = i
			o := PlaceGroup{Keys: keys, Place: p, Unsaid: !p.Said(level)}
			o.Key = key
			if s := in[n.ID]; s != nil {
				o.Name, o.Around = s.Name, s.Around
			}
			out = append(out, o)
		}
		out[i].Nodes = append(out[i].Nodes, n.ID)
		if by[n.ID] != SiteBeside {
			how[n.ID] = SiteOf{How: by[n.ID]}
		}
	}
	return out, how, at
}

// placed has the place of each device.
type placed map[string]Place

// fill gives a rack its room and a room its floor where some devices say it and
// others do not, when there is only one it can be: "Paris, rack 12" is the rack 12
// of the server room, if no other room of Paris has one.
func (at placed) fill(g *Graph, site func(string) string) {
	for _, level := range []PlaceLevel{ByRoom, ByRack} {
		known := map[string]map[string]Place{}
		of := func(id string) string {
			p := at[id]
			return strings.Join([]string{site(id), strconv.Itoa(int(level)), placeKey(p.parts(level)[level])}, "/")
		}
		over := func(p Place) string {
			key := ""
			for _, part := range p.parts(level)[:level] {
				key += "/" + placeKey(part)
			}
			return key
		}
		none := over(Place{})
		for _, n := range g.Nodes {
			if p := at[n.ID]; p.Said(level) && over(p) != none {
				if known[of(n.ID)] == nil {
					known[of(n.ID)] = map[string]Place{}
				}
				known[of(n.ID)][over(p)] = p
			}
		}
		for _, n := range g.Nodes {
			p := at[n.ID]
			if !p.Said(level) || over(p) != none || len(known[of(n.ID)]) != 1 {
				continue
			}
			for _, q := range known[of(n.ID)] {
				p.Building, p.Floor = q.Building, q.Floor
				if level == ByRack {
					p.Room = q.Room
				}
			}
			at[n.ID] = p
		}
	}
}

// spread gives the devices at the end of the network of which nothing is said the
// floor of what they are plugged into, and says what that is.
func (at placed) spread(g *Graph, site func(string) string) map[string]string {
	ends := map[string]bool{}
	var from, last []string // the switches first: they are what the rest hangs from
	for _, n := range g.Nodes {
		p, carries := at[n.ID], n.Kind == "switch" || n.Kind == "router"
		ends[n.ID] = !carries && p.Building+p.Floor+p.Room+p.Rack == ""
		switch {
		case p.Floor == "":
		case carries:
			from = append(from, n.ID)
		default:
			last = append(last, n.ID)
		}
	}
	from = append(from, last...)
	linked := map[string][]string{}
	for i := range g.Links {
		if l := &g.Links[i]; l.Wired() && l.A != l.B {
			linked[l.A], linked[l.B] = append(linked[l.A], l.B), append(linked[l.B], l.A)
		}
	}
	beside := map[string]string{}
	for len(from) > 0 {
		id := from[0]
		from = from[1:]
		for _, o := range linked[id] {
			if ends[o] && beside[o] == "" && site(o) == site(id) {
				p := at[o]
				p.Building, p.Floor = at[id].Building, at[id].Floor
				at[o], beside[o] = p, id
				from = append(from, o)
			}
		}
	}
	return beside
}
