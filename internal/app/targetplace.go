package app

import (
	"encoding/json"
	"strings"
	"unicode"

	"SnmpLens/pkg/topology"
)

// TargetPlace is where a target is, as the person who looks after it says:
// kept with the target, on this machine, and never read from the device nor
// written to it. What the device says of itself is its sysLocation, which is
// often years old, and the two are shown apart.
type TargetPlace struct {
	Site     string `json:"site,omitempty"`
	Building string `json:"building,omitempty"`
	Floor    string `json:"floor,omitempty"`
	Room     string `json:"room,omitempty"`
	Rack     string `json:"rack,omitempty"`
	// Unit is where in the rack: "38", "U38", "38-40".
	Unit  string `json:"unit,omitempty"`
	Notes string `json:"notes,omitempty"`
}

// MaxPlaceField and MaxPlaceNotes are how long a field of a place may be, in
// characters.
const (
	MaxPlaceField = 80
	MaxPlaceNotes = 1000
)

// Empty says that nothing is known of where the target is.
func (p TargetPlace) Empty() bool { return p == TargetPlace{} }

// OnMap is the place as a map sorts its devices by.
func (p TargetPlace) OnMap() topology.Place {
	return topology.Place{Site: p.Site, Building: p.Building, Floor: p.Floor, Room: p.Room, Rack: p.Rack, Unit: p.Unit}
}

// clean is p as it is kept: each field on one line, trimmed and cut; the notes
// keep their lines.
func (p TargetPlace) clean() TargetPlace {
	for _, f := range []*string{&p.Site, &p.Building, &p.Floor, &p.Room, &p.Rack, &p.Unit} {
		*f = cutRunes(strings.Join(strings.FieldsFunc(*f, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " "), MaxPlaceField)
	}
	p.Notes = cutRunes(strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return ' '
		}
		return r
	}, strings.ReplaceAll(p.Notes, "\r\n", "\n"))), MaxPlaceNotes)
	return p
}

// over is p with the fields q gives written over its own; one q leaves empty
// is kept.
func (p TargetPlace) over(q TargetPlace) TargetPlace {
	for _, f := range [][2]*string{
		{&p.Site, &q.Site}, {&p.Building, &q.Building}, {&p.Floor, &q.Floor}, {&p.Room, &q.Room},
		{&p.Rack, &q.Rack}, {&p.Unit, &q.Unit}, {&p.Notes, &q.Notes},
	} {
		if strings.TrimSpace(*f[1]) != "" {
			*f[0] = *f[1]
		}
	}
	return p
}

// assetsField is what the targets are called in a register of assets kept elsewhere, by
// address. It is no part of targetLocations, which a version that does not know it
// writes whole, as it reads it: naming one target from such a window would take them
// from every other.
const assetsField = "targetAssets"

func cleanAsset(id string) string { return TargetPlace{Unit: id}.clean().Unit }

// assetsOf is the document's, those of targets the list holds.
func assetsOf(d settingsDoc, list []Target) map[string]string {
	var raws map[string]json.RawMessage
	field(d, &raws, assetsField)
	out := map[string]string{}
	for _, t := range list {
		var id string
		if raw, ok := raws[t.Address]; ok && json.Unmarshal(raw, &id) == nil {
			if id = cleanAsset(id); id != "" {
				out[t.Address] = id
			}
		}
	}
	return out
}

// Asset is what a target is called in the register of assets it is in, "" when nobody
// said.
func (b *TargetBook) Asset(address string) string { return b.assets[address] }

// Assets says whether one target at least has one.
func (b *TargetBook) Assets() bool { return len(b.assets) > 0 }

// SetAsset says what a target is called in the register of assets, "" for nothing.
func (b *TargetBook) SetAsset(address, id string) {
	if b.index(address) < 0 {
		return
	}
	if b.assets == nil {
		b.assets = map[string]string{}
	}
	if id = cleanAsset(id); id == "" {
		delete(b.assets, address)
	} else {
		b.assets[address] = id
	}
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

// placesOf is the document's places: those of targets the list holds, each
// read by itself, so that one of another shape does not cost the others.
func placesOf(d settingsDoc, list []Target) map[string]TargetPlace {
	var raws map[string]json.RawMessage
	field(d, &raws, "targetLocations")
	out := map[string]TargetPlace{}
	for _, t := range list {
		var p TargetPlace
		if raw, ok := raws[t.Address]; ok && json.Unmarshal(raw, &p) == nil {
			if p = p.clean(); !p.Empty() {
				out[t.Address] = p
			}
		}
	}
	return out
}

// Place is where a target is, empty when nobody said.
func (b *TargetBook) Place(address string) TargetPlace { return b.places[address] }

// SetPlace says where a target is; an empty place says nothing.
func (b *TargetBook) SetPlace(address string, p TargetPlace) {
	if b.index(address) < 0 {
		return
	}
	if b.places == nil {
		b.places = map[string]TargetPlace{}
	}
	if p = p.clean(); p.Empty() {
		delete(b.places, address)
	} else {
		b.places[address] = p
	}
}
