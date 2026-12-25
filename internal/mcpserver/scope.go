package mcpserver

import (
	"fmt"
	"slices"
	"strings"

	"SnmpLens/internal/app"
)

// narrowed is what of the map a question is about: a network of hundreds of devices is
// read whole, and answered for a part at a time.
type narrowed struct {
	Around string `json:"around,omitempty" jsonschema:"keep only this device, by its address, label or name, and what is linked to it"`
	Site   string `json:"site,omitempty" jsonschema:"keep only the devices of this site, as the map gives it, and the links that leave it"`
	Group  string `json:"group,omitempty" jsonschema:"keep only the devices of this group, as the targets tool gives it"`
	Kind   string `json:"kind,omitempty" jsonschema:"keep only the devices of this kind: switch, router, server, ap, phone, printer, ups and the like"`
}

func (n narrowed) words() string {
	var out []string
	for _, w := range []struct{ of, is string }{{"around", n.Around}, {"site", n.Site}, {"group", n.Group}, {"kind", n.Kind}} {
		if w.is != "" {
			out = append(out, w.of+" "+w.is)
		}
	}
	return strings.Join(out, ", ")
}

// scope is the devices and the links that are kept.
type scope struct {
	node func(id string) bool
	link func(a, b string) bool
}

// scope is what of the map n keeps. Around a device, the links are those between what is
// kept; otherwise one that leaves is kept too, with the name of where it goes.
func (m mapWords) scope(n narrowed) (scope, error) {
	near := func(string) bool { return true }
	if n.Around != "" {
		at, err := m.Node(n.Around)
		if err != nil {
			return scope{}, err
		}
		set := map[string]bool{at: true}
		for _, l := range m.Links {
			if l.A == at || l.B == at {
				set[l.A], set[l.B] = true, true
			}
		}
		near = func(id string) bool { return set[id] }
	}
	var kept []func(string) bool
	if n.Site != "" {
		s, err := app.SiteNamed(m.Sites, n.Site)
		if err != nil {
			return scope{}, err
		}
		set := map[string]bool{}
		for _, id := range s.Nodes {
			set[id] = true
		}
		kept = append(kept, func(id string) bool { return set[id] })
	}
	if group := strings.TrimSpace(n.Group); group != "" {
		kept = append(kept, func(id string) bool { return strings.EqualFold(m.Asked[id].Group, group) })
	}
	if kind := strings.TrimSpace(n.Kind); kind != "" {
		kinds := map[string]string{}
		var known []string
		for i := range m.Nodes {
			k := m.Nodes[i].Kind
			kinds[m.Nodes[i].ID] = k
			if k != "" && !slices.Contains(known, k) {
				known = append(known, k)
			}
		}
		if !slices.ContainsFunc(known, func(k string) bool { return strings.EqualFold(k, kind) }) {
			slices.Sort(known)
			return scope{}, fmt.Errorf("no device of the map is of the kind %q: they are %s", kind, strings.Join(known, ", "))
		}
		kept = append(kept, func(id string) bool { return strings.EqualFold(kinds[id], kind) })
	}
	in := func(id string) bool {
		return !slices.ContainsFunc(kept, func(keep func(string) bool) bool { return !keep(id) })
	}
	out := scope{
		node: func(id string) bool { return near(id) && in(id) },
		link: func(a, b string) bool { return near(a) && near(b) && (in(a) || in(b)) },
	}
	if n.Group != "" && !slices.ContainsFunc(m.ids(), out.node) {
		return scope{}, fmt.Errorf("no device of the map is in a group named %q", n.Group)
	}
	return out, nil
}

func (m mapWords) ids() []string {
	out := make([]string, len(m.Nodes))
	for i := range m.Nodes {
		out[i] = m.Nodes[i].ID
	}
	return out
}

// sitesOf is the name of the site each node is in.
func (m mapWords) sitesOf() map[string]string {
	out := map[string]string{}
	for i := range m.Sites {
		for _, id := range m.Sites[i].Nodes {
			out[id] = m.Sites[i].Name
		}
	}
	return out
}
